package source

import (
	"context"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Limiter is a per-source token bucket with a runtime-configurable rate and burst.
type Limiter struct {
	limiter  *rate.Limiter
	updateMu sync.Mutex
}

// NewLimiter creates a token bucket with the given rate in requests per second.
func NewLimiter(limit rate.Limit, burst int) *Limiter {
	return &Limiter{limiter: rate.NewLimiter(limit, burst)}
}

// Wait waits for one request token or for ctx to end.
func (l *Limiter) Wait(ctx context.Context) error {
	return l.limiter.Wait(ctx)
}

// SetLimit updates the rate and burst of the existing token bucket.
// Pending waits retain their reservations under the previous settings.
func (l *Limiter) SetLimit(limit rate.Limit, burst int) {
	l.updateMu.Lock()
	defer l.updateMu.Unlock()

	now := time.Now()
	l.limiter.SetLimitAt(now, limit)
	l.limiter.SetBurstAt(now, burst)
}
