// Package topoadapter connects pinned ports to the live topology pool.
package topoadapter

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"

	"github.com/Resinat/Resin/internal/ext/pinport"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/routing"
	"github.com/Resinat/Resin/internal/topology"
	M "github.com/sagernet/sing/common/metadata"
)

// Adapter provides node lookup, dialing, and passive feedback for pinned ports.
type Adapter struct {
	pool              *topology.GlobalNodePool
	healthyAndEnabled func(*node.NodeEntry) bool
	subLookup         node.SubLookupFunc
	launchFeedback    func(func())
}

var (
	_ pinport.NodeSource = (*Adapter)(nil)
	_ pinport.Dialer     = (*Adapter)(nil)
	_ pinport.Feedback   = (*Adapter)(nil)
)

// New adapts the given pool for use by pinned ports.
func New(pool *topology.GlobalNodePool) *Adapter {
	return &Adapter{
		pool:              pool,
		healthyAndEnabled: pool.MakeHealthyAndEnabledEvaluator(),
		subLookup:         pool.MakeSubLookup(),
		launchFeedback:    func(run func()) { go run() },
	}
}

// HealthyNodesByIP returns the current routing candidates for an IPv4 address.
func (a *Adapter) HealthyNodesByIP(ip netip.Addr) []pinport.Node {
	ip = ip.Unmap()
	if !ip.Is4() {
		return nil
	}
	var candidates []pinport.Node
	a.pool.Range(func(hash node.Hash, entry *node.NodeEntry) bool {
		if entry.GetEgressIP() == ip && a.healthyAndEnabled(entry) {
			candidates = append(candidates, pinport.Node{
				Hash:           hash.Hex(),
				EgressIP:       ip,
				RoutingVersion: entry.RoutingVersion(),
			})
		}
		return true
	})
	return candidates
}

// Lookup returns the current state of a healthy, enabled node.
func (a *Adapter) Lookup(hash string) (pinport.Node, bool) {
	parsedHash, err := node.ParseHex(hash)
	if err != nil {
		return pinport.Node{}, false
	}
	entry, ok := a.pool.GetEntry(parsedHash)
	if !ok || !a.healthyAndEnabled(entry) {
		return pinport.Node{}, false
	}
	return pinport.Node{
		Hash:           parsedHash.Hex(),
		EgressIP:       entry.GetEgressIP(),
		RoutingVersion: entry.RoutingVersion(),
	}, true
}

// ProbeCandidatesByIP returns enabled nodes on the IP, including circuit-open nodes.
func (a *Adapter) ProbeCandidatesByIP(ip netip.Addr) []node.Hash {
	if !ip.IsValid() {
		return nil
	}
	var candidates []node.Hash
	a.pool.Range(func(hash node.Hash, entry *node.NodeEntry) bool {
		if entry.GetEgressIP() == ip && !entry.IsDisabledBySubscriptions(a.subLookup) {
			candidates = append(candidates, hash)
		}
		return true
	})
	return candidates
}

// DialContext dials through the outbound for the selected routing version.
func (a *Adapter) DialContext(ctx context.Context, candidate pinport.Node, network, address string) (net.Conn, error) {
	hash, err := node.ParseHex(candidate.Hash)
	if err != nil {
		return nil, err
	}
	entry, ok := a.pool.GetEntry(hash)
	if !ok {
		return nil, fmt.Errorf("pinport: node %s is missing", hash)
	}
	outbound := entry.Outbound.Load()
	if outbound == nil || *outbound == nil {
		return nil, fmt.Errorf("pinport: node %s has no outbound", hash)
	}
	version := candidate.RoutingVersion
	if versioned, ok := (*outbound).(interface{ RoutingVersion() uint64 }); ok && versioned.RoutingVersion() != version {
		return nil, fmt.Errorf("pinport: node %s outbound routing version changed", hash)
	}
	if version == 0 || entry.RoutingVersion() != version {
		return nil, fmt.Errorf("pinport: node %s routing version changed", hash)
	}
	return (*outbound).DialContext(ctx, network, M.ParseSocksaddr(address))
}

// ReportSuccess queues passive success for the routing version used by the dial.
func (a *Adapter) ReportSuccess(candidate pinport.Node, _ string) {
	a.report(candidate, true, nil)
}

// ReportFailure queues passive failure for the routing version used by the dial.
func (a *Adapter) ReportFailure(candidate pinport.Node, _ string, err error) {
	if errors.Is(err, routing.ErrNoAvailableRelay) || errors.Is(err, context.Canceled) {
		return
	}
	a.report(candidate, false, err)
}

func (a *Adapter) report(candidate pinport.Node, success bool, err error) {
	hash, parseErr := node.ParseHex(candidate.Hash)
	if parseErr != nil {
		return
	}
	a.launchFeedback(func() {
		a.pool.ApplyFeedback(hash, candidate.RoutingVersion, node.Feedback{Result: &success, Err: err})
	})
}
