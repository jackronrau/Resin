package pinport_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/ext/pinport/pinporttest"
	"github.com/Resinat/Resin/internal/ext/pinport/store"
)

var (
	oldSwitchNode = pinport.Node{Hash: "old", EgressIP: serviceIP}
	newSwitchNode = pinport.Node{Hash: "new", EgressIP: otherServiceIP}
)

func TestServiceSwitchKeepsPort(t *testing.T) {
	fixture := startSwitchFixture(t, pinporttest.DialBehavior{}, pinport.TestHooks{})
	oldClient := connectServicePort(t, fixture.port.Port, switchPayload(oldSwitchNode))
	oldBinding := readServiceBinding(t, fixture.service, fixture.port.Port)

	switched, err := fixture.service.Switch(t.Context(), fixture.port.ID, otherServiceIP)
	serviceOK(t, err)
	if switched.Port != fixture.port.Port || switched.ID != fixture.port.ID || switched.IP != otherServiceIP {
		t.Fatalf("switched port = %+v, want binding %q on port %d at %v", switched.Row, fixture.port.ID, fixture.port.Port, otherServiceIP)
	}
	if switched.ActiveConns != 1 || switched.Status != pinport.StatusDegraded || switched.HealthyNodes != 1 {
		t.Fatalf("switched port = %+v, want one active connection and one healthy node", switched)
	}
	binding := readServiceBinding(t, fixture.service, switched.Port)
	if binding.IP != otherServiceIP || binding.Version <= oldBinding.Version {
		t.Fatalf("switched binding = %+v, previous binding = %+v", binding, oldBinding)
	}

	newClient := connectServicePort(t, switched.Port, switchPayload(newSwitchNode))
	if got, want := newClient.RemoteAddr().String(), oldClient.RemoteAddr().String(); got != want {
		t.Fatalf("listener address = %q, want %q", got, want)
	}

	payload := []byte("keep relaying after switch")
	sendServiceBytes(t, oldClient, payload)
	serviceOK(t, oldClient.(*net.TCPConn).CloseWrite())
	waitServiceSignal(t, fixture.oldUpstream.Closed)
	assertServiceClientClosed(t, oldClient)
	if got := getPort(t, fixture.service, switched.ID).BytesUp; got != uint64(len(payload)) {
		t.Fatalf("bytes relayed after switch = %d, want %d", got, len(payload))
	}
}

func TestServiceSwitchRecordsHistory(t *testing.T) {
	db := openServiceDB(t)
	port := findServicePorts(t, 1)
	now := time.Unix(1, 0)
	service := startService(t, db, newServiceConfig(port, port), func(opts *pinport.Options) {
		opts.Now = func() time.Time { return now }
	})
	enabled := false
	info := createPort(t, service, pinport.CreateRequest{IP: serviceIP, Enabled: &enabled})

	const switches, limit = 23, 20
	events := make([]store.SwitchEvent, 0, switches)
	fromIP, toIP := serviceIP, otherServiceIP
	for range switches {
		now = now.Add(time.Second)
		events = append(events, store.SwitchEvent{FromIP: fromIP.String(), ToIP: toIP.String(), AtNS: now.UnixNano()})
		var err error
		info, err = service.Switch(t.Context(), info.ID, toIP)
		serviceOK(t, err)
		fromIP, toIP = toIP, fromIP
	}
	want := events[switches-limit:]
	var historyJSON string
	var lastSwitched int64
	query := "SELECT switch_history_json, last_switched_at_ns FROM ext_pinned_ports WHERE id = ?"
	serviceOK(t, db.QueryRowContext(t.Context(), query, info.ID).Scan(&historyJSON, &lastSwitched))
	var history []store.SwitchEvent
	serviceOK(t, json.Unmarshal([]byte(historyJSON), &history))
	if !slices.Equal(history, want) {
		t.Fatalf("persisted switch history = %+v, want %+v", history, want)
	}
	if !slices.Equal(info.SwitchHistory, want) {
		t.Fatalf("returned switch history = %+v, want %+v", info.SwitchHistory, want)
	}
	if lastSwitched != now.UnixNano() || info.LastSwitchedAtNS == nil || *info.LastSwitchedAtNS != lastSwitched {
		t.Fatalf("last switch timestamp in state.db = %d, returned row = %+v, want %d", lastSwitched, info.Row, now.UnixNano())
	}
}

