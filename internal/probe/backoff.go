package probe

import (
	"strings"
	"time"

	"github.com/Resinat/Resin/internal/node"
)

const (
	defaultMaxConsecutiveFailures = 3
	maxCircuitOpenBackoffInterval = 24 * time.Hour
	maxCircuitOpenBackoffShift    = 4
)

// isPermanentProbeError classifies non-transient node configuration, auth, or DNS
// failures that cannot recover via frequent retries and should back off quickly.
func isPermanentProbeError(errMsg string) bool {
	if errMsg == "" {
		return false
	}
	lower := strings.ToLower(errMsg)
	return strings.Contains(lower, "outbound detour not found") ||
		strings.Contains(lower, "authentication required") ||
		strings.Contains(lower, "incorrect username or password") ||
		strings.Contains(lower, "nxdomain") ||
		strings.Contains(lower, "no such host")
}

// circuitOpenInterval computes the effective probe interval for an entry.
// Healthy nodes always receive base unchanged. Circuit-open nodes back off
// exponentially with failure_count (or immediately to ceiling for permanent errors).
func circuitOpenInterval(base time.Duration, entry *node.NodeEntry, maxFailures int) time.Duration {
	if entry == nil || base <= 0 || !entry.IsCircuitOpen() {
		return base
	}
	if maxFailures <= 0 {
		maxFailures = defaultMaxConsecutiveFailures
	}
	ceiling := maxCircuitOpenBackoffInterval
	if base > ceiling {
		ceiling = base
	}
	if isPermanentProbeError(entry.GetLastError()) {
		return ceiling
	}
	fc := int(entry.FailureCount.Load())
	if fc <= maxFailures {
		return base
	}
	shift := fc - maxFailures
	if shift > maxCircuitOpenBackoffShift {
		shift = maxCircuitOpenBackoffShift
	}
	scaled := base
	for i := 0; i < shift; i++ {
		if scaled >= ceiling/2 {
			return ceiling
		}
		scaled *= 2
	}
	if scaled > ceiling {
		return ceiling
	}
	return scaled
}

// shouldReleaseDeadOutbound reports whether a node has remained circuit-open long
// enough (or hit a permanent error) that its sing-box outbound should be closed
// to reclaim heap memory until the next backed-off probe lazily rebuilds it.
func shouldReleaseDeadOutbound(entry *node.NodeEntry, maxFailures int) bool {
	if entry == nil || !entry.IsCircuitOpen() {
		return false
	}
	if maxFailures <= 0 {
		maxFailures = defaultMaxConsecutiveFailures
	}
	if isPermanentProbeError(entry.GetLastError()) {
		return true
	}
	return int(entry.FailureCount.Load()) >= maxFailures*2
}
