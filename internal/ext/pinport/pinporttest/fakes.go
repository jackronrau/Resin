// Package pinporttest provides test doubles for fixed-port routing.
package pinporttest

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/netip"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/Resinat/Resin/internal/ext/pinport"
)

// FakeNodeSource keeps nodes in source order and treats them as healthy by default.
type FakeNodeSource struct {
	// AfterCandidates runs after a candidate list has been captured. Set it
	// before using the source.
	AfterCandidates func()

	mu        sync.RWMutex
	nodes     []pinport.Node
	unhealthy map[string]bool
}

func NewFakeNodeSource(nodes ...pinport.Node) *FakeNodeSource {
	return &FakeNodeSource{nodes: slices.Clone(nodes), unhealthy: make(map[string]bool)}
}

func (s *FakeNodeSource) HealthyNodesByIP(ip netip.Addr) []pinport.Node {
	s.mu.RLock()
	var candidates []pinport.Node
	for _, node := range s.nodes {
		if node.EgressIP == ip && !s.unhealthy[node.Hash] {
			candidates = append(candidates, node)
		}
	}
	s.mu.RUnlock()
	if s.AfterCandidates != nil {
		s.AfterCandidates()
	}
	return candidates
}

func (s *FakeNodeSource) Lookup(hash string) (pinport.Node, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, node := range s.nodes {
		if node.Hash == hash {
			return node, true
		}
	}
	return pinport.Node{}, false
}

// SetNode replaces an existing hash in place or appends a new node.
func (s *FakeNodeSource) SetNode(node pinport.Node) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, old := range s.nodes {
		if old.Hash == node.Hash {
			s.nodes[i] = node
			return
		}
	}
	s.nodes = append(s.nodes, node)
}

func (s *FakeNodeSource) SetEgressIP(hash string, ip netip.Addr) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, node := range s.nodes {
		if node.Hash == hash {
			s.nodes[i].EgressIP = ip
			return
		}
	}
}

// MarkUnhealthy removes a node from candidate lists while keeping it in Lookup.
func (s *FakeNodeSource) MarkUnhealthy(hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.unhealthy[hash] = true
}

// ChangeIPOnDial creates a DialBehavior.OnStart hook for an IP change in flight.
func (s *FakeNodeSource) ChangeIPOnDial(ip netip.Addr) func(pinport.Node) {
	return func(node pinport.Node) {
		s.SetEgressIP(node.Hash, ip)
	}
}

// DialBehavior controls one node's dials. Started signals after OnStart has
// run. Closing Gate releases every waiting dial. Cancellation also releases
// a dial waiting to signal or to proceed.
type DialBehavior struct {
	Address string
	Err     error
	Started chan<- pinport.Node
	Gate    <-chan struct{}
	OnStart func(pinport.Node)
}

type FakeDialer struct {
	behaviors map[string]DialBehavior
	mu        sync.Mutex
	attempts  []pinport.Node
}

func NewFakeDialer(behaviors map[string]DialBehavior) *FakeDialer {
	return &FakeDialer{behaviors: maps.Clone(behaviors)}
}

func (d *FakeDialer) DialContext(ctx context.Context, node pinport.Node, network, _ string) (net.Conn, error) {
	d.mu.Lock()
	d.attempts = append(d.attempts, node)
	d.mu.Unlock()

	behavior := d.behaviors[node.Hash]
	if behavior.OnStart != nil {
		behavior.OnStart(node)
	}
	if behavior.Started != nil {
		select {
		case behavior.Started <- node:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if behavior.Gate != nil {
		select {
		case <-behavior.Gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if behavior.Err != nil {
		return nil, behavior.Err
	}
	if behavior.Address == "" {
		return nil, errors.New("fake dialer: no address for " + node.Hash)
	}
	var dialer net.Dialer
	return dialer.DialContext(ctx, network, behavior.Address)
}

// Attempts returns the Node values in dial order.
func (d *FakeDialer) Attempts() []pinport.Node {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.attempts)
}

func (d *FakeDialer) DialCount(hash string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	count := 0
	for _, node := range d.attempts {
		if node.Hash == hash {
			count++
		}
	}
	return count
}

func (d *FakeDialer) TotalDials() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.attempts)
}

// Report records one attempt. Err is nil for a success.
type Report struct {
	Node   pinport.Node
	Target string
	Err    error
}

type FakeFeedback struct {
	mu      sync.Mutex
	reports []Report
}

func (f *FakeFeedback) ReportSuccess(node pinport.Node, target string) {
	f.record(Report{Node: node, Target: target})
}

func (f *FakeFeedback) ReportFailure(node pinport.Node, target string, err error) {
	f.record(Report{Node: node, Target: target, Err: err})
}

func (f *FakeFeedback) record(report Report) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reports = append(f.reports, report)
}

func (f *FakeFeedback) Reports() []Report {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.reports)
}

// FakeUpstream writes "<hash> <egress IP>\n" for each connection and signals
// Closed when it observes the remote connection close.
type FakeUpstream struct {
	Address  string
	Closed   <-chan struct{}
	accepted atomic.Uint64
}

func (u *FakeUpstream) AcceptedCount() uint64 {
	return u.accepted.Load()
}

func NewFakeUpstream(t testing.TB, node pinport.Node) *FakeUpstream {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	closed := make(chan struct{}, 1)
	upstream := &FakeUpstream{Address: listener.Addr().String(), Closed: closed}
	var workers sync.WaitGroup
	workers.Go(func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			upstream.accepted.Add(1)
			workers.Go(func() {
				defer conn.Close()
				stop := context.AfterFunc(ctx, func() { conn.Close() })
				defer stop()
				if _, err := fmt.Fprintf(conn, "%s %s\n", node.Hash, node.EgressIP); err == nil {
					io.Copy(io.Discard, conn)
				}
				select {
				case closed <- struct{}{}:
				case <-ctx.Done():
				}
			})
		}
	})
	t.Cleanup(func() {
		cancel()
		listener.Close()
		workers.Wait()
	})
	return upstream
}
