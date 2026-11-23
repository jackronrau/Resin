package wiring

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/ext/ipquality"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/ext/ipquality/wiring/testsupport"
	pinportstore "github.com/Resinat/Resin/internal/ext/pinport/store"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/testutil"
	"github.com/Resinat/Resin/internal/topology"
)

func TestNodeViewSelectsHealthyEnabledByEgressIP(t *testing.T) {
	enabled := subscription.NewSubscription("enabled", "Enabled", "", true, false)
	disabled := subscription.NewSubscription("disabled", "Disabled", "", false, false)
	subs := map[string]*subscription.Subscription{enabled.ID: enabled, disabled.ID: disabled}
	pool := newTestPool(func(id string) *subscription.Subscription { return subs[id] })
	target := netip.MustParseAddr("192.0.2.1")
	other := netip.MustParseAddr("192.0.2.2")
	v6 := netip.MustParseAddr("2001:db8::1")
	healthy := addTestNode(pool, 1, enabled.ID, netip.MustParseAddr("::ffff:192.0.2.1"))
	disabledNode := addTestNode(pool, 2, disabled.ID, target)
	unhealthy := addTestNode(pool, 3, enabled.ID, target)
	unhealthy.CircuitOpenSince.Store(1)
	otherNode := addTestNode(pool, 4, enabled.ID, other)
	v6Node := addTestNode(pool, 5, enabled.ID, v6)
	for _, entry := range []*node.NodeEntry{healthy, unhealthy, otherNode, v6Node} {
		enabled.ManagedNodes().StoreNode(entry.Hash, subscription.ManagedNode{})
	}
	disabled.ManagedNodes().StoreNode(disabledNode.Hash, subscription.ManagedNode{})

	view := newNodeView(pool)
	candidates := view.NodesForEgressIP(target)
	slices.SortFunc(candidates, func(a, b ipquality.Node) int { return int(a.Hash[0]) - int(b.Hash[0]) })
	want := []ipquality.Node{
		{Hash: healthy.Hash, Healthy: true, Enabled: true},
		{Hash: disabledNode.Hash, Healthy: true, Enabled: false},
		{Hash: unhealthy.Hash, Healthy: false, Enabled: true},
	}
	if !slices.Equal(candidates, want) {
		t.Fatalf("candidates = %+v, want %+v", candidates, want)
	}
	ips := make(map[netip.Addr]bool)
	view.RangeEgressIPs(func(ip netip.Addr) bool {
		ips[ip] = true
		return true
	})
	if len(ips) != 2 || !ips[target] || !ips[other] {
		t.Fatalf("IPv4 egress IPs = %v, want %s and %s", ips, target, other)
	}
	visits := 0
	view.RangeEgressIPs(func(netip.Addr) bool {
		visits++
		return false
	})
	if visits != 1 {
		t.Fatalf("visited %d IPs after early stop, want 1", visits)
	}
}

func TestWiringHotReloadAppliesConfig(t *testing.T) {
	pool := newTestPool(nil)
	firstIP := netip.MustParseAddr("192.0.2.1")
	addTestNode(pool, 1, "enabled", firstIP)
	second := addTestNode(pool, 2, "enabled", netip.Addr{})
	firstCheck, secondCheck := make(chan string, 1), make(chan string, 1)
	firstURL := blockingCheckService(t, firstCheck)
	secondServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			io.WriteString(w, `{"ok":true}`)
			return
		}
		secondCheck <- r.URL.Query().Get("ip")
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(secondServer.Close)
	secondURL := secondServer.URL
	timeouts := make(chan time.Duration, 2)
	client := secondServer.Client()
	transport := client.Transport
	client.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/check" {
			var remaining time.Duration
			if deadline, ok := req.Context().Deadline(); ok {
				remaining = time.Until(deadline)
			}
			timeouts <- remaining
		}
		return transport.RoundTrip(req)
	})
	rt := newTestRuntime(t, pool, Options{HTTPClient: client})
	if _, err := rt.ext.Config.Patch(fmt.Appendf(nil,
		`{"ipquality_workers":1,"ipquality_service_url":%q}`, firstURL)); err != nil {
		t.Fatal(err)
	}
	rt.Start()
	if got := receive(t, firstCheck); got != firstIP.String() {
		t.Fatalf("startup request for %s, want %s", got, firstIP)
	}
	if timeout := receive(t, timeouts); timeout <= time.Second {
		t.Fatalf("initial request deadline is in %v, want more than 1s", timeout)
	}
	nextIP := netip.MustParseAddr("192.0.2.2")
	pool.UpdateNodeEgressIP(second.Hash, &nextIP, nil)
	before, err := rt.service.Stats()
	if err != nil || before.InFlight != 1 || before.Queue.Healthy+before.Queue.Other != 1 || before.Service.URL != firstURL {
		t.Fatalf("stats after topology hook = %+v, error = %v", before, err)
	}
	if _, err := rt.ext.Config.Patch(fmt.Appendf(nil,
		`{"ipquality_workers":2,"ipquality_service_url":%q,"ipquality_service_timeout":"1s"}`, secondURL)); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, secondCheck); got != nextIP.String() {
		t.Fatalf("new endpoint received %s, want %s", got, nextIP)
	}
	if timeout := receive(t, timeouts); timeout <= 0 || timeout > time.Second {
		t.Fatalf("reloaded request deadline is in %v, want a deadline within 1s", timeout)
	}
	deadline := time.After(5 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		after, err := rt.service.Stats()
		if err != nil {
			t.Fatal(err)
		}
		if after.Service.URL == secondURL && after.InFlight == 1 && after.Completed == 1 &&
			after.Service.ConsecutiveFailures == 1 && after.Service.LastCheckError != nil &&
			strings.Contains(*after.Service.LastCheckError, "HTTP status 400 (after 1 attempt)") {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("expected the new endpoint's rejection to finish the second check: %+v", after)
		case <-ticker.C:
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestWiringHotReloadAppliesFailedRetryInterval(t *testing.T) {
	check := make(chan string, 1)
	serviceURL := blockingCheckService(t, check)
	rt := newTestRuntime(t, newTestPool(nil), Options{})
	if _, err := rt.ext.Config.Patch(fmt.Appendf(nil, `{"ipquality_service_url":%q}`, serviceURL)); err != nil {
		t.Fatal(err)
	}
	rt.Start()
	const ip = "192.0.2.1"
	records := store.New(rt.ext.Config.StateDB())
	if err := records.Upsert(store.Record{
		IP: ip, Status: store.StatusFailed, CheckedAtNS: time.Now().Add(-5 * time.Minute).UnixNano(),
	}); err != nil {
		t.Fatal(err)
	}
	if err := rt.service.Reconcile(); err != nil {
		t.Fatal(err)
	}
	if stats, err := rt.service.Stats(); err != nil || stats.Queue != (ipquality.QueueStats{}) || stats.InFlight != 0 {
		t.Fatalf("reconcile before PATCH = %+v, err = %v", stats, err)
	}

	mux := http.NewServeMux()
	rt.ext.Registry.Install(mux)
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPatch, "/api/v1/ext/config", strings.NewReader(`{"ipquality_failed_retry_interval":"1m"}`))
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("PATCH status = %d, body = %s", w.Code, w.Body)
	}
	if err := rt.service.Reconcile(); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, check); got != ip {
		t.Fatalf("reconcile after PATCH checked %s, want %s", got, ip)
	}
}

