package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"portfolio/internal/middleware"
	"portfolio/internal/store"
)

const (
	testAdminUsername = "haoyuan"
	testAdminPassword = "correct-horse-battery-staple"
	testJWTSecret     = "0123456789abcdef0123456789abcdef" // 32 bytes
)

func setupAdminTestRouter(t *testing.T, hash, secret string, limiter *middleware.RateLimiter) (*gin.Engine, *store.SQLiteStore) {
	t.Helper()
	s, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	r := gin.New()
	v1 := r.Group("/api/v1")
	NewProjectsHandler(s).RegisterRoutes(v1)
	NewAdminHandler(s, testAdminUsername, hash, secret, limiter).RegisterRoutes(v1)
	return r, s
}

func makeTestBcryptHash(t *testing.T, pwd string) string {
	t.Helper()
	b, err := bcrypt.GenerateFromPassword([]byte(pwd), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	return string(b)
}

func TestAdmin_NotConfiguredReturns503(t *testing.T) {
	r, _ := setupAdminTestRouter(t, "", "too-short", nil)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/v1/admin/login", strings.NewReader(`{"password":"any"}`)))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("login unconfigured expected 503, got %d", w.Code)
	}

	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodPost, "/api/v1/admin/projects", strings.NewReader(`{}`)))
	if w2.Code != http.StatusServiceUnavailable {
		t.Fatalf("crud unconfigured expected 503, got %d", w2.Code)
	}
}

