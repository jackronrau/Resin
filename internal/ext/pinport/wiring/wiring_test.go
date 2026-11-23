package wiring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/extstate"
	"github.com/Resinat/Resin/internal/ext/ipquality/nodelist"
	ipqualitystore "github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/ext/pinport/store"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/probe"
	"github.com/Resinat/Resin/internal/routing"
	"github.com/Resinat/Resin/internal/service"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/testutil"
	"github.com/Resinat/Resin/internal/topology"
	"github.com/golang-migrate/migrate/v4"
)

const listenHost = "127.0.0.1"

var (
	boundIP = netip.MustParseAddr("192.0.2.1")
	otherIP = netip.MustParseAddr("192.0.2.2")
)

type fakeRouter struct {
	filter routing.AllocationFilter
	sets   []routing.AllocationFilter
	onSet  func(routing.AllocationFilter)
}

func (r *fakeRouter) SetNewAllocationFilter(filter routing.AllocationFilter) routing.AllocationFilter {
	previous := r.filter
	r.filter = filter
	r.sets = append(r.sets, filter)
	if r.onSet != nil {
		r.onSet(filter)
	}
	return previous
}

type fakeProbeManager struct {
	hint      probe.EgressIntervalHint
	sets      []probe.EgressIntervalHint
	onSet     func(probe.EgressIntervalHint)
	triggered chan node.Hash
}

func (p *fakeProbeManager) SetEgressIntervalHint(hint probe.EgressIntervalHint) probe.EgressIntervalHint {
	previous := p.hint
	p.hint = hint
	p.sets = append(p.sets, hint)
	if p.onSet != nil {
		p.onSet(hint)
	}
	return previous
}

func (p *fakeProbeManager) TriggerImmediateEgressProbe(hash node.Hash) {
	p.triggered <- hash
}

type trackedConfig struct {
	*extconfig.Manager
	subscribed, unsubscribed int
}

func (c *trackedConfig) Subscribe(fn func(*extconfig.Config, *extconfig.Config)) func() {
	c.subscribed++
	cancel := c.Manager.Subscribe(fn)
	return func() {
		c.unsubscribed++
		cancel()
	}
}

type fixture struct {
	deps       Deps
	config     *trackedConfig
	router     *fakeRouter
	probe      *fakeProbeManager
	enabled    *subscription.Subscription
	disabled   *subscription.Subscription
	binding    store.Row
	address    string
	priorCalls []string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := extstate.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := ipqualitystore.Migrate(db); err != nil {
		t.Fatal(err)
	}
	manager, err := extconfig.NewManager(db)
	if err != nil {
		t.Fatal(err)
	}
	port := reserveExtTestPort(t)
	f := &fixture{
		config:   &trackedConfig{Manager: manager},
		router:   &fakeRouter{},
		probe:    &fakeProbeManager{triggered: make(chan node.Hash, 8)},
		enabled:  subscription.NewSubscription("enabled", "Enabled", "", true, false),
		disabled: subscription.NewSubscription("disabled", "Disabled", "", false, false),
		binding:  store.Row{ID: "pinned", Port: port, IP: boundIP, Enabled: true},
		address:  net.JoinHostPort(listenHost, strconv.Itoa(port)),
	}
	f.router.filter = func(node.Hash, netip.Addr) bool {
		f.priorCalls = append(f.priorCalls, "filter")
		return true
	}
	f.probe.hint = func(node.Hash, *node.NodeEntry) (time.Duration, bool) {
		f.priorCalls = append(f.priorCalls, "hint")
		return time.Hour, true
	}
	subs := topology.NewSubscriptionManager()
	subs.Register(f.enabled)
	subs.Register(f.disabled)
	pool := topology.NewGlobalNodePool(topology.PoolConfig{
		SubLookup:              subs.Lookup,
		MaxConsecutiveFailures: func() int { return 3 },
	})
	f.deps = Deps{DB: db, Config: f.config, Pool: pool, Router: f.router, Probe: f.probe, ListenHost: listenHost}
	if err := store.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := store.Insert(t.Context(), db, f.binding); err != nil {
		t.Fatal(err)
	}
	return f
}

