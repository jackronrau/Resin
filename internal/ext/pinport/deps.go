package pinport

import (
	"context"
	"net"
	"net/netip"
)

// Node is a routing candidate. R4b copies RoutingVersion from
// node.NodeEntry.RoutingVersion() so topology.ApplyFeedback can reject stale
// generations. Pinport treats this value as opaque.
type Node struct {
	Hash           string
	EgressIP       netip.Addr
	RoutingVersion uint64
}

// NodeSource is the topology adapter implemented by R4b. Lookup runs during
// handoff under the snapshot lock and must be a quick in-memory read.
type NodeSource interface {
	HealthyNodesByIP(ip netip.Addr) []Node
	Lookup(hash string) (Node, bool)
}

// Dialer is the outbound dialing adapter implemented by R4b.
type Dialer interface {
	DialContext(ctx context.Context, node Node, network, address string) (net.Conn, error)
}

// Feedback is the routing feedback adapter implemented by R4b. Connector
// reports the exact Node value passed to DialContext so feedback carries the
// attempt's routing version even if the node was replaced during the dial.
// Both methods must be nonblocking.
type Feedback interface {
	ReportSuccess(node Node, target string)
	ReportFailure(node Node, target string, err error)
}
