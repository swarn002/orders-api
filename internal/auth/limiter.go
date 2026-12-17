// Package auth implements credential-independent authentication helpers.
package auth

import (
	"sync"
	"time"
)

// LoginLimiter throttles repeated failed logins for a key (normally client IP + email).
// It uses a fixed window per key and is safe for concurrent use. State is in memory,
// so limits are per API instance and reset on restart.
type LoginLimiter struct {
	mu          sync.Mutex
	maxAttempts int
	window      time.Duration
	now         func() time.Time
	entries     map[string]*attemptRecord
}

type attemptRecord struct {
	windowStart time.Time
	failures    int
}

// NewLoginLimiter creates a limiter that blocks a key for window after maxAttempts failures.
func NewLoginLimiter(maxAttempts int, window time.Duration) *LoginLimiter {
	if maxAttempts < 1 {
		maxAttempts = 1
	}
	if window <= 0 {
		window = time.Minute
	}
	return &LoginLimiter{
		maxAttempts: maxAttempts,
		window:      window,
		now:         time.Now,
		entries:     make(map[string]*attemptRecord),
	}
}

// Allow reports whether key may attempt a login now. When it returns false,
// retryAfter is the remaining time until the block expires.
func (l *LoginLimiter) Allow(key string) (allowed bool, retryAfter time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	record, ok := l.entries[key]
	if !ok {
		return true, 0
	}
	expiresAt := record.windowStart.Add(l.window)
	if !now.Before(expiresAt) {
		delete(l.entries, key)
		return true, 0
	}
	if record.failures >= l.maxAttempts {
		return false, expiresAt.Sub(now)
	}
	return true, 0
}

// RecordFailure counts one failed login for key.
func (l *LoginLimiter) RecordFailure(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	record, ok := l.entries[key]
	if !ok || !now.Before(record.windowStart.Add(l.window)) {
		if len(l.entries) >= 1024 {
			l.pruneLocked(now)
		}
		l.entries[key] = &attemptRecord{windowStart: now, failures: 1}
		return
	}
	record.failures++
}

// Reset clears the failure history for key, for example after a successful login.
func (l *LoginLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}

func (l *LoginLimiter) pruneLocked(now time.Time) {
	for key, record := range l.entries {
		if !now.Before(record.windowStart.Add(l.window)) {
			delete(l.entries, key)
		}
	}
}
