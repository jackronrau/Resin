package pinport_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/netip"
	"path/filepath"
	"reflect"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/ext/pinport/pinporttest"
	"github.com/Resinat/Resin/internal/ext/pinport/socks5"
	"github.com/Resinat/Resin/internal/ext/pinport/store"
	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

const serviceTimeout = 3 * time.Second

// The service, pinportapi, and wiring test binaries can run concurrently.
const (
	servicePortStart = 4000
	servicePortEnd   = 4299
)

var (
	serviceIP      = netip.MustParseAddr("192.0.2.10")
	otherServiceIP = netip.MustParseAddr("192.0.2.20")
)

func TestServiceCreateAutoAllocatesLowestFreePort(t *testing.T) {
	db := openServiceDB(t)
	start := findServicePorts(t, 5)
	config := newServiceConfig(start, start+4)
	service := startService(t, db, config, nil)
	blocked := holdServicePort(t, start+1)
	defer blocked.Close()
	disabled := createPort(t, service, pinport.CreateRequest{IP: serviceIP, Port: start, Enabled: new(false)})
	assertRefused(t, disabled.Port)

	first := createPort(t, service, pinport.CreateRequest{IP: otherServiceIP})
	if first.Port != start+2 {
		t.Fatalf("auto port = %d, want %d", first.Port, start+2)
	}
	second := createPort(t, service, pinport.CreateRequest{IP: otherServiceIP, ForceShared: true, Enabled: new(false)})
	if second.Port != start+3 {
		t.Fatalf("second auto port = %d, want %d", second.Port, start+3)
	}
	assertRefused(t, second.Port)

	next := config.Snapshot()
	next.PinportPortStart = start + 4
	config.update(next)
	third := createPort(t, service, pinport.CreateRequest{IP: otherServiceIP, ForceShared: true})
	if third.Port != start+4 {
		t.Fatalf("auto port after range update = %d, want %d", third.Port, start+4)
	}
	_, err := service.Create(t.Context(), pinport.CreateRequest{IP: otherServiceIP, ForceShared: true})
	wantError(t, err, pinport.ErrPortRangeExhausted)
}

func TestServiceCreateExplicitPort(t *testing.T) {
	db := openServiceDB(t)
	start := findServicePorts(t, 3)
	now := time.Unix(100, 123)
	service := startService(t, db, newServiceConfig(start, start+1), func(opts *pinport.Options) {
		opts.Now = func() time.Time { return now }
	})
	info := createPort(t, service, pinport.CreateRequest{IP: serviceIP, Port: start + 2, Label: "explicit"})
	if _, err := uuid.Parse(info.ID); err != nil {
		t.Fatalf("invalid binding UUID %q: %v", info.ID, err)
	}
	if info.Port != start+2 || info.IP != serviceIP || info.Label != "explicit" || !info.Enabled ||
		info.CreatedAtNS != now.UnixNano() || info.UpdatedAtNS != now.UnixNano() {
		t.Fatalf("unexpected binding: %+v", info)
	}
	binding := readServiceBinding(t, service, info.Port)
	if binding.ID != info.ID || binding.IP != info.IP || !binding.Enabled {
		t.Fatalf("unexpected snapshot binding: %+v", binding)
	}
	_, err := service.Create(t.Context(), pinport.CreateRequest{IP: otherServiceIP, Port: info.Port})
	wantError(t, err, pinport.ErrPortInUse)

	for _, req := range []pinport.CreateRequest{
		{IP: netip.Addr{}},
		{IP: netip.MustParseAddr("2001:db8::1")},
		{IP: otherServiceIP, Port: -1},
		{IP: otherServiceIP, Port: 65536},
	} {
		_, err := service.Create(t.Context(), req)
		wantError(t, err, pinport.ErrInvalidArgument)
	}
}

func TestServiceCreateBindFailureLeavesNoRow(t *testing.T) {
	db := openServiceDB(t)
	port := findServicePorts(t, 1)
	service := startService(t, db, newServiceConfig(port, port), nil)
	blocked := holdServicePort(t, port)
	defer blocked.Close()
	_, err := service.Create(t.Context(), pinport.CreateRequest{IP: serviceIP, Port: port})
	wantError(t, err, pinport.ErrPortUnavailable)
	assertNoServiceRows(t, db)
	if _, ok := service.SnapshotBinding(port); ok {
		t.Fatal("failed create published a binding")
	}
}

