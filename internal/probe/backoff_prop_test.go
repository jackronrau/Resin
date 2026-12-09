package probe

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/netutil"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/topology"
	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

type stubOutbound struct {
	closed atomic.Bool
}

func (s *stubOutbound) Type() string                                                      { return "stub" }
func (s *stubOutbound) Tag() string                                                       { return "stub" }
func (s *stubOutbound) Network() []string                                                 { return []string{"tcp"} }
func (s *stubOutbound) Dependencies() []string                                            { return nil }
func (s *stubOutbound) DialContext(context.Context, string, M.Socksaddr) (net.Conn, error) { return nil, errors.New("stub") }
func (s *stubOutbound) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) { return nil, errors.New("stub") }
func (s *stubOutbound) Close() error                                                      { s.closed.Store(true); return nil }

// TestProperty_CircuitOpenBackoffMonotonicAndBounded verifies across 500 random
// configurations that:
//  1. Healthy nodes ALWAYS get exact base interval.
//  2. Circuit-open backoff is monotonically non-decreasing with failure_count.
//  3. Backoff never exceeds max(base, 24h).
//  4. Permanent errors jump straight to max(base, 24h) and trigger outbound release.
func TestProperty_CircuitOpenBackoffMonotonicAndBounded(t *testing.T) {
	rng := rand.New(rand.NewPCG(20261209, 99))
	permErrs := []string{
		`Get "https://www.gstatic.com/generate_204": outbound detour not found`,
		`Get "https://www.gstatic.com/generate_204": authentication required`,
		`socks5: incorrect username or password`,
		`lookup bad.invalid: NXDOMAIN`,
		`dial tcp: lookup dead.host: no such host`,
	}

	for iter := 0; iter < 500; iter++ {
		base := time.Duration(1+rng.IntN(180)) * time.Minute
		maxFail := 1 + rng.IntN(5)
		ceiling := maxCircuitOpenBackoffInterval
		if base > ceiling {
			ceiling = base
		}

		raw := json.RawMessage(`{"type":"http","server":"198.51.100.1","server_port":8080}`)
		entry := node.NewNodeEntry(node.HashFromRawOptions(raw), raw, time.Now(), 8)

		// Healthy invariant: always exact base regardless of error text.
		entry.CircuitOpenSince.Store(0)
		entry.FailureCount.Store(0)
		if got := circuitOpenInterval(base, entry, maxFail); got != base {
			t.Fatalf("healthy node interval changed: got %v want %v", got, base)
		}
		if shouldReleaseDeadOutbound(entry, maxFail) {
			t.Fatalf("healthy node must never release outbound")
		}

		// Monotonicity under transient circuit-open failures.
		entry.CircuitOpenSince.Store(time.Now().UnixNano())
		entry.SetLastError("i/o timeout")
		prev := base
		for fc := 0; fc <= maxFail*4; fc++ {
			entry.FailureCount.Store(int32(fc))
			cur := circuitOpenInterval(base, entry, maxFail)
			if cur < prev {
				t.Fatalf("non-monotonic backoff at fc=%d: %v < %v", fc, cur, prev)
			}
			if cur > ceiling {
				t.Fatalf("backoff exceeded ceiling at fc=%d: %v > %v", fc, cur, ceiling)
			}
			prev = cur
		}

		// Permanent error invariant.
		entry.SetLastError(permErrs[iter%len(permErrs)])
		entry.FailureCount.Store(int32(maxFail))
		if got := circuitOpenInterval(base, entry, maxFail); got != ceiling {
			t.Fatalf("permanent error expected ceiling %v, got %v", ceiling, got)
		}
		if !shouldReleaseDeadOutbound(entry, maxFail) {
			t.Fatalf("permanent circuit-open error must trigger outbound release")
		}
	}
}

