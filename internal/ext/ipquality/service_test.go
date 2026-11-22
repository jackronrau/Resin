package ipquality

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/config"
	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/ipquality/source"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/state"
	"golang.org/x/time/rate"
)

var testIP = netip.MustParseAddr("192.0.2.42")

const testTimeout = 5 * time.Second

type testNode struct {
	ip   netip.Addr
	node Node
}

type fakeView struct {
	mu    sync.RWMutex
	nodes []testNode
}

func (v *fakeView) put(hash node.Hash, ip netip.Addr, healthy, enabled bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	entry := testNode{ip: ip, node: Node{Hash: hash, Healthy: healthy, Enabled: enabled}}
	for i, previous := range v.nodes {
		if previous.node.Hash == hash {
			v.nodes[i] = entry
			return
		}
	}
	v.nodes = append(v.nodes, entry)
}

func (v *fakeView) NodesForEgressIP(ip netip.Addr) []Node {
	v.mu.RLock()
	defer v.mu.RUnlock()
	var nodes []Node
	for _, entry := range v.nodes {
		if entry.ip == ip {
			nodes = append(nodes, entry.node)
		}
	}
	return nodes
}

func (v *fakeView) RangeEgressIPs(fn func(netip.Addr) bool) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	for _, entry := range v.nodes {
		if !fn(entry.ip) {
			return
		}
	}
}

func (v *fakeView) ip(hash node.Hash) netip.Addr {
	v.mu.RLock()
	defer v.mu.RUnlock()
	for _, entry := range v.nodes {
		if entry.node.Hash == hash {
			return entry.ip
		}
	}
	return netip.Addr{}
}

type fetchFunc func(context.Context, string, http.Header) ([]byte, error)

func (f fetchFunc) Get(ctx context.Context, url string, header http.Header) ([]byte, error) {
	return f(ctx, url, header)
}

func traceBody(ip netip.Addr) []byte { return []byte("fl=123\nip=" + ip.String() + "\nloc=US\n") }

func traceOnly(ip netip.Addr) source.Fetcher {
	return fetchFunc(func(_ context.Context, url string, _ http.Header) ([]byte, error) {
		if url != traceURL {
			return nil, fmt.Errorf("unexpected fetch %s", url)
		}
		return traceBody(ip), nil
	})
}

type fakeSource struct {
	name    string
	limiter *source.Limiter
	query   func(context.Context, source.Fetcher, netip.Addr) (source.Result, error)
}

func (s fakeSource) Name() string              { return s.name }
func (s fakeSource) Category() source.Category { return source.CategoryRisk }
func (s fakeSource) Limiter() *source.Limiter  { return s.limiter }
func (s fakeSource) Query(ctx context.Context, f source.Fetcher, ip netip.Addr) (source.Result, error) {
	return s.query(ctx, f, ip)
}

func staticSource(name string, result source.Result, err error) source.Source {
	return fakeSource{name: name, query: func(context.Context, source.Fetcher, netip.Addr) (source.Result, error) {
		return result, err
	}}
}

func testRiskSources(risk float64) []source.Source {
	return []source.Source{
		staticSource(extconfig.SourceProxycheck, source.Result{RawRisk: &risk}, nil),
		staticSource(extconfig.SourceScamalytics, source.Result{RawRisk: &risk}, nil),
		staticSource(extconfig.SourceStopForumSpam, source.Result{SFSAppears: new(false)}, nil),
	}
}

func newTestService(t *testing.T, view *fakeView, customize func(*Options)) (*Service, *store.Store) {
	t.Helper()
	db, err := state.OpenDB(filepath.Join(t.TempDir(), "state.db"))
	must(t, err)
	t.Cleanup(func() { must(t, db.Close()) })
	must(t, store.Migrate(db))
	records := store.New(db)
	opts := Options{
		Store: records, Nodes: view, Workers: 1, Sources: testRiskSources(30),
		FetcherFactory: func(n Node) source.Fetcher { return traceOnly(view.ip(n.Hash)) },
	}
	if customize != nil {
		customize(&opts)
	}
	s := New(opts)
	t.Cleanup(s.Stop)
	return s, records
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(testTimeout):
		t.Fatal("timed out waiting for channel")
		var zero T
		return zero
	}
}

func eventually(t *testing.T, test func() bool) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(testTimeout)
	defer timeout.Stop()
	for !test() {
		select {
		case <-ticker.C:
		case <-timeout.C:
			t.Fatal("timed out waiting for condition")
		}
	}
}

