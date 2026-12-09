package topology

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"

	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/subscription"
)

// TestProperty_SubscriptionEnableDisableOutboundLifecycle fuzzes 500 random
// enable/disable transitions across overlapping subscriptions and asserts the
// hard invariant at every step:
//   - Disabled nodes (0 enabled subscriptions) NEVER retain an outbound.
//   - Active nodes (>=1 enabled subscription) ALWAYS hold an outbound.
//   - Disabling one subscription NEVER closes an outbound still owned by another
//     enabled subscription.
func TestProperty_SubscriptionEnableDisableOutboundLifecycle(t *testing.T) {
	subMgr := NewSubscriptionManager()
	pool := NewGlobalNodePool(PoolConfig{
		SubLookup:              subMgr.Lookup,
		MaxLatencyTableEntries: 8,
		MaxConsecutiveFailures: func() int { return 3 },
	})

	var mu sync.Mutex
	activeOutbounds := make(map[node.Hash]bool)

	ensureOutbound := func(h node.Hash) {
		mu.Lock()
		activeOutbounds[h] = true
		mu.Unlock()
	}
	releaseOutbound := func(h node.Hash) {
		mu.Lock()
		delete(activeOutbounds, h)
		mu.Unlock()
	}

	pool.SetOnNodeAdded(func(h node.Hash) {
		if !pool.IsNodeDisabled(h) {
			ensureOutbound(h)
		}
	})
	pool.SetOnNodeRemoved(func(h node.Hash, _ *node.NodeEntry) {
		releaseOutbound(h)
	})

	sched := NewSubscriptionScheduler(SchedulerConfig{
		SubManager: subMgr,
		Pool:       pool,
		OnSubReenabledNode: func(h node.Hash) {
			if !pool.IsNodeDisabled(h) {
				ensureOutbound(h)
			}
		},
		OnSubDisabledNode: func(h node.Hash) {
			if pool.IsNodeDisabled(h) {
				releaseOutbound(h)
			}
		},
	})

	// Create 4 subscriptions with overlapping subsets of 12 nodes.
	subs := make([]*subscription.Subscription, 4)
	for i := 0; i < 4; i++ {
		s := subscription.NewSubscription(fmt.Sprintf("sub-%d", i), fmt.Sprintf("sub-%d", i), "https://example.com", true, false)
		subMgr.Register(s)
		subs[i] = s
	}

	allHashes := make([]node.Hash, 12)
	for i := 0; i < 12; i++ {
		raw := json.RawMessage(fmt.Sprintf(`{"type":"http","server":"198.51.100.%d","server_port":8080}`, i+1))
		h := node.HashFromRawOptions(raw)
		allHashes[i] = h
		// Assign each node to 1..3 subscriptions to test both exclusive and shared ownership.
		owners := []int{i % 4}
		if i%2 == 0 {
			owners = append(owners, (i+1)%4)
		}
		if i%3 == 0 {
			owners = append(owners, (i+2)%4)
		}
		for _, sid := range owners {
			subs[sid].ManagedNodes().StoreNode(h, subscription.ManagedNode{Tags: []string{fmt.Sprintf("n-%d", i)}})
			pool.AddNodeFromSub(h, raw, subs[sid].ID)
		}
	}

	rng := rand.New(rand.NewPCG(20261209, 42))
	for step := 0; step < 500; step++ {
		sub := subs[rng.IntN(len(subs))]
		targetEnabled := rng.IntN(2) == 0
		sched.SetSubscriptionEnabled(sub, targetEnabled)

		// Verify hard invariants across all 12 nodes after every transition.
		mu.Lock()
		for _, h := range allHashes {
			disabled := pool.IsNodeDisabled(h)
			hasOb := activeOutbounds[h]
			if disabled && hasOb {
				mu.Unlock()
				t.Fatalf("step %d: disabled node %s leaked live outbound", step, h.Hex())
			}
			if !disabled && !hasOb {
				mu.Unlock()
				t.Fatalf("step %d: enabled node %s missing live outbound", step, h.Hex())
			}
		}
		mu.Unlock()
	}
}