func reserveExtTestPort(t *testing.T) int {
	t.Helper()
	for port := 4999; port >= 4000; port-- {
		listener, err := net.Listen("tcp4", net.JoinHostPort(listenHost, strconv.Itoa(port)))
		if err == nil {
			if err := listener.Close(); err != nil {
				t.Fatal(err)
			}
			return port
		}
	}
	t.Fatal("no free loopback test ports in 4000–4999")
	return 0
}

func (f *fixture) start(t *testing.T) *Runtime {
	t.Helper()
	r, err := Start(t.Context(), f.deps)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	return r
}

func (f *fixture) assertListening(t *testing.T) {
	t.Helper()
	conn, err := net.DialTimeout("tcp4", f.address, time.Second)
	if err != nil {
		t.Errorf("expected listener at %s: %v", f.address, err)
		return
	}
	conn.Close()
}

func (f *fixture) assertReleased(t *testing.T) {
	t.Helper()
	listener, err := net.Listen("tcp4", f.address)
	if err != nil {
		t.Fatalf("fresh listen on %s: %v", f.address, err)
	}
	listener.Close()
}

func (f *fixture) assertPreviousCallbacks(t *testing.T) {
	t.Helper()
	if f.router.filter == nil || f.probe.hint == nil {
		t.Fatal("previous callbacks are missing")
	}
	f.priorCalls = nil
	f.router.filter(node.Zero, boundIP)
	f.probe.hint(node.Zero, &node.NodeEntry{})
	if !slices.Equal(f.priorCalls, []string{"filter", "hint"}) {
		t.Fatalf("previous callbacks called = %v, want both", f.priorCalls)
	}
}

func TestStartInstallsCallbacksAfterLoad(t *testing.T) {
	f := newFixture(t)
	var order []string
	f.router.onSet = func(filter routing.AllocationFilter) {
		if len(f.router.sets) != 1 {
			return
		}
		order = append(order, "filter")
		if filter(node.Zero, boundIP) {
			t.Error("filter did not see the loaded enabled binding")
		}
		f.assertListening(t)
	}
	f.probe.onSet = func(hint probe.EgressIntervalHint) {
		if len(f.probe.sets) != 1 {
			return
		}
		order = append(order, "hint")
		entry := &node.NodeEntry{}
		entry.SetEgressIP(boundIP)
		if _, ok := hint(entry.Hash, entry); !ok {
			t.Error("hint did not see the loaded enabled binding")
		}
		f.assertListening(t)
	}
	r := f.start(t)
	if !slices.Equal(order, []string{"filter", "hint"}) {
		t.Fatalf("callback installation order = %v", order)
	}
	if binding, ok := r.Service().SnapshotBinding(f.binding.Port); !ok || binding.ID != f.binding.ID || !binding.Enabled {
		t.Fatalf("published binding = %+v, present = %t", binding, ok)
	}
}