func settled(t *testing.T, s *Service, completed uint64) Stats {
	t.Helper()
	var stats Stats
	eventually(t, func() bool {
		var err error
		stats, err = s.Stats()
		must(t, err)
		return stats.Queue == (QueueStats{}) && stats.InFlight == 0
	})
	if stats.Completed != completed {
		t.Fatalf("completed checks = %d, want %d", stats.Completed, completed)
	}
	return stats
}

func missing(t *testing.T, records *store.Store, ip netip.Addr) {
	t.Helper()
	has, err := records.Has(ip.String())
	must(t, err)
	if has {
		t.Fatalf("unexpected record for %v", ip)
	}
}

func TestNewIPEnqueuedAndChecked(t *testing.T) {
	view := &fakeView{}
	hash := node.Hash{1}
	view.put(hash, testIP, true, true)
	clock := newTestClock()
	s, records := newTestService(t, view, func(opts *Options) {
		opts.Clock = clock
		opts.GeoCountry = func(netip.Addr) string { return " US " }
		opts.Sources = append(opts.Sources,
			staticSource(extconfig.SourceRDAP, source.Result{RegisteredCountry: new("us")}, nil),
			staticSource(extconfig.SourceIPAPI, source.Result{Usage: new("hosting")}, nil),
			staticSource(extconfig.SourceIP2Location, source.Result{Usage: new("mobile")}, nil),
		)
	})
	must(t, s.OnEgressIPChanged(hash, testIP))
	stats, err := s.Stats()
	must(t, err)
	if stats.Queue != (QueueStats{Healthy: 1}) {
		t.Fatalf("queue = %+v", stats.Queue)
	}
	s.Start(context.Background())
	stats = settled(t, s, 1)
	record, err := records.Get(testIP.String())
	must(t, err)
	if record.Status != store.StatusOK || record.Score == nil || record.SourceCount != 3 ||
		record.IsNative == nil || !*record.IsNative || record.Country == nil || *record.Country != "us" ||
		record.Usage == nil || *record.Usage != "mobile" || !record.UsageDisputed ||
		record.CheckedAtNS != clock.Now().UnixNano() || record.UpdatedAtNS != record.CheckedAtNS ||
		stats.StatusCounts[store.StatusOK] != 1 {
		t.Fatalf("record = %+v, stats = %+v", record, stats)
	}
}