func TestServiceCreateRejectsOccupiedIP(t *testing.T) {
	db := openServiceDB(t)
	start := findServicePorts(t, 2)
	service := startService(t, db, newServiceConfig(start, start+1), nil)
	first := createPort(t, service, pinport.CreateRequest{IP: serviceIP, Enabled: new(false)})
	_, err := service.Create(t.Context(), pinport.CreateRequest{IP: serviceIP})
	wantError(t, err, pinport.ErrIPOccupied)

	shared := createPort(t, service, pinport.CreateRequest{IP: serviceIP, ForceShared: true})
	_, err = service.Patch(t.Context(), shared.ID, pinport.PatchRequest{ForceShared: new(false), Label: new("must roll back")})
	wantError(t, err, pinport.ErrIPOccupied)
	if info := getPort(t, service, shared.ID); !info.ForceShared || info.Label != shared.Label {
		t.Fatalf("binding changed after occupancy rejection: %+v", info)
	}
	serviceOK(t, service.Delete(t.Context(), first.ID))
	info, err := service.Patch(t.Context(), shared.ID, pinport.PatchRequest{ForceShared: new(false), Label: new("updated")})
	serviceOK(t, err)
	if info.ForceShared || info.Label != "updated" {
		t.Fatalf("unexpected patched binding: %+v", info)
	}
}

func TestServiceConcurrentCreateSameIP(t *testing.T) {
	testConcurrentCreate(t, false, 1)
}

func TestServiceConcurrentCreateSameIPForceShared(t *testing.T) {
	testConcurrentCreate(t, true, 8)
}

func testConcurrentCreate(t *testing.T, forceShared bool, wantSuccess int) {
	t.Helper()
	const count = 8
	db := openServiceDB(t)
	start := findServicePorts(t, count)
	service := startService(t, db, newServiceConfig(start, start+count-1), nil)
	gate := make(chan struct{})
	results := make(chan error, count)
	for range count {
		go func() {
			<-gate
			_, err := service.Create(t.Context(), pinport.CreateRequest{IP: serviceIP, ForceShared: forceShared})
			results <- err
		}()
	}
	close(gate)
	successes := 0
	for range count {
		err := waitServiceSignal(t, results)
		if err == nil {
			successes++
		} else {
			wantError(t, err, pinport.ErrIPOccupied)
		}
	}
	rows, err := service.List(t.Context())
	serviceOK(t, err)
	if successes != wantSuccess || len(rows) != wantSuccess {
		t.Fatalf("successes = %d, rows = %d, want %d of each", successes, len(rows), wantSuccess)
	}
}

func TestServiceEnableDBFailureClosesListener(t *testing.T) {
	db := openServiceDB(t)
	port := findServicePorts(t, 1)
	service := startService(t, db, newServiceConfig(port, port), nil)
	info := createPort(t, service, pinport.CreateRequest{IP: serviceIP, Label: "before", Enabled: new(false)})
	before := readServiceBinding(t, service, port)
	serviceSQL(t, db, `CREATE TRIGGER fail_enable BEFORE UPDATE OF enabled ON ext_pinned_ports
		WHEN NEW.enabled = 1 BEGIN SELECT RAISE(ABORT, 'enable failed'); END`)

	_, err := service.Patch(t.Context(), info.ID, pinport.PatchRequest{Enabled: new(true), Label: new("after")})
	if err == nil {
		t.Fatal("expected the enable trigger to abort the patch")
	}
	assertRefused(t, port)
	if got := getPort(t, service, info.ID); !reflect.DeepEqual(got.Row, info.Row) {
		t.Fatalf("row changed after failed patch: %+v", got.Row)
	}
	if got := readServiceBinding(t, service, port); got != before {
		t.Fatalf("snapshot changed after failed patch: %+v", got)
	}

	serviceSQL(t, db, `DROP TRIGGER fail_enable`)
	next, err := service.Patch(t.Context(), info.ID, pinport.PatchRequest{Enabled: new(true), Label: new("after")})
	serviceOK(t, err)
	if !next.Enabled || next.Label != "after" {
		t.Fatalf("unexpected retried patch: %+v", next)
	}
	client := dialServicePort(t, port)
	sendServiceBytes(t, client, []byte{5, 1, 0})
	expectServiceBytes(t, client, []byte{5, 0})
}

