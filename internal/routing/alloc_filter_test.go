package routing

import (
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/model"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/platform"
	"github.com/Resinat/Resin/internal/subscription"
	"github.com/Resinat/Resin/internal/topology"
)

const (
	allocationAllowedIP  = "198.51.100.10"
	allocationRejectedIP = "198.51.100.20"
	allocationTarget     = "https://example.com"
)

func newAllocationTestPool() (*topology.GlobalNodePool, *platform.Platform, *subscription.Subscription) {
	subMgr := topology.NewSubscriptionManager()
	sub := subscription.NewSubscription("sub-test", "Test", "", true, false)
	subMgr.Register(sub)
	pool := topology.NewGlobalNodePool(topology.PoolConfig{
		SubLookup:              subMgr.Lookup,
		MaxConsecutiveFailures: func() int { return 3 },
	})
	plat := platform.NewPlatform("alloc-test", "Allocation Test", nil, nil)
	pool.RegisterPlatform(plat)
	return pool, plat, sub
}

func addAllocationTestNode(t *testing.T, pool *topology.GlobalNodePool, sub *subscription.Subscription, raw, ip string) node.Hash {
	t.Helper()
	h, entry := newRoutableEntry(t, raw, ip)
	sub.ManagedNodes().StoreNode(h, subscription.ManagedNode{})
	pool.LoadNodeFromBootstrap(entry)
	pool.NotifyNodeDirty(h)
	return h
}

func allowAllocationTestIP(_ node.Hash, ip netip.Addr) bool {
	return ip.String() == allocationAllowedIP
}

func TestAllocationFilterRandomRouteSkipsRejected(t *testing.T) {
	pool, plat, sub := newAllocationTestPool()
	allowed := addAllocationTestNode(t, pool, sub, `{"id":"allowed"}`, allocationAllowedIP)
	addAllocationTestNode(t, pool, sub, `{"id":"rejected"}`, allocationRejectedIP)
	router := newTestRouter(pool, nil)
	router.SetNewAllocationFilter(allowAllocationTestIP)

	for i := 0; i < 100; i++ {
		result, err := router.RouteRequest(plat.Name, "", allocationTarget)
		if err != nil || result.NodeHash != allowed || result.EgressIP.String() != allocationAllowedIP {
			t.Fatalf("random route %d: got %+v, %v, want node %s on %s", i, result, err, allowed.Hex(), allocationAllowedIP)
		}
	}

	router.SetNewAllocationFilter(func(node.Hash, netip.Addr) bool { return false })
	if _, err := router.RouteRequest(plat.Name, "", allocationTarget); !errors.Is(err, ErrNoAvailableNodes) {
		t.Fatalf("route with all nodes rejected: got %v, want %v", err, ErrNoAvailableNodes)
	}
}

func TestAllocationFilterNewLeaseSkipsRejected(t *testing.T) {
	pool, plat, sub := newAllocationTestPool()
	allowed := addAllocationTestNode(t, pool, sub, `{"id":"allowed"}`, allocationAllowedIP)
	addAllocationTestNode(t, pool, sub, `{"id":"rejected"}`, allocationRejectedIP)
	router := newTestRouter(pool, nil)
	router.SetNewAllocationFilter(allowAllocationTestIP)

	for i := 0; i < 100; i++ {
		account := fmt.Sprintf("account-%d", i)
		result, err := router.RouteRequest(plat.Name, account, allocationTarget)
		if err != nil || !result.LeaseCreated || result.NodeHash != allowed || result.EgressIP.String() != allocationAllowedIP {
			t.Fatalf("new lease for %s: got %+v, %v, want node %s on %s", account, result, err, allowed.Hex(), allocationAllowedIP)
		}
		lease := router.ReadLease(model.LeaseKey{PlatformID: plat.ID, Account: account})
		if lease == nil || lease.NodeHash != allowed.Hex() || lease.EgressIP != allocationAllowedIP {
			t.Fatalf("stored lease for %s: got %+v, want node %s on %s", account, lease, allowed.Hex(), allocationAllowedIP)
		}
	}
}

