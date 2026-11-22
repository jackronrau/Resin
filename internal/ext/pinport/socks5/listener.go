// Package socks5 serves CONNECT tunnels for pinned ports.
package socks5

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const handshakeTimeout = 15 * time.Second

// ErrReject indicates that Connect rejected a tunnel. Any Connect error
// produces the same SOCKS5 reply.
var ErrReject = errors.New("socks5 connect rejected")

// Config supplies the policy and outbound connection callback for a listener.
// The callbacks may be called concurrently. Allowlist and Admit are evaluated
// once per accepted connection. An empty allowlist or nil Admit allows access.
// Connect should return promptly when its context is canceled.
type Config struct {
	Host      string
	Port      int
	Name      string
	Token     func() string
	Limiter   *AuthLimiter
	Allowlist func() []netip.Prefix
	Admit     func() bool
	Connect   func(ctx context.Context, target string) (net.Conn, error)
	Logger    *log.Logger
}

// Stats reports current accepted connections and cumulative relay payload bytes.
type Stats struct {
	ActiveConns int64
	BytesUp     uint64
	BytesDown   uint64
}

// Listener accepts and tracks SOCKS5 connections.
type Listener struct {
	socket *net.TCPListener
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc

	mu    sync.Mutex
	conns map[*net.TCPConn]net.Conn
	wg    sync.WaitGroup

	bytesUp   atomic.Uint64
	bytesDown atomic.Uint64
	closeOnce sync.Once
	closeErr  error
}

// Listen binds immediately and starts accepting connections. A nil Limiter uses
// the package-wide limiter. A nil Logger uses the standard logger.
func Listen(cfg Config) (*Listener, error) {
	address, err := net.ResolveTCPAddr("tcp", net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)))
	if err != nil {
		return nil, err
	}
	socket, err := net.ListenTCP("tcp", address)
	if err != nil {
		return nil, err
	}
	if cfg.Limiter == nil {
		cfg.Limiter = &defaultLimiter
	}
	if cfg.Logger == nil {
		cfg.Logger = log.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	listener := &Listener{
		socket: socket,
		cfg:    cfg,
		ctx:    ctx,
		cancel: cancel,
		conns:  make(map[*net.TCPConn]net.Conn),
	}
	listener.wg.Add(1)
	go listener.accept()
	return listener, nil
}

// Addr returns the bound listener address.
func (l *Listener) Addr() net.Addr {
	return l.socket.Addr()
}

// Stats returns current connection and byte counts.
func (l *Listener) Stats() Stats {
	l.mu.Lock()
	active := len(l.conns)
	l.mu.Unlock()
	return Stats{ActiveConns: int64(active), BytesUp: l.bytesUp.Load(), BytesDown: l.bytesDown.Load()}
}

// Close stops accepting, cancels handler contexts, closes every tracked
// connection, and waits for handlers to exit. Concurrent calls are safe.
// Callers must release any lock a Connect callback may need before calling Close.
func (l *Listener) Close() error {
	l.closeOnce.Do(func() {
		l.closeErr = l.socket.Close()
		l.cancel()

		l.mu.Lock()
		conns := make([]net.Conn, 0, len(l.conns)*2)
		for client, upstream := range l.conns {
			conns = append(conns, client)
			if upstream != nil {
				conns = append(conns, upstream)
			}
		}
		l.mu.Unlock()

		for _, conn := range conns {
			_ = conn.Close()
		}
		l.wg.Wait()
	})
	return l.closeErr
}

func (l *Listener) accept() {
	defer l.wg.Done()
	for {
		client, err := l.socket.AcceptTCP()
		if err != nil {
			return
		}
		start := time.Now()
		l.mu.Lock()
		if l.ctx.Err() != nil {
			l.mu.Unlock()
			_ = client.Close()
			return
		}
		l.conns[client] = nil
		l.wg.Add(1)
		l.mu.Unlock()
		go l.serve(client, start)
	}
}

