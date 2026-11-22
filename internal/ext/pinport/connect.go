package pinport

import (
	"context"
	"net"
	"slices"
)

// Connector dials nodes that share a binding's egress IP.
type Connector struct {
	Snapshot *Snapshot
	Nodes    NodeSource
	Dialer   Dialer
	Feedback Feedback

	// OnPreferred optionally queues a preference update after handoff.
	// It must be nonblocking. The Service callback only enqueues the update.
	OnPreferred func(port int, bindingID string, version uint64, nodeHash string)

	// Hooks holds test-only callbacks.
	Hooks ConnectorHooks
}

// ConnectorHooks allows tests to act between the post-dial IP check and handoff.
type ConnectorHooks struct {
	BeforeHandoff func(port int)
}

// Connect returns a connection and the Node used to dial it.
func (c *Connector) Connect(ctx context.Context, port int, network, target string) (net.Conn, Node, error) {
	binding, ok := c.Snapshot.Get(port)
	if !ok || !binding.Enabled {
		return nil, Node{}, ErrBindingUnavailable
	}

	candidates := c.Nodes.HealthyNodesByIP(binding.IP)
	if binding.PreferredNodeHash != "" {
		preferred := slices.IndexFunc(candidates, func(node Node) bool {
			return node.Hash == binding.PreferredNodeHash
		})
		if preferred > 0 {
			candidates = slices.Clone(candidates)
			node := candidates[preferred]
			copy(candidates[1:preferred+1], candidates[:preferred])
			candidates[0] = node
		}
	}

	bindingMatches := func() bool {
		current, ok := c.Snapshot.Get(port)
		return ok && current.Enabled && current.ID == binding.ID && current.Version == binding.Version
	}
	lookup := func(hash string) (Node, bool) {
		node, ok := c.Nodes.Lookup(hash)
		return node, ok && node.EgressIP == binding.IP
	}

	for _, candidate := range candidates {
		if !bindingMatches() {
			return nil, Node{}, ErrBindingUnavailable
		}
		node, ok := lookup(candidate.Hash)
		if !ok {
			continue
		}

		conn, err := c.Dialer.DialContext(ctx, node, network, target)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, Node{}, ctxErr
			}
			if !bindingMatches() {
				return nil, Node{}, ErrBindingUnavailable
			}
			if _, ok := lookup(candidate.Hash); ok && c.Feedback != nil {
				c.Feedback.ReportFailure(node, target, err)
			}
			continue
		}

		if _, ok := lookup(candidate.Hash); !ok {
			conn.Close()
			continue
		}
		if c.Hooks.BeforeHandoff != nil {
			c.Hooks.BeforeHandoff(port)
		}

		// A check that runs confirms the binding matched under the lock, even
		// if the node's IP subsequently causes the handoff to fail.
		matchedAtHandoff := false
		if !c.Snapshot.ValidateHandoff(port, binding.ID, binding.Version, func() bool {
			matchedAtHandoff = true
			_, ok := lookup(candidate.Hash)
			return ok
		}) {
			conn.Close()
			if !matchedAtHandoff {
				return nil, Node{}, ErrBindingUnavailable
			}
			continue
		}

		if c.Feedback != nil {
			c.Feedback.ReportSuccess(node, target)
		}
		if c.OnPreferred != nil && candidate.Hash != binding.PreferredNodeHash {
			c.OnPreferred(port, binding.ID, binding.Version, candidate.Hash)
		}
		return conn, node, nil
	}
	return nil, Node{}, ErrNoNodes
}