func TestServiceCreateManyRollback(t *testing.T) {
	db := openServiceDB(t)
	start := findServicePorts(t, 3)
	service := startService(t, db, newServiceConfig(start, start+2), nil)
	blocked := holdServicePort(t, start+2)
	defer blocked.Close()
	batch := []pinport.CreateRequest{
		{IP: serviceIP, Port: start},
		{IP: otherServiceIP, Port: start + 1},
		{IP: netip.MustParseAddr("192.0.2.30"), Port: start + 2},
	}
	created, err := service.CreateMany(t.Context(), batch)
	wantError(t, err, pinport.ErrPortUnavailable)
	if len(created) != 0 {
		t.Fatalf("failed batch returned bindings: %+v", created)
	}
	assertNoServiceRows(t, db)
	for port := start; port < start+2; port++ {
		assertRefused(t, port)
		if _, ok := service.SnapshotBinding(port); ok {
			t.Fatalf("failed batch published port %d", port)
		}
	}
	serviceOK(t, blocked.Close())
	serviceSQL(t, db, fmt.Sprintf(`CREATE TRIGGER fail_batch BEFORE INSERT ON ext_pinned_ports
		WHEN NEW.port = %d BEGIN SELECT RAISE(ABORT, 'insert failed'); END`, start+2))
	if _, err := service.CreateMany(t.Context(), batch); err == nil {
		t.Fatal("expected the insert trigger to abort the batch")
	}
	assertNoServiceRows(t, db)
	for port := start; port <= start+2; port++ {
		assertRefused(t, port)
		if _, ok := service.SnapshotBinding(port); ok {
			t.Fatalf("failed insert published port %d", port)
		}
	}
	serviceSQL(t, db, `DROP TRIGGER fail_batch`)
	created, err = service.CreateMany(t.Context(), batch)
	serviceOK(t, err)
	for i, info := range created {
		if info.Port != batch[i].Port || !info.Enabled || !readServiceBinding(t, service, info.Port).Enabled {
			t.Fatalf("unexpected retried batch binding: %+v", info)
		}
	}
	if len(created) != len(batch) {
		t.Fatalf("batch created %d bindings, want %d", len(created), len(batch))
	}
}

func TestServicePatchDisableStopsListening(t *testing.T) {
	db := openServiceDB(t)
	port := findServicePorts(t, 1)
	node := pinport.Node{Hash: "A", EgressIP: serviceIP}
	upstream := pinporttest.NewFakeUpstream(t, node)
	service := startService(t, db, newServiceConfig(port, port), useServiceUpstream(node, upstream))
	info := createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	client := connectServicePort(t, port, "A 192.0.2.10\n")
	_, err := service.Patch(t.Context(), info.ID, pinport.PatchRequest{Enabled: new(false)})
	serviceOK(t, err)
	assertRefused(t, port)
	assertServiceClientClosed(t, client)
	waitServiceSignal(t, upstream.Closed)
	if got := getPort(t, service, info.ID); got.Enabled || got.Status != pinport.StatusDisabled || got.ActiveConns != 0 {
		t.Fatalf("unexpected disabled binding: %+v", got)
	}
}

func TestServiceDeleteClosesListener(t *testing.T) {
	db := openServiceDB(t)
	port := findServicePorts(t, 1)
	node := pinport.Node{Hash: "A", EgressIP: serviceIP}
	upstream := pinporttest.NewFakeUpstream(t, node)
	service := startService(t, db, newServiceConfig(port, port), useServiceUpstream(node, upstream))
	info := createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	client := connectServicePort(t, port, "A 192.0.2.10\n")
	serviceOK(t, service.Delete(t.Context(), info.ID))
	assertRefused(t, port)
	assertServiceClientClosed(t, client)
	waitServiceSignal(t, upstream.Closed)
	_, err := service.Get(t.Context(), info.ID)
	wantError(t, err, pinport.ErrNotFound)
	if _, ok := service.SnapshotBinding(port); ok {
		t.Fatal("deleted binding remains published")
	}
}

func TestServiceStatusTransitions(t *testing.T) {
	db := openServiceDB(t)
	port := findServicePorts(t, 1)
	nodes := pinporttest.NewFakeNodeSource(
		pinport.Node{Hash: "A", EgressIP: serviceIP}, pinport.Node{Hash: "B", EgressIP: serviceIP},
	)
	service := startService(t, db, newServiceConfig(port, port), func(opts *pinport.Options) {
		opts.Nodes = nodes
	})
	info := createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	check := func(status string, healthy int) {
		t.Helper()
		got := getPort(t, service, info.ID)
		if got.Status != status || got.HealthyNodes != healthy {
			t.Fatalf("status = %s with %d nodes, want %s with %d nodes", got.Status, got.HealthyNodes, status, healthy)
		}
	}
	check(pinport.StatusActive, 2)
	nodes.SetEgressIP("A", otherServiceIP)
	check(pinport.StatusDegraded, 1)
	nodes.SetEgressIP("B", otherServiceIP)
	check(pinport.StatusDown, 0)
	client := dialServicePort(t, port)
	sendServiceBytes(t, client, []byte{5, 1, 0})
	expectServiceBytes(t, client, []byte{5, 0})
	sendServiceBytes(t, client, serviceConnectRequest)
	expectServiceBytes(t, client, []byte{5, 2, 0, 1, 0, 0, 0, 0, 0, 0})
	nodes.SetEgressIP("A", serviceIP)
	nodes.SetEgressIP("B", serviceIP)
	check(pinport.StatusActive, 2)
}

