package middleware

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func setupCORSRouter(origins []string, regex *regexp.Regexp) *gin.Engine {
	r := gin.New()
	r.Use(CORS(origins, regex))
	r.GET("/ping", func(c *gin.Context) {
		OK(c, gin.H{"pong": true})
	})
	return r
}

func TestCORS_ExactOriginAllowed(t *testing.T) {
	r := setupCORSRouter([]string{"https://www.haoyuanlin.uk"}, nil)

	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set("Origin", "https://www.haoyuanlin.uk")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "https://www.haoyuanlin.uk" {
		t.Fatalf("expected allow origin header, got %q", got)
	}
	if got := w.Header().Get("Access-Control-Allow-Headers"); !strings.Contains(got, "Authorization") || !strings.Contains(got, "Content-Type") {
		t.Fatalf("expected Authorization and Content-Type in allow headers, got %q", got)
	}
}

func TestCORS_RegexOriginAllowedForVercelPreview(t *testing.T) {
	re := regexp.MustCompile(`^https://haoyuan-web-[a-z0-9-]+\.vercel\.app$`)
	r := setupCORSRouter([]string{"https://www.haoyuanlin.uk"}, re)

	previewOrigin := "https://haoyuan-web-git-feat-abc123.vercel.app"
	req := httptest.NewRequest(http.MethodOptions, "/ping", nil)
	req.Header.Set("Origin", previewOrigin)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusNoContent {
		t.Fatalf("expected 204 for allowed preflight, got %d", w.Code)
	}
	if got := w.Header().Get("Access-Control-Allow-Origin"); got != previewOrigin {
		t.Fatalf("expected preview origin %q, got %q", previewOrigin, got)
	}
	methods := w.Header().Get("Access-Control-Allow-Methods")
	for _, m := range []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"} {
		if !strings.Contains(methods, m) {
			t.Fatalf("expected method %s in %q", m, methods)
		}
	}
}

func TestCORS_DisallowedOriginRejected(t *testing.T) {
	re := regexp.MustCompile(`^https://haoyuan-web-[a-z0-9-]+\.vercel\.app$`)
	r := setupCORSRouter([]string{"https://www.haoyuanlin.uk"}, re)

	// Disallowed GET: no ACAO header
	req := httptest.NewRequest(http.MethodGet, "/ping", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if got := w.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("expected empty Access-Control-Allow-Origin, got %q", got)
	}

	// Disallowed OPTIONS preflight: 403 Forbidden
	pre := httptest.NewRequest(http.MethodOptions, "/ping", nil)
	pre.Header.Set("Origin", "https://evil.example.com")
	pw := httptest.NewRecorder()
	r.ServeHTTP(pw, pre)

	if pw.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed preflight, got %d", pw.Code)
	}
}
