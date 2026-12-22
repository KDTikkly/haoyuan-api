package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
	"portfolio/internal/store"
)

func setupSettingsTestRouter(t *testing.T, jwtSecret string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	s, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	r := gin.New()
	v1 := r.Group("/api/v1")
	NewSettingsHandler(s, jwtSecret).RegisterRoutes(v1)
	return r
}

func TestSettingsTheme_DefaultPublicGet(t *testing.T) {
	r := setupSettingsTestRouter(t, testJWTSecret)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/settings/theme", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("expected Cache-Control: no-store, got %q", cc)
	}

	var resp struct {
		Data struct {
			Theme           string   `json:"theme"`
			AvailableThemes []string `json:"available_themes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Data.Theme != "default" {
		t.Fatalf("expected default theme, got %q", resp.Data.Theme)
	}
	if len(resp.Data.AvailableThemes) != 2 {
		t.Fatalf("expected 2 available themes, got %v", resp.Data.AvailableThemes)
	}
}

func TestSettingsTheme_AdminAuthGuards(t *testing.T) {
	// Unconfigured JWT secret -> 503
	rUnconf := setupSettingsTestRouter(t, "short")
	w503 := httptest.NewRecorder()
	req503 := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/theme", strings.NewReader(`{"theme":"christmas"}`))
	req503.Header.Set("Content-Type", "application/json")
	rUnconf.ServeHTTP(w503, req503)
	if w503.Code != http.StatusServiceUnavailable {
		t.Fatalf("unconfigured expected 503, got %d", w503.Code)
	}

	// Missing Bearer token -> 401
	r := setupSettingsTestRouter(t, testJWTSecret)
	wNoAuth := httptest.NewRecorder()
	reqNoAuth := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/theme", strings.NewReader(`{"theme":"christmas"}`))
	reqNoAuth.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wNoAuth, reqNoAuth)
	if wNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("missing token expected 401, got %d", wNoAuth.Code)
	}

	// Invalid Bearer token -> 401
	wBadAuth := httptest.NewRecorder()
	reqBadAuth := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/theme", strings.NewReader(`{"theme":"christmas"}`))
	reqBadAuth.Header.Set("Content-Type", "application/json")
	reqBadAuth.Header.Set("Authorization", "Bearer not-a-valid-jwt")
	r.ServeHTTP(wBadAuth, reqBadAuth)
	if wBadAuth.Code != http.StatusUnauthorized {
		t.Fatalf("invalid token expected 401, got %d", wBadAuth.Code)
	}
}

func TestSettingsTheme_UpdateAndReadRoundTrip(t *testing.T) {
	r := setupSettingsTestRouter(t, testJWTSecret)
	token, _, err := middleware.IssueAdminJWT(testJWTSecret, "haoyuan", time.Now())
	if err != nil {
		t.Fatalf("IssueAdminJWT: %v", err)
	}

	// Set to christmas
	wPut := httptest.NewRecorder()
	reqPut := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/theme", strings.NewReader(`{"theme":"christmas"}`))
	reqPut.Header.Set("Content-Type", "application/json")
	reqPut.Header.Set("Authorization", "Bearer "+token)
	r.ServeHTTP(wPut, reqPut)
	if wPut.Code != http.StatusOK {
		t.Fatalf("put christmas expected 200, got %d: %s", wPut.Code, wPut.Body.String())
	}

	var putResp struct {
		Data struct {
			Theme     string `json:"theme"`
			UpdatedAt string `json:"updated_at"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wPut.Body.Bytes(), &putResp); err != nil {
		t.Fatalf("unmarshal put: %v", err)
	}
	if putResp.Data.Theme != "christmas" || putResp.Data.UpdatedAt == "" {
		t.Fatalf("unexpected put response: %+v", putResp.Data)
	}

	// Public GET returns christmas
	wGet := httptest.NewRecorder()
	r.ServeHTTP(wGet, httptest.NewRequest(http.MethodGet, "/api/v1/settings/theme", nil))
	if wGet.Code != http.StatusOK {
		t.Fatalf("get expected 200, got %d", wGet.Code)
	}
	if !strings.Contains(wGet.Body.String(), `"theme":"christmas"`) {
		t.Fatalf("expected christmas in public GET, got %s", wGet.Body.String())
	}

	// Reset back to default
	wPutDef := httptest.NewRecorder()
	reqPutDef := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/theme", strings.NewReader(`{"theme":"default"}`))
	reqPutDef.Header.Set("Content-Type", "application/json")
	reqPutDef.Header.Set("Authorization", "Bearer "+token)
	r.ServeHTTP(wPutDef, reqPutDef)
	if wPutDef.Code != http.StatusOK {
		t.Fatalf("put default expected 200, got %d: %s", wPutDef.Code, wPutDef.Body.String())
	}

	wGetDef := httptest.NewRecorder()
	r.ServeHTTP(wGetDef, httptest.NewRequest(http.MethodGet, "/api/v1/settings/theme", nil))
	if !strings.Contains(wGetDef.Body.String(), `"theme":"default"`) {
		t.Fatalf("expected default in public GET, got %s", wGetDef.Body.String())
	}
}

func TestSettingsTheme_InvalidThemeRejected(t *testing.T) {
	r := setupSettingsTestRouter(t, testJWTSecret)
	token, _, err := middleware.IssueAdminJWT(testJWTSecret, "haoyuan", time.Now())
	if err != nil {
		t.Fatalf("IssueAdminJWT: %v", err)
	}

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/admin/settings/theme", strings.NewReader(`{"theme":"halloween"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"code":"INVALID_THEME"`) {
		t.Fatalf("expected INVALID_THEME error code, got %s", w.Body.String())
	}
}
