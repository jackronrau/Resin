package pinport_test

import (
	"io"
	"net"
	"testing"

	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/ext/pinport/pinporttest"
	"github.com/Resinat/Resin/internal/ext/pinport/socks5"
	"github.com/Resinat/Resin/internal/ext/pinport/store"
)

var (
	e2ePrimary = pinport.Node{Hash: "primary", EgressIP: serviceIP}
	e2eBackup  = pinport.Node{Hash: "backup", EgressIP: serviceIP}
	e2eOtherIP = pinport.Node{Hash: "other", EgressIP: otherServiceIP}
)

func TestE2EEgressAlwaysBoundIP(t *testing.T) {
	primary := pinporttest.NewFakeUpstream(t, e2ePrimary)
	other := pinporttest.NewFakeUpstream(t, e2eOtherIP)
	nodes := pinporttest.NewFakeNodeSource(e2eOtherIP, e2ePrimary)
	dialer := pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
		e2ePrimary.Hash: {Address: primary.Address},
		e2eOtherIP.Hash: {Address: other.Address},
	})
	service := startService(t, openServiceDB(t), e2eConfig(), e2eRouting(nodes, dialer))
	binding := createPort(t, service, pinport.CreateRequest{IP: serviceIP})

	const connections = 8
	want := make([]pinport.Node, 0, connections)
	for range connections {
		connectE2E(t, binding.Port, e2ePrimary)
		want = append(want, e2ePrimary)
	}
	requireAttempts(t, dialer, want...)
}

func TestE2EPreferredFailoverSameIP(t *testing.T) {
	backup := pinporttest.NewFakeUpstream(t, e2eBackup)
	other := pinporttest.NewFakeUpstream(t, e2eOtherIP)
	nodes := pinporttest.NewFakeNodeSource(e2eBackup, e2eOtherIP, e2ePrimary)
	dialer := pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
		e2ePrimary.Hash: {Err: dialFailed},
		e2eBackup.Hash:  {Address: backup.Address},
		e2eOtherIP.Hash: {Address: other.Address},
	})
	db := openServiceDB(t)
	service := startService(t, db, e2eConfig(), e2eRouting(nodes, dialer))
	binding := createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	updated, err := store.UpdatePreferred(t.Context(), db, binding.ID, binding.IP, e2ePrimary.Hash)
	serviceOK(t, err)
	if !updated {
		t.Fatal("could not seed the preferred node")
	}
	serviceOK(t, service.Load(t.Context()))

	connectE2E(t, binding.Port, e2eBackup)
	requireAttempts(t, dialer, e2ePrimary, e2eBackup)
}

func TestE2ENodeIPChangeDuringDial(t *testing.T) {
	moved := e2ePrimary
	moved.EgressIP = otherServiceIP
	movedUpstream := pinporttest.NewFakeUpstream(t, moved)
	backup := pinporttest.NewFakeUpstream(t, e2eBackup)
	nodes := pinporttest.NewFakeNodeSource(e2ePrimary, e2eBackup)
	started := make(chan pinport.Node, 1)
	gate := make(chan struct{})
	dialer := pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
		e2ePrimary.Hash: {Address: movedUpstream.Address, Started: started, Gate: gate},
		e2eBackup.Hash:  {Address: backup.Address},
	})
	service := startService(t, openServiceDB(t), e2eConfig(), e2eRouting(nodes, dialer))
	binding := createPort(t, service, pinport.CreateRequest{IP: serviceIP})

	client := noAuthE2E(t, binding.Port)
	client.sendConnect()
	got := waitServiceSignal(t, started)
	nodes.SetEgressIP(moved.Hash, moved.EgressIP)
	close(gate)
	if got != e2ePrimary {
		t.Fatalf("dial started with %+v, want %+v", got, e2ePrimary)
	}
	client.expectEgress(e2eBackup)
	waitServiceSignal(t, movedUpstream.Closed)

	connectE2E(t, binding.Port, e2eBackup)
	requireAttempts(t, dialer, e2ePrimary, e2eBackup, e2eBackup)
}

func TestE2EAllNodesDownRep02ZeroDial(t *testing.T) {
	primary := pinporttest.NewFakeUpstream(t, e2ePrimary)
	backup := pinporttest.NewFakeUpstream(t, e2eBackup)
	other := pinporttest.NewFakeUpstream(t, e2eOtherIP)
	nodes := pinporttest.NewFakeNodeSource(e2ePrimary, e2eBackup, e2eOtherIP)
	dialer := pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
		e2ePrimary.Hash: {Address: primary.Address},
		e2eBackup.Hash:  {Address: backup.Address},
		e2eOtherIP.Hash: {Address: other.Address},
	})
	service := startService(t, openServiceDB(t), e2eConfig(), e2eRouting(nodes, dialer))
	binding := createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	nodes.MarkUnhealthy(e2ePrimary.Hash)
	nodes.MarkUnhealthy(e2eBackup.Hash)

	client := noAuthE2E(t, binding.Port)
	client.sendConnect()
	client.expectConnectReply(0x02)
	assertServiceClientClosed(t, client)
	requireAttempts(t, dialer)
	for _, upstream := range []*pinporttest.FakeUpstream{primary, backup, other} {
		if got := upstream.AcceptedCount(); got != 0 {
			t.Errorf("upstream %s accepted %d connections, want zero", upstream.Address, got)
		}
	}
}

