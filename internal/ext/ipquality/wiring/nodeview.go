package wiring

import (
	"net/netip"

	"github.com/Resinat/Resin/internal/ext/ipquality"
	"github.com/Resinat/Resin/internal/ext/ipquality/source"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/topology"
)

type nodeView struct {
	pool              *topology.GlobalNodePool
	healthyAndEnabled func(*node.NodeEntry) bool
	subLookup         node.SubLookupFunc
}

func newNodeView(pool *topology.GlobalNodePool) nodeView {
	return nodeView{
		pool:              pool,
		healthyAndEnabled: pool.MakeHealthyAndEnabledEvaluator(),
		subLookup:         pool.MakeSubLookup(),
	}
}

func (v nodeView) NodesForEgressIP(ip netip.Addr) []ipquality.Node {
	ip = ip.Unmap()
	if !ip.Is4() {
		return nil
	}
	var nodes []ipquality.Node
	v.pool.Range(func(hash node.Hash, entry *node.NodeEntry) bool {
		if entry.GetEgressIP().Unmap() == ip {
			candidate := ipquality.Node{Hash: hash, Healthy: true, Enabled: true}
			if !v.healthyAndEnabled(entry) {
				candidate.Healthy = entry.IsHealthy()
				candidate.Enabled = entry.HasEnabledSubscription(v.subLookup)
			}
			nodes = append(nodes, candidate)
		}
		return true
	})
	return nodes
}

func (v nodeView) RangeEgressIPs(visit func(netip.Addr) bool) {
	v.pool.Range(func(_ node.Hash, entry *node.NodeEntry) bool {
		ip := entry.GetEgressIP().Unmap()
		return !ip.Is4() || visit(ip)
	})
}

func (v nodeView) fetcher(candidate ipquality.Node) source.Fetcher {
	entry, ok := v.pool.GetEntry(candidate.Hash)
	if !ok || !v.healthyAndEnabled(entry) {
		return nil
	}
	if outbound := entry.Outbound.Load(); outbound != nil {
		return ipquality.NewOutboundFetcher(*outbound)
	}
	return nil
}
