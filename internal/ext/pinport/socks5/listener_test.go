package socks5

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

var ipv4Request = []byte{5, 1, 0, 1, 192, 0, 2, 1, 1, 187}

func TestRejectedConnGets05FF(t *testing.T) {
	var admitCalls, allowlistCalls, connectCalls atomic.Int32
	var admit atomic.Bool
	listener := startListener(t, Config{
		Admit: func() bool {
			allowed := admit.Load()
			admitCalls.Add(1)
			return allowed
		},
		Allowlist: func() []netip.Prefix {
			allowlistCalls.Add(1)
			return nil
		},
		Connect: unexpectedConnect(&connectCalls),
	})
	client := dialListener(t, listener)
	waitFor(t, func() bool { return admitCalls.Load() == 1 })
	admit.Store(true)
	send(t, client, []byte{5, 2, 0, 2})
	expectBytes(t, client, []byte{5, 255})
	expectClosed(t, client)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if admitCalls.Load() != 1 || allowlistCalls.Load() != 1 || connectCalls.Load() != 0 {
		t.Fatalf("callback counts: Admit=%d Allowlist=%d Connect=%d",
			admitCalls.Load(), allowlistCalls.Load(), connectCalls.Load())
	}
}

func TestConnectRejectGetsRep02(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
	}{
		{"wrapped rejection", fmt.Errorf("unavailable: %w", ErrReject)},
		{"other error", errors.New("dial failed")},
	} {
		t.Run(test.name, func(t *testing.T) {
			targets := make(chan string, 1)
			listener := startListener(t, Config{Connect: func(_ context.Context, target string) (net.Conn, error) {
				targets <- target
				return nil, test.err
			}})
			client := dialListener(t, listener)
			greet(t, client, 0)
			send(t, client, ipv4Request)
			expectBytes(t, client, []byte{5, 2, 0, 1, 0, 0, 0, 0, 0, 0})
			expectClosed(t, client)
			expectTarget(t, targets, "192.0.2.1:443")
		})
	}
}

func TestNoAuthWhenTokenEmpty(t *testing.T) {
	for _, test := range []struct {
		name, target string
		request      []byte
		bound        *net.TCPAddr
		reply        []byte
	}{
		{
			name: "IPv4", target: "192.0.2.1:443", request: ipv4Request,
			bound: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4242},
			reply: []byte{5, 0, 0, 1, 127, 0, 0, 1, 0x10, 0x92},
		},
		{
			name: "domain", target: "example.test:80",
			request: []byte{5, 1, 0, 3, 12, 'e', 'x', 'a', 'm', 'p', 'l', 'e', '.', 't', 'e', 's', 't', 0, 80},
			bound:   &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 4242},
			reply:   []byte{5, 0, 0, 1, 127, 0, 0, 1, 0x10, 0x92},
		},
		{
			name: "IPv6", target: "[2001:db8::2]:443",
			request: []byte{5, 1, 0, 4, 0x20, 1, 0x0d, 0xb8, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 2, 1, 187},
			bound:   &net.TCPAddr{IP: net.IPv6loopback, Port: 4242},
			reply:   []byte{5, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0x10, 0x92},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			upstream, _ := pipe(t)
			targets := make(chan string, 1)
			listener := startListener(t, Config{
				Token: func() string { return "" },
				Connect: func(_ context.Context, target string) (net.Conn, error) {
					targets <- target
					return boundConn{Conn: upstream, addr: test.bound}, nil
				},
			})
			client := dialListener(t, listener)
			send(t, client, []byte{5, 2, 2, 0})
			expectBytes(t, client, []byte{5, 0})
			send(t, client, test.request)
			expectBytes(t, client, test.reply)
			expectTarget(t, targets, test.target)

			clientWithoutNoAuth := dialListener(t, listener)
			send(t, clientWithoutNoAuth, []byte{5, 1, 2})
			expectBytes(t, clientWithoutNoAuth, []byte{5, 255})
			expectClosed(t, clientWithoutNoAuth)
		})
	}
}