func TestSameIPCheckedOnce(t *testing.T) {
	view := &fakeView{}
	hash := node.Hash{1}
	view.put(hash, testIP, true, true)
	view.put(node.Hash{2}, testIP, true, true)
	started, release := make(chan struct{}), make(chan struct{})
	var traces atomic.Int32
	s, _ := newTestService(t, view, func(opts *Options) {
		opts.Workers = 4
		opts.FetcherFactory = func(Node) source.Fetcher {
			return fetchFunc(func(ctx context.Context, _ string, _ http.Header) ([]byte, error) {
				if traces.Add(1) == 1 {
					close(started)
					select {
					case <-release:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
				}
				return traceBody(testIP), nil
			})
		}
	})
	for range 20 {
		must(t, s.OnEgressIPChanged(hash, testIP))
	}
	s.Start(context.Background())
	await(t, started)
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if err := s.OnEgressIPChanged(hash, testIP); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	must(t, s.Recheck(testIP))
	must(t, s.StartupScan())
	must(t, s.Reconcile())
	close(release)
	settled(t, s, 1)
	if got := traces.Load(); got != 2 {
		t.Fatalf("trace requests = %d, want two for one check", got)
	}
}

func TestExistingRecordNotAutoChecked(t *testing.T) {
	view := &fakeView{}
	hash := node.Hash{1}
	ipv6 := netip.MustParseAddr("2001:db8::1")
	view.put(hash, testIP, true, true)
	view.put(node.Hash{2}, ipv6, true, true)
	s, records := newTestService(t, view, nil)
	must(t, records.Upsert(store.Record{IP: testIP.String(), Status: store.StatusFailed}))
	must(t, s.OnEgressIPChanged(hash, testIP))
	must(t, s.OnEgressIPChanged(node.Hash{2}, ipv6))
	must(t, s.StartupScan())
	s.Start(context.Background())
	settled(t, s, 0)
	record, err := records.Get(testIP.String())
	must(t, err)
	if record.Status != store.StatusFailed {
		t.Fatalf("existing record changed: %+v", record)
	}
	missing(t, records, ipv6)
	if err := s.Recheck(netip.MustParseAddr("192.0.2.99")); !errors.Is(err, ErrUnknownEgressIP) {
		t.Fatalf("Recheck unknown IP = %v", err)
	}
}

func TestRecheckOverwrites(t *testing.T) {
	view := &fakeView{}
	view.put(node.Hash{1}, testIP, true, true)
	s, records := newTestService(t, view, nil)
	must(t, records.Upsert(store.Record{
		IP: testIP.String(), Status: store.StatusOK, Score: new(1),
		Usage: new("residential"), UsageDisputed: true,
	}))
	must(t, s.Recheck(testIP))
	s.Start(context.Background())
	settled(t, s, 1)
	record, err := records.Get(testIP.String())
	must(t, err)
	if record.Score == nil || *record.Score == 1 || record.Usage == nil ||
		*record.Usage != "residential" || !record.UsageDisputed {
		t.Fatalf("rechecked record = %+v", record)
	}
}

func TestPriorityOrder(t *testing.T) {
	view := &fakeView{}
	ips := []netip.Addr{
		netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2"),
		netip.MustParseAddr("192.0.2.3"), netip.MustParseAddr("192.0.2.4"),
	}
	hashes := []node.Hash{{1}, {2}, {3}, {4}}
	view.put(hashes[0], ips[0], false, true)
	view.put(hashes[1], ips[1], true, true)
	view.put(hashes[2], ips[2], true, true)
	view.put(hashes[3], ips[3], true, true)
	var order []netip.Addr
	s, _ := newTestService(t, view, func(opts *Options) {
		opts.PinnedIPChecker = func(ip netip.Addr) bool { return ip == ips[2] }
		opts.FetcherFactory = func(n Node) source.Fetcher {
			ip := view.ip(n.Hash)
			order = append(order, ip)
			return traceOnly(ip)
		}
	})
	for i, ip := range ips {
		must(t, s.OnEgressIPChanged(hashes[i], ip))
	}
	must(t, s.Recheck(ips[3]))
	stats, err := s.Stats()
	must(t, err)
	if stats.Queue != (QueueStats{High: 2, Healthy: 1, Other: 1}) {
		t.Fatalf("queue = %+v", stats.Queue)
	}
	view.put(hashes[0], ips[0], true, true)
	must(t, s.OnEgressIPChanged(hashes[2], ips[2]))
	s.Start(context.Background())
	settled(t, s, 4)
	s.Stop()
	want := []netip.Addr{ips[2], ips[3], ips[1], ips[0]}
	if !slices.Equal(order, want) {
		t.Fatalf("check order = %v, want %v", order, want)
	}
}

type testClock struct {
	tick    chan time.Time
	waiting chan struct{}
	stopped chan struct{}
}

func newTestClock() *testClock {
	return &testClock{make(chan time.Time), make(chan struct{}, 1), make(chan struct{})}
}

func (c *testClock) Now() time.Time { return time.Unix(123456789, 10) }
func (c *testClock) NewTicker(d time.Duration) Ticker {
	if d != time.Minute {
		panic("unexpected reconciliation interval")
	}
	return c
}
func (c *testClock) C() <-chan time.Time {
	select {
	case c.waiting <- struct{}{}:
	default:
	}
	return c.tick
}
func (c *testClock) Stop() { close(c.stopped) }
func (c *testClock) advance(t *testing.T) {
	t.Helper()
	select {
	case c.tick <- c.Now():
	case <-time.After(testTimeout):
		t.Fatal("ticker was not read")
	}
	await(t, c.waiting)
}

func TestReconcileRequeuesRecoveredIP(t *testing.T) {
	view := &fakeView{}
	hash := node.Hash{1}
	view.put(hash, testIP, false, true)
	view.put(node.Hash{2}, testIP, true, false)
	clock := newTestClock()
	s, records := newTestService(t, view, func(opts *Options) { opts.Clock = clock })
	must(t, s.StartupScan())
	s.Start(context.Background())
	await(t, clock.waiting)
	settled(t, s, 0)
	missing(t, records, testIP)
	must(t, s.Reconcile())
	settled(t, s, 0)

	view.put(hash, testIP, true, true)
	clock.advance(t)
	settled(t, s, 1)
	must(t, s.Reconcile())
	clock.advance(t)
	clock.advance(t)
	settled(t, s, 1)
	_, err := records.Get(testIP.String())
	must(t, err)
}

func TestApplyConfig(t *testing.T) {
	view := &fakeView{}
	ips := []netip.Addr{testIP, netip.MustParseAddr("192.0.2.43"), netip.MustParseAddr("192.0.2.44"), netip.MustParseAddr("192.0.2.45")}
	for i, ip := range ips {
		view.put(node.Hash{byte(i + 1)}, ip, true, true)
	}
	started := make(chan netip.Addr, len(ips))
	gates := map[netip.Addr]chan struct{}{ips[0]: make(chan struct{}), ips[1]: make(chan struct{})}
	limiter := source.NewLimiter(rate.Inf, 1)
	var calls atomic.Int32
	s, records := newTestService(t, view, func(opts *Options) {
		opts.Sources[0] = fakeSource{name: extconfig.SourceProxycheck, limiter: limiter,
			query: func(context.Context, source.Fetcher, netip.Addr) (source.Result, error) {
				calls.Add(1)
				return source.Result{RawRisk: new(30.0)}, nil
			},
		}
		opts.FetcherFactory = func(n Node) source.Fetcher {
			ip := view.ip(n.Hash)
			first := true
			return fetchFunc(func(ctx context.Context, _ string, _ http.Header) ([]byte, error) {
				if first {
					first = false
					started <- ip
					if gate := gates[ip]; gate != nil {
						select {
						case <-gate:
						case <-ctx.Done():
							return nil, ctx.Err()
						}
					}
				}
				return traceBody(ip), nil
			})
		}
	})
	cfg := &extconfig.Config{
		IPQualityWorkers: 1,
		IPQualitySources: map[string]extconfig.SourceConfig{
			extconfig.SourceProxycheck: {Enabled: false, MinInterval: config.Duration(time.Hour)},
		},
	}
	s.ApplyConfig(cfg)
	must(t, limiter.Wait(context.Background()))
	short, cancel := context.WithTimeout(context.Background(), time.Second)
	err := limiter.Wait(short)
	cancel()
	if err == nil {
		t.Fatal("limiter accepted a second token at the updated rate")
	}

	must(t, s.StartupScan())
	s.Start(context.Background())
	if first := await(t, started); first != ips[0] {
		t.Fatalf("first check = %v", first)
	}
	cfg.IPQualityWorkers = 2
	s.ApplyConfig(cfg)
	if second := await(t, started); second != ips[1] {
		t.Fatalf("second check = %v", second)
	}
	cfg.IPQualityWorkers = 1
	s.ApplyConfig(cfg)
	close(gates[ips[0]])
	eventually(t, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.run.workers == 1
	})
	stats, err := s.Stats()
	must(t, err)
	if stats.InFlight != 1 || stats.Queue.Healthy != 2 || stats.Sources[extconfig.SourceProxycheck].Enabled {
		t.Fatalf("stats after reducing workers and disabling source = %+v", stats)
	}
	first, err := records.Get(ips[0].String())
	must(t, err)
	if first.SourceCount != 2 || calls.Load() != 0 {
		t.Fatalf("disabled provider contributed to first check: %+v", first)
	}

	cfg.IPQualitySources[extconfig.SourceProxycheck] = extconfig.SourceConfig{Enabled: true}
	s.ApplyConfig(cfg)
	updated, cancelUpdated := context.WithTimeout(context.Background(), time.Second)
	defer cancelUpdated()
	must(t, limiter.Wait(updated))
	close(gates[ips[1]])
	stats = settled(t, s, 4)
	if calls.Load() != 3 || !stats.Sources[extconfig.SourceProxycheck].Enabled {
		t.Fatalf("re-enabled provider calls = %d, stats = %+v", calls.Load(), stats)
	}
}