func TestServiceLoadRestart(t *testing.T) {
	db := openServiceDB(t)
	start := findServicePorts(t, 3)
	config := newServiceConfig(start, start+2)
	node := pinport.Node{Hash: "A", EgressIP: serviceIP}
	upstream := pinporttest.NewFakeUpstream(t, node)
	configure := useServiceUpstream(node, upstream)
	first := startService(t, db, config, configure)
	const payload = "A 192.0.2.10\n"
	enabled := createPort(t, first, pinport.CreateRequest{IP: serviceIP})
	disabled := createPort(t, first, pinport.CreateRequest{IP: otherServiceIP, Enabled: new(false)})
	busy := createPort(t, first, pinport.CreateRequest{IP: serviceIP, ForceShared: true})
	serviceOK(t, first.Close())
	assertRefused(t, enabled.Port)
	blocked := holdServicePort(t, busy.Port)
	defer blocked.Close()

	restarted := startService(t, db, config, configure)
	serviceOK(t, restarted.Load(t.Context()))
	client := connectServicePort(t, enabled.Port, payload)
	assertRefused(t, disabled.Port)
	got := getPort(t, restarted, busy.ID)
	if got.Status != pinport.StatusDown || got.ListenError == "" || got.HealthyNodes != 1 || !got.Enabled {
		t.Fatalf("unexpected failed listener status: %+v", got)
	}
	if binding := readServiceBinding(t, restarted, busy.Port); !binding.Enabled {
		t.Fatalf("load changed the busy binding: %+v", binding)
	}
	deadline := time.Now().Add(serviceTimeout)
	for {
		stats, err := restarted.Stats(t.Context())
		serviceOK(t, err)
		if stats[enabled.Port].BytesDown == uint64(len(payload)) {
			if stats[enabled.Port].ActiveConns != 1 || len(stats) != 3 || stats[disabled.Port] != (socks5.Stats{}) {
				t.Fatalf("unexpected runtime counters: %+v", stats)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("relay counters did not record downstream bytes: %+v", stats)
		}
		time.Sleep(time.Millisecond)
	}
	serviceOK(t, blocked.Close())
	if _, err := restarted.Patch(t.Context(), busy.ID, pinport.PatchRequest{Enabled: new(true)}); err != nil {
		t.Fatal(err)
	}
	if got := getPort(t, restarted, busy.ID); got.ListenError != "" || got.Status != pinport.StatusDegraded {
		t.Fatalf("unexpected recovered listener status: %+v", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	wantError(t, restarted.Load(ctx), context.Canceled)
	assertServiceClientClosed(t, client)
	assertRefused(t, enabled.Port)
	assertRefused(t, busy.Port)
	if _, ok := restarted.SnapshotBinding(enabled.Port); ok {
		t.Fatal("failed load retained a published binding")
	}
	serviceOK(t, restarted.Load(t.Context()))
	connectServicePort(t, enabled.Port, payload)
}

func TestServiceOccupiedIPsAndNodesInUse(t *testing.T) {
	db := openServiceDB(t)
	start := findServicePorts(t, 3)
	unusedIP := netip.MustParseAddr("192.0.2.30")
	nodes := pinporttest.NewFakeNodeSource(
		pinport.Node{Hash: "A", EgressIP: serviceIP},
		pinport.Node{Hash: "B", EgressIP: serviceIP},
		pinport.Node{Hash: "C", EgressIP: otherServiceIP},
		pinport.Node{Hash: "D", EgressIP: unusedIP},
	)
	service := startService(t, db, newServiceConfig(start, start+2), func(opts *pinport.Options) {
		opts.Nodes = nodes
	})
	enabled := createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	shared := createPort(t, service, pinport.CreateRequest{IP: serviceIP, ForceShared: true})
	createPort(t, service, pinport.CreateRequest{IP: otherServiceIP, Enabled: new(false)})
	check := func(wantIPs map[netip.Addr]struct{}, wantNodes map[string]struct{}) {
		t.Helper()
		ips, err := service.OccupiedIPs(t.Context())
		serviceOK(t, err)
		inUse, err := service.NodesInUse(t.Context())
		serviceOK(t, err)
		if !maps.Equal(ips, wantIPs) || !maps.Equal(inUse, wantNodes) {
			t.Fatalf("occupied IPs = %v, nodes in use = %v, want %v and %v", ips, inUse, wantIPs, wantNodes)
		}
	}
	check(map[netip.Addr]struct{}{serviceIP: {}}, map[string]struct{}{"A": {}, "B": {}})
	serviceOK(t, service.Delete(t.Context(), shared.ID))
	check(map[netip.Addr]struct{}{serviceIP: {}}, map[string]struct{}{"A": {}, "B": {}})
	_, err := service.Patch(t.Context(), enabled.ID, pinport.PatchRequest{Enabled: new(false)})
	serviceOK(t, err)
	check(nil, nil)
}

func TestServiceAllowlistFromExtconfig(t *testing.T) {
	db := openServiceDB(t)
	port := findServicePorts(t, 1)
	config := newServiceConfig(port, port)
	cfg := config.Snapshot()
	cfg.PinportClientAllowlist = []string{"192.0.2.0/24"}
	config.update(cfg)
	service := startService(t, db, config, nil)
	createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	denied := dialServicePort(t, port)
	sendServiceBytes(t, denied, []byte{5, 1, 0})
	expectServiceBytes(t, denied, []byte{5, 255})
	assertServiceClientClosed(t, denied)

	cfg = config.Snapshot()
	cfg.PinportClientAllowlist = []string{"127.0.0.1/32"}
	config.update(cfg)
	allowed := dialServicePort(t, port)
	sendServiceBytes(t, allowed, []byte{5, 1, 0})
	expectServiceBytes(t, allowed, []byte{5, 0})
	serviceOK(t, service.Close())
	config.mu.Lock()
	defer config.mu.Unlock()
	if config.notify != nil {
		t.Fatal("closed service remains subscribed to configuration")
	}
}

func TestServicePreferredWritePersistsAndPublishes(t *testing.T) {
	results, hook := preferredResults()
	service, db, row := preferredFixture(t, pinport.TestHooks{AfterPreferredWrite: hook})
	connectServicePort(t, row.Port, "B 192.0.2.10\n")

	result := waitServiceSignal(t, results)
	assertPreferredResult(t, result, row, true)
	serviceOK(t, result.err)
	assertPersistedPreference(t, db, row.ID, "B")
	if binding := readServiceBinding(t, service, row.Port); binding.PreferredNodeHash != "B" {
		t.Fatalf("preferred node in snapshot = %q, want B", binding.PreferredNodeHash)
	}
}

func TestServicePreferredWriteFailureKeepsSnapshot(t *testing.T) {
	results, hook := preferredResults()
	service, db, row := preferredFixture(t, pinport.TestHooks{AfterPreferredWrite: hook})
	before := readServiceBinding(t, service, row.Port)
	serviceSQL(t, db, `CREATE TRIGGER fail_preferred BEFORE UPDATE OF preferred_node_hash ON ext_pinned_ports
		BEGIN SELECT RAISE(ABORT, 'preferred write failed'); END`)
	client := connectServicePort(t, row.Port, "B 192.0.2.10\n")

	result := waitServiceSignal(t, results)
	assertPreferredResult(t, result, row, false)
	if result.err == nil {
		t.Fatal("expected the preferred write trigger to report an error")
	}
	assertPersistedPreference(t, db, row.ID, "A")
	if info := getPort(t, service, row.ID); !reflect.DeepEqual(info.Row, row) {
		t.Fatalf("row changed after failed preferred write: %+v", info.Row)
	}
	if binding := readServiceBinding(t, service, row.Port); binding != before {
		t.Fatalf("snapshot changed after failed preferred write: %+v", binding)
	}

	serviceSQL(t, db, `DROP TRIGGER fail_preferred`)
	serviceOK(t, client.Close())
	connectServicePort(t, row.Port, "B 192.0.2.10\n")
	result = waitServiceSignal(t, results)
	assertPreferredResult(t, result, row, true)
	serviceOK(t, result.err)
	assertPersistedPreference(t, db, row.ID, "B")
	if binding := readServiceBinding(t, service, row.Port); binding.PreferredNodeHash != "B" {
		t.Fatalf("preferred node in snapshot after retry = %q, want B", binding.PreferredNodeHash)
	}
}

func TestServicePreferredIgnoresRecreatedBinding(t *testing.T) {
	entered, release, beforeLock := preferredBarrier()
	defer release()
	type discard struct {
		port    int
		id      string
		version int64
	}
	discarded := make(chan discard, 1)
	service, db, old := preferredFixture(t, pinport.TestHooks{
		BeforePreferredLock: beforeLock,
		PreferredDiscarded: func(port int, id string, version int64) {
			discarded <- discard{port: port, id: id, version: version}
		},
	})
	oldBinding := readServiceBinding(t, service, old.Port)
	client := connectServicePort(t, old.Port, "B 192.0.2.10\n")
	waitServiceSignal(t, entered)

	done := make(chan error, 1)
	go func() { done <- service.Delete(t.Context(), old.ID) }()
	serviceOK(t, waitServiceSignal(t, done))
	assertServiceClientClosed(t, client)
	fresh := createPort(t, service, pinport.CreateRequest{IP: old.IP, Port: old.Port})
	newBinding := readServiceBinding(t, service, fresh.Port)

	release()
	want := discard{port: old.Port, id: old.ID, version: int64(oldBinding.Version)}
	if got := waitServiceSignal(t, discarded); got != want {
		t.Fatalf("discarded request = %+v, want %+v", got, want)
	}
	if fresh.ID == old.ID || newBinding.ID != fresh.ID || fresh.PreferredNodeHash != "" {
		t.Fatalf("unexpected new binding: row %+v, snapshot %+v", fresh.Row, newBinding)
	}
	assertPersistedPreference(t, db, fresh.ID, "")
	if binding := readServiceBinding(t, service, fresh.Port); binding != newBinding || binding.PreferredNodeHash != "" {
		t.Fatalf("new binding changed after old preferred write: %+v", binding)
	}
}

func TestServiceDisableWithPendingPreferredWriteNoDeadlock(t *testing.T) {
	testServicePendingPreferredTeardown(t, "disable", func(service *pinport.Service, ctx context.Context, id string) error {
		_, err := service.Patch(ctx, id, pinport.PatchRequest{Enabled: new(false)})
		return err
	})
}

func TestServiceDeleteWithPendingPreferredWriteNoDeadlock(t *testing.T) {
	testServicePendingPreferredTeardown(t, "delete", (*pinport.Service).Delete)
}

func TestServiceCloseWithPendingPreferredWriteNoDeadlock(t *testing.T) {
	testServicePendingPreferredTeardown(t, "close", func(service *pinport.Service, _ context.Context, _ string) error {
		return service.Close()
	})
}

func testServicePendingPreferredTeardown(t *testing.T, action string, teardown func(*pinport.Service, context.Context, string) error) {
	t.Helper()
	entered, release, beforeLock := preferredBarrier()
	defer release()
	results, hook := preferredResults()
	service, db, row := preferredFixture(t, pinport.TestHooks{
		BeforePreferredLock: beforeLock,
		AfterPreferredWrite: hook,
	})
	before := readServiceBinding(t, service, row.Port)
	client := connectServicePort(t, row.Port, "B 192.0.2.10\n")
	waitServiceSignal(t, entered)

	done := make(chan error, 1)
	go func() { done <- teardown(service, t.Context(), row.ID) }()
	serviceOK(t, waitServiceSignal(t, done))
	assertServiceClientClosed(t, client)
	assertRefused(t, row.Port)
	postTeardown, postExists := service.SnapshotBinding(row.Port)
	postRow, postRowErr := store.Get(t.Context(), db, row.ID)

	release()
	result := waitServiceSignal(t, results)
	assertPreferredResult(t, result, row, false)
	serviceOK(t, result.err)

	gotBinding, exists := service.SnapshotBinding(row.Port)
	gotRow, gotRowErr := store.Get(t.Context(), db, row.ID)
	if postTeardown != gotBinding || postExists != exists || !reflect.DeepEqual(postRow, gotRow) || !errors.Is(gotRowErr, postRowErr) {
		t.Fatalf("stale write changed state after %s: row (%+v, %v), snapshot (%+v, %t)", action, gotRow, gotRowErr, gotBinding, exists)
	}
	switch action {
	case "delete":
		wantError(t, gotRowErr, store.ErrNotFound)
		if exists {
			t.Fatalf("deleted binding still exists: %+v", gotBinding)
		}
	case "disable":
		serviceOK(t, gotRowErr)
		assertPersistedPreference(t, db, row.ID, "A")
		if gotRow.Enabled || !exists || gotBinding.Enabled || gotBinding.Version == before.Version || gotBinding.PreferredNodeHash != "A" {
			t.Fatalf("unexpected state after disable: row %+v, snapshot %+v", gotRow, gotBinding)
		}
	case "close":
		serviceOK(t, gotRowErr)
		assertPersistedPreference(t, db, row.ID, "A")
		if !reflect.DeepEqual(gotRow, row) || !exists || gotBinding != before {
			t.Fatalf("unexpected state after close: row %+v, snapshot %+v", gotRow, gotBinding)
		}
	}
}

func preferredFixture(t *testing.T, hooks pinport.TestHooks) (*pinport.Service, *sql.DB, store.Row) {
	t.Helper()
	db := openServiceDB(t)
	port := findServicePorts(t, 1)
	a := pinport.Node{Hash: "A", EgressIP: serviceIP}
	b := pinport.Node{Hash: "B", EgressIP: serviceIP}
	upstream := pinporttest.NewFakeUpstream(t, b)
	row := store.Row{
		ID: uuid.NewString(), IP: serviceIP, Port: port, Enabled: true, PreferredNodeHash: a.Hash,
		CreatedAtNS: 1, UpdatedAtNS: 1, SwitchHistory: []store.SwitchEvent{},
	}
	serviceOK(t, store.Insert(t.Context(), db, row))
	service := startService(t, db, newServiceConfig(port, port), func(opts *pinport.Options) {
		opts.Nodes = pinporttest.NewFakeNodeSource(a, b)
		opts.Dialer = pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
			a.Hash: {Err: errors.New("preferred node failed")}, b.Hash: {Address: upstream.Address},
		})
		opts.TestHooks = hooks
	})
	serviceOK(t, service.Load(t.Context()))
	return service, db, row
}

type preferredResult struct {
	port    int
	id      string
	hash    string
	applied bool
	err     error
}

func preferredResults() (<-chan preferredResult, func(int, string, string, bool, error)) {
	results := make(chan preferredResult, 1)
	return results, func(port int, id string, hash string, applied bool, err error) {
		results <- preferredResult{port: port, id: id, hash: hash, applied: applied, err: err}
	}
}

func preferredBarrier() (entered <-chan struct{}, release func(), beforeLock func()) {
	started, unblock := make(chan struct{}), make(chan struct{})
	return started, sync.OnceFunc(func() { close(unblock) }), sync.OnceFunc(func() {
		close(started)
		<-unblock
	})
}

func assertPreferredResult(t *testing.T, got preferredResult, row store.Row, applied bool) {
	t.Helper()
	if got.port != row.Port || got.id != row.ID || got.hash != "B" || got.applied != applied {
		t.Fatalf("preferred result = %+v, want port %d binding %q hash B applied=%t", got, row.Port, row.ID, applied)
	}
}

func assertPersistedPreference(t *testing.T, db *sql.DB, id, want string) {
	t.Helper()
	var hash sql.NullString
	serviceOK(t, db.QueryRowContext(t.Context(), `SELECT preferred_node_hash FROM ext_pinned_ports WHERE id = ?`, id).Scan(&hash))
	if hash.String != want {
		t.Fatalf("preferred node in state.db = %q, want %q", hash.String, want)
	}
}

type serviceConfig struct {
	mu     sync.Mutex
	cfg    *extconfig.Config
	notify func(old, new *extconfig.Config)
}

func newServiceConfig(start, end int) *serviceConfig {
	cfg := extconfig.Default()
	cfg.PinportPortStart, cfg.PinportPortEnd = start, end
	return &serviceConfig{cfg: cfg}
}

func (c *serviceConfig) Snapshot() *extconfig.Config {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg.Clone()
}

func (c *serviceConfig) Subscribe(notify func(old, new *extconfig.Config)) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.notify = notify
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.notify = nil
	}
}

