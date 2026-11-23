package pinport_test

import (
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/ext/pinport"
)

var (
	boundIP = netip.MustParseAddr("192.0.2.1")
	otherIP = netip.MustParseAddr("192.0.2.2")
)

func testBinding() pinport.Binding {
	return pinport.Binding{ID: "fixed-port", Port: 20000, IP: boundIP, Enabled: true}
}

func requireBinding(t *testing.T, snapshot *pinport.Snapshot, port int) pinport.Binding {
	t.Helper()
	binding, ok := snapshot.Get(port)
	if !ok {
		t.Fatalf("missing binding for port %d", port)
	}
	return binding
}

func TestSnapshotReplaceAndGet(t *testing.T) {
	var snapshot pinport.Snapshot
	first := testBinding()
	second := pinport.Binding{ID: "second", Port: first.Port + 1, IP: otherIP}

	snapshot.Replace([]pinport.Binding{first, second})
	for _, want := range []pinport.Binding{first, second} {
		got := requireBinding(t, &snapshot, want.Port)
		if got.Version == 0 {
			t.Fatalf("binding %q has no version", got.ID)
		}
		want.Version = got.Version
		if got != want {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
	before := requireBinding(t, &snapshot, second.Port)
	snapshot.Replace([]pinport.Binding{second})
	if _, ok := snapshot.Get(first.Port); ok {
		t.Fatal("Replace kept a port omitted from the new set")
	}
	if got := requireBinding(t, &snapshot, second.Port); got != before {
		t.Fatalf("unchanged binding became %+v, want %+v", got, before)
	}
}

func TestSnapshotPortsByIP(t *testing.T) {
	var snapshot pinport.Snapshot
	missingIP := netip.MustParseAddr("192.0.2.3")
	unrequestedIP := netip.MustParseAddr("192.0.2.4")
	snapshot.Replace([]pinport.Binding{
		{ID: "higher", Port: 20003, IP: boundIP, Enabled: true},
		{ID: "lower", Port: 20001, IP: boundIP},
		{ID: "disabled-only", Port: 20002, IP: otherIP},
		{ID: "unrequested", Port: 20004, IP: unrequestedIP, Enabled: true},
	})
	ports := snapshot.PortsByIP([]netip.Addr{boundIP, otherIP, boundIP, missingIP})
	if len(ports) != 2 || !slices.Equal(ports[boundIP], []int{20001, 20003}) || !slices.Equal(ports[otherIP], []int{20002}) {
		t.Errorf("PortsByIP = %v, want only %v:[20001 20003] and %v:[20002]", ports, boundIP, otherIP)
	}
	if ports := snapshot.PortsByIP(nil); len(ports) != 0 {
		t.Errorf("PortsByIP(nil) = %v, want no matches", ports)
	}
}

func TestSnapshotVersionBumpsOnChange(t *testing.T) {
	var snapshot pinport.Snapshot
	binding := testBinding()
	snapshot.Put(binding)
	original := requireBinding(t, &snapshot, binding.Port)

	if !snapshot.SetPreferred(binding.Port, binding.ID, original.Version, "preferred") {
		t.Fatal("preference update with the current ID and version failed")
	}
	preferred := requireBinding(t, &snapshot, binding.Port)
	if preferred.Version != original.Version || preferred.PreferredNodeHash != "preferred" {
		t.Fatalf("unexpected preferred binding %+v", preferred)
	}
	if snapshot.SetPreferred(binding.Port, "other-id", preferred.Version, "wrong") {
		t.Fatal("preference update accepted the wrong ID")
	}

	binding = preferred
	binding.IP = otherIP
	snapshot.Put(binding)
	switched := requireBinding(t, &snapshot, binding.Port)
	if switched.Version <= original.Version || switched.IP != otherIP {
		t.Fatalf("unexpected switched binding %+v", switched)
	}

	binding.Enabled = false
	snapshot.Put(binding)
	disabled := requireBinding(t, &snapshot, binding.Port)
	if disabled.Version <= switched.Version || disabled.Enabled {
		t.Fatalf("unexpected disabled binding %+v", disabled)
	}

	binding.ID = "replacement"
	snapshot.Put(binding)
	replaced := requireBinding(t, &snapshot, binding.Port)
	if replaced.Version <= disabled.Version || replaced.ID != binding.ID {
		t.Fatalf("unexpected replacement binding %+v", replaced)
	}
}

func TestSnapshotVersionNotReusedAfterRecreate(t *testing.T) {
	var snapshot pinport.Snapshot
	binding := testBinding()
	snapshot.Put(binding)
	old := requireBinding(t, &snapshot, binding.Port)

	snapshot.Remove(binding.Port)
	snapshot.Put(binding)
	current := requireBinding(t, &snapshot, binding.Port)
	if current.Version <= old.Version {
		t.Fatalf("recreated version %d did not advance past %d", current.Version, old.Version)
	}
	if snapshot.SetPreferred(binding.Port, old.ID, old.Version, "stale") {
		t.Fatal("recreated binding accepted a stale update")
	}
}

func TestComputeStatus(t *testing.T) {
	for _, tc := range []struct {
		enabled bool
		count   int
		want    string
	}{
		{false, 3, "disabled"},
		{false, 0, "disabled"},
		{true, 0, "down"},
		{true, 1, "degraded"},
		{true, 2, "active"},
		{true, 3, "active"},
	} {
		if got := pinport.ComputeStatus(tc.enabled, tc.count); got != tc.want {
			t.Errorf("ComputeStatus(%t, %d) = %q, want %q", tc.enabled, tc.count, got, tc.want)
		}
	}
}

func TestSnapshotHandoffWaitsForPublish(t *testing.T) {
	var snapshot pinport.Snapshot
	binding := testBinding()
	snapshot.Put(binding)
	binding = requireBinding(t, &snapshot, binding.Port)

	committing := make(chan struct{})
	release := make(chan struct{})
	published := make(chan error, 1)
	switched := binding
	switched.IP = otherIP
	go func() {
		published <- snapshot.Publish(func(pub pinport.Publisher) error {
			close(committing)
			<-release
			pub.Put(switched)
			return nil
		})
	}()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	await(t, committing)

	validating := make(chan struct{})
	validated := make(chan bool, 1)
	go func() {
		close(validating)
		validated <- snapshot.ValidateHandoff(binding.Port, binding.ID, binding.Version, func() bool {
			return true
		})
	}()
	await(t, validating)
	select {
	case valid := <-validated:
		t.Fatalf("handoff returned %t during publication", valid)
	case <-time.After(25 * time.Millisecond):
	}

	close(release)
	if err := await(t, published); err != nil {
		t.Fatal(err)
	}
	if await(t, validated) {
		t.Fatal("handoff accepted the old binding after the switch")
	}
	current := requireBinding(t, &snapshot, binding.Port)
	if current.IP != otherIP || current.Version <= binding.Version {
		t.Fatalf("unexpected published binding %+v", current)
	}

	abort := errors.New("abort publish")
	added := binding
	added.Port++
	err := snapshot.Publish(func(pub pinport.Publisher) error {
		pub.SetPreferred(current.Port, current.ID, current.Version, "discarded")
		pub.Remove(current.Port)
		pub.Put(added)
		return abort
	})
	if err != abort {
		t.Fatalf("Publish returned %v, want %v", err, abort)
	}
	if got := requireBinding(t, &snapshot, binding.Port); got != current {
		t.Fatalf("failed Publish changed binding to %+v, want %+v", got, current)
	}
	if _, ok := snapshot.Get(added.Port); ok {
		t.Fatal("failed Publish added a binding")
	}
}

func await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for test event")
		var zero T
		return zero
	}
}
