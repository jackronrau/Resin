package source

import "sync"

// FailureTracker disables a source after a configured number of consecutive
// failures. A disabled source stays disabled until Reset.
type FailureTracker struct {
	mu        sync.Mutex
	threshold int
	failures  int
}

// NewFailureTracker creates a tracker with a threshold of at least one failure.
func NewFailureTracker(threshold int) *FailureTracker {
	return &FailureTracker{threshold: max(1, threshold)}
}

// RecordFailure increments the consecutive failure count up to the threshold.
func (t *FailureTracker) RecordFailure() {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.failures < t.threshold {
		t.failures++
	}
}

// RecordSuccess clears the failure count while the source is enabled.
func (t *FailureTracker) RecordSuccess() {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.failures < t.threshold {
		t.failures = 0
	}
}

// Disabled reports whether the failure threshold has been reached.
func (t *FailureTracker) Disabled() bool {
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.failures >= t.threshold
}

// Reset clears the failure count and enables the source again.
func (t *FailureTracker) Reset() {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.failures = 0
}