func (c *serviceConfig) update(cfg *extconfig.Config) {
	c.mu.Lock()
	old, notify := c.cfg, c.notify
	c.cfg = cfg.Clone()
	c.mu.Unlock()
	if notify != nil {
		notify(old.Clone(), cfg.Clone())
	}
}

func openServiceDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "state.db"))
	serviceOK(t, err)
	t.Cleanup(func() { serviceOK(t, db.Close()) })
	serviceOK(t, store.Migrate(db))
	return db
}

func startService(t *testing.T, db *sql.DB, config *serviceConfig, configure func(*pinport.Options)) *pinport.Service {
	t.Helper()
	opts := pinport.Options{
		DB: db, Config: config, ListenHost: "127.0.0.1", Logger: log.New(io.Discard, "", 0),
		Nodes: pinporttest.NewFakeNodeSource(), Dialer: pinporttest.NewFakeDialer(nil),
	}
	if configure != nil {
		configure(&opts)
	}
	service, err := pinport.NewService(opts)
	serviceOK(t, err)
	t.Cleanup(func() { serviceOK(t, service.Close()) })
	return service
}

func useServiceUpstream(node pinport.Node, upstream *pinporttest.FakeUpstream) func(*pinport.Options) {
	return func(opts *pinport.Options) {
		opts.Nodes = pinporttest.NewFakeNodeSource(node)
		opts.Dialer = pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
			node.Hash: {Address: upstream.Address},
		})
	}
}

