package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
	"portfolio/internal/service"
	"portfolio/internal/store"
)

func setupGoogleAdminTestRouter(
	t *testing.T,
	clientID string,
	allowedEmails []string,
	verifier service.GoogleTokenVerifier,
	limiter *middleware.RateLimiter,
) *gin.Engine {
	t.Helper()
	s, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	r := gin.New()
	v1 := r.Group("/api/v1")
	NewAdminHandler(s, testAdminUsername, "", testJWTSecret, nil).
		WithGoogleAuth(clientID, allowedEmails, verifier, limiter).
		RegisterRoutes(v1)
	return r
}

func TestAdminGoogleLogin_SuccessCaseInsensitiveAndPassesMe(t *testing.T) {
	mockVerifier := service.GoogleTokenVerifierFunc(func(ctx context.Context, credential string) (*service.GoogleIdentity, error) {
		if credential != "valid-google-id-token" {
			return nil, errors.New("unexpected credential")
		}
		return &service.GoogleIdentity{
			Email:         "  Admin.User@Example.COM ",
			EmailVerified: true,
		}, nil
	})

	r := setupGoogleAdminTestRouter(
		t,
		"test-google-client-id.apps.googleusercontent.com",
		[]string{"admin.user@example.com"},
		mockVerifier,
		nil,
	)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/google-login", strings.NewReader(`{"credential":"valid-google-id-token"}`))
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var loginResp struct {
		Data struct {
			Token     string `json:"token"`
			ExpiresIn int    `json:"expires_in"`
			Username  string `json:"username"`
			Provider  string `json:"provider"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &loginResp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	if loginResp.Data.Token == "" {
		t.Fatalf("expected non-empty JWT token")
	}
	if loginResp.Data.ExpiresIn != 7200 {
		t.Fatalf("expected expires_in=7200, got %d", loginResp.Data.ExpiresIn)
	}
	if loginResp.Data.Username != "admin.user@example.com" {
		t.Fatalf("expected normalized username admin.user@example.com, got %q", loginResp.Data.Username)
	}
	if loginResp.Data.Provider != "google" {
		t.Fatalf("expected provider=google, got %q", loginResp.Data.Provider)
	}

	// Verify the issued JWT works directly on GET /api/v1/admin/me
	reqMe := httptest.NewRequest(http.MethodGet, "/api/v1/admin/me", nil)
	reqMe.Header.Set("Authorization", "Bearer "+loginResp.Data.Token)
	wMe := httptest.NewRecorder()
	r.ServeHTTP(wMe, reqMe)
	if wMe.Code != http.StatusOK {
		t.Fatalf("/admin/me expected 200, got %d: %s", wMe.Code, wMe.Body.String())
	}

	var meResp struct {
		Data struct {
			Authenticated bool   `json:"authenticated"`
			Username      string `json:"username"`
			ExpiresAt     string `json:"expires_at"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wMe.Body.Bytes(), &meResp); err != nil {
		t.Fatalf("unmarshal /admin/me: %v", err)
	}
	if !meResp.Data.Authenticated || meResp.Data.Username != "admin.user@example.com" || meResp.Data.ExpiresAt == "" {
		t.Fatalf("unexpected /admin/me response: %+v", meResp.Data)
	}
}

func TestAdminGoogleLogin_NonWhitelistReturns403(t *testing.T) {
	testCases := []struct {
		name  string
		email string
	}{
		{name: "completely different", email: "outsider@example.com"},
		{name: "prefix match trick", email: "admin@example.com.evil.com"},
		{name: "substring match trick", email: "super-admin@example.com"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			mockVerifier := service.GoogleTokenVerifierFunc(func(ctx context.Context, credential string) (*service.GoogleIdentity, error) {
				return &service.GoogleIdentity{
					Email:         tc.email,
					EmailVerified: true,
				}, nil
			})

			r := setupGoogleAdminTestRouter(
				t,
				"test-google-client-id.apps.googleusercontent.com",
				[]string{"admin@example.com"},
				mockVerifier,
				nil,
			)

			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/google-login", strings.NewReader(`{"credential":"tok"}`))
			r.ServeHTTP(w, req)
			if w.Code != http.StatusForbidden {
				t.Fatalf("email %q: expected 403, got %d: %s", tc.email, w.Code, w.Body.String())
			}
		})
	}
}

