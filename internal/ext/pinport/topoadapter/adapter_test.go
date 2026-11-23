package topoadapter

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/routing"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/testutil"
	"github.com/Resinat/Resin/internal/topology"
	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

var (
	boundIP = netip.MustParseAddr("192.0.2.1")
	otherIP = netip.MustParseAddr("192.0.2.2")
	ipv6    = netip.MustParseAddr("2001:db8::1")
)

type fixture struct {
	pool     *topology.GlobalNodePool
	adapter  *Adapter
	enabled  *subscription.Subscription
	disabled *subscription.Subscription
}

func newFixture() fixture {
	manager := topology.NewSubscriptionManager()
	enabled := subscription.NewSubscription("enabled", "Enabled", "", true, false)
	disabled := subscription.NewSubscription("disabled", "Disabled", "", false, false)
	manager.Register(enabled)
	manager.Register(disabled)
	pool := topology.NewGlobalNodePool(topology.PoolConfig{
		SubLookup:              manager.Lookup,
		MaxConsecutiveFailures: func() int { return 3 },
	})
	return fixture{pool: pool, adapter: New(pool), enabled: enabled, disabled: disabled}
}

func (f fixture) addNode(t *testing.T, sub *subscription.Subscription, name string, ip netip.Addr) *node.NodeEntry {
	t.Helper()
	raw := []byte(fmt.Sprintf(`{"type":"ss","server":%q}`, name))
	hash := node.HashFromRawOptions(raw)
	sub.ManagedNodes().StoreNode(hash, subscription.ManagedNode{})
	f.pool.AddNodeFromSub(hash, raw, sub.ID)
	entry, ok := f.pool.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing from pool", hash)
	}
	outbound := testutil.NewNoopOutbound()
	entry.Outbound.Store(&outbound)
	f.pool.UpdateNodeEgressIP(hash, &ip, nil)
	return entry
}

func TestNodeSourceHealthyNodesByIP(t *testing.T) {
	f := newFixture()
	healthy := f.addNode(t, f.enabled, "healthy", boundIP)
	other := f.addNode(t, f.enabled, "other", otherIP)
	unhealthy := f.addNode(t, f.enabled, "unhealthy", boundIP)
	disabled := f.addNode(t, f.disabled, "disabled", boundIP)
	noOutbound := f.addNode(t, f.enabled, "no-outbound", boundIP)
	v6 := f.addNode(t, f.enabled, "ipv6", ipv6)
	for _, entry := range []*node.NodeEntry{healthy, other, disabled, noOutbound, v6} {
		f.pool.RecordResult(entry.Hash, true)
	}
	noOutbound.Outbound.Store(nil)

	want := pinport.Node{Hash: healthy.Hash.Hex(), EgressIP: boundIP, RoutingVersion: healthy.RoutingVersion()}
	for _, ip := range []netip.Addr{boundIP, netip.MustParseAddr("::ffff:192.0.2.1")} {
		if got := f.adapter.HealthyNodesByIP(ip); !slices.Equal(got, []pinport.Node{want}) {
			t.Errorf("HealthyNodesByIP(%s) = %+v, want %+v", ip, got, want)
		}
	}
	if got := f.adapter.HealthyNodesByIP(ipv6); got != nil {
		t.Errorf("HealthyNodesByIP(%s) = %+v, want nil", ipv6, got)
	}
	if got, ok := f.adapter.Lookup(strings.ToUpper(want.Hash)); !ok || got != want {
		t.Errorf("Lookup(%s) = %+v, %t, want %+v, true", want.Hash, got, ok, want)
	}
	for _, hash := range []string{unhealthy.Hash.Hex(), disabled.Hash.Hex(), noOutbound.Hash.Hex(), node.Zero.Hex(), "invalid"} {
		if got, ok := f.adapter.Lookup(hash); ok {
			t.Errorf("Lookup(%s) = %+v, true, want false", hash, got)
		}
	}
}

