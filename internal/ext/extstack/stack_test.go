package extstack

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/ext/extruntime"
	"github.com/Resinat/Resin/internal/ext/ipquality/wiring/testsupport"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/probe"
	"github.com/Resinat/Resin/internal/routing"
	"github.com/Resinat/Resin/internal/topology"
)

type noopRouter struct{}

func (noopRouter) SetNewAllocationFilter(routing.AllocationFilter) routing.AllocationFilter {
	return nil
}

type noopProbe struct{}

func (noopProbe) SetEgressIntervalHint(probe.EgressIntervalHint) probe.EgressIntervalHint {
	return nil
}
func (noopProbe) TriggerImmediateEgressProbe(node.Hash) {}

func TestStack_LifecycleAndRollbackOnFailure(t *testing.T) {
	baseline := extruntime.OpenHandles()
	pool := topology.NewGlobalNodePool(topology.PoolConfig{
		GeoLookup:              func(netip.Addr) string { return "us" },
		MaxConsecutiveFailures: func() int { return 3 },
		LatencyDecayWindow:     func() time.Duration { return 10 * time.Minute },
	})

	// Partial startup failure (nil Router fails pinport) must roll back ipquality & release DB handle.
	if rt, err := New(context.Background(), Deps{
		StateDir:   t.TempDir(),
		Pool:       pool,
		Router:     nil,
		Probe:      noopProbe{},
		ListenHost: "127.0.0.1",
	}); err == nil || rt != nil {
		t.Fatalf("expected error on nil Router, got rt=%v err=%v", rt, err)
	}
	if got := extruntime.OpenHandles(); got != baseline {
		t.Fatalf("OpenHandles after failed New = %d, want %d", got, baseline)
	}

	// Clean lifecycle: New -> Start -> Close (idempotent, nil-safe).
	var nilRT *Runtime
	if err := nilRT.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}

	rt, err := New(context.Background(), Deps{
		StateDir:   t.TempDir(),
		Pool:       pool,
		Router:     noopRouter{},
		Probe:      noopProbe{},
		ProxyToken: "tok",
		ListenHost: "127.0.0.1",
		GeoCountry: func(netip.Addr) string { return "us" },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if rt.Config() == nil || rt.Pinport() == nil {
		t.Fatalf("expected non-nil Config and Pinport accessors")
	}
	// Point check service to offline fake before Start.
	_, err = rt.Config().Patch([]byte(`{"ipquality_service_url":"` + testsupport.FakeCheckService(t) + `"}`))
	if err != nil {
		t.Fatalf("patch offline check service: %v", err)
	}
	rt.Start()
	if err := rt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := rt.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if got := extruntime.OpenHandles(); got != baseline {
		t.Fatalf("OpenHandles after Close = %d, want %d", got, baseline)
	}
}
