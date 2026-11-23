package probe

import (
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/topology"
)

func newEgressHintTestManager(interval time.Duration) (*ProbeManager, *subscription.Subscription) {
	subMgr := topology.NewSubscriptionManager()
	sub := subscription.NewSubscription("egress-hint", "Test", "", true, false)
	subMgr.Register(sub)
	pool := topology.NewGlobalNodePool(topology.PoolConfig{
		SubLookup:              subMgr.Lookup,
		MaxConsecutiveFailures: func() int { return 3 },
	})
	mgr := NewProbeManager(ProbeConfig{
		Pool:                  pool,
		MaxEgressTestInterval: func() time.Duration { return interval },
	})
	return mgr, sub
}

func addEgressHintTestNode(t *testing.T, mgr *ProbeManager, sub *subscription.Subscription, raw string) *node.NodeEntry {
	t.Helper()
	h := node.HashFromRawOptions([]byte(raw))
	sub.ManagedNodes().StoreNode(h, subscription.ManagedNode{})
	mgr.pool.AddNodeFromSub(h, []byte(raw), sub.ID)
	entry, ok := mgr.pool.GetEntry(h)
	if !ok {
		t.Fatalf("node %s missing after add", h.Hex())
	}
	storeOutbound(entry)
	entry.LastEgressUpdateAttempt.Store(time.Now().Add(-6 * time.Minute).UnixNano())
	return entry
}

func TestEgressIntervalHintShortensInterval(t *testing.T) {
	mgr, sub := newEgressHintTestManager(24 * time.Hour)
	hinted := addEgressHintTestNode(t, mgr, sub, `{"id":"hinted"}`)
	addEgressHintTestNode(t, mgr, sub, `{"id":"unhinted"}`)
	mgr.scanEgress()
	if got := mgr.taskQueue.normal.len(); got != 0 {
		t.Fatalf("normal queue without hint has %d tasks, want 0", got)
	}

	if previous := mgr.SetEgressIntervalHint(func(h node.Hash, entry *node.NodeEntry) (time.Duration, bool) {
		return 5 * time.Minute, h == hinted.Hash && entry == hinted
	}); previous != nil {
		t.Fatal("first setter call returned a hint")
	}
	mgr.scanEgress()
	if got := mgr.taskQueue.normal.len(); got != 1 {
		t.Fatalf("normal queue with hint has %d tasks, want 1", got)
	}
	if task, ok := mgr.taskQueue.Dequeue(); !ok || task.key != (probeTaskKey{hash: hinted.Hash, kind: probeTaskKindEgress}) {
		t.Fatalf("dequeued %+v, want egress task for %s", task, hinted.Hash.Hex())
	}
	previous := mgr.SetEgressIntervalHint(nil)
	if previous == nil {
		t.Fatal("clearing the hint did not return the installed callback")
	}
	if interval, ok := previous(hinted.Hash, hinted); !ok || interval != 5*time.Minute {
		t.Fatalf("previous hint returned %v, %t, want 5m, true", interval, ok)
	}
}

func TestEgressIntervalHintNeverLengthensInterval(t *testing.T) {
	for _, tc := range []struct {
		name     string
		global   time.Duration
		hint     time.Duration
		ok       bool
		wantJobs int
	}{
		{name: "longer", global: 5 * time.Minute, hint: 24 * time.Hour, ok: true, wantJobs: 1},
		{name: "declined", global: 24 * time.Hour, hint: 5 * time.Minute},
		{name: "zero", global: 24 * time.Hour, ok: true},
		{name: "negative", global: 24 * time.Hour, hint: -time.Minute, ok: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mgr, sub := newEgressHintTestManager(tc.global)
			addEgressHintTestNode(t, mgr, sub, `{"id":"candidate"}`)
			mgr.SetEgressIntervalHint(func(node.Hash, *node.NodeEntry) (time.Duration, bool) {
				return tc.hint, tc.ok
			})
			mgr.scanEgress()
			if got := mgr.taskQueue.normal.len(); got != tc.wantJobs {
				t.Fatalf("normal queue has %d tasks, want %d", got, tc.wantJobs)
			}
		})
	}
}
