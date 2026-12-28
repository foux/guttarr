package api

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"
)

type oidcFlowState struct {
	isLink    bool
	userID    string
	sessionID string
	expiresAt time.Time
}

type oidcFlowStore struct {
	mu    sync.Mutex
	flows map[string]oidcFlowState
}

func newOIDCFlowStore() *oidcFlowStore {
	return &oidcFlowStore{
		flows: make(map[string]oidcFlowState),
	}
}

func (s *oidcFlowStore) Record(state string, isLink bool, userID, sessionID string) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	for k, v := range s.flows {
		if now.After(v.expiresAt) {
			delete(s.flows, k)
		}
	}
	if len(s.flows) >= 1024 {
		// Evict oldest expiring entry to bound memory under uncompleted login floods.
		var oldestKey string
		var oldestExp time.Time
		for k, v := range s.flows {
			if oldestKey == "" || v.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expiresAt
			}
		}
		if oldestKey != "" {
			delete(s.flows, oldestKey)
		}
	}
	s.flows[state] = oidcFlowState{
		isLink:    isLink,
		userID:    userID,
		sessionID: sessionID,
		expiresAt: now.Add(5 * time.Minute),
	}
}

func (s *oidcFlowStore) Consume(state string) (oidcFlowState, bool) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()

	rec, ok := s.flows[state]
	if ok {
		delete(s.flows, state)
	}
	if !ok || now.After(rec.expiresAt) {
		return oidcFlowState{}, false
	}
	return rec, true
}

func parseTrustedProxyPrefixes(entries []string) []netip.Prefix {
	out := make([]netip.Prefix, 0, len(entries))
	for _, raw := range entries {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, "/") {
			if p, err := netip.ParsePrefix(trimmed); err == nil {
				out = append(out, p.Masked())
			}
			continue
		}
		if ip, err := netip.ParseAddr(trimmed); err == nil {
			ip = ip.Unmap()
			out = append(out, netip.PrefixFrom(ip, ip.BitLen()))
		}
	}
	return out
}

func parsePeerAddr(raw string) (netip.Addr, bool) {
	host := clientIPKey(raw)
	if idx := strings.IndexByte(host, '%'); idx >= 0 {
		host = host[:idx]
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

func (s *Server) isTrustedProxy(ip netip.Addr) bool {
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	for _, p := range s.trustedProxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func (s *Server) resolveRequestClientAndScheme(r *http.Request) (remoteIP string, scheme string) {
	remoteIP = clientIPKey(r.RemoteAddr)
	scheme = "http"
	if r.TLS != nil || strings.HasPrefix(strings.ToLower(s.publicURL), "https://") {
		scheme = "https"
	}

	peerIP, ok := parsePeerAddr(r.RemoteAddr)
	if !ok {
		return remoteIP, scheme
	}
	remoteIP = peerIP.String()
	if !s.isTrustedProxy(peerIP) {
		return remoteIP, scheme
	}

	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		scheme = "https"
	}

	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		var fallbackValid string
		for i := len(parts) - 1; i >= 0; i-- {
			cand, valid := parsePeerAddr(parts[i])
			if !valid {
				continue
			}
			fallbackValid = cand.String()
			if !s.isTrustedProxy(cand) {
				return cand.String(), scheme
			}
		}
		if fallbackValid != "" {
			return fallbackValid, scheme
		}
	}

	if xrip := strings.TrimSpace(r.Header.Get("X-Real-IP")); xrip != "" {
		if cand, valid := parsePeerAddr(xrip); valid {
			return cand.String(), scheme
		}
	}

	return remoteIP, scheme
}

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