func TestStopWorkersExit(t *testing.T) {
	view := &fakeView{}
	for i := byte(1); i <= 3; i++ {
		view.put(node.Hash{i}, netip.AddrFrom4([4]byte{192, 0, 2, i}), true, true)
	}
	entered, exited := make(chan struct{}, 3), make(chan struct{}, 3)
	clock := newTestClock()
	s, _ := newTestService(t, view, func(opts *Options) {
		opts.Workers = 4
		opts.Clock = clock
		opts.FetcherFactory = func(Node) source.Fetcher {
			return fetchFunc(func(ctx context.Context, _ string, _ http.Header) ([]byte, error) {
				entered <- struct{}{}
				<-ctx.Done()
				exited <- struct{}{}
				return nil, ctx.Err()
			})
		}
	})
	must(t, s.StartupScan())
	s.Start(context.Background())
	for range 3 {
		await(t, entered)
	}
	s.mu.Lock()
	run := s.run
	s.mu.Unlock()
	done := make(chan struct{})
	go func() {
		s.Stop()
		s.Stop()
		close(done)
	}()
	await(t, done)
	for range 3 {
		await(t, exited)
	}
	await(t, clock.stopped)
	if run.workers != 0 {
		t.Fatalf("%d workers left after Stop", run.workers)
	}
	stats, err := s.Stats()
	must(t, err)
	if stats.InFlight != 0 || stats.Completed != 0 || stats.Queue.Healthy != 3 {
		t.Fatalf("stats after Stop = %+v", stats)
	}
}