// TestProbeManager_ReleaseDeadOutboundAndRecoverLazily verifies that a node whose
// outbound is released after hitting a permanent/sustained circuit-open failure
// seamlessly rebuilds its outbound and returns to healthy on a later recovery probe.
func TestProbeManager_ReleaseDeadOutboundAndRecoverLazily(t *testing.T) {
	subMgr := topology.NewSubscriptionManager()
	sub := subscription.NewSubscription("s1", "s1", "https://example.com", true, false)
	subMgr.Register(sub)
	pool := topology.NewGlobalNodePool(topology.PoolConfig{
		SubLookup:              subMgr.Lookup,
		MaxLatencyTableEntries: 8,
		MaxConsecutiveFailures: func() int { return 2 },
	})

	raw := json.RawMessage(`{"type":"http","server":"198.51.100.9","server_port":8080}`)
	h := node.HashFromRawOptions(raw)
	sub.ManagedNodes().StoreNode(h, subscription.ManagedNode{Tags: []string{"n1"}})
	pool.AddNodeFromSub(h, raw, "s1")
	entry, _ := pool.GetEntry(h)

	var builds atomic.Int32
	var releases atomic.Int32
	var shouldSucceed atomic.Bool

	ensureOb := func(hash node.Hash) {
		e, ok := pool.GetEntry(hash)
		if !ok || e.Outbound.Load() != nil {
			return
		}
		var ob adapter.Outbound = &stubOutbound{}
		if e.Outbound.CompareAndSwap(nil, &ob) {
			builds.Add(1)
		}
	}
	releaseOb := func(e *node.NodeEntry) {
		if old := e.Outbound.Swap(nil); old != nil {
			_ = (*old).(*stubOutbound).Close()
			releases.Add(1)
		}
	}

	pm := NewProbeManager(ProbeConfig{
		EnsureOutbound:         ensureOb,
		ReleaseOutbound:        releaseOb,
		MaxConsecutiveFailures: func() int { return 2 },
		Pool:                   pool,
		Concurrency:            1,
		Fetcher: func(hash node.Hash, url string) (netutil.OutboundHTTPResult, error) {
			if shouldSucceed.Load() {
				return netutil.OutboundHTTPResult{Body: []byte("ip=203.0.113.55\nloc=US\n"), Latency: 25 * time.Millisecond}, nil
			}
			return netutil.OutboundHTTPResult{}, errors.New("authentication required")
		},
	})

	// Start from a healthy node with a live outbound.
	entry.CircuitOpenSince.Store(0)
	ensureOb(h)

	// Probe 1 fails once (below threshold=2): still closed, outbound kept.
	pm.executeTask(probeTask{key: probeTaskKey{hash: h, kind: probeTaskKindLatency}})
	if entry.IsCircuitOpen() || !entry.HasOutbound() {
		t.Fatalf("probe 1 should not trip circuit or release outbound yet")
	}

	// Probe 2 trips circuit_open (threshold=2) with permanent error -> outbound released.
	pm.executeTask(probeTask{key: probeTaskKey{hash: h, kind: probeTaskKindLatency}})
	if !entry.IsCircuitOpen() {
		t.Fatalf("expected circuit_open after 2 failures")
	}
	if entry.HasOutbound() {
		t.Fatalf("expected dead outbound to be released after permanent circuit-open error")
	}
	if releases.Load() != 1 {
		t.Fatalf("expected 1 release, got %d", releases.Load())
	}

	// Now upstream recovers -> next probe lazily rebuilds outbound and restores healthy state.
	shouldSucceed.Store(true)
	pm.executeTask(probeTask{key: probeTaskKey{hash: h, kind: probeTaskKindEgress}})
	if entry.IsCircuitOpen() {
		t.Fatalf("expected node to recover from circuit_open")
	}
	if !entry.HasOutbound() {
		t.Fatalf("expected recovered node to retain lazily rebuilt outbound")
	}
	if builds.Load() != 2 {
		t.Fatalf("expected 2 outbound builds (initial + lazy recovery), got %d", builds.Load())
	}
}