func TestE2ESwitchUsesNewIP(t *testing.T) {
	primary := pinporttest.NewFakeUpstream(t, e2ePrimary)
	other := pinporttest.NewFakeUpstream(t, e2eOtherIP)
	nodes := pinporttest.NewFakeNodeSource(e2ePrimary, e2eOtherIP)
	dialer := pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
		e2ePrimary.Hash: {Address: primary.Address},
		e2eOtherIP.Hash: {Address: other.Address},
	})
	service := startService(t, openServiceDB(t), e2eConfig(), e2eRouting(nodes, dialer))
	binding := createPort(t, service, pinport.CreateRequest{IP: serviceIP})

	connectE2E(t, binding.Port, e2ePrimary)
	switched, err := service.Switch(t.Context(), binding.ID, otherServiceIP)
	serviceOK(t, err)
	if switched.Port != binding.Port {
		t.Fatalf("switched port = %d, want %d", switched.Port, binding.Port)
	}
	connectE2E(t, binding.Port, e2eOtherIP)
	requireAttempts(t, dialer, e2ePrimary, e2eOtherIP)
}

func TestE2ERejectedGreetingBytes(t *testing.T) {
	nodes := pinporttest.NewFakeNodeSource(e2ePrimary)
	dialer := pinporttest.NewFakeDialer(nil)
	service := startService(t, openServiceDB(t), e2eConfig(), func(opts *pinport.Options) {
		e2eRouting(nodes, dialer)(opts)
		opts.Token = "test-token"
	})
	binding := createPort(t, service, pinport.CreateRequest{IP: serviceIP})

	client := dialE2E(t, binding.Port)
	client.send(0x05, 0x01, 0x00)
	client.expect(0x05, 0xff)
	assertServiceClientClosed(t, client)
	requireAttempts(t, dialer)
}

func TestE2EConnectRejectRep02Bytes(t *testing.T) {
	nodes := pinporttest.NewFakeNodeSource(e2ePrimary)
	dialer := pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
		e2ePrimary.Hash: {Err: dialFailed},
	})
	service := startService(t, openServiceDB(t), e2eConfig(), e2eRouting(nodes, dialer))
	binding := createPort(t, service, pinport.CreateRequest{IP: serviceIP})

	client := noAuthE2E(t, binding.Port)
	client.sendConnect()
	client.expectConnectReply(0x02)
	assertServiceClientClosed(t, client)
	requireAttempts(t, dialer, e2ePrimary)
}

func TestE2EAuthFailureLimitAcrossPorts(t *testing.T) {
	const token = "test-token"
	upstream := pinporttest.NewFakeUpstream(t, e2ePrimary)
	nodes := pinporttest.NewFakeNodeSource(e2ePrimary)
	dialer := pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
		e2ePrimary.Hash: {Address: upstream.Address},
	})
	service := startService(t, openServiceDB(t), e2eConfig(), func(opts *pinport.Options) {
		e2eRouting(nodes, dialer)(opts)
		opts.Token = token
		opts.Limiter = &socks5.AuthLimiter{MaxFailures: 2}
	})
	first := createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	second := createPort(t, service, pinport.CreateRequest{IP: serviceIP, ForceShared: true})

	for _, port := range []int{first.Port, second.Port} {
		client := dialE2E(t, port)
		client.authenticate(token, 0x00)
		client.sendConnect()
		client.expectEgress(e2ePrimary)
		serviceOK(t, client.Close())
	}
	for _, port := range []int{first.Port, second.Port} {
		client := dialE2E(t, port)
		client.authenticate("wrong-token", 0x01)
		assertServiceClientClosed(t, client)
	}
	for _, port := range []int{first.Port, second.Port} {
		client := dialE2E(t, port)
		client.authenticate(token, 0x01)
		assertServiceClientClosed(t, client)
	}
	requireAttempts(t, dialer, e2ePrimary, e2ePrimary)
}