func TestServiceSwitchRejectsOccupiedIP(t *testing.T) {
	db := openServiceDB(t)
	port := findServicePorts(t, 2)
	service := startService(t, db, newServiceConfig(port, port+1), nil)
	binding := createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	createPort(t, service, pinport.CreateRequest{IP: otherServiceIP, ForceShared: true})
	before := readServiceBinding(t, service, binding.Port)

	_, err := service.Switch(t.Context(), binding.ID, otherServiceIP)
	wantError(t, err, pinport.ErrIPOccupied)
	if info := getPort(t, service, binding.ID); info.IP != serviceIP || len(info.SwitchHistory) != 0 {
		t.Fatalf("row after rejected switch = %+v", info.Row)
	}
	if got := readServiceBinding(t, service, binding.Port); got != before {
		t.Fatalf("binding after rejected switch = %+v, want %+v", got, before)
	}

	forceShared := true
	_, err = service.Patch(t.Context(), binding.ID, pinport.PatchRequest{ForceShared: &forceShared})
	serviceOK(t, err)
	switched, err := service.Switch(t.Context(), binding.ID, otherServiceIP)
	serviceOK(t, err)
	if switched.IP != otherServiceIP || !switched.ForceShared {
		t.Fatalf("force-shared switch = %+v, want IP %v", switched.Row, otherServiceIP)
	}
}

func TestServiceSwitchDropsStalePreferredUpdate(t *testing.T) {
	entered, release, beforeLock := preferredBarrier()
	defer release()
	type discardedPreference struct {
		port    int
		id      string
		version int64
	}
	discarded := make(chan discardedPreference, 1)
	service, db, row := preferredFixture(t, pinport.TestHooks{
		BeforePreferredLock: beforeLock,
		PreferredDiscarded: func(port int, id string, version int64) {
			discarded <- discardedPreference{port: port, id: id, version: version}
		},
	})
	oldBinding := readServiceBinding(t, service, row.Port)
	connectServicePort(t, row.Port, "B 192.0.2.10\n")
	waitServiceSignal(t, entered)

	_, err := service.Switch(t.Context(), row.ID, otherServiceIP)
	serviceOK(t, err)
	release()

	want := discardedPreference{port: row.Port, id: row.ID, version: int64(oldBinding.Version)}
	if got := waitServiceSignal(t, discarded); got != want {
		t.Fatalf("discarded preference = %+v, want %+v", got, want)
	}
	assertPersistedPreference(t, db, row.ID, "")
	binding := readServiceBinding(t, service, row.Port)
	if binding.IP != otherServiceIP || binding.PreferredNodeHash != "" {
		t.Fatalf("snapshot after stale preference was discarded = %+v", binding)
	}
}

func TestServiceSwitchNotFound(t *testing.T) {
	db := openServiceDB(t)
	service := startService(t, db, newServiceConfig(4000, 4000), nil)
	_, err := service.Switch(t.Context(), "missing", otherServiceIP)
	wantError(t, err, pinport.ErrNotFound)
}

func TestServiceSwitchRejectsInvalidIP(t *testing.T) {
	db := openServiceDB(t)
	port := findServicePorts(t, 1)
	service := startService(t, db, newServiceConfig(port, port), nil)
	binding := createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	for _, ip := range []netip.Addr{{}, netip.MustParseAddr("2001:db8::1"), serviceIP, netip.MustParseAddr("::ffff:192.0.2.10")} {
		_, err := service.Switch(t.Context(), binding.ID, ip)
		wantError(t, err, pinport.ErrInvalidArgument)
	}
}

func TestServiceSwitchDuringDialClosesOldConn(t *testing.T) {
	behavior, dialStarted, releaseDial := gatedDial(pinporttest.DialBehavior{})
	releaseDial = sync.OnceFunc(releaseDial)
	defer releaseDial()
	fixture := startSwitchFixture(t, behavior, pinport.TestHooks{})
	client := startSwitchConnect(t, fixture.port.Port)
	if node := waitServiceSignal(t, dialStarted); node != oldSwitchNode {
		t.Fatalf("dialed node = %+v, want %+v", node, oldSwitchNode)
	}

	serviceOK(t, waitServiceSignal(t, fixture.switchAsync(t)))
	releaseDial()
	expectSwitchRejection(t, client, fixture.oldUpstream)
}

func TestServiceSwitchBeforeHandoffClosesOldConn(t *testing.T) {
	handoffEntered, releaseHandoff, holdHandoff := preferredBarrier()
	defer releaseHandoff()
	fixture := startSwitchFixture(t, pinporttest.DialBehavior{}, pinport.TestHooks{
		BeforeHandoff: func(int) { holdHandoff() },
	})
	client := startSwitchConnect(t, fixture.port.Port)
	waitServiceSignal(t, handoffEntered)

	serviceOK(t, waitServiceSignal(t, fixture.switchAsync(t)))
	releaseHandoff()
	expectSwitchRejection(t, client, fixture.oldUpstream)
	connectServicePort(t, fixture.port.Port, switchPayload(newSwitchNode))
}