func TestAllocationFilterKeepsExistingLeaseOnSameIPRotation(t *testing.T) {
	pool, plat, sub := newAllocationTestPool()
	original := addAllocationTestNode(t, pool, sub, `{"id":"original"}`, allocationRejectedIP)
	router := newTestRouter(pool, nil)
	key := model.LeaseKey{PlatformID: plat.ID, Account: "existing"}
	if _, err := router.RouteRequest(plat.Name, key.Account, allocationTarget); err != nil {
		t.Fatal(err)
	}
	before := router.ReadLease(key)
	if before == nil {
		t.Fatal("initial lease missing")
	}
	replacement := addAllocationTestNode(t, pool, sub, `{"id":"replacement"}`, allocationRejectedIP)
	filterCalls := 0
	router.SetNewAllocationFilter(func(h node.Hash, ip netip.Addr) bool {
		filterCalls++
		return allowAllocationTestIP(h, ip)
	})

	hit, err := router.RouteRequest(plat.Name, key.Account, allocationTarget)
	if err != nil || hit.LeaseCreated || hit.NodeHash != original || hit.EgressIP.String() != allocationRejectedIP {
		t.Fatalf("lease hit: got %+v, %v, want original node on %s", hit, err, allocationRejectedIP)
	}

	entry, _ := pool.GetEntry(original)
	entry.CircuitOpenSince.Store(time.Now().UnixNano())
	pool.NotifyNodeDirty(original)

	result, err := router.RouteRequest(plat.Name, key.Account, allocationTarget)
	if err != nil || result.LeaseCreated || result.NodeHash != replacement || result.EgressIP.String() != allocationRejectedIP {
		t.Fatalf("lease rotation: got %+v, %v, want replacement node on %s", result, err, allocationRejectedIP)
	}
	after := router.ReadLease(key)
	if after == nil || after.NodeHash != replacement.Hex() || after.EgressIP != before.EgressIP || after.ExpiryNs != before.ExpiryNs {
		t.Fatalf("lease rotation changed IP or expiry, or failed to replace the node: before %+v, after %+v", before, after)
	}
	if filterCalls != 0 {
		t.Fatalf("filter called %d times during lease hit or rotation", filterCalls)
	}
}

func TestAllocationFilterResultUsesCheckedIP(t *testing.T) {
	testAllocationFilterUsesCheckedIP(t, false)
}

func TestAllocationFilterFallbackUsesCheckedIP(t *testing.T) {
	testAllocationFilterUsesCheckedIP(t, true)
}

func testAllocationFilterUsesCheckedIP(t *testing.T, fallback bool) {
	t.Helper()
	for _, tc := range []struct{ name, account string }{
		{name: "random"},
		{name: "new lease", account: "new"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool, plat, sub := newAllocationTestPool()
			allowed := addAllocationTestNode(t, pool, sub, `{"id":"allowed"}`, allocationAllowedIP)
			if fallback {
				addAllocationTestNode(t, pool, sub, `{"id":"rejected"}`, allocationRejectedIP)
			}
			router := newTestRouter(pool, nil)
			newIP := netip.MustParseAddr("198.51.100.30")
			var checkedIP netip.Addr
			calls, changedOnCall := 0, 0
			router.SetNewAllocationFilter(func(h node.Hash, ip netip.Addr) bool {
				calls++
				if fallback && calls <= livePickAttempts {
					return false
				}
				if h != allowed {
					return false
				}
				checkedIP, changedOnCall = ip, calls
				pool.UpdateNodeEgressIP(h, &newIP, nil)
				return true
			})

			result, err := routeAllocationWithTimeout(t, router, plat.Name, tc.account)
			if err != nil || result.NodeHash != allowed || result.EgressIP != checkedIP || checkedIP.String() != allocationAllowedIP {
				t.Fatalf("route returned %+v, %v, want node %s and checked IP %s", result, err, allowed.Hex(), checkedIP)
			}
			if fallback {
				if calls <= livePickAttempts || changedOnCall <= livePickAttempts {
					t.Fatalf("expected IP change during fallback, got %d calls with change on call %d", calls, changedOnCall)
				}
			} else if calls != 1 || changedOnCall != 1 {
				t.Fatalf("expected IP change on the first pick, got %d calls with change on call %d", calls, changedOnCall)
			}
			entry, _ := pool.GetEntry(allowed)
			if got := entry.GetEgressIP(); got != newIP {
				t.Fatalf("pool egress IP = %s, want %s", got, newIP)
			}
			if tc.account != "" {
				lease := router.ReadLease(model.LeaseKey{PlatformID: plat.ID, Account: tc.account})
				if !result.LeaseCreated || lease == nil || lease.EgressIP != checkedIP.String() {
					t.Fatalf("stored new lease = %+v, want checked IP %s", lease, checkedIP)
				}
			}
		})
	}
}