func TestNodeSourceDropsNodeAfterIPChange(t *testing.T) {
	f := newFixture()
	entry := f.addNode(t, f.enabled, "changing", boundIP)
	f.pool.RecordResult(entry.Hash, true)
	candidates := f.adapter.HealthyNodesByIP(boundIP)
	if len(candidates) != 1 {
		t.Fatalf("initial candidates = %+v, want one", candidates)
	}

	f.pool.UpdateNodeEgressIP(entry.Hash, &otherIP, nil)
	if got := f.adapter.HealthyNodesByIP(boundIP); len(got) != 0 {
		t.Errorf("old IP candidates = %+v, want none", got)
	}
	want := candidates[0]
	want.EgressIP = otherIP
	if got, ok := f.adapter.Lookup(want.Hash); !ok || got != want {
		t.Errorf("Lookup after IP change = %+v, %t, want %+v, true", got, ok, want)
	}
	if got := f.adapter.HealthyNodesByIP(otherIP); !slices.Equal(got, []pinport.Node{want}) {
		t.Errorf("new IP candidates = %+v, want %+v", got, want)
	}
}

func TestProbeCandidatesIncludeUnhealthyNodes(t *testing.T) {
	f := newFixture()
	healthy := f.addNode(t, f.enabled, "healthy", boundIP)
	f.pool.RecordResult(healthy.Hash, true)
	unhealthy := f.addNode(t, f.enabled, "circuit-open", boundIP)
	noOutbound := f.addNode(t, f.enabled, "no-outbound", boundIP)
	noOutbound.Outbound.Store(nil)
	f.addNode(t, f.disabled, "disabled", boundIP)
	f.addNode(t, f.enabled, "other", otherIP)

	got := f.adapter.ProbeCandidatesByIP(boundIP)
	if len(got) != 3 || !slices.Contains(got, healthy.Hash) || !slices.Contains(got, unhealthy.Hash) || !slices.Contains(got, noOutbound.Hash) {
		t.Errorf("probe candidates = %v, want %v", got, []node.Hash{healthy.Hash, unhealthy.Hash, noOutbound.Hash})
	}
}

type dialOutbound struct {
	testutil.NoopOutbound
	dial func(context.Context, string, M.Socksaddr) (net.Conn, error)
}

func (o *dialOutbound) DialContext(ctx context.Context, network string, address M.Socksaddr) (net.Conn, error) {
	return o.dial(ctx, network, address)
}

type versionedOutbound struct {
	*dialOutbound
	version uint64
}

func (o *versionedOutbound) RoutingVersion() uint64 { return o.version }

func TestDialerUsesNodeOutbound(t *testing.T) {
	f := newFixture()
	entry := f.addNode(t, f.enabled, "dial", boundIP)
	f.pool.RecordResult(entry.Hash, true)
	ctx := t.Context()
	const target = "example.test:443"
	client, peer := net.Pipe()
	t.Cleanup(func() {
		client.Close()
		peer.Close()
	})
	dialErr := errors.New("outbound dial failed")
	calls := 0
	dial := &dialOutbound{dial: func(gotCtx context.Context, network string, address M.Socksaddr) (net.Conn, error) {
		t.Helper()
		if gotCtx != ctx || network != "tcp" || address.Fqdn != "example.test" || address.Port != 443 {
			t.Errorf("outbound received unexpected context, network %q, or address %v", network, address)
		}
		calls++
		if calls == 1 {
			return client, nil
		}
		return nil, dialErr
	}}
	var outbound adapter.Outbound = &versionedOutbound{dialOutbound: dial, version: entry.RoutingVersion()}
	entry.Outbound.Store(&outbound)
	candidate, ok := f.adapter.Lookup(entry.Hash.Hex())
	if !ok {
		t.Fatal("dial candidate missing")
	}
	f.adapter.launchFeedback = func(func()) { t.Error("dialer queued feedback") }
	if got, err := f.adapter.DialContext(ctx, candidate, "tcp", target); got != client || err != nil {
		t.Fatalf("dial = %v, %v, want pipe connection", got, err)
	}
	if got, err := f.adapter.DialContext(ctx, candidate, "tcp", target); got != nil || err != dialErr {
		t.Fatalf("failed dial = %v, %v, want nil, %v", got, err, dialErr)
	}
	if calls != 2 || entry.FailureCount.Load() != 0 {
		t.Errorf("dial calls = %d and failures = %d, want 2 and 0", calls, entry.FailureCount.Load())
	}
}