func createPort(t *testing.T, service *pinport.Service, req pinport.CreateRequest) pinport.PortInfo {
	t.Helper()
	info, err := service.Create(t.Context(), req)
	serviceOK(t, err)
	return info
}

func getPort(t *testing.T, service *pinport.Service, id string) pinport.PortInfo {
	t.Helper()
	info, err := service.Get(t.Context(), id)
	serviceOK(t, err)
	return info
}

func readServiceBinding(t *testing.T, service *pinport.Service, port int) pinport.Binding {
	t.Helper()
	binding, ok := service.SnapshotBinding(port)
	if !ok {
		t.Fatalf("port %d has no snapshot binding", port)
	}
	return binding
}

func assertNoServiceRows(t *testing.T, db *sql.DB) {
	t.Helper()
	var count int
	serviceOK(t, db.QueryRowContext(t.Context(), `SELECT COUNT(*) FROM ext_pinned_ports`).Scan(&count))
	if count != 0 {
		t.Fatalf("state.db contains %d bindings, want none", count)
	}
}

func serviceSQL(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), query)
	serviceOK(t, err)
}

func serviceOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func wantError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}

func waitServiceSignal[T any](t *testing.T, signal <-chan T) T {
	t.Helper()
	select {
	case value := <-signal:
		return value
	case <-time.After(serviceTimeout):
		t.Fatal("timed out waiting for operation")
		var zero T
		return zero
	}
}

