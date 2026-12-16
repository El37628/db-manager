package auth

import (
	"strings"
	"sync"
	"time"
)

const (
	defaultLoginWindow = 15 * time.Minute
	maxTrackedKeys     = 10000
)

type loginEntry struct {
	failures    int
	windowStart time.Time
	lastSeen    time.Time
}

// LoginLimiter enforces bounded-memory per-(IP, username) login throttling.
type LoginLimiter struct {
	mu          sync.Mutex
	maxFailures int
	window      time.Duration
	entries     map[string]*loginEntry
	now         func() time.Time
}

// NewLoginLimiter constructs a LoginLimiter with a 15-minute sliding window.
func NewLoginLimiter(maxFailures int, now func() time.Time) *LoginLimiter {
	if maxFailures <= 0 {
		maxFailures = 5
	}
	if now == nil {
		now = time.Now
	}
	return &LoginLimiter{
		maxFailures: maxFailures,
		window:      defaultLoginWindow,
		entries:     make(map[string]*loginEntry),
		now:         now,
	}
}

func loginKey(ip, username string) string {
	return strings.TrimSpace(ip) + "|" + strings.ToLower(strings.TrimSpace(username))
}

// Allow returns false when failed attempts within the active window reached maxFailures.
func (l *LoginLimiter) Allow(ip, username string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	key := loginKey(ip, username)
	e, ok := l.entries[key]
	if !ok {
		return true
	}
	now := l.now()
	if now.Sub(e.windowStart) >= l.window {
		delete(l.entries, key)
		return true
	}
	return e.failures < l.maxFailures
}

// RecordFailure increments failed login tracking for (ip, username).
func (l *LoginLimiter) RecordFailure(ip, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	key := loginKey(ip, username)
	if e, ok := l.entries[key]; ok {
		if now.Sub(e.windowStart) >= l.window {
			e.failures = 1
			e.windowStart = now
		} else {
			e.failures++
		}
		e.lastSeen = now
		return
	}

	if len(l.entries) >= maxTrackedKeys {
		l.evictExpiredLocked(now)
	}
	if len(l.entries) >= maxTrackedKeys {
		for k := range l.entries {
			delete(l.entries, k)
			break
		}
	}
	l.entries[key] = &loginEntry{
		failures:    1,
		windowStart: now,
		lastSeen:    now,
	}
}

// Reset clears failure tracking after a successful login.
func (l *LoginLimiter) Reset(ip, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, loginKey(ip, username))
}

func (l *LoginLimiter) evictExpiredLocked(now time.Time) {
	for k, e := range l.entries {
		if now.Sub(e.windowStart) >= l.window {
			delete(l.entries, k)
		}
	}
}

type bucket struct {
	tokens   float64
	lastTick time.Time
}

// IPRateLimiter provides bounded-memory token-bucket rate limiting per client IP.
type IPRateLimiter struct {
	mu      sync.Mutex
	rps     float64
	burst   float64
	buckets map[string]*bucket
	now     func() time.Time
}

// NewIPRateLimiter constructs an IPRateLimiter with steady rate rps and burst capacity.
func NewIPRateLimiter(rps float64, burst int, now func() time.Time) *IPRateLimiter {
	if rps <= 0 {
		rps = 20
	}
	if burst <= 0 {
		burst = 40
	}
	if now == nil {
		now = time.Now
	}
	return &IPRateLimiter{
		rps:     rps,
		burst:   float64(burst),
		buckets: make(map[string]*bucket),
		now:     now,
	}
}

// Allow consumes one request token for ip, returning false if rate limit is exceeded.
func (r *IPRateLimiter) Allow(ip string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.now()
	key := strings.TrimSpace(ip)
	if key == "" {
		key = "unknown"
	}

	b, ok := r.buckets[key]
	if !ok {
		if len(r.buckets) >= maxTrackedKeys {
			for k, existing := range r.buckets {
				if now.Sub(existing.lastTick) > 10*time.Minute {
					delete(r.buckets, k)
				}
			}
		}
		if len(r.buckets) >= maxTrackedKeys {
			for k := range r.buckets {
				delete(r.buckets, k)
				break
			}
		}
		b = &bucket{
			tokens:   r.burst,
			lastTick: now,
		}
		r.buckets[key] = b
	}

	elapsed := now.Sub(b.lastTick).Seconds()
	if elapsed > 0 {
		b.tokens += elapsed * r.rps
		if b.tokens > r.burst {
			b.tokens = r.burst
		}
		b.lastTick = now
	}

	if b.tokens < 1.0 {
		return false
	}
	b.tokens -= 1.0
	return true
}