func TestAdmin_LoginWithUsernameAndMeSession(t *testing.T) {
	hash := makeTestBcryptHash(t, testAdminPassword)
	r, _ := setupAdminTestRouter(t, hash, testJWTSecret, nil)

	// Wrong username -> 401
	wWrongUser := httptest.NewRecorder()
	r.ServeHTTP(wWrongUser, httptest.NewRequest(http.MethodPost, "/api/v1/admin/login", strings.NewReader(`{"username":"intruder","password":"`+testAdminPassword+`"}`)))
	if wWrongUser.Code != http.StatusUnauthorized {
		t.Fatalf("wrong username expected 401, got %d", wWrongUser.Code)
	}

	// Correct username + password -> 200 with JWT
	wLogin := httptest.NewRecorder()
	r.ServeHTTP(wLogin, httptest.NewRequest(http.MethodPost, "/api/v1/admin/login", strings.NewReader(`{"username":"haoyuan","password":"`+testAdminPassword+`"}`)))
	if wLogin.Code != http.StatusOK {
		t.Fatalf("login expected 200, got %d: %s", wLogin.Code, wLogin.Body.String())
	}
	var loginResp struct {
		Data struct {
			Token     string `json:"token"`
			Username  string `json:"username"`
			ExpiresIn int    `json:"expires_in"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wLogin.Body.Bytes(), &loginResp); err != nil {
		t.Fatalf("unmarshal login: %v", err)
	}
	if loginResp.Data.Username != "haoyuan" || loginResp.Data.Token == "" {
		t.Fatalf("unexpected login response: %+v", loginResp.Data)
	}

	// GET /api/v1/admin/me -> 200 with authenticated=true, username=haoyuan, expires_at non-empty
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
	if !meResp.Data.Authenticated || meResp.Data.Username != "haoyuan" || meResp.Data.ExpiresAt == "" {
		t.Fatalf("unexpected /admin/me response: %+v", meResp.Data)
	}
}

func TestAdmin_LoginWrongPasswordAndRateLimit429(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	limiter := middleware.NewRateLimiter(ctx, 5, 15*time.Minute, time.Hour)
	defer limiter.Stop()

	hash := makeTestBcryptHash(t, testAdminPassword)
	r, _ := setupAdminTestRouter(t, hash, testJWTSecret, limiter)

	for i := 1; i <= 5; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/admin/login", strings.NewReader(`{"password":"wrong"}`))
		req.RemoteAddr = "198.51.100.42:5555"
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i, w.Code)
		}
	}

	// 6th consecutive attempt from same IP -> 429
	req6 := httptest.NewRequest(http.MethodPost, "/api/v1/admin/login", strings.NewReader(`{"password":"wrong"}`))
	req6.RemoteAddr = "198.51.100.42:5555"
	w6 := httptest.NewRecorder()
	r.ServeHTTP(w6, req6)
	if w6.Code != http.StatusTooManyRequests {
		t.Fatalf("attempt 6: expected 429, got %d: %s", w6.Code, w6.Body.String())
	}
}

func TestAdmin_JWTAuthRejectsMissingTamperedAndExpiredTokens(t *testing.T) {
	hash := makeTestBcryptHash(t, testAdminPassword)
	r, _ := setupAdminTestRouter(t, hash, testJWTSecret, nil)

	// 1. Missing token
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, httptest.NewRequest(http.MethodPost, "/api/v1/admin/projects", strings.NewReader(`{}`)))
	if w1.Code != http.StatusUnauthorized {
		t.Fatalf("missing token: expected 401, got %d", w1.Code)
	}

	// 2. Tampered token (signed with wrong secret)
	badTok, _, _ := middleware.IssueAdminJWT("ffffffffffffffffffffffffffffffff", testAdminUsername, time.Now())
	req2 := httptest.NewRequest(http.MethodPost, "/api/v1/admin/projects", strings.NewReader(`{}`))
	req2.Header.Set("Authorization", "Bearer "+badTok)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("tampered token: expected 401, got %d", w2.Code)
	}

	// 3. Expired token
	expiredClaims := jwt.RegisteredClaims{
		Issuer:    middleware.JWTIssuer,
		Subject:   "admin",
		IssuedAt:  jwt.NewNumericDate(time.Now().Add(-4 * time.Hour)),
		ExpiresAt: jwt.NewNumericDate(time.Now().Add(-2 * time.Hour)),
	}
	expiredTok, _ := jwt.NewWithClaims(jwt.SigningMethodHS256, expiredClaims).SignedString([]byte(testJWTSecret))
	req3 := httptest.NewRequest(http.MethodPost, "/api/v1/admin/projects", strings.NewReader(`{}`))
	req3.Header.Set("Authorization", "Bearer "+expiredTok)
	w3 := httptest.NewRecorder()
	r.ServeHTTP(w3, req3)
	if w3.Code != http.StatusUnauthorized {
		t.Fatalf("expired token: expected 401, got %d", w3.Code)
	}
}

func TestAdmin_FullProjectCRUDLifecycle(t *testing.T) {
	hash := makeTestBcryptHash(t, testAdminPassword)
	r, _ := setupAdminTestRouter(t, hash, testJWTSecret, nil)

	// Step 1: Login and obtain JWT
	wLogin := httptest.NewRecorder()
	r.ServeHTTP(wLogin, httptest.NewRequest(http.MethodPost, "/api/v1/admin/login", strings.NewReader(`{"password":"`+testAdminPassword+`"}`)))
	if wLogin.Code != http.StatusOK {
		t.Fatalf("login expected 200, got %d: %s", wLogin.Code, wLogin.Body.String())
	}
	var loginResp struct {
		Data struct {
			Token     string `json:"token"`
			ExpiresIn int    `json:"expires_in"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wLogin.Body.Bytes(), &loginResp); err != nil {
		t.Fatalf("unmarshal login: %v", err)
	}
	if loginResp.Data.Token == "" || loginResp.Data.ExpiresIn != 7200 {
		t.Fatalf("unexpected login response: %+v", loginResp.Data)
	}
	authHeader := "Bearer " + loginResp.Data.Token

	// Step 2: Invalid project ID -> 400
	reqInvalid := httptest.NewRequest(http.MethodPost, "/api/v1/admin/projects", strings.NewReader(`{"id":"Bad_ID!","title_zh":"x"}`))
	reqInvalid.Header.Set("Authorization", authHeader)
	wInvalid := httptest.NewRecorder()
	r.ServeHTTP(wInvalid, reqInvalid)
	if wInvalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid id expected 400, got %d", wInvalid.Code)
	}

	// Step 3: POST create project with real geographic coordinates -> 201
	createBody := `{
		"id": "geo-lab",
		"title_zh": "地理实验",
		"title_en": "Geo Lab",
		"tags": ["AI", "Geo"],
		"featured": false,
		"sort_order": 1,
		"date": "2026-12",
		"content_zh": "# 初始正文",
		"content_en": "# Initial Content",
		"location": {"name": "Shenzhen, CN", "lat": 22.5431, "lng": 114.0579}
	}`
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/v1/admin/projects", strings.NewReader(createBody))
	reqCreate.Header.Set("Authorization", authHeader)
	wCreate := httptest.NewRecorder()
	r.ServeHTTP(wCreate, reqCreate)
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("create expected 201, got %d: %s", wCreate.Code, wCreate.Body.String())
	}

	// Duplicate ID -> 409 Conflict
	reqDup := httptest.NewRequest(http.MethodPost, "/api/v1/admin/projects", strings.NewReader(createBody))
	reqDup.Header.Set("Authorization", authHeader)
	wDup := httptest.NewRecorder()
	r.ServeHTTP(wDup, reqDup)
	if wDup.Code != http.StatusConflict {
		t.Fatalf("duplicate create expected 409, got %d", wDup.Code)
	}

	// Step 4: GET /api/v1/projects immediately reflects new project + location
	wList := httptest.NewRecorder()
	r.ServeHTTP(wList, httptest.NewRequest(http.MethodGet, "/api/v1/projects", nil))
	if wList.Code != http.StatusOK || !strings.Contains(wList.Body.String(), `"geo-lab"`) || !strings.Contains(wList.Body.String(), `"Shenzhen, CN"`) {
		t.Fatalf("GET /api/v1/projects did not reflect created project: %s", wList.Body.String())
	}

	// Step 5: PUT toggle featured + update markdown & location -> 200
	updateBody := `{"featured": true, "content_zh": "# 更新后的正文", "location": {"name": "Tokyo, JP", "lat": 35.6762, "lng": 139.6503}}`
	reqUpdate := httptest.NewRequest(http.MethodPut, "/api/v1/admin/projects/geo-lab", strings.NewReader(updateBody))
	reqUpdate.Header.Set("Authorization", authHeader)
	wUpdate := httptest.NewRecorder()
	r.ServeHTTP(wUpdate, reqUpdate)
	if wUpdate.Code != http.StatusOK {
		t.Fatalf("update expected 200, got %d: %s", wUpdate.Code, wUpdate.Body.String())
	}

	// Verify featured=true & updated markdown immediately visible
	wFeat := httptest.NewRecorder()
	r.ServeHTTP(wFeat, httptest.NewRequest(http.MethodGet, "/api/v1/projects?featured=true", nil))
	if !strings.Contains(wFeat.Body.String(), `"geo-lab"`) || !strings.Contains(wFeat.Body.String(), `"Tokyo, JP"`) {
		t.Fatalf("updated featured/location not visible: %s", wFeat.Body.String())
	}
	wMd := httptest.NewRecorder()
	r.ServeHTTP(wMd, httptest.NewRequest(http.MethodGet, "/api/v1/projects/geo-lab/content?lang=zh", nil))
	if wMd.Code != http.StatusOK || !strings.Contains(wMd.Body.String(), "# 更新后的正文") {
		t.Fatalf("updated markdown not visible: status=%d body=%s", wMd.Code, wMd.Body.String())
	}

	// Step 6: DELETE project -> 200, then GET -> 404, DELETE again -> 404
	reqDel := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/projects/geo-lab", nil)
	reqDel.Header.Set("Authorization", authHeader)
	wDel := httptest.NewRecorder()
	r.ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusOK {
		t.Fatalf("delete expected 200, got %d: %s", wDel.Code, wDel.Body.String())
	}

	wGone := httptest.NewRecorder()
	r.ServeHTTP(wGone, httptest.NewRequest(http.MethodGet, "/api/v1/projects/geo-lab", nil))
	if wGone.Code != http.StatusNotFound {
		t.Fatalf("deleted project GET expected 404, got %d", wGone.Code)
	}

	reqDel2 := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/projects/geo-lab", nil)
	reqDel2.Header.Set("Authorization", authHeader)
	wDel2 := httptest.NewRecorder()
	r.ServeHTTP(wDel2, reqDel2)
	if wDel2.Code != http.StatusNotFound {
		t.Fatalf("second delete expected 404, got %d", wDel2.Code)
	}
}