func serviceAddress(port int) string {
	return fmt.Sprintf("127.0.0.1:%d", port)
}

func findServicePorts(t *testing.T, count int) int {
	t.Helper()
	for start := servicePortStart; start+count-1 <= servicePortEnd; start++ {
		var held []net.Listener
		for port := start; port < start+count; port++ {
			listener, err := net.Listen("tcp", serviceAddress(port))
			if err != nil {
				break
			}
			held = append(held, listener)
		}
		for _, listener := range held {
			serviceOK(t, listener.Close())
		}
		if len(held) == count {
			return start
		}
	}
	t.Fatalf("no %d consecutive free ports in %d–%d", count, servicePortStart, servicePortEnd)
	return 0
}

func holdServicePort(t *testing.T, port int) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", serviceAddress(port))
	serviceOK(t, err)
	return listener
}

func dialServicePort(t *testing.T, port int) net.Conn {
	t.Helper()
	client, err := net.DialTimeout("tcp", serviceAddress(port), serviceTimeout)
	serviceOK(t, err)
	t.Cleanup(func() { _ = client.Close() })
	serviceOK(t, client.SetDeadline(time.Now().Add(serviceTimeout)))
	return client
}

var serviceConnectRequest = []byte{5, 1, 0, 1, 192, 0, 2, 100, 1, 187}