func (l *Listener) serve(client *net.TCPConn, start time.Time) {
	defer l.wg.Done()
	source := client.RemoteAddr().(*net.TCPAddr)
	ip := source.AddrPort().Addr().WithZone("").Unmap()
	result, target := "handshake_failed", ""
	up := relayWriter{total: &l.bytesUp}
	down := relayWriter{conn: client, total: &l.bytesDown}
	defer func() {
		_ = client.Close()
		l.mu.Lock()
		delete(l.conns, client)
		l.mu.Unlock()
		l.cfg.Logger.Printf("socks5 name=%q port=%d source=%q target=%q result=%s bytes_up=%d bytes_down=%d duration=%s",
			l.cfg.Name, l.socket.Addr().(*net.TCPAddr).Port, source, target, result, up.bytes, down.bytes, time.Since(start))
	}()

	ctx, cancel := context.WithCancel(l.ctx)
	defer cancel()
	deadline := start.Add(handshakeTimeout)
	if err := client.SetDeadline(deadline); err != nil {
		return
	}
	timer := time.AfterFunc(time.Until(deadline), cancel)
	defer timer.Stop()

	allowed := l.allowed(ip)
	admitted := l.cfg.Admit == nil || l.cfg.Admit()
	methods, ok := readGreeting(client)
	if !ok {
		return
	}
	var token string
	if allowed && admitted && l.cfg.Token != nil {
		token = l.cfg.Token()
	}
	switch negotiate(client, methods, allowed && admitted, token) {
	case methodRejected:
		result = "method_rejected"
		return
	case methodUserPass:
		if !authenticate(client, client, l.cfg.Limiter, ip, token) {
			result = "auth_failed"
			return
		}
	}

	target, code, err := readRequest(client)
	if err != nil {
		return
	}
	if code != replySuccess {
		result = "request_rejected"
		_ = writeReply(client, code, nil)
		return
	}

	reader := bufio.NewReader(client)
	upstream, err := l.connect(ctx, cancel, client, reader, target)
	if upstream != nil {
		defer upstream.Close()
	}
	if err != nil || upstream == nil {
		result = "connect_rejected"
		_ = writeReply(client, replyRejected, nil)
		return
	}

	l.mu.Lock()
	connected := ctx.Err() == nil
	if connected {
		l.conns[client] = upstream
	}
	l.mu.Unlock()
	if !connected || writeReply(client, replySuccess, upstream.LocalAddr()) != nil {
		return
	}
	if !timer.Stop() || client.SetDeadline(time.Time{}) != nil {
		return
	}

	up.conn = upstream
	result = "relayed"
	if err := relay(cancel, reader, &up, &down); err != nil && l.ctx.Err() == nil {
		result = "relay_error"
	}
}

func (l *Listener) connect(ctx context.Context, cancel context.CancelFunc, client *net.TCPConn, reader *bufio.Reader, target string) (net.Conn, error) {
	if l.cfg.Connect == nil {
		return nil, ErrReject
	}
	// Read while Connect runs so a stalled dial can be canceled on disconnect.
	// Keep any pipelined bytes in the reader for the relay.
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		if _, err := reader.Peek(reader.Size()); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			cancel()
		}
	}()
	upstream, err := l.cfg.Connect(ctx, target)
	_ = client.SetReadDeadline(time.Now())
	<-readDone
	return upstream, err
}

func (l *Listener) allowed(ip netip.Addr) bool {
	if l.cfg.Allowlist == nil {
		return true
	}
	prefixes := l.cfg.Allowlist()
	for _, prefix := range prefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return len(prefixes) == 0
}

// ParseAllowlist parses the normalized CIDRs from extension configuration.
func ParseAllowlist(values []string) ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(values))
	for i, value := range values {
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return nil, fmt.Errorf("allowlist entry %d: %w", i, err)
		}
		if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

type relayWriter struct {
	conn  net.Conn
	total *atomic.Uint64
	bytes uint64
}

func (w *relayWriter) Write(p []byte) (int, error) {
	n, err := w.conn.Write(p)
	w.bytes += uint64(n)
	w.total.Add(uint64(n))
	return n, err
}

func relay(cancel context.CancelFunc, reader io.Reader, up, down *relayWriter) error {
	done := make(chan error, 2)
	go func() {
		_, err := io.Copy(up, reader)
		done <- err
	}()
	go func() {
		_, err := io.Copy(down, up.conn)
		done <- err
	}()
	err := <-done
	cancel()
	_ = up.conn.Close()
	_ = down.conn.Close()
	<-done
	return err
}
