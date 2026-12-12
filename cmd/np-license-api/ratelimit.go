package main

import (
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	defaultBucketIdleTTL = 15 * time.Minute
	defaultMaxIPBuckets  = 16384
)

type ipBucket struct {
	tokens float64
	last   time.Time
}

// IPRateLimiter enforces a bounded-memory per-IP token-bucket rate limit.
type IPRateLimiter struct {
	mu         sync.Mutex
	rate       float64
	burst      float64
	idleTTL    time.Duration
	maxEntries int
	now        func() time.Time
	buckets    map[string]*ipBucket
}

// NewIPRateLimiter constructs a per-IP token bucket limiter allowing rate
// requests/second with an initial and maximum capacity of burst tokens.
func NewIPRateLimiter(rate float64, burst int, nowFn func() time.Time) *IPRateLimiter {
	if nowFn == nil {
		nowFn = time.Now
	}
	if burst < 1 {
		burst = 1
	}
	if rate <= 0 {
		rate = 0.1
	}
	return &IPRateLimiter{
		rate:       rate,
		burst:      float64(burst),
		idleTTL:    defaultBucketIdleTTL,
		maxEntries: defaultMaxIPBuckets,
		now:        nowFn,
		buckets:    make(map[string]*ipBucket),
	}
}

// Allow consumes one token for ip if available. When denied, retryAfterSec
// indicates how many seconds the caller must wait for at least one token.
func (l *IPRateLimiter) Allow(ip string) (allowed bool, retryAfterSec int) {
	if ip == "" {
		ip = "unknown"
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	b, ok := l.buckets[ip]
	if !ok {
		if len(l.buckets) >= l.maxEntries {
			l.sweepLocked(now)
			if len(l.buckets) >= l.maxEntries {
				l.evictOldestLocked()
			}
		}
		l.buckets[ip] = &ipBucket{
			tokens: l.burst - 1.0,
			last:   now,
		}
		return true, 0
	}

	if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens = math.Min(l.burst, b.tokens+elapsed*l.rate)
		b.last = now
	} else if now.After(b.last) {
		b.last = now
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, 0
	}

	needed := 1.0 - b.tokens
	wait := int(math.Ceil(needed / l.rate))
	if wait < 1 {
		wait = 1
	}
	return false, wait
}

// Sweep removes IP buckets that have been idle longer than idleTTL.
func (l *IPRateLimiter) Sweep() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.sweepLocked(l.now())
}

func (l *IPRateLimiter) sweepLocked(now time.Time) int {
	removed := 0
	for k, b := range l.buckets {
		if now.Sub(b.last) > l.idleTTL {
			delete(l.buckets, k)
			removed++
		}
	}
	return removed
}

func (l *IPRateLimiter) evictOldestLocked() {
	var oldestKey string
	var oldestTime time.Time
	first := true
	for k, b := range l.buckets {
		if first || b.last.Before(oldestTime) {
			oldestKey = k
			oldestTime = b.last
			first = false
		}
	}
	if !first {
		delete(l.buckets, oldestKey)
	}
}

// ClientIP extracts a canonical client IP address. Forwarding headers are only
// honored when trustProxy is explicitly enabled behind a trusted reverse proxy.
func ClientIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			if parsed := net.ParseIP(xri); parsed != nil {
				return parsed.String()
			}
		}
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first, _, _ := strings.Cut(xff, ",")
			first = strings.TrimSpace(first)
			if parsed := net.ParseIP(first); parsed != nil {
				return parsed.String()
			}
		}
	}
	addr := strings.TrimSpace(r.RemoteAddr)
	if addr == "" {
		return "unknown"
	}
	host, _, err := net.SplitHostPort(addr)
	if err == nil && host != "" {
		if parsed := net.ParseIP(host); parsed != nil {
			return parsed.String()
		}
		return host
	}
	if parsed := net.ParseIP(addr); parsed != nil {
		return parsed.String()
	}
	return addr
}
