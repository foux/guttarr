package api

import (
	"net"
	"strings"
	"sync"
	"time"
)

type loginBucket struct {
	attempts []time.Time
	failures []time.Time
}

type loginRateLimiter struct {
	mu          sync.Mutex
	window      time.Duration
	maxAttempts int
	maxFailures int
	buckets     map[string]*loginBucket
	lastPrune   time.Time
}

func newLoginRateLimiter(window time.Duration, maxAttempts, maxFailures int) *loginRateLimiter {
	return &loginRateLimiter{
		window:      window,
		maxAttempts: maxAttempts,
		maxFailures: maxFailures,
		buckets:     make(map[string]*loginBucket),
		lastPrune:   time.Now(),
	}
}

func clientIPKey(remoteAddr string) string {
	trimmed := strings.TrimSpace(remoteAddr)
	if host, _, err := net.SplitHostPort(trimmed); err == nil && host != "" {
		return host
	}
	return trimmed
}

// Allow checks whether an attempt from remoteAddr is permitted and records the attempt timestamp.
func (l *loginRateLimiter) Allow(remoteAddr string) bool {
	key := clientIPKey(remoteAddr)
	now := time.Now()
	cutoff := now.Add(-l.window)

	l.mu.Lock()
	defer l.mu.Unlock()

	if now.Sub(l.lastPrune) > l.window {
		for k, b := range l.buckets {
			b.attempts = filterRecent(b.attempts, cutoff)
			b.failures = filterRecent(b.failures, cutoff)
			if len(b.attempts) == 0 && len(b.failures) == 0 {
				delete(l.buckets, k)
			}
		}
		l.lastPrune = now
	}

	b, ok := l.buckets[key]
	if !ok {
		b = &loginBucket{}
		l.buckets[key] = b
	}
	b.attempts = filterRecent(b.attempts, cutoff)
	b.failures = filterRecent(b.failures, cutoff)

	if len(b.attempts) >= l.maxAttempts || len(b.failures) >= l.maxFailures {
		return false
	}
	b.attempts = append(b.attempts, now)
	return true
}

// RecordFailure records a failed authentication attempt for remoteAddr.
func (l *loginRateLimiter) RecordFailure(remoteAddr string) {
	key := clientIPKey(remoteAddr)
	now := time.Now()
	cutoff := now.Add(-l.window)

	l.mu.Lock()
	defer l.mu.Unlock()

	b, ok := l.buckets[key]
	if !ok {
		b = &loginBucket{}
		l.buckets[key] = b
	}
	b.failures = append(filterRecent(b.failures, cutoff), now)
}

// ResetFailures clears failure history for remoteAddr after a valid login.
func (l *loginRateLimiter) ResetFailures(remoteAddr string) {
	key := clientIPKey(remoteAddr)
	l.mu.Lock()
	if b, ok := l.buckets[key]; ok {
		b.failures = nil
	}
	l.mu.Unlock()
}

func filterRecent(ts []time.Time, cutoff time.Time) []time.Time {
	idx := 0
	for idx < len(ts) && ts[idx].Before(cutoff) {
		idx++
	}
	if idx == 0 {
		return ts
	}
	return append([]time.Time(nil), ts[idx:]...)
}