func (f *fixture) assertNodeListPinnedPorts(t *testing.T, want ...string) {
	t.Helper()
	ext := nodelist.New(ipqualitystore.New(f.deps.DB))
	req := httptest.NewRequest(http.MethodGet, "/api/v1/nodes", nil)
	rec := httptest.NewRecorder()
	nodes := []service.NodeSummary{{EgressIP: boundIP.String()}, {EgressIP: otherIP.String()}, {EgressIP: "invalid"}}
	if !ext.ServeNodeList(rec, req, nodes, func([]service.NodeSummary, string, string) {}) || rec.Code != http.StatusOK {
		t.Fatalf("node list status = %d, body %s", rec.Code, rec.Body)
	}
	var page struct {
		Items []struct {
			PinnedPorts json.RawMessage `json:"pinned_ports"`
		} `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, item := range page.Items {
		got = append(got, string(item.PinnedPorts))
	}
	if !slices.Equal(got, want) {
		t.Errorf("node list pinned ports = %v, want %v", got, want)
	}
}

func TestStartInstallsPinnedPortLookup(t *testing.T) {
	f := newFixture(t)
	disabled := store.Row{ID: "disabled-port", Port: f.binding.Port - 1, IP: otherIP}
	if err := store.Insert(t.Context(), f.deps.DB, disabled); err != nil {
		t.Fatal(err)
	}
	f.assertNodeListPinnedPorts(t, "[]", "[]", "[]")
	r := f.start(t)
	f.assertNodeListPinnedPorts(t, fmt.Sprintf("[%d]", f.binding.Port), fmt.Sprintf("[%d]", disabled.Port), "[]")
	if r.Service().IsOccupiedIP(otherIP) {
		t.Error("disabled binding marked its IP as occupied")
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	f.assertNodeListPinnedPorts(t, "[]", "[]", "[]")
}

func TestCloseRestoresCallbacksAndStopsListeners(t *testing.T) {
	f := newFixture(t)
	r := f.start(t)
	f.assertListening(t)
	var restored []string
	f.router.onSet = func(routing.AllocationFilter) {
		restored = append(restored, "filter")
		f.assertListening(t)
	}
	f.probe.onSet = func(probe.EgressIntervalHint) {
		restored = append(restored, "hint")
		f.assertListening(t)
	}
	for _, runtime := range []*Runtime{r, r, nil} {
		if err := runtime.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(restored, []string{"filter", "hint"}) {
		t.Fatalf("callback restoration order = %v", restored)
	}
	f.assertPreviousCallbacks(t)
	f.assertReleased(t)
	if f.config.unsubscribed != 1 {
		t.Fatalf("config unsubscriptions = %d, want one", f.config.unsubscribed)
	}
	if err := f.deps.DB.PingContext(t.Context()); err != nil {
		t.Fatalf("caller database after Close: %v", err)
	}
}

func TestStartFailureCleanup(t *testing.T) {
	t.Run("migration", func(t *testing.T) {
		f := newFixture(t)
		if _, err := f.deps.DB.ExecContext(t.Context(), "UPDATE ext_pinport_schema_migrations SET dirty = 1"); err != nil {
			t.Fatal(err)
		}
		f.deps.afterStep = func(step startStep) error {
			t.Fatalf("startup reached step %d after failed migration", step)
			return nil
		}
		r, err := Start(t.Context(), f.deps)
		var dirty migrate.ErrDirty
		if r != nil || !errors.As(err, &dirty) {
			t.Fatalf("Start = %v, %v, want nil and dirty migration error", r, err)
		}
		if f.config.subscribed != 0 || len(f.router.sets) != 0 || len(f.probe.sets) != 0 {
			t.Fatal("startup created a service or installed callbacks after failed migration")
		}
		f.assertPreviousCallbacks(t)
		f.assertReleased(t)
	})

	for _, tc := range []struct {
		name              string
		failAfter         startStep
		filterSets, hints int
	}{
		{name: "load", failAfter: serviceLoaded},
		{name: "routing filter", failAfter: filterInstalled, filterSets: 1},
		{name: "probe hint", failAfter: hintInstalled, filterSets: 1, hints: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			injected := errors.New("injected startup failure")
			f.deps.afterStep = func(step startStep) error {
				if step != tc.failAfter {
					return nil
				}
				f.assertListening(t)
				if len(f.router.sets) != tc.filterSets || len(f.probe.sets) != tc.hints {
					t.Errorf("callbacks installed before failure = %d filter, %d hint, want %d filter, %d hint",
						len(f.router.sets), len(f.probe.sets), tc.filterSets, tc.hints)
				}
				return injected
			}
			r, err := Start(t.Context(), f.deps)
			if r != nil || !errors.Is(err, injected) {
				t.Fatalf("Start = %v, %v, want nil and %v", r, err, injected)
			}
			if len(f.router.sets) != 2*tc.filterSets || len(f.probe.sets) != 2*tc.hints {
				t.Errorf("callback sets after cleanup = %d filter, %d hint", len(f.router.sets), len(f.probe.sets))
			}
			if f.config.subscribed != 1 || f.config.unsubscribed != 1 {
				t.Errorf("config subscriptions = %d started, %d canceled, want one each", f.config.subscribed, f.config.unsubscribed)
			}
			f.assertPreviousCallbacks(t)
			f.assertNodeListPinnedPorts(t, "[]", "[]", "[]")
			f.assertReleased(t)
		})
	}
}

func TestAllocationFilterHonoursExcludeSwitch(t *testing.T) {
	f := newFixture(t)
	entry := addNode(t, f.deps.Pool, f.enabled, "test", otherIP)
	f.start(t)
	filter := f.router.filter
	if filter(entry.Hash, boundIP) || !filter(entry.Hash, otherIP) {
		t.Error("filter should exclude the occupied IP passed by the caller")
	}
	f.deps.Pool.UpdateNodeEgressIP(entry.Hash, &boundIP, nil)
	if !filter(entry.Hash, otherIP) {
		t.Error("filter used the entry's changed IP instead of the supplied free IP")
	}
	if _, err := f.config.Patch([]byte(`{"pinport_exclude_from_pool":false}`)); err != nil {
		t.Fatal(err)
	}
	if !filter(entry.Hash, boundIP) || !filter(entry.Hash, otherIP) {
		t.Error("filter should accept both IPs with exclusion disabled")
	}
	if _, err := f.config.Patch([]byte(`{"pinport_exclude_from_pool":true}`)); err != nil {
		t.Fatal(err)
	}
	if filter(entry.Hash, boundIP) {
		t.Error("filter should exclude the occupied IP after exclusion is re-enabled")
	}
}

func TestEgressIntervalHintIndependentOfExcludeSwitch(t *testing.T) {
	f := newFixture(t)
	f.start(t)
	entry := &node.NodeEntry{}
	entry.SetEgressIP(boundIP)
	checkHint := func(want time.Duration, wantOK bool) {
		t.Helper()
		if got, ok := f.probe.hint(entry.Hash, entry); got != want || ok != wantOK {
			t.Errorf("hint = %s, %t, want %s, %t", got, ok, want, wantOK)
		}
	}
	checkHint(5*time.Minute, true)
	if _, err := f.config.Patch([]byte(`{"pinport_exclude_from_pool":false}`)); err != nil {
		t.Fatal(err)
	}
	checkHint(5*time.Minute, true)
	if _, err := f.config.Patch([]byte(`{"pinport_egress_probe_interval":"2m"}`)); err != nil {
		t.Fatal(err)
	}
	checkHint(2*time.Minute, true)
	entry.SetEgressIP(otherIP)
	checkHint(0, false)
}

func TestSwitchTriggersEgressProbeForNewIP(t *testing.T) {
	for _, tc := range []struct {
		name         string
		healthyNodes int
	}{
		{name: "mixed health", healthyNodes: 1},
		{name: "all circuit open"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			pool := f.deps.Pool
			addNode(t, pool, f.enabled, "old-IP", boundIP)
			addNode(t, pool, f.disabled, "disabled", otherIP)
			first := addNode(t, pool, f.enabled, "first", otherIP)
			second := addNode(t, pool, f.enabled, "second", otherIP)
			if tc.healthyNodes == 1 {
				pool.RecordResult(first.Hash, true)
			}
			if !second.IsCircuitOpen() || first.IsCircuitOpen() != (tc.healthyNodes == 0) {
				t.Fatal("new IP nodes do not have the expected circuit states")
			}
			r := f.start(t)
			info, err := r.Service().Switch(t.Context(), f.binding.ID, otherIP)
			if err != nil {
				t.Fatal(err)
			}
			if info.IP != otherIP || info.HealthyNodes != tc.healthyNodes {
				t.Fatalf("switched binding IP = %s with %d healthy nodes, want %s with %d", info.IP, info.HealthyNodes, otherIP, tc.healthyNodes)
			}
			want := map[node.Hash]bool{first.Hash: true, second.Hash: true}
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			for len(want) > 0 {
				select {
				case hash := <-f.probe.triggered:
					if !want[hash] {
						t.Fatalf("unexpected probe for %s", hash)
					}
					delete(want, hash)
				case <-ctx.Done():
					t.Fatalf("missing probes for %v", want)
				}
			}
		})
	}
}

func addNode(t *testing.T, pool *topology.GlobalNodePool, sub *subscription.Subscription, name string, ip netip.Addr) *node.NodeEntry {
	t.Helper()
	raw := []byte(fmt.Sprintf(`{"type":"ss","server":%q}`, name))
	hash := node.HashFromRawOptions(raw)
	sub.ManagedNodes().StoreNode(hash, subscription.ManagedNode{})
	pool.AddNodeFromSub(hash, raw, sub.ID)
	entry, ok := pool.GetEntry(hash)
	if !ok {
		t.Fatalf("node %s missing from pool", hash)
	}
	outbound := testutil.NewNoopOutbound()
	entry.Outbound.Store(&outbound)
	pool.UpdateNodeEgressIP(hash, &ip, nil)
	return entry
}
