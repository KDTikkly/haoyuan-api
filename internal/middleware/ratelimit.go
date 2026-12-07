package middleware

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type bucket struct {
	tokens     float64
	lastRefill time.Time
	lastSeen   time.Time
}

// RateLimiter implements an in-memory per-IP token bucket limiter with periodic stale-entry cleanup.
type RateLimiter struct {
	mu              sync.Mutex
	buckets         map[string]*bucket
	ratePerSec      float64
	burst           float64
	entryTTL        time.Duration
	cleanupInterval time.Duration
	now             func() time.Time
	stopOnce        sync.Once
	cancel          context.CancelFunc
}

// NewRateLimiter creates a per-IP token bucket limiter.
// maxRequests is the burst capacity granted per window duration.
// cleanupInterval controls how often expired IP buckets are evicted to prevent memory leaks.
func NewRateLimiter(ctx context.Context, maxRequests int, window time.Duration, cleanupInterval time.Duration) *RateLimiter {
	if maxRequests <= 0 {
		maxRequests = 60
	}
	if window <= 0 {
		window = time.Minute
	}
	if cleanupInterval <= 0 {
		cleanupInterval = 5 * time.Minute
	}

	childCtx, cancel := context.WithCancel(ctx)
	rl := &RateLimiter{
		buckets:         make(map[string]*bucket),
		ratePerSec:      float64(maxRequests) / window.Seconds(),
		burst:           float64(maxRequests),
		entryTTL:        window * 2,
		cleanupInterval: cleanupInterval,
		now:             time.Now,
		cancel:          cancel,
	}

	go rl.cleanupLoop(childCtx)
	return rl
}

// Stop terminates the background cleanup goroutine.
func (rl *RateLimiter) Stop() {
	rl.stopOnce.Do(func() {
		if rl.cancel != nil {
			rl.cancel()
		}
	})
}

// Allow consumes one token for the given key. Returns (allowed, retryAfterSeconds).
func (rl *RateLimiter) Allow(key string) (bool, int) {
	now := rl.now()

	rl.mu.Lock()
	defer rl.mu.Unlock()

	b, exists := rl.buckets[key]
	if !exists {
		rl.buckets[key] = &bucket{
			tokens:     rl.burst - 1,
			lastRefill: now,
			lastSeen:   now,
		}
		return true, 0
	}

	elapsed := now.Sub(b.lastRefill).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(rl.burst, b.tokens+elapsed*rl.ratePerSec)
		b.lastRefill = now
	}
	b.lastSeen = now

	if b.tokens >= 1 {
		b.tokens -= 1
		return true, 0
	}

	needed := 1 - b.tokens
	retryAfter := int(math.Ceil(needed / rl.ratePerSec))
	if retryAfter < 1 {
		retryAfter = 1
	}
	return false, retryAfter
}

// Size returns the number of currently tracked IP entries (useful for metrics and tests).
func (rl *RateLimiter) Size() int {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	return len(rl.buckets)
}

func (rl *RateLimiter) cleanup() {
	cutoff := rl.now().Add(-rl.entryTTL)
	rl.mu.Lock()
	defer rl.mu.Unlock()
	for k, b := range rl.buckets {
		if b.lastSeen.Before(cutoff) {
			delete(rl.buckets, k)
		}
	}
}

func (rl *RateLimiter) cleanupLoop(ctx context.Context) {
	ticker := time.NewTicker(rl.cleanupInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rl.cleanup()
		}
	}
}

// Middleware returns a Gin handler enforcing the rate limit by client IP.
func (rl *RateLimiter) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		ip := c.ClientIP()
		if ip == "" {
			ip = "unknown"
		}

		allowed, retryAfter := rl.Allow(ip)
		if !allowed {
			c.Header("Retry-After", strconv.Itoa(retryAfter))
			Error(c, http.StatusTooManyRequests, "RATE_LIMIT_EXCEEDED", "too many requests, please try again later")
			c.Abort()
			return
		}

		c.Next()
	}
}
