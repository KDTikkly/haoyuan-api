package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"portfolio/internal/middleware"
)

func TestGaming_ListAndReview(t *testing.T) {
	r, _ := setupSeededTestRouter(t)

	// 1. GET /api/v1/gaming returns all 4 seeded profiles
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/gaming", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp struct {
		Data []map[string]any `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal gaming list: %v", err)
	}
	if resp.Meta.Total != 4 || len(resp.Data) != 4 {
		t.Fatalf("expected 4 gaming profiles, got len=%d total=%d", len(resp.Data), resp.Meta.Total)
	}

	// 2. GET /api/v1/gaming/zenless-zone-zero/review returns Markdown
	wr := httptest.NewRecorder()
	r.ServeHTTP(wr, httptest.NewRequest(http.MethodGet, "/api/v1/gaming/zenless-zone-zero/review", nil))
	if wr.Code != http.StatusOK {
		t.Fatalf("expected 200 for review, got %d", wr.Code)
	}
	if ct := wr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/markdown") {
		t.Fatalf("expected text/markdown content-type, got %q", ct)
	}
	if strings.TrimSpace(wr.Body.String()) == "" {
		t.Fatalf("expected non-empty review markdown")
	}

	// 3. GET /api/v1/gaming/unknown/review returns 404 unified error
	w404 := httptest.NewRecorder()
	r.ServeHTTP(w404, httptest.NewRequest(http.MethodGet, "/api/v1/gaming/unknown/review", nil))
	if w404.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w404.Code)
	}
	var errResp middleware.ErrorResponse
	if err := json.Unmarshal(w404.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if errResp.Error.Code != "GAMING_PROFILE_NOT_FOUND" {
		t.Fatalf("expected GAMING_PROFILE_NOT_FOUND, got %q", errResp.Error.Code)
	}
}