func connectServicePort(t *testing.T, port int, payload string) net.Conn {
	t.Helper()
	client := dialServicePort(t, port)
	sendServiceBytes(t, client, []byte{5, 1, 0})
	expectServiceBytes(t, client, []byte{5, 0})
	sendServiceBytes(t, client, serviceConnectRequest)
	var reply [10]byte
	_, err := io.ReadFull(client, reply[:])
	serviceOK(t, err)
	if reply[0] != 5 || reply[1] != 0 || reply[2] != 0 || reply[3] != 1 {
		t.Fatalf("CONNECT reply = % x, want IPv4 REP=0x00", reply)
	}
	expectServiceBytes(t, client, []byte(payload))
	return client
}

func sendServiceBytes(t *testing.T, client net.Conn, bytes []byte) {
	t.Helper()
	_, err := client.Write(bytes)
	serviceOK(t, err)
}

func expectServiceBytes(t *testing.T, client net.Conn, want []byte) {
	t.Helper()
	got := make([]byte, len(want))
	_, err := io.ReadFull(client, got)
	serviceOK(t, err)
	if string(got) != string(want) {
		t.Fatalf("read %q, want %q", got, want)
	}
}

func assertRefused(t *testing.T, port int) {
	t.Helper()
	client, err := net.DialTimeout("tcp", serviceAddress(port), serviceTimeout)
	if client != nil {
		client.Close()
	}
	wantError(t, err, syscall.ECONNREFUSED)
}

func assertServiceClientClosed(t *testing.T, client net.Conn) {
	t.Helper()
	serviceOK(t, client.SetReadDeadline(time.Now().Add(serviceTimeout)))
	var b [1]byte
	_, err := client.Read(b[:])
	if !errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("client read after teardown = %v, want closed connection", err)
	}
}
