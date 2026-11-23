package wiring

import (
	"net/netip"
	"slices"

	"github.com/Resinat/Resin/internal/ext/pinport/pinportapi"
	"github.com/Resinat/Resin/internal/node"
	"github.com/Resinat/Resin/internal/topology"
)

// Candidates reads pinned-port candidates from the global node pool.
type Candidates struct {
	pool *topology.GlobalNodePool
}

// EgressIPs returns the known IPv4 egress IPs in ascending address order.
func (c Candidates) EgressIPs() []pinportapi.Candidate {
	healthyAndEnabled := c.pool.MakeHealthyAndEnabledEvaluator()
	counts := make(map[netip.Addr]int)
	c.pool.RangeNodes(func(_ node.Hash, entry *node.NodeEntry) bool {
		ip := entry.GetEgressIP().Unmap()
		if !ip.Is4() {
			return true
		}
		count := counts[ip]
		if healthyAndEnabled(entry) {
			count++
		}
		counts[ip] = count
		return true
	})

	candidates := make([]pinportapi.Candidate, 0, len(counts))
	for ip, count := range counts {
		candidates = append(candidates, pinportapi.Candidate{IP: ip, HealthyNodes: count})
	}
	slices.SortFunc(candidates, func(a, b pinportapi.Candidate) int {
		return a.IP.Compare(b.IP)
	})
	return candidates
}
