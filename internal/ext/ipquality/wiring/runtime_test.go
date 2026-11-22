package wiring

import (
	"context"
	"net/http"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/ipquality"
	"github.com/Resinat/Resin/internal/ext/ipquality/source"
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
	var candidates []ipquality.Node
	for _, candidate := range view.NodesForEgressIP(target) {
		candidates = append(candidates, candidate)
		if got := view.fetcher(candidate) != nil; got != (candidate.Hash == healthy.Hash) {
			t.Errorf("fetcher available for node %v = %v", candidate.Hash, got)
		}
	}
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
	first := addTestNode(pool, 1, "enabled", netip.MustParseAddr("192.0.2.1"))
	second := addTestNode(pool, 2, "enabled", netip.Addr{})
	inFlight := make(chan node.Hash, 2)
	rdap := source.NewRDAP()
	rt := newTestRuntime(t, pool, Options{
		Sources: []source.Source{rdap, source.NewScamalytics()},
		FetcherFactory: func(candidate ipquality.Node) source.Fetcher {
			return fetchFunc(func(ctx context.Context, _ string, _ http.Header) ([]byte, error) {
				inFlight <- candidate.Hash
				<-ctx.Done()
				return nil, ctx.Err()
			})
		},
	})
	if _, err := rt.ext.Config.Patch([]byte(`{"ipquality_workers":1,"ipquality_sources":{"rdap":{"min_interval":"30s"}}}`)); err != nil {
		t.Fatal(err)
	}
	rt.Start()
	if got := receive(t, inFlight); got != first.Hash {
		t.Fatalf("startup scan checked %v, want %v", got, first.Hash)
	}
	nextIP := netip.MustParseAddr("192.0.2.2")
	pool.UpdateNodeEgressIP(second.Hash, &nextIP, nil)
	before, err := rt.service.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if before.InFlight != 1 || before.Queue.Healthy != 1 || !before.Sources[extconfig.SourceScamalytics].Enabled {
		t.Fatalf("stats after topology hook = %+v, want one active and one queued job and Scamalytics enabled", before)
	}
	if err := waitForToken(rdap.Limiter()); err != nil {
		t.Fatal(err)
	}
	if err := waitForToken(rdap.Limiter()); err == nil {
		t.Fatal("initial RDAP rate allowed a second immediate request")
	}

	if _, err := rt.ext.Config.Patch([]byte(`{
		"ipquality_workers": 2,
		"ipquality_sources": {"scamalytics":{"enabled":false},"rdap":{"min_interval":"0s"}}
	}`)); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, inFlight); got != second.Hash {
		t.Fatalf("additional worker checked %v, want %v", got, second.Hash)
	}
	after, err := rt.service.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if after.InFlight != 2 || after.Sources[extconfig.SourceScamalytics].Enabled {
		t.Fatalf("stats after PATCH = %+v, want two active jobs and Scamalytics disabled", after)
	}
	for range 2 {
		if err := waitForToken(rdap.Limiter()); err != nil {
			t.Fatalf("updated RDAP rate rejected an immediate request: %v", err)
		}
	}
}

func TestWiringStopBeforeClose(t *testing.T) {
	pool := newTestPool(nil)
	entry := addTestNode(pool, 1, "enabled", netip.Addr{})
	inFlight := make(chan struct{}, 1)
	databaseAtStop := make(chan error, 1)
	var databasePing func() error
	rt := newTestRuntime(t, pool, Options{
		Sources: []source.Source{},
		FetcherFactory: func(ipquality.Node) source.Fetcher {
			return fetchFunc(func(ctx context.Context, _ string, _ http.Header) ([]byte, error) {
				inFlight <- struct{}{}
				<-ctx.Done()
				databaseAtStop <- databasePing()
				return nil, ctx.Err()
			})
		},
	})
	db := rt.ext.Config.StateDB()
	databasePing = db.Ping
	if _, err := rt.ext.Config.Patch([]byte(`{"ipquality_reconcile_interval":"10ms"}`)); err != nil {
		t.Fatal(err)
	}
	rt.Start()
	// Set the IP without notifying the topology hook so only reconciliation can pick it up.
	entry.SetEgressIP(netip.MustParseAddr("192.0.2.1"))
	receive(t, inFlight)
	if err := rt.Close(); err != nil {
		t.Fatal(err)
	}
	if err := receive(t, databaseAtStop); err != nil {
		t.Fatalf("worker could not use state.db during shutdown: %v", err)
	}
	if err := db.Ping(); err == nil {
		t.Fatal("state.db still open after Close")
	}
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
	rt, err := New(t.TempDir(), pool, nil, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := rt.Close(); err != nil {
			t.Error(err)
		}
	})
	return rt
}

type fetchFunc func(context.Context, string, http.Header) ([]byte, error)

func (f fetchFunc) Get(ctx context.Context, url string, headers http.Header) ([]byte, error) {
	return f(ctx, url, headers)
}

func waitForToken(limiter *source.Limiter) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	return limiter.Wait(ctx)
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
