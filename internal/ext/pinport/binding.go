package pinport

import "net/netip"

// Binding is the routing state for a fixed port. Version is assigned by Snapshot.
type Binding struct {
	ID                string
	Port              int
	IP                netip.Addr
	Enabled           bool
	PreferredNodeHash string
	Version           uint64
}

const (
	StatusActive   = "active"
	StatusDegraded = "degraded"
	StatusDown     = "down"
	StatusDisabled = "disabled"
)

// ComputeStatus derives a binding's status from its enabled flag and node count.
func ComputeStatus(enabled bool, healthyNodes int) string {
	switch {
	case !enabled:
		return StatusDisabled
	case healthyNodes >= 2:
		return StatusActive
	case healthyNodes == 1:
		return StatusDegraded
	default:
		return StatusDown
	}
}