func TestE2EAllowlistRejects(t *testing.T) {
	upstream := pinporttest.NewFakeUpstream(t, e2ePrimary)
	nodes := pinporttest.NewFakeNodeSource(e2ePrimary)
	dialer := pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
		e2ePrimary.Hash: {Address: upstream.Address},
	})
	config := e2eConfig()
	cfg := config.Snapshot()
	cfg.PinportClientAllowlist = []string{"192.0.2.0/24"}
	config.update(cfg)
	service := startService(t, openServiceDB(t), config, e2eRouting(nodes, dialer))
	binding := createPort(t, service, pinport.CreateRequest{IP: serviceIP})

	client := dialE2E(t, binding.Port)
	client.send(0x05, 0x01, 0x00)
	client.expect(0x05, 0xff)
	assertServiceClientClosed(t, client)
	requireAttempts(t, dialer)

	cfg = config.Snapshot()
	cfg.PinportClientAllowlist = []string{"127.0.0.1/32"}
	config.update(cfg)
	connectE2E(t, binding.Port, e2ePrimary)
	requireAttempts(t, dialer, e2ePrimary)
}

func TestE2ERestartEnabledConnectsDisabledNotListening(t *testing.T) {
	upstream := pinporttest.NewFakeUpstream(t, e2ePrimary)
	nodes := pinporttest.NewFakeNodeSource(e2ePrimary)
	dialer := pinporttest.NewFakeDialer(map[string]pinporttest.DialBehavior{
		e2ePrimary.Hash: {Address: upstream.Address},
	})
	db := openServiceDB(t)
	config := e2eConfig()
	routing := e2eRouting(nodes, dialer)
	service := startService(t, db, config, routing)
	enabled := createPort(t, service, pinport.CreateRequest{IP: serviceIP})
	disabled := createPort(t, service, pinport.CreateRequest{IP: serviceIP, ForceShared: true})
	_, err := service.Patch(t.Context(), disabled.ID, pinport.PatchRequest{Enabled: new(false)})
	serviceOK(t, err)
	serviceOK(t, service.Close())
	assertRefused(t, enabled.Port)

	restarted := startService(t, db, config, routing)
	serviceOK(t, restarted.Load(t.Context()))

	connectE2E(t, enabled.Port, e2ePrimary)
	assertRefused(t, disabled.Port)
	requireAttempts(t, dialer, e2ePrimary)
}

func e2eConfig() *serviceConfig {
	return newServiceConfig(servicePortStart, servicePortEnd)
}

func e2eRouting(nodes *pinporttest.FakeNodeSource, dialer *pinporttest.FakeDialer) func(*pinport.Options) {
	return func(opts *pinport.Options) {
		opts.Nodes, opts.Dialer = nodes, dialer
	}
}

type e2eClient struct {
	net.Conn
	t *testing.T
}

func dialE2E(t *testing.T, port int) *e2eClient {
	t.Helper()
	return &e2eClient{Conn: dialServicePort(t, port), t: t}
}

func noAuthE2E(t *testing.T, port int) *e2eClient {
	t.Helper()
	client := dialE2E(t, port)
	client.send(0x05, 0x01, 0x00)
	client.expect(0x05, 0x00)
	return client
}

func connectE2E(t *testing.T, port int, want pinport.Node) {
	t.Helper()
	client := noAuthE2E(t, port)
	defer client.Close()
	client.sendConnect()
	client.expectEgress(want)
}

func (c *e2eClient) send(raw ...byte) {
	c.t.Helper()
	sendServiceBytes(c.t, c, raw)
}

func (c *e2eClient) expect(raw ...byte) {
	c.t.Helper()
	expectServiceBytes(c.t, c, raw)
}

func (c *e2eClient) authenticate(password string, wantStatus byte) {
	c.t.Helper()
	c.send(0x05, 0x01, 0x02)
	c.expect(0x05, 0x02)
	const username = "e2e"
	request := append([]byte{0x01, byte(len(username))}, username...)
	request = append(request, byte(len(password)))
	request = append(request, password...)
	c.send(request...)
	c.expect(0x01, wantStatus)
}

func (c *e2eClient) sendConnect() {
	c.t.Helper()
	// CONNECT 127.0.0.1:4000. The fake dialer selects the upstream by node.
	c.send(0x05, 0x01, 0x00, 0x01, 127, 0, 0, 1, 0x0f, 0xa0)
}

func (c *e2eClient) expectConnectReply(wantREP byte) {
	c.t.Helper()
	c.expect(0x05, wantREP, 0x00, 0x01)
	var addressAndPort [6]byte
	_, err := io.ReadFull(c, addressAndPort[:])
	serviceOK(c.t, err)
}

func (c *e2eClient) expectEgress(want pinport.Node) {
	c.t.Helper()
	c.expectConnectReply(0x00)
	c.expect([]byte(want.Hash + " " + want.EgressIP.String() + "\n")...)
}
