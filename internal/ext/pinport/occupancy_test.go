package pinport_test

import (
	"net/netip"
	"testing"
	"time"

	"github.com/Resinat/Resin/internal/ext/pinport"
)

func TestServiceOccupiedIPTracksSnapshot(t *testing.T) {
	db := openServiceDB(t)
	start := findServicePorts(t, 3)
	first := startService(t, db, newServiceConfig(start, start+2), nil)
	enabled := createPort(t, first, pinport.CreateRequest{IP: serviceIP})
	createPort(t, first, pinport.CreateRequest{IP: otherServiceIP, Enabled: new(false)})
	serviceOK(t, first.Close())

	service := startService(t, db, newServiceConfig(start, start+2), nil)
	check := func(step string, ip netip.Addr, want bool) {
		t.Helper()
		if got := service.IsOccupiedIP(ip); got != want {
			t.Errorf("%s: IsOccupiedIP(%s) = %t, want %t", step, ip, got, want)
		}
	}
	setEnabled := func(id string, enabled bool) {
		t.Helper()
		_, err := service.Patch(t.Context(), id, pinport.PatchRequest{Enabled: &enabled})
		serviceOK(t, err)
	}

	check("before load", serviceIP, false)
	serviceOK(t, service.Load(t.Context()))
	check("after load", serviceIP, true)
	check("after load with mapped address", netip.MustParseAddr("::ffff:192.0.2.10"), true)
	check("after loading disabled binding", otherServiceIP, false)

	shared := createPort(t, service, pinport.CreateRequest{IP: serviceIP, ForceShared: true})
	setEnabled(enabled.ID, false)
	check("after disabling original binding", serviceIP, true)
	setEnabled(shared.ID, false)
	check("after disabling both bindings", serviceIP, false)
	setEnabled(enabled.ID, true)
	check("after re-enabling original binding", serviceIP, true)
	setEnabled(shared.ID, true)
	serviceOK(t, service.Delete(t.Context(), enabled.ID))
	check("after deleting original binding", serviceIP, true)

	_, err := service.Switch(t.Context(), shared.ID, otherServiceIP)
	serviceOK(t, err)
	check("after switching away", serviceIP, false)
	check("after switching to IP with a disabled binding", otherServiceIP, true)
	serviceOK(t, service.Delete(t.Context(), shared.ID))
	check("after deleting the last enabled binding", otherServiceIP, false)
}

func TestServiceOnSwitchedHook(t *testing.T) {
	type switchCall struct {
		port         int
		fromIP, toIP netip.Addr
	}
	var calls []switchCall
	var service *pinport.Service
	var binding pinport.PortInfo
	db := openServiceDB(t)
	port := findServicePorts(t, 1)
	service = startService(t, db, newServiceConfig(port, port), func(opts *pinport.Options) {
		opts.OnSwitched = func(port int, fromIP, toIP netip.Addr) {
			calls = append(calls, switchCall{port, fromIP, toIP})
			// Get takes the service mutex. Bound the wait so the test can report
			// a hook called under either publication lock without deadlocking.
			committed := make(chan bool, 1)
			go func() {
				info, err := service.Get(t.Context(), binding.ID)
				committed <- err == nil && info.IP == toIP && service.IsOccupiedIP(toIP)
			}()
			select {
			case ok := <-committed:
				if !ok {
					t.Error("OnSwitched could not read the committed and published IP")
				}
			case <-time.After(serviceTimeout):
				t.Error("OnSwitched could not read the service while the hook was running")
			}
		}
	})
	binding = createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	_, err := service.Switch(t.Context(), binding.ID, netip.MustParseAddr("::ffff:192.0.2.20"))
	serviceOK(t, err)
	want := switchCall{port, serviceIP, otherServiceIP}
	if len(calls) != 1 || calls[0] != want {
		t.Fatalf("OnSwitched calls = %v, want [%v]", calls, want)
	}
	_, err = service.Switch(t.Context(), binding.ID, otherServiceIP)
	wantError(t, err, pinport.ErrInvalidArgument)
	if len(calls) != 1 {
		t.Errorf("OnSwitched calls after failed switch = %v, want [%v]", calls, want)
	}
}