func TestUserPassAnyUsername(t *testing.T) {
	upstream, _ := pipe(t)
	listener := startListener(t, Config{
		Token: func() string { return "token" },
		Connect: func(context.Context, string) (net.Conn, error) {
			return upstream, nil
		},
	})
	noAuth := dialListener(t, listener)
	send(t, noAuth, []byte{5, 1, 0})
	expectBytes(t, noAuth, []byte{5, 255})
	expectClosed(t, noAuth)

	client := dialListener(t, listener)
	greet(t, client, 2)
	credentials(t, client, "any:username", "token", 0)
	send(t, client, ipv4Request)
	expectBytes(t, client, []byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
}

func TestUnsupportedCommandRep07(t *testing.T) {
	for _, test := range []struct {
		name    string
		request []byte
		reply   byte
	}{
		{"BIND", []byte{5, 2, 0, 1, 192, 0, 2, 1, 1, 187}, 7},
		{"UDP ASSOCIATE", []byte{5, 3, 0, 1, 192, 0, 2, 1, 1, 187}, 7},
		{"unknown address type", []byte{5, 1, 0, 9}, 8},
	} {
		t.Run(test.name, func(t *testing.T) {
			var calls atomic.Int32
			listener := startListener(t, Config{Connect: unexpectedConnect(&calls)})
			client := dialListener(t, listener)
			greet(t, client, 0)
			send(t, client, test.request)
			expectBytes(t, client, []byte{5, test.reply, 0, 1, 0, 0, 0, 0, 0, 0})
			expectClosed(t, client)
			if calls.Load() != 0 {
				t.Fatal("unsupported request called Connect")
			}
		})
	}
}

func TestAuthLimiterSharedAcrossListeners(t *testing.T) {
	start := time.Unix(100, 0)
	var elapsed atomic.Int64
	limiter := &AuthLimiter{
		MaxFailures: 2,
		Window:      20 * time.Second,
		Block:       30 * time.Second,
		Now:         func() time.Time { return start.Add(time.Duration(elapsed.Load())) },
	}
	cfg := Config{Token: func() string { return "token" }, Limiter: limiter}
	first := startListener(t, cfg)
	second := startListener(t, cfg)
	for _, test := range []struct {
		listener *Listener
		elapsed  time.Duration
		password string
		status   byte
	}{
		{first, 0, "wrong", 1},
		{second, 20 * time.Second, "wrong", 1},
		{first, 21 * time.Second, "token", 0},
		{first, 22 * time.Second, "wrong", 1},
		{second, 23 * time.Second, "token", 1},
		{first, 51 * time.Second, "token", 1},
		{second, 52 * time.Second, "token", 0},
	} {
		elapsed.Store(int64(test.elapsed))
		client := dialListener(t, test.listener)
		greet(t, client, 2)
		credentials(t, client, "someone", test.password, test.status)
		if test.status == 1 {
			expectClosed(t, client)
		}
		_ = client.Close()
	}
}

func TestAllowlistRejectsClient(t *testing.T) {
	prefixes, err := ParseAllowlist([]string{"192.0.2.0/24", "2001:db8::/32"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseAllowlist([]string{"not-cidr"}); err == nil {
		t.Fatal("accepted invalid CIDR")
	}
	var admitCalls, allowlistCalls, connectCalls atomic.Int32
	listener := startListener(t, Config{
		Allowlist: func() []netip.Prefix {
			allowlistCalls.Add(1)
			return prefixes
		},
		Admit: func() bool {
			admitCalls.Add(1)
			return true
		},
		Connect: unexpectedConnect(&connectCalls),
	})
	client := dialListener(t, listener)
	send(t, client, []byte{5, 1, 0})
	expectBytes(t, client, []byte{5, 255})
	expectClosed(t, client)
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if admitCalls.Load() != 1 || allowlistCalls.Load() != 1 || connectCalls.Load() != 0 {
		t.Fatalf("callback counts: Admit=%d Allowlist=%d Connect=%d",
			admitCalls.Load(), allowlistCalls.Load(), connectCalls.Load())
	}
}

func TestCloseForceDisconnectsConns(t *testing.T) {
	upstream, peer := pipe(t)
	contexts := make(chan context.Context, 1)
	listener := startListener(t, Config{
		Token: func() string { return "token" },
		Connect: func(ctx context.Context, _ string) (net.Conn, error) {
			contexts <- ctx
			return upstream, nil
		},
	})
	beforeGreeting := dialListener(t, listener)
	waitFor(t, func() bool { return listener.Stats().ActiveConns == 1 })
	midAuth := dialListener(t, listener)
	greet(t, midAuth, 2)
	established := dialListener(t, listener)
	greet(t, established, 2)
	credentials(t, established, "someone", "token", 0)
	send(t, established, ipv4Request)
	expectBytes(t, established, []byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	if active := listener.Stats().ActiveConns; active != 3 {
		t.Fatalf("active connections = %d, want 3", active)
	}

	closed := make(chan error, 2)
	go func() { closed <- listener.Close() }()
	go func() { closed <- listener.Close() }()
	timeout := time.After(2 * time.Second)
	for range 2 {
		select {
		case err := <-closed:
			if err != nil {
				t.Fatal(err)
			}
		case <-timeout:
			t.Fatal("Close did not return within 2s")
		}
	}
	for _, client := range []net.Conn{beforeGreeting, midAuth, established, peer} {
		expectClosed(t, client)
	}
	if ctx := <-contexts; ctx.Err() != context.Canceled {
		t.Fatalf("Connect context error = %v, want canceled", ctx.Err())
	}
	if active := listener.Stats().ActiveConns; active != 0 {
		t.Fatalf("active connections after Close = %d, want 0", active)
	}
}

func TestStatsConnsAndBytes(t *testing.T) {
	upstream, peer := pipe(t)
	listener := startListener(t, Config{
		Connect: func(context.Context, string) (net.Conn, error) {
			return upstream, nil
		},
	})
	if got := listener.Stats(); got != (Stats{}) {
		t.Fatalf("initial stats = %+v, want zero", got)
	}
	client := dialListener(t, listener)
	waitFor(t, func() bool { return listener.Stats().ActiveConns == 1 })
	greet(t, client, 0)
	payload := []byte("upload")
	send(t, client, append(bytes.Clone(ipv4Request), payload...))
	expectBytes(t, client, []byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	expectBytes(t, peer, payload)
	send(t, peer, []byte("download"))
	expectBytes(t, client, []byte("download"))

	want := Stats{ActiveConns: 1, BytesUp: 6, BytesDown: 8}
	waitFor(t, func() bool { return listener.Stats() == want })
	_ = client.Close()
	expectClosed(t, peer)
	want.ActiveConns = 0
	waitFor(t, func() bool { return listener.Stats() == want })
}

func TestClientDisconnectCancelsConnect(t *testing.T) {
	started := make(chan struct{})
	canceled := make(chan error, 1)
	listener := startListener(t, Config{
		Connect: func(ctx context.Context, _ string) (net.Conn, error) {
			close(started)
			<-ctx.Done()
			canceled <- ctx.Err()
			return nil, ctx.Err()
		},
	})
	client := dialListener(t, listener)
	greet(t, client, 0)
	send(t, client, ipv4Request)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("Connect did not start")
	}
	_ = client.Close()
	select {
	case err := <-canceled:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Connect context error = %v, want canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Connect context was not canceled after disconnect")
	}
}

func TestListenReturnsBindError(t *testing.T) {
	listener := startListener(t, Config{})
	port := listener.Addr().(*net.TCPAddr).Port
	duplicate, err := Listen(Config{Host: "127.0.0.1", Port: port})
	if err == nil {
		_ = duplicate.Close()
		t.Fatal("Listen succeeded on an occupied port")
	}
}

type boundConn struct {
	net.Conn
	addr *net.TCPAddr
}

func (c boundConn) LocalAddr() net.Addr { return c.addr }

func startListener(t *testing.T, cfg Config) *Listener {
	t.Helper()
	cfg.Host = "127.0.0.1"
	cfg.Logger = log.New(io.Discard, "", 0)
	listener, err := Listen(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := listener.Close(); err != nil {
			t.Error(err)
		}
	})
	return listener
}

func dialListener(t *testing.T, listener *Listener) net.Conn {
	t.Helper()
	client, err := net.DialTimeout("tcp", listener.Addr().String(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if err := client.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return client
}

func pipe(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	upstream, peer := net.Pipe()
	t.Cleanup(func() {
		_ = upstream.Close()
		_ = peer.Close()
	})
	if err := peer.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return upstream, peer
}

func greet(t *testing.T, conn net.Conn, method byte) {
	t.Helper()
	send(t, conn, []byte{5, 1, method})
	expectBytes(t, conn, []byte{5, method})
}

func credentials(t *testing.T, conn net.Conn, username, password string, status byte) {
	t.Helper()
	packet := append([]byte{1, byte(len(username))}, username...)
	packet = append(packet, byte(len(password)))
	send(t, conn, append(packet, password...))
	expectBytes(t, conn, []byte{1, status})
}

func send(t *testing.T, conn net.Conn, data []byte) {
	t.Helper()
	if n, err := conn.Write(data); err != nil || n != len(data) {
		t.Fatalf("write %x: wrote %d, error %v", data, n, err)
	}
}

func expectBytes(t *testing.T, conn net.Conn, want []byte) {
	t.Helper()
	buf := make([]byte, len(want))
	n, err := io.ReadFull(conn, buf)
	if err != nil || !bytes.Equal(buf, want) {
		t.Fatalf("read %x (%v), want %x", buf[:n], err, want)
	}
}

func expectClosed(t *testing.T, conn net.Conn) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil && !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	var buf [1]byte
	n, err := conn.Read(buf[:])
	if n != 0 || (!errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET)) {
		t.Fatalf("read %x (%v), want EOF or reset", buf[:n], err)
	}
}

func expectTarget(t *testing.T, targets <-chan string, want string) {
	t.Helper()
	select {
	case target := <-targets:
		if target != want {
			t.Fatalf("target = %q, want %q", target, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Connect was not called")
	}
}

func unexpectedConnect(calls *atomic.Int32) func(context.Context, string) (net.Conn, error) {
	return func(context.Context, string) (net.Conn, error) {
		calls.Add(1)
		return nil, ErrReject
	}
}

func waitFor(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("condition did not become true within 2s")
		}
		time.Sleep(time.Millisecond)
	}
}
