package middleware

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestRateLimiter_EnforcesBurstAndReturnsUnifiedError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	current := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	rl := NewRateLimiter(ctx, 2, time.Minute, time.Hour)
	defer rl.Stop()
	rl.now = func() time.Time { return current }

	r := gin.New()
	r.Use(rl.Middleware())
	r.GET("/test", func(c *gin.Context) {
		OK(c, gin.H{"ok": true})
	})

	doReq := func(ip string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		req.RemoteAddr = ip + ":12345"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}

	// First 2 requests allowed
	if w := doReq("203.0.113.10"); w.Code != http.StatusOK {
		t.Fatalf("req 1: expected 200, got %d", w.Code)
	}
	if w := doReq("203.0.113.10"); w.Code != http.StatusOK {
		t.Fatalf("req 2: expected 200, got %d", w.Code)
	}

	// 3rd request blocked with 429 and unified error envelope
	w3 := doReq("203.0.113.10")
	if w3.Code != http.StatusTooManyRequests {
		t.Fatalf("req 3: expected 429, got %d", w3.Code)
	}
	if w3.Header().Get("Retry-After") == "" {
		t.Fatalf("expected Retry-After header on 429")
	}

	var resp ErrorResponse
	if err := json.Unmarshal(w3.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to unmarshal error response: %v", err)
	}
	if resp.Error.Code != "RATE_LIMIT_EXCEEDED" {
		t.Fatalf("expected error code RATE_LIMIT_EXCEEDED, got %q", resp.Error.Code)
	}

	// Different IP is unaffected
	if w := doReq("203.0.113.11"); w.Code != http.StatusOK {
		t.Fatalf("other IP: expected 200, got %d", w.Code)
	}

	// Advance clock past refill time: original IP allowed again
	current = current.Add(35 * time.Second)
	if w := doReq("203.0.113.10"); w.Code != http.StatusOK {
		t.Fatalf("after refill: expected 200, got %d", w.Code)
	}
}

func TestRateLimiter_BackgroundCleanupEvictsStaleEntries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	current := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	rl := NewRateLimiter(ctx, 5, 10*time.Millisecond, 15*time.Millisecond)
	defer rl.Stop()
	rl.now = func() time.Time { return current }

	rl.Allow("198.51.100.1")
	rl.Allow("198.51.100.2")
	if got := rl.Size(); got != 2 {
		t.Fatalf("expected 2 tracked IPs, got %d", got)
	}

	// Advance virtual clock beyond entryTTL (2 * window = 20ms) and wait for ticker cleanup
	current = current.Add(time.Minute)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if rl.Size() == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected stale IP entries to be evicted by background cleanup, still have %d", rl.Size())
}
