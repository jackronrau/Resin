package pinportapi

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/api"
	"github.com/Resinat/Resin/internal/ext/extapi"
	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/ext/pinport/pinporttest"
	"github.com/Resinat/Resin/internal/ext/pinport/store"
)

const (
	firstIP  = "192.0.2.1"
	secondIP = "192.0.2.2"
	thirdIP  = "192.0.2.3"
	timeout  = 3 * time.Second
)

type fakeQuality map[string]Quality

func (q fakeQuality) Summaries(ips []string) (map[string]Quality, error) {
	result := make(map[string]Quality)
	for _, ip := range ips {
		if summary, ok := q[ip]; ok {
			result[ip] = summary
		}
	}
	return result, nil
}

type fakeCandidates []Candidate

func (c fakeCandidates) EgressIPs() []Candidate { return c }

type fixture struct {
	deps      Deps
	db        *sql.DB
	node      pinport.Node
	startPort int
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	db, err := extstate.Open(t.TempDir())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, db.Close()) })
	requireOK(t, store.Migrate(db))

	startPort := findFreePorts(t, 5)
	cfg, err := extconfig.NewManager(db)
	requireOK(t, err)
	_, err = cfg.Patch(fmt.Appendf(nil, `{"pinport_port_start":%d,"pinport_port_end":%d}`, startPort, startPort+4))
	requireOK(t, err)

	ip1 := netip.MustParseAddr(firstIP)
	ip2 := netip.MustParseAddr(secondIP)
	node := pinport.Node{Hash: "first", EgressIP: ip1}
	nodes := pinporttest.NewFakeNodeSource(
		node,
		pinport.Node{Hash: "second", EgressIP: ip1},
		pinport.Node{Hash: "third", EgressIP: ip2},
	)
	upstream := pinporttest.NewFakeUpstream(t, node)
	dialer := pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
		"first":  {Address: upstream.Address},
		"second": {Address: upstream.Address},
	})
	svc, err := pinport.NewService(pinport.Options{
		DB: db, Config: cfg, Nodes: nodes, Dialer: dialer,
		ListenHost: "127.0.0.1", Logger: log.New(io.Discard, "", 0),
	})
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, svc.Close()) })
	return fixture{
		db: db, node: node, startPort: startPort,
		deps: Deps{
			Service: svc,
			Config:  cfg,
			Quality: fakeQuality{firstIP: {Score: new(87), Usage: new("residential"), Native: new(true)}},
			GeoCountry: func(ip netip.Addr) string {
				return map[string]string{firstIP: "US", secondIP: "CA", thirdIP: "us"}[ip.String()]
			},
			Candidates: fakeCandidates{{IP: ip1, HealthyNodes: 2}, {IP: ip2, HealthyNodes: 1}},
		},
	}
}

func (f fixture) registry() *extapi.Registry {
	reg := &extapi.Registry{}
	Register(reg, f.deps)
	return reg
}

func (f fixture) mux() http.Handler {
	mux := http.NewServeMux()
	f.registry().Install(mux)
	return mux
}

func findFreePorts(t *testing.T, count int) int {
	t.Helper()
	// Use a range separate from the service and wiring test binaries.
	const portStart, portEnd = 5000, 5999
	for start := portStart; start+count-1 <= portEnd; start++ {
		var listeners []net.Listener
		for port := start; port < start+count; port++ {
			listener, err := net.Listen("tcp", loopbackAddress(port))
			if err != nil {
				break
			}
			listeners = append(listeners, listener)
		}
		for _, listener := range listeners {
			requireOK(t, listener.Close())
		}
		if len(listeners) == count {
			return start
		}
	}
	t.Fatalf("could not find %d consecutive free loopback ports in %d–%d", count, portStart, portEnd)
	return 0
}

func loopbackAddress(port int) string { return fmt.Sprintf("127.0.0.1:%d", port) }

func request(handler http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func requireStatus(t *testing.T, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("HTTP status = %d, want %d, body = %s", rec.Code, status, rec.Body)
	}
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) T {
	t.Helper()
	requireStatus(t, rec, status)
	if contentType := rec.Header().Get("Content-Type"); !strings.HasPrefix(contentType, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", contentType)
	}
	var value T
	requireOK(t, json.Unmarshal(rec.Body.Bytes(), &value))
	return value
}

func assertAPIError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, messagePart string) {
	t.Helper()
	got := decode[api.ErrorResponse](t, rec, status).Error
	if got.Code != code || got.Message == "" || !strings.Contains(got.Message, messagePart) {
		t.Fatalf("error = %+v, want code %q and a message containing %q", got, code, messagePart)
	}
}

func createPort(t *testing.T, handler http.Handler, body string) portView {
	t.Helper()
	return decode[portView](t, request(handler, http.MethodPost, route, "", body), http.StatusCreated)
}

func listPorts(t *testing.T, handler http.Handler, query string) api.PageResponse[portView] {
	t.Helper()
	return decode[api.PageResponse[portView]](t, request(handler, http.MethodGet, route+query, "", ""), http.StatusOK)
}

func exchangeSOCKS5Data(t *testing.T, port int, node pinport.Node) {
	t.Helper()
	client, err := net.DialTimeout("tcp", loopbackAddress(port), timeout)
	requireOK(t, err)
	t.Cleanup(func() { _ = client.Close() })
	requireOK(t, client.SetDeadline(time.Now().Add(timeout)))

	_, err = client.Write([]byte{5, 1, 0})
	requireOK(t, err)
	expectBytes(t, client, []byte{5, 0})
	// CONNECT to a documentation address. The fake dialer routes it to the loopback upstream.
	_, err = client.Write([]byte{5, 1, 0, 1, 192, 0, 2, 100, 1, 187})
	requireOK(t, err)
	var reply [10]byte
	_, err = io.ReadFull(client, reply[:])
	requireOK(t, err)
	if reply[0] != 5 || reply[1] != 0 || reply[2] != 0 || reply[3] != 1 {
		t.Fatalf("CONNECT reply = % x, want a successful IPv4 reply", reply)
	}
	expectBytes(t, client, fmt.Appendf(nil, "%s %s\n", node.Hash, node.EgressIP))
	_, err = io.WriteString(client, "payload for the loopback upstream")
	requireOK(t, err)
}

func expectBytes(t *testing.T, reader io.Reader, want []byte) {
	t.Helper()
	got := make([]byte, len(want))
	_, err := io.ReadFull(reader, got)
	requireOK(t, err)
	if string(got) != string(want) {
		t.Fatalf("read %q, want %q", got, want)
	}
}
