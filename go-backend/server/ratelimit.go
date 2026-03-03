package server

import (
	"fmt"
	"go-backend/apperrors"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RateLimiter enforces a token-bucket limit per client IP address.
//
// Each IP gets its own bucket that refills at rate tokens per second up to a
// maximum of burst tokens. Buckets that have seen no traffic for longer than
// idleTimeout are deleted to bound memory usage.
//
// Standard response headers are written on every request:
//
//	X-RateLimit-Limit     – maximum requests allowed in a burst window
//	X-RateLimit-Remaining – tokens remaining in the current bucket
//	X-RateLimit-Reset     – Unix timestamp when the bucket will be full again
//
// When the bucket is empty a Retry-After header is also set and the
// middleware short-circuits with 429 Too Many Requests.
type RateLimiter struct {
	mu      sync.Mutex
	buckets map[string]*bucket

	rate            float64       // tokens added per second
	burst           int           // maximum token capacity
	cleanupInterval time.Duration
	idleTimeout     time.Duration
}

// bucket is the per-IP token-bucket state.
type bucket struct {
	tokens   float64
	lastSeen time.Time
	resetAt  time.Time // when the bucket will next be completely full
}

// RateLimiterConfig controls the limiter's behaviour.
type RateLimiterConfig struct {
	// RequestsPerSecond is the sustained token fill rate.
	RequestsPerSecond float64

	// Burst is the maximum tokens a bucket can accumulate.
	// A fresh or long-idle IP can fire up to Burst requests immediately.
	Burst int

	// CleanupInterval is how often idle buckets are swept. Default: 5m.
	CleanupInterval time.Duration

	// IdleTimeout is inactivity duration before a bucket is removed. Default: 10m.
	IdleTimeout time.Duration
}

// NewRateLimiter creates a RateLimiter and starts the background cleanup goroutine.
func NewRateLimiter(cfg RateLimiterConfig) *RateLimiter {
	if cfg.CleanupInterval == 0 {
		cfg.CleanupInterval = 5 * time.Minute
	}
	if cfg.IdleTimeout == 0 {
		cfg.IdleTimeout = 10 * time.Minute
	}
	rl := &RateLimiter{
		buckets:         make(map[string]*bucket),
		rate:            cfg.RequestsPerSecond,
		burst:           cfg.Burst,
		cleanupInterval: cfg.CleanupInterval,
		idleTimeout:     cfg.IdleTimeout,
	}
	go rl.cleanupLoop()
	return rl
}

// Middleware returns an http.Handler middleware that applies rate limiting.
// It should be placed after authMiddleware in the chain so that only
// authenticated requests consume bucket tokens.
func (rl *RateLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := clientIP(r)
		remaining, resetAt, allowed := rl.take(ip)

		// Always write the standard headers so clients can implement back-off.
		setRateLimitHeaders(w, rl.burst, remaining, resetAt)

		if !allowed {
			retrySecs := int(time.Until(resetAt).Seconds()) + 1
			w.Header().Set("Retry-After", strconv.Itoa(retrySecs))
			log.Printf("RATE_LIMIT ip=%s path=%s retry_after=%ds", ip, r.URL.Path, retrySecs)
			respondError(w, r, apperrors.TooManyRequests(
				fmt.Sprintf("rate limit exceeded, retry after %d seconds", retrySecs),
				fmt.Errorf("ip %s exhausted bucket: %w", ip, apperrors.ErrRateLimited),
			))
			return
		}

		next.ServeHTTP(w, r)
	})
}

// take consumes one token from the IP's bucket using the token-bucket algorithm.
// Returns (remaining tokens, reset timestamp, allowed).
func (rl *RateLimiter) take(ip string) (remaining int, resetAt time.Time, allowed bool) {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	b, exists := rl.buckets[ip]

	if !exists {
		b = &bucket{
			tokens:   float64(rl.burst),
			lastSeen: now,
			resetAt:  now,
		}
		rl.buckets[ip] = b
	} else {
		// Refill tokens proportional to the time elapsed since last request.
		elapsed := now.Sub(b.lastSeen).Seconds()
		b.tokens = clampMax(b.tokens+elapsed*rl.rate, float64(rl.burst))
		b.lastSeen = now
	}

	// Recompute when the bucket will next be completely full.
	deficit := float64(rl.burst) - b.tokens
	if deficit <= 0 {
		b.resetAt = now
	} else {
		b.resetAt = now.Add(time.Duration(deficit/rl.rate) * time.Second)
	}

	if b.tokens < 1 {
		return 0, b.resetAt, false
	}

	b.tokens--
	return int(b.tokens), b.resetAt, true
}

// cleanupLoop runs on a timer and removes idle buckets to bound memory use.
func (rl *RateLimiter) cleanupLoop() {
	ticker := time.NewTicker(rl.cleanupInterval)
	defer ticker.Stop()
	for range ticker.C {
		rl.sweep()
	}
}

// sweep deletes buckets that have been idle longer than idleTimeout.
func (rl *RateLimiter) sweep() {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	cutoff := time.Now().Add(-rl.idleTimeout)
	for ip, b := range rl.buckets {
		if b.lastSeen.Before(cutoff) {
			delete(rl.buckets, ip)
		}
	}
}

// ── helpers ───────────────────────────────────────────────────────────────────

// clientIP extracts the real client IP.
// It respects the X-Forwarded-For header (set by trusted reverse proxies)
// and falls back to RemoteAddr.
func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		// X-Forwarded-For can be a comma-separated list; take the first entry.
		ip := strings.TrimSpace(strings.SplitN(fwd, ",", 2)[0])
		if ip != "" {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// setRateLimitHeaders writes the three standard X-RateLimit-* headers.
func setRateLimitHeaders(w http.ResponseWriter, limit, remaining int, resetAt time.Time) {
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
	w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(resetAt.Unix(), 10))
}

// clampMax returns v clamped to [−∞, max].
func clampMax(v, max float64) float64 {
	if v > max {
		return max
	}
	return v
}