func TestDialerRejectsStaleRoutingVersion(t *testing.T) {
	f := newFixture()
	entry := f.addNode(t, f.enabled, "stale", boundIP)
	version := entry.RoutingVersion()
	staleVersion := version + 1
	for _, tc := range []struct {
		name            string
		candidate       uint64
		outboundVersion uint64
	}{
		{name: "entry mismatch", candidate: staleVersion, outboundVersion: staleVersion},
		{name: "outbound mismatch", candidate: version, outboundVersion: staleVersion},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dial := &dialOutbound{dial: func(context.Context, string, M.Socksaddr) (net.Conn, error) {
				t.Fatal("dial called with a routing version mismatch")
				return nil, nil
			}}
			var outbound adapter.Outbound = &versionedOutbound{dialOutbound: dial, version: tc.outboundVersion}
			entry.Outbound.Store(&outbound)
			candidate := pinport.Node{Hash: entry.Hash.Hex(), EgressIP: boundIP, RoutingVersion: tc.candidate}
			if conn, err := f.adapter.DialContext(t.Context(), candidate, "tcp", "example.test:443"); conn != nil || err == nil {
				t.Errorf("dial with version mismatch = %v, %v, want nil and an error", conn, err)
			}
		})
	}
}

func TestFeedbackReportsFailureOnce(t *testing.T) {
	f := newFixture()
	entry := f.addNode(t, f.enabled, "feedback", boundIP)
	f.pool.RecordResult(entry.Hash, true)
	candidate := pinport.Node{Hash: entry.Hash.Hex(), EgressIP: boundIP, RoutingVersion: entry.RoutingVersion()}
	var pending []func()
	f.adapter.launchFeedback = func(run func()) { pending = append(pending, run) }

	for _, skipped := range []error{context.Canceled, routing.ErrNoAvailableRelay} {
		f.adapter.ReportFailure(candidate, "example.test:443", fmt.Errorf("dial: %w", skipped))
	}
	if len(pending) != 0 {
		t.Fatalf("ignored errors queued %d reports, want 0", len(pending))
	}
	f.adapter.ReportFailure(candidate, "example.test:443", errors.New("dial failed"))
	if len(pending) != 1 || entry.FailureCount.Load() != 0 {
		t.Fatalf("failure queued %d reports and recorded %d failures before launch, want 1 and 0", len(pending), entry.FailureCount.Load())
	}
	pending[0]()
	if got := entry.FailureCount.Load(); got != 1 {
		t.Fatalf("failure count = %d, want 1", got)
	}
	f.adapter.ReportSuccess(candidate, "example.test:443")
	if len(pending) != 2 || entry.FailureCount.Load() != 1 {
		t.Fatalf("success queued %d total reports with %d failures before launch, want 2 and 1", len(pending), entry.FailureCount.Load())
	}
	pending[1]()
	if got := entry.FailureCount.Load(); got != 0 {
		t.Errorf("failure count after success = %d, want 0", got)
	}
}

func TestFeedbackIgnoresStaleVersion(t *testing.T) {
	f := newFixture()
	previous := f.addNode(t, f.enabled, "replaced", boundIP)
	candidate := pinport.Node{Hash: previous.Hash.Hex(), EgressIP: boundIP, RoutingVersion: previous.RoutingVersion()}
	f.pool.RemoveNodeFromSub(previous.Hash, f.enabled.ID)
	current := f.addNode(t, f.enabled, "replaced", boundIP)
	if current.Hash != previous.Hash || current.RoutingVersion() == candidate.RoutingVersion {
		t.Fatal("replacement must have the same hash and a new routing version")
	}
	f.pool.RecordResult(current.Hash, false)
	f.adapter.launchFeedback = func(run func()) { run() }

	f.adapter.ReportFailure(candidate, "example.test:443", errors.New("stale failure"))
	if got := current.FailureCount.Load(); got != 1 {
		t.Errorf("failure count after stale failure = %d, want 1", got)
	}
	f.adapter.ReportSuccess(candidate, "example.test:443")
	if got := current.FailureCount.Load(); got != 1 || !current.IsCircuitOpen() {
		t.Errorf("after stale success, failure count = %d and circuit open = %t, want 1 and true", got, current.IsCircuitOpen())
	}
}