func TestAdminGoogleLogin_UnverifiedOrInvalidTokenReturns401(t *testing.T) {
	t.Run("email_verified false", func(t *testing.T) {
		mockVerifier := service.GoogleTokenVerifierFunc(func(ctx context.Context, credential string) (*service.GoogleIdentity, error) {
			return &service.GoogleIdentity{
				Email:         "admin@example.com",
				EmailVerified: false,
			}, nil
		})
		r := setupGoogleAdminTestRouter(
			t,
			"test-google-client-id.apps.googleusercontent.com",
			[]string{"admin@example.com"},
			mockVerifier,
			nil,
		)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/google-login", strings.NewReader(`{"credential":"unverified-tok"}`))
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d: %s", w.Code, w.Body.String())
		}
	})

	t.Run("invalid token", func(t *testing.T) {
		mockVerifier := service.GoogleTokenVerifierFunc(func(ctx context.Context, credential string) (*service.GoogleIdentity, error) {
			return nil, errors.New("signature verification failed")
		})
		r := setupGoogleAdminTestRouter(
			t,
			"test-google-client-id.apps.googleusercontent.com",
			[]string{"admin@example.com"},
			mockVerifier,
			nil,
		)

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/google-login", strings.NewReader(`{"credential":"bad-tok"}`))
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("expected 401, got %d: %s", w.Code, w.Body.String())
		}
	})
}

func TestAdminGoogleLogin_MissingCredentialReturns400(t *testing.T) {
	mockVerifier := service.GoogleTokenVerifierFunc(func(ctx context.Context, credential string) (*service.GoogleIdentity, error) {
		t.Fatal("verifier should not be called when credential is missing")
		return nil, nil
	})
	r := setupGoogleAdminTestRouter(
		t,
		"test-google-client-id.apps.googleusercontent.com",
		[]string{"admin@example.com"},
		mockVerifier,
		nil,
	)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/google-login", strings.NewReader(`{}`))
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}
}

func TestAdminGoogleLogin_UnconfiguredReturns503(t *testing.T) {
	r := setupGoogleAdminTestRouter(t, "", []string{"admin@example.com"}, nil, nil)

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/google-login", strings.NewReader(`{"credential":"any"}`))
	r.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when GOOGLE_CLIENT_ID unset, got %d: %s", w.Code, w.Body.String())
	}
}

func TestAdminGoogleLogin_RateLimit429(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	limiter := middleware.NewRateLimiter(ctx, 10, 15*time.Minute, time.Hour)
	defer limiter.Stop()

	mockVerifier := service.GoogleTokenVerifierFunc(func(ctx context.Context, credential string) (*service.GoogleIdentity, error) {
		return nil, errors.New("invalid token")
	})

	r := setupGoogleAdminTestRouter(
		t,
		"test-google-client-id.apps.googleusercontent.com",
		[]string{"admin@example.com"},
		mockVerifier,
		limiter,
	)

	for i := 1; i <= 10; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/google-login", strings.NewReader(`{"credential":"bad"}`))
		req.RemoteAddr = "203.0.113.10:4444"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i, w.Code)
		}
	}

	req11 := httptest.NewRequest(http.MethodPost, "/api/v1/admin/google-login", strings.NewReader(`{"credential":"bad"}`))
	req11.RemoteAddr = "203.0.113.10:4444"
	w11 := httptest.NewRecorder()
	r.ServeHTTP(w11, req11)
	if w11.Code != http.StatusTooManyRequests {
		t.Fatalf("attempt 11: expected 429, got %d: %s", w11.Code, w11.Body.String())
	}
}
