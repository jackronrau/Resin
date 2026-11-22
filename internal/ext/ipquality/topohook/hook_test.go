package topohook_test

import (
	"encoding/json"
	"net/netip"
	"slices"
	"testing"

	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/topology"
)

func newPoolWithNode() (*topology.GlobalNodePool, node.Hash) {
	pool := topology.NewGlobalNodePool(topology.PoolConfig{
		MaxConsecutiveFailures: func() int { return 3 },
	})
	raw := json.RawMessage(`{"type":"ss","server":"192.0.2.1"}`)
	hash := node.HashFromRawOptions(raw)
	pool.AddNodeFromSub(hash, raw, "test-sub")
	return pool, hash
}

func TestEgressHookFirstIPAndChange(t *testing.T) {
	pool, hash := newPoolWithNode()
	first := netip.MustParseAddr("192.0.2.10")
	second := netip.MustParseAddr("192.0.2.20")
	type change struct {
		hash         node.Hash
		oldIP, newIP netip.Addr
	}
	var changes []change
	pool.SetOnEgressIPChanged(func(hash node.Hash, oldIP, newIP netip.Addr) {
		changes = append(changes, change{hash, oldIP, newIP})
	})
	want := []change{{hash, netip.Addr{}, first}, {hash, first, second}}
	pool.UpdateNodeEgressIP(hash, &first, nil)
	if !slices.Equal(changes, want[:1]) {
		t.Fatalf("first update produced %v, want %v", changes, want[:1])
	}
	pool.UpdateNodeEgressIP(hash, &second, nil)
	if !slices.Equal(changes, want) {
		t.Fatalf("updates produced %v, want %v", changes, want)
	}
}

func TestEgressHookNotOnSameIPOrFailure(t *testing.T) {
	pool, hash := newPoolWithNode()
	ip := netip.MustParseAddr("192.0.2.10")
	calls := 0
	pool.SetOnEgressIPChanged(func(node.Hash, netip.Addr, netip.Addr) {
		calls++
	})
	pool.UpdateNodeEgressIP(hash, &ip, nil)
	if calls != 1 {
		t.Fatalf("first update produced %d callbacks, want 1", calls)
	}
	pool.UpdateNodeEgressIP(hash, &ip, nil)
	pool.UpdateNodeEgressIP(hash, nil, nil)
	invalid := netip.Addr{}
	pool.UpdateNodeEgressIP(hash, &invalid, nil)
	if calls != 1 {
		t.Fatalf("same-IP, failed and invalid updates left %d callbacks, want 1", calls)
	}
}

func TestEgressHookNilSafe(t *testing.T) {
	pool, hash := newPoolWithNode()
	pool.SetOnEgressIPChanged(nil)
	ip := netip.MustParseAddr("192.0.2.10")
	pool.UpdateNodeEgressIP(hash, &ip, nil)
	if snapshot := pool.SnapshotNodeDynamic(hash); snapshot == nil || snapshot.EgressIP != ip.String() {
		t.Fatalf("snapshot after update = %+v, want egress IP %s", snapshot, ip)
	}
}