func TestWiringStopBeforeClose(t *testing.T) {
	pool := newTestPool(nil)
	entry := addTestNode(pool, 1, "enabled", netip.Addr{})
	inFlight := make(chan string, 1)
	serviceURL := blockingCheckService(t, inFlight)
	rt := newTestRuntime(t, pool, Options{})
	db := rt.ext.Config.StateDB()
	if _, err := rt.ext.Config.Patch(fmt.Appendf(nil,
		`{"ipquality_service_url":%q,"ipquality_reconcile_interval":"10ms"}`, serviceURL)); err != nil {
		t.Fatal(err)
	}
	rt.Start()
	// Updating the entry directly leaves reconciliation to discover its IP.
	entry.SetEgressIP(netip.MustParseAddr("192.0.2.1"))
	receive(t, inFlight)
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	stats, err := rt.service.Stats()
	if err == nil || stats.InFlight != 0 {
		t.Fatalf("after Close: service stats = %+v, want no in-flight work and DB closed, err = %v", stats, err)
	}
	if err := db.Ping(); err == nil {
		t.Fatal("state.db still open after Close")
	}
}

func TestPinnedIPCheckerUsesSharedState(t *testing.T) {
	rt := newTestRuntime(t, newTestPool(nil), Options{})
	db := rt.ext.Config.StateDB()
	check := pinnedIPChecker(db)
	ip := netip.MustParseAddr("192.0.2.1")
	if check(ip) {
		t.Fatal("missing pinned-port table reported a pinned IP")
	}
	if err := pinportstore.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := pinportstore.Insert(context.Background(), db, pinportstore.Row{
		ID: "disabled-binding", Port: 4567, IP: ip, Enabled: false,
	}); err != nil {
		t.Fatal(err)
	}
	if !check(ip) || check(netip.MustParseAddr("192.0.2.2")) {
		t.Fatal("pinned checker did not recognize the stored binding")
	}
}

func blockingCheckService(t *testing.T, requested chan<- string) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"ok":true}`) })
	mux.HandleFunc("GET /check", func(_ http.ResponseWriter, r *http.Request) {
		requested <- r.URL.Query().Get("ip")
		<-r.Context().Done()
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL
}

func newTestPool(lookup func(string) *subscription.Subscription) *topology.GlobalNodePool {
	return topology.NewGlobalNodePool(topology.PoolConfig{
		SubLookup:              lookup,
		MaxConsecutiveFailures: func() int { return 3 },
	})
}

func addTestNode(pool *topology.GlobalNodePool, id byte, subID string, ip netip.Addr) *node.NodeEntry {
	entry := node.NewNodeEntry(node.Hash{id}, nil, time.Now(), 0)
	entry.AddSubscriptionID(subID)
	entry.SetEgressIP(ip)
	outbound := testutil.NewNoopOutbound()
	entry.Outbound.Store(&outbound)
	pool.LoadNodeFromBootstrap(entry)
	return entry
}

func newTestRuntime(t *testing.T, pool *topology.GlobalNodePool, opts Options) *Runtime {
	t.Helper()
	rt, err := New(t.TempDir(), pool, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.ext.Config.Patch(fmt.Appendf(nil,
		`{"ipquality_service_url":%q}`, testsupport.FakeCheckService(t))); err != nil {
		rt.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := rt.Close(); err != nil {
			t.Error(err)
		}
	})
	return rt
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for worker")
		var zero T
		return zero
	}
}
