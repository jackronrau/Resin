package socks5

import (
	"crypto/subtle"
	"net/netip"
	"sync"
	"time"
)

// AuthLimiter counts authentication failures per IP across listeners. Its
// settings must be fixed before use. The zero value allows five failures in a
// minute before blocking the IP for one minute.
type AuthLimiter struct {
	MaxFailures int
	Window      time.Duration
	Block       time.Duration
	Now         func() time.Time

	mu        sync.Mutex
	attempts  map[netip.Addr]authFailures
	nextSweep time.Time
}

type authFailures struct {
	count   int
	expires time.Time
}

var defaultLimiter AuthLimiter

func (l *AuthLimiter) authenticate(ip netip.Addr, password []byte, token string) bool {
	maxFailures, window, block := l.MaxFailures, l.Window, l.Block
	if maxFailures <= 0 {
		maxFailures = 5
	}
	if window <= 0 {
		window = time.Minute
	}
	if block <= 0 {
		block = time.Minute
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	if l.Now != nil {
		now = l.Now()
	}
	if !now.Before(l.nextSweep) {
		for addr, failures := range l.attempts {
			if !now.Before(failures.expires) {
				delete(l.attempts, addr)
			}
		}
		l.nextSweep = now.Add(window)
	}

	failures := l.attempts[ip]
	if !now.Before(failures.expires) {
		failures = authFailures{expires: now.Add(window)}
	}
	if failures.count >= maxFailures {
		return false
	}
	if subtle.ConstantTimeCompare(password, []byte(token)) == 1 {
		return true
	}

	failures.count++
	if failures.count == maxFailures {
		failures.expires = now.Add(block)
	}
	if l.attempts == nil {
		l.attempts = make(map[netip.Addr]authFailures)
	}
	l.attempts[ip] = failures
	return false
}