func TestServiceSwitchHandoffDuringCommitWindow(t *testing.T) {
	handoffEntered, releaseHandoff, holdHandoff := preferredBarrier()
	defer releaseHandoff()
	handoffReleased := make(chan struct{})
	commitEntered, releaseCommit, holdCommit := preferredBarrier()
	defer releaseCommit()
	preferred, preferredHook := preferredResults()
	acknowledgeHandoff := sync.OnceFunc(func() { close(handoffReleased) })
	fixture := startSwitchFixture(t, pinporttest.DialBehavior{}, pinport.TestHooks{
		BeforeHandoff: func(int) {
			holdHandoff()
			acknowledgeHandoff()
		},
		AfterSwitchCommit:   func(int) { holdCommit() },
		AfterPreferredWrite: preferredHook,
	})
	client := startSwitchConnect(t, fixture.port.Port)
	waitServiceSignal(t, handoffEntered)

	switchDone := fixture.switchAsync(t)
	waitServiceSignal(t, commitEntered)
	var ip string
	serviceOK(t, fixture.db.QueryRowContext(t.Context(), "SELECT ip FROM ext_pinned_ports WHERE id = ?", fixture.port.ID).Scan(&ip))
	if ip != otherServiceIP.String() {
		t.Fatalf("IP in state.db during commit hook = %q, want %v", ip, otherServiceIP)
	}

	releaseHandoff()
	waitServiceSignal(t, handoffReleased)
	serviceOK(t, client.SetReadDeadline(time.Now().Add(100*time.Millisecond)))
	var reply [1]byte
	n, err := client.Read(reply[:])
	var timeout net.Error
	if n != 0 || !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatalf("CONNECT read while publication was held = % x, %v, want timeout without bytes", reply[:n], err)
	}
	serviceOK(t, client.SetReadDeadline(time.Now().Add(serviceTimeout)))

	releaseCommit()
	serviceOK(t, waitServiceSignal(t, switchDone))
	expectSwitchRejection(t, client, fixture.oldUpstream)
	requireReports(t, fixture.feedback)

	// The preferred writer processes writes in queue order. The first result
	// must belong to the following successful CONNECT.
	connectServicePort(t, fixture.port.Port, switchPayload(newSwitchNode))
	result := waitServiceSignal(t, preferred)
	serviceOK(t, result.err)
	if result.port != fixture.port.Port || result.id != fixture.port.ID || result.hash != newSwitchNode.Hash || !result.applied {
		t.Fatalf("first preferred update = %+v, want successful update for %q", result, newSwitchNode.Hash)
	}
}

type switchFixture struct {
	service     *pinport.Service
	db          *sql.DB
	port        pinport.PortInfo
	oldUpstream *pinporttest.FakeUpstream
	feedback    *pinporttest.FakeFeedback
}

func startSwitchFixture(t *testing.T, oldDial pinporttest.DialBehavior, hooks pinport.TestHooks) switchFixture {
	t.Helper()
	db := openServiceDB(t)
	port := findServicePorts(t, 1)
	oldUpstream := pinporttest.NewFakeUpstream(t, oldSwitchNode)
	newUpstream := pinporttest.NewFakeUpstream(t, newSwitchNode)
	oldDial.Address = oldUpstream.Address
	feedback := &pinporttest.FakeFeedback{}
	service := startService(t, db, newServiceConfig(port, port), func(opts *pinport.Options) {
		opts.Nodes = pinporttest.NewFakeNodeSource(oldSwitchNode, newSwitchNode)
		opts.Dialer = pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
			oldSwitchNode.Hash: oldDial,
			newSwitchNode.Hash: {Address: newUpstream.Address},
		})
		opts.Feedback = feedback
		opts.TestHooks = hooks
	})
	info := createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	return switchFixture{service: service, db: db, port: info, oldUpstream: oldUpstream, feedback: feedback}
}

func (f switchFixture) switchAsync(t *testing.T) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	ctx := t.Context()
	go func() {
		_, err := f.service.Switch(ctx, f.port.ID, otherServiceIP)
		done <- err
	}()
	return done
}

func startSwitchConnect(t *testing.T, port int) net.Conn {
	t.Helper()
	client := dialServicePort(t, port)
	sendServiceBytes(t, client, []byte{5, 1, 0})
	expectServiceBytes(t, client, []byte{5, 0})
	sendServiceBytes(t, client, serviceConnectRequest)
	return client
}

func expectSwitchRejection(t *testing.T, client net.Conn, upstream *pinporttest.FakeUpstream) {
	t.Helper()
	expectServiceBytes(t, client, []byte{5, 2, 0, 1, 0, 0, 0, 0, 0, 0})
	waitServiceSignal(t, upstream.Closed)
}

func switchPayload(node pinport.Node) string {
	return fmt.Sprintf("%s %s\n", node.Hash, node.EgressIP)
}