func routeAllocationWithTimeout(t *testing.T, router *Router, platformName, account string) (RouteResult, error) {
	t.Helper()
	type outcome struct {
		result RouteResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := router.RouteRequest(platformName, account, allocationTarget)
		done <- outcome{result: result, err: err}
	}()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case got := <-done:
		return got.result, got.err
	case <-timer.C:
		t.Fatal("route timed out while the allocation filter updated the pool")
		return RouteResult{}, nil
	}
}

func TestAllocationFilterFallbackRevalidatesCandidates(t *testing.T) {
	for _, tc := range []struct {
		name        string
		remove      bool
		alternative bool
	}{
		{name: "removed with alternative", remove: true, alternative: true},
		{name: "unhealthy with alternative", alternative: true},
		{name: "removed without alternative", remove: true},
		{name: "unhealthy without alternative"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool, plat, sub := newAllocationTestPool()
			plat.AllocationPolicy = platform.AllocationPolicyPreferIdleIP
			invalid := addAllocationTestNode(t, pool, sub, `{"id":"invalidated"}`, allocationRejectedIP)
			router := newTestRouter(pool, nil)
			var alternative node.Hash
			if tc.alternative {
				alternative = addAllocationTestNode(t, pool, sub, `{"id":"alternative"}`, allocationAllowedIP)
				// The invalidated node has the better score, forcing a re-pick.
				router.ensurePlatformState(plat.ID).IPLoadStats.Inc(netip.MustParseAddr(allocationAllowedIP))
			}
			calls, invalidatedOnCall := 0, 0
			router.SetNewAllocationFilter(func(h node.Hash, _ netip.Addr) bool {
				calls++
				if calls <= livePickAttempts {
					return false
				}
				if h == invalid {
					invalidatedOnCall = calls
					if tc.remove {
						pool.RemoveNodeFromSub(h, sub.ID)
					} else {
						entry, _ := pool.GetEntry(h)
						entry.CircuitOpenSince.Store(time.Now().UnixNano())
					}
				}
				return true
			})

			result, err := routeAllocationWithTimeout(t, router, plat.Name, "")
			if invalidatedOnCall <= livePickAttempts {
				t.Fatalf("invalidation did not happen during fallback, got call %d", invalidatedOnCall)
			}
			if tc.alternative {
				if err != nil || result.NodeHash != alternative {
					t.Fatalf("route returned %+v, %v, want healthy alternative %s", result, err, alternative.Hex())
				}
			} else if !errors.Is(err, ErrNoAvailableNodes) {
				t.Fatalf("route returned %+v, %v, want %v", result, err, ErrNoAvailableNodes)
			}
		})
	}
}

func TestAllocationFilterNilKeepsUpstreamBehavior(t *testing.T) {
	pool, plat, sub := newAllocationTestPool()
	hash := addAllocationTestNode(t, pool, sub, `{"id":"only"}`, allocationRejectedIP)
	router := newTestRouter(pool, nil)
	if previous := router.SetNewAllocationFilter(allowAllocationTestIP); previous != nil {
		t.Fatal("first setter call returned a filter")
	}
	if _, err := router.RouteRequest(plat.Name, "", allocationTarget); !errors.Is(err, ErrNoAvailableNodes) {
		t.Fatalf("route with filter installed: got %v, want %v", err, ErrNoAvailableNodes)
	}
	previous := router.SetNewAllocationFilter(nil)
	if previous == nil || previous(hash, netip.MustParseAddr(allocationRejectedIP)) || !previous(hash, netip.MustParseAddr(allocationAllowedIP)) {
		t.Fatal("clearing the filter did not return the installed callback")
	}
	result, err := router.RouteRequest(plat.Name, "", allocationTarget)
	if err != nil || result.NodeHash != hash || result.EgressIP.String() != allocationRejectedIP {
		t.Fatalf("route after clearing filter: got %+v, %v, want node %s on %s", result, err, hash.Hex(), allocationRejectedIP)
	}
}
