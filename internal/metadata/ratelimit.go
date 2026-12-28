package metadata

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrRateLimited indicates a metadata provider rejected a request due to rate limiting (HTTP 420/429).
var ErrRateLimited = errors.New("metadata provider rate limited")

// RateLimitError carries structured rate-limit details returned by an upstream provider.
type RateLimitError struct {
	Provider   string
	StatusCode int
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("%s rate limited (HTTP %d, retry after %s)", e.Provider, e.StatusCode, e.RetryAfter.Round(time.Second))
	}
	return fmt.Sprintf("%s rate limited (HTTP %d)", e.Provider, e.StatusCode)
}

func (e *RateLimitError) Unwrap() error {
	return ErrRateLimited
}

// MaxRetryAfter caps upstream Retry-After cooldowns to prevent indefinite provider lockouts.
const MaxRetryAfter = 15 * time.Minute

// ParseRetryAfter parses an HTTP Retry-After header (seconds or HTTP-date), falling back to defaultWait.
// The returned duration is capped at MaxRetryAfter.
func ParseRetryAfter(header string, defaultWait time.Duration) time.Duration {
	header = strings.TrimSpace(header)
	if header == "" {
		return min(defaultWait, MaxRetryAfter)
	}
	if secs, err := strconv.Atoi(header); err == nil && secs > 0 {
		d := time.Duration(secs) * time.Second
		if d > MaxRetryAfter {
			return MaxRetryAfter
		}
		return d
	}
	if t, err := http.ParseTime(header); err == nil {
		if d := time.Until(t); d > 0 {
			if d > MaxRetryAfter {
				return MaxRetryAfter
			}
			return d
		}
	}
	return min(defaultWait, MaxRetryAfter)
}

type providerBucket struct {
	tokens     float64
	lastRefill time.Time
	cooldownTo time.Time
}

// RateLimiter enforces per-provider RPM limits with a small interactive burst
// and explicit cooldowns on HTTP 420/429 responses.
type RateLimiter struct {
	mu       sync.Mutex
	buckets  map[string]*providerBucket
	maxBurst int
	nowFunc  func() time.Time
}

// NewRateLimiter creates a per-provider token-bucket rate limiter.
// maxBurst caps interactive burst tokens (defaults to 3 when <= 0).
func NewRateLimiter(maxBurst int) *RateLimiter {
	if maxBurst <= 0 {
		maxBurst = 3
	}
	return &RateLimiter{
		buckets:  make(map[string]*providerBucket),
		maxBurst: maxBurst,
		nowFunc:  time.Now,
	}
}

// Wait blocks until one request token is available for providerID at the given rpm,
// or returns ctx.Err() if the context is cancelled while waiting.
func (rl *RateLimiter) Wait(ctx context.Context, providerID string, rpm int) error {
	if rl == nil || rpm <= 0 {
		return nil
	}

	burst := float64(min(rpm, rl.maxBurst))
	if burst < 1 {
		burst = 1
	}
	ratePerSec := float64(rpm) / 60.0

	for {
		rl.mu.Lock()
		now := rl.nowFunc()
		b, ok := rl.buckets[providerID]
		if !ok {
			b = &providerBucket{
				tokens:     burst,
				lastRefill: now,
			}
			rl.buckets[providerID] = b
		}

		// Refill tokens elapsed since last check.
		if elapsed := now.Sub(b.lastRefill).Seconds(); elapsed > 0 {
			b.tokens += elapsed * ratePerSec
			if b.tokens > burst {
				b.tokens = burst
			}
			b.lastRefill = now
		}

		var waitDur time.Duration
		if now.Before(b.cooldownTo) {
			waitDur = b.cooldownTo.Sub(now)
		} else if b.tokens >= 1.0 {
			b.tokens -= 1.0
			rl.mu.Unlock()
			return nil
		} else {
			needed := 1.0 - b.tokens
			waitDur = time.Duration((needed / ratePerSec) * float64(time.Second))
			if waitDur < time.Millisecond {
				waitDur = time.Millisecond
			}
		}
		rl.mu.Unlock()

		timer := time.NewTimer(waitDur)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// SetCooldown drains available tokens for providerID and enforces a minimum wait duration.
func (rl *RateLimiter) SetCooldown(providerID string, d time.Duration) {
	if rl == nil || d <= 0 {
		return
	}
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := rl.nowFunc()
	b, ok := rl.buckets[providerID]
	if !ok {
		b = &providerBucket{lastRefill: now}
		rl.buckets[providerID] = b
	}
	b.tokens = 0
	b.lastRefill = now
	until := now.Add(d)
	if until.After(b.cooldownTo) {
		b.cooldownTo = until
	}
}
