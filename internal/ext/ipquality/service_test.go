package ipquality

import (
	"context"
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/config"
	"github.com/Resinat/Resin/internal/ext/extconfig"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
	"github.com/Resinat/Resin/internal/ext/ipquality/wiring/testsupport"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/state"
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

const okCheck = `{"ok":true,"complete":false,"summary":{"risk":20},"sources":{"ippure":{"ok":true}}}`

func newTestService(t *testing.T, view *fakeView, configure func(*Options), handler http.HandlerFunc) (*Service, *store.Store, *sql.DB) {
	t.Helper()
	db, err := state.OpenDB(filepath.Join(t.TempDir(), "state.db"))
	must(t, err)
	t.Cleanup(func() { must(t, db.Close()) })
	records := store.New(db)
	if handler == nil {
		handler = func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, okCheck) }
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{"ok":true}`) })
	mux.HandleFunc("GET /check", handler)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	opts := Options{
		Store: records, Nodes: view, Workers: 1, ServiceURL: server.URL, HTTPClient: server.Client(),
		RetrySleep: func(ctx context.Context, _ time.Duration) error { return ctx.Err() },
	}
	if configure != nil {
		configure(&opts)
	}
	s := New(opts)
	t.Cleanup(s.Stop)
	return s, records, db
}

func migratePending(t *testing.T, db *sql.DB, ip netip.Addr) {
	t.Helper()
	testsupport.MigrateLegacyQuality(t, db)
	_, err := db.Exec(`INSERT INTO ext_ip_quality (ip, status, score, checked_at_ns, updated_at_ns)
		VALUES (?, 'ok', 64, 1, 1)`, ip.String())
	must(t, err)
	must(t, store.Migrate(db))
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

func TestStartupChecksMigratedIPWithoutCurrentNode(t *testing.T) {
	checked := make(chan string, 1)
	s, records, db := newTestService(t, &fakeView{}, nil, func(w http.ResponseWriter, r *http.Request) {
		checked <- r.URL.Query().Get("ip")
		io.WriteString(w, okCheck)
	})
	migratePending(t, db, testIP)
	must(t, s.StartupScan())
	stats, err := s.Stats()
	must(t, err)
	if stats.Queue != (QueueStats{Other: 1}) {
		t.Fatalf("startup queue = %+v, want one other IP", stats.Queue)
	}
	s.Start(context.Background())
	settled(t, s, 1)
	if got := await(t, checked); got != testIP.String() {
		t.Fatalf("checked %s, want %s", got, testIP)
	}
	record, err := records.Get(testIP.String())
	must(t, err)
	if record.Status != store.StatusOK || record.Score == nil || *record.Score != 80 {
		t.Fatalf("unexpected record: %+v", record)
	}
}

func TestCompletedRowsAreNeverAutomaticallyRechecked(t *testing.T) {
	for _, tc := range []struct{ body, status string }{
		{okCheck, store.StatusOK},
		{`{"ok":true,"summary":{}}`, store.StatusInsufficientSources},
	} {
		t.Run(tc.status, func(t *testing.T) {
			view, clock := &fakeView{}, newTestClock()
			hash := node.Hash{1}
			view.put(hash, testIP, true, true)
			var checks atomic.Int32
			s, records, db := newTestService(t, view, func(opts *Options) { opts.Clock = clock },
				func(w http.ResponseWriter, _ *http.Request) {
					checks.Add(1)
					io.WriteString(w, tc.body)
				})
			must(t, store.Migrate(db))
			must(t, s.OnEgressIPChanged(hash, testIP))
			must(t, s.OnEgressIPChanged(node.Hash{2}, testIP))
			s.Start(context.Background())
			settled(t, s, 1)
			await(t, clock.waiting)
			record, err := records.Get(testIP.String())
			must(t, err)
			if record.Status != tc.status {
				t.Fatalf("status = %q, want %q", record.Status, tc.status)
			}
			for range 3 {
				clock.advance(t, time.Minute)
				must(t, s.OnEgressIPChanged(hash, testIP))
				settled(t, s, 1)
			}
			if got := checks.Load(); got != 1 {
				t.Fatalf("made %d check requests, want 1", got)
			}
			must(t, s.Recheck(testIP))
			settled(t, s, 2)
			if got := checks.Load(); got != 2 {
				t.Fatalf("manual recheck made %d total requests, want 2", got)
			}
		})
	}
}

func TestFailedCheckRetriesOnNextReconcile(t *testing.T) {
	view, clock := &fakeView{}, newTestClock()
	view.put(node.Hash{1}, testIP, false, false)
	var checks atomic.Int32
	s, records, db := newTestService(t, view, func(opts *Options) { opts.Clock = clock },
		func(w http.ResponseWriter, _ *http.Request) {
			if checks.Add(1) <= 3 {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			io.WriteString(w, okCheck)
		})
	must(t, store.Migrate(db))
	must(t, s.StartupScan())
	s.Start(context.Background())
	await(t, clock.waiting)
	stats := settled(t, s, 1)
	service := stats.Service
	if service.Healthy == nil || !*service.Healthy || service.LastHealthAtNS == 0 || service.LastHealthError != nil ||
		service.ConsecutiveFailures != 1 || service.LastCheckAtNS == 0 || service.LastCheckError == nil {
		t.Fatalf("expected healthy service with a failed check, got %+v", service)
	}
	record, err := records.Get(testIP.String())
	must(t, err)
	if record.Status != store.StatusFailed || checks.Load() != 3 {
		t.Fatalf("before reconcile: status = %s, checks = %d; want failed after 3 requests", record.Status, checks.Load())
	}
	view.put(node.Hash{1}, netip.Addr{}, false, false)
	clock.advance(t, time.Minute)
	settled(t, s, 1)
	clock.advance(t, 14*time.Minute)
	settled(t, s, 1)
	clock.advance(t, time.Minute)
	stats = settled(t, s, 2)
	if stats.Service.LastCheckError != nil || stats.Service.ConsecutiveFailures != 0 {
		t.Fatalf("successful retry left check errors in stats: %+v", stats.Service)
	}
	record, err = records.Get(testIP.String())
	must(t, err)
	if record.Status != store.StatusOK || checks.Load() != 4 {
		t.Fatalf("after reconcile: status = %s, checks = %d", record.Status, checks.Load())
	}
}

type countingRecordStore struct {
	RecordStore
	upserts int
}

func (s *countingRecordStore) Upsert(record store.Record) error {
	s.upserts++
	return s.RecordStore.Upsert(record)
}

func TestCheckRetriesTransient503CountsOnce(t *testing.T) {
	var writes countingRecordStore
	var hits atomic.Int32
	s, records, db := newTestService(t, &fakeView{}, func(opts *Options) {
		writes.RecordStore = opts.Store
		opts.Store = &writes
	}, func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) <= 5 {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, okCheck)
	})
	must(t, store.Migrate(db))

	written, err := s.check(t.Context(), testIP)
	if !written || err == nil || writes.upserts != 1 || hits.Load() != 3 {
		t.Fatalf("first check: written=%t, error=%v, upserts=%d, hits=%d; want one failed write after three requests", written, err, writes.upserts, hits.Load())
	}
	stats, err := s.Stats()
	must(t, err)
	if stats.Service.ConsecutiveFailures != 1 || stats.Service.LastCheckError == nil {
		t.Fatalf("first check stats = %+v; want one failure and a last check error", stats.Service)
	}

	written, err = s.check(t.Context(), testIP)
	must(t, err)
	record, err := records.Get(testIP.String())
	must(t, err)
	stats, err = s.Stats()
	must(t, err)
	if !written || record.Status != store.StatusOK || writes.upserts != 2 || hits.Load() != 6 {
		t.Fatalf("second check: written=%t, status=%s, upserts=%d, hits=%d; want OK with two total writes and six requests", written, record.Status, writes.upserts, hits.Load())
	}
	if stats.Service.ConsecutiveFailures != 0 || stats.Service.LastCheckError != nil {
		t.Fatalf("second check stats = %+v; want cleared check failures", stats.Service)
	}
}

func TestCheckRetryExhaustedCountsOneFailure(t *testing.T) {
	var writes countingRecordStore
	var hits atomic.Int32
	s, records, db := newTestService(t, &fakeView{}, func(opts *Options) {
		writes.RecordStore = opts.Store
		opts.Store = &writes
	}, func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, "error code: 1102", http.StatusServiceUnavailable)
	})
	must(t, store.Migrate(db))

	written, err := s.check(t.Context(), testIP)
	if !written || err == nil || writes.upserts != 1 || hits.Load() != 3 {
		t.Fatalf("check: written=%t, error=%v, upserts=%d, hits=%d; want one failed write after three requests", written, err, writes.upserts, hits.Load())
	}
	record, err := records.Get(testIP.String())
	must(t, err)
	if record.Status != store.StatusFailed {
		t.Fatalf("status = %s; want failed", record.Status)
	}
	stats, err := s.Stats()
	must(t, err)
	if stats.Service.ConsecutiveFailures != 1 || stats.Service.LastCheckError == nil ||
		!strings.Contains(*stats.Service.LastCheckError, "error code: 1102") || !strings.Contains(*stats.Service.LastCheckError, "(after 3 attempts)") {
		t.Fatalf("stats = %+v, check error = %v; want one failure with the 503 response and attempt count", stats.Service, err)
	}
}

func TestReconcileFailedRetryResumesAfterHealthyProbe(t *testing.T) {
	view, clock := &fakeView{}, newTestClock()
	missingIP := netip.MustParseAddr("192.0.2.1")
	pendingIP := netip.MustParseAddr("192.0.2.2")
	view.put(node.Hash{1}, missingIP, true, true)
	var healthy atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !healthy.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(server.Close)
	s, records, db := newTestService(t, view, func(opts *Options) {
		opts.Clock = clock
		opts.ServiceURL = server.URL
		opts.HTTPClient = server.Client()
	}, nil)
	must(t, store.Migrate(db))
	must(t, records.Upsert(store.Record{IP: pendingIP.String(), Status: store.StatusPending, CheckedAtNS: clock.Now().UnixNano()}))
	must(t, records.Upsert(store.Record{IP: testIP.String(), Status: store.StatusFailed, CheckedAtNS: -1}))

	s.probeHealth(context.Background())
	must(t, s.Reconcile())
	if s.queue.jobs[missingIP] == nil || s.queue.jobs[pendingIP] == nil || s.queue.jobs[testIP] != nil {
		t.Fatalf("unhealthy reconcile queued unexpected IPs: %v", s.queue.jobs)
	}

	healthy.Store(true)
	s.probeHealth(context.Background())
	must(t, s.Reconcile())
	if s.queue.jobs[testIP] == nil {
		t.Fatal("reconcile after a healthy probe did not queue the old failure")
	}
}

func TestApplyConfigUpdatesFailedRetryInterval(t *testing.T) {
	clock := newTestClock()
	s, records, db := newTestService(t, &fakeView{}, func(opts *Options) {
		opts.Clock = clock
		opts.FailedRetryInterval = 10 * time.Minute
	}, nil)
	must(t, store.Migrate(db))
	must(t, records.Upsert(store.Record{
		IP: testIP.String(), Status: store.StatusFailed,
		CheckedAtNS: clock.Now().Add(-5 * time.Minute).UnixNano(),
	}))
	must(t, s.Reconcile())
	if s.queue.jobs[testIP] != nil {
		t.Fatal("reconcile queued a failure within the initial retry interval")
	}

	cfg := extconfig.Default()
	cfg.IPQualityServiceURL = s.opts.ServiceURL
	cfg.IPQualityFailedRetryInterval = config.Duration(time.Minute)
	s.ApplyConfig(cfg)
	must(t, s.Reconcile())
	if s.queue.jobs[testIP] == nil {
		t.Fatal("reconcile did not queue an eligible failure with the updated retry interval")
	}
}

func TestStartupScanAndRecheckIncludeRecentFailures(t *testing.T) {
	view, clock := &fakeView{}, newTestClock()
	view.put(node.Hash{1}, testIP, true, true)
	s, records, db := newTestService(t, view, func(opts *Options) { opts.Clock = clock }, nil)
	must(t, store.Migrate(db))
	s.serviceStats.Healthy = new(false)
	absentIP := netip.MustParseAddr("192.0.2.1")
	for _, ip := range []netip.Addr{testIP, absentIP} {
		must(t, records.Upsert(store.Record{IP: ip.String(), Status: store.StatusFailed, CheckedAtNS: clock.Now().UnixNano()}))
	}

	must(t, s.Recheck(testIP))
	if item := s.queue.jobs[testIP]; item == nil || item.priority != priorityHigh {
		t.Fatal("manual recheck did not queue a recent failure at high priority")
	}
	// Clear the manual job so startup must queue both failures itself.
	s.queue.finish(s.queue.take(), false)
	must(t, s.StartupScan())
	if s.queue.jobs[testIP] == nil || s.queue.jobs[absentIP] == nil {
		t.Fatalf("startup did not queue both recent failures: %v", s.queue.jobs)
	}
}

func TestMigratedPinnedIPIsDequeuedBeforeHealthyIP(t *testing.T) {
	view := &fakeView{}
	healthy := netip.MustParseAddr("192.0.2.1")
	view.put(node.Hash{1}, healthy, true, true)
	checked := make(chan string, 2)
	s, _, db := newTestService(t, view, func(opts *Options) {
		opts.PinnedIPChecker = func(ip netip.Addr) bool { return ip == testIP }
	}, func(w http.ResponseWriter, r *http.Request) {
		checked <- r.URL.Query().Get("ip")
		io.WriteString(w, okCheck)
	})
	migratePending(t, db, testIP)
	must(t, s.StartupScan())
	stats, err := s.Stats()
	must(t, err)
	if stats.Queue != (QueueStats{High: 1, Healthy: 1}) {
		t.Fatalf("startup queue = %+v, want one pinned and one healthy IP", stats.Queue)
	}
	s.Start(context.Background())
	settled(t, s, 2)
	for _, want := range []netip.Addr{testIP, healthy} {
		if got := await(t, checked); got != want.String() {
			t.Fatalf("check requested %s, want %s", got, want)
		}
	}
}

type testClock struct {
	elapsed atomic.Int64
	tick    chan time.Time
	waiting chan struct{}
	stopped chan struct{}
}

func newTestClock() *testClock {
	return &testClock{
		tick: make(chan time.Time), waiting: make(chan struct{}, 1), stopped: make(chan struct{}),
	}
}

func (c *testClock) Now() time.Time {
	return time.Unix(123456789, 10).Add(time.Duration(c.elapsed.Load()))
}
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
func (c *testClock) advance(t *testing.T, d time.Duration) {
	t.Helper()
	c.elapsed.Add(int64(d))
	select {
	case c.tick <- c.Now():
	case <-time.After(testTimeout):
		t.Fatal("ticker was not read")
	}
	await(t, c.waiting)
}

func TestStopWorkersExit(t *testing.T) {
	view, clock := &fakeView{}, newTestClock()
	view.put(node.Hash{1}, testIP, true, true)
	requested := make(chan struct{})
	s, records, db := newTestService(t, view, func(opts *Options) { opts.Clock = clock },
		func(_ http.ResponseWriter, r *http.Request) {
			close(requested)
			<-r.Context().Done()
		})
	must(t, store.Migrate(db))
	must(t, s.StartupScan())
	s.Start(context.Background())
	await(t, requested)
	s.Stop()
	await(t, clock.stopped)
	stats, err := s.Stats()
	must(t, err)
	if stats.InFlight != 0 || stats.Queue.Healthy != 1 || stats.Service.ConsecutiveFailures != 0 {
		t.Fatalf("interrupted request did not return to queue: %+v", stats)
	}
	if exists, err := records.Has(testIP.String()); err != nil || exists {
		t.Fatalf("interrupted check persisted a row: exists %t, err %v", exists, err)
	}
}
