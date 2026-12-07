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

func setupExperienceTestRouter(t *testing.T) *gin.Engine {
	t.Helper()
	s, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	r := gin.New()
	v1 := r.Group("/api/v1")
	NewExperienceHandler(s, testJWTSecret).RegisterRoutes(v1)
	return r
}

func TestExperience_UnauthorizedAdminWriteReturns401(t *testing.T) {
	r := setupExperienceTestRouter(t)

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPost, "/api/v1/admin/experiences"},
		{http.MethodPut, "/api/v1/admin/experiences/sztu-edu"},
		{http.MethodDelete, "/api/v1/admin/experiences/sztu-edu"},
	} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{}`)))
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s without token: expected 401, got %d", tc.method, tc.path, w.Code)
		}
	}
}

func TestExperience_FullCRUDAndCategoryFilter(t *testing.T) {
	r := setupExperienceTestRouter(t)

	tok, _, err := middleware.IssueAdminJWT(testJWTSecret, "haoyuan", time.Now())
	if err != nil {
		t.Fatalf("IssueAdminJWT: %v", err)
	}
	authHeader := "Bearer " + tok

	// 1. Empty list returns [] not null
	wEmpty := httptest.NewRecorder()
	r.ServeHTTP(wEmpty, httptest.NewRequest(http.MethodGet, "/api/v1/experiences", nil))
	if wEmpty.Code != http.StatusOK || !strings.Contains(wEmpty.Body.String(), `"data":[]`) {
		t.Fatalf("empty experiences expected 200 with [], got %d: %s", wEmpty.Code, wEmpty.Body.String())
	}

	// 2. Invalid category -> 400
	reqBadCat := httptest.NewRequest(http.MethodPost, "/api/v1/admin/experiences", strings.NewReader(`{"id":"exp-1","category":"hobby","start_date":"2025-01"}`))
	reqBadCat.Header.Set("Authorization", authHeader)
	wBadCat := httptest.NewRecorder()
	r.ServeHTTP(wBadCat, reqBadCat)
	if wBadCat.Code != http.StatusBadRequest {
		t.Fatalf("invalid category expected 400, got %d", wBadCat.Code)
	}

	// 3. POST create work experience -> 201
	createWork := `{
		"id": "tencent-intern",
		"category": "work",
		"org_zh": "腾讯互动娱乐",
		"org_en": "Tencent IEG",
		"role_zh": "游戏策划实习生",
		"role_en": "Game Design Intern",
		"location_zh": "深圳",
		"location_en": "Shenzhen, CN",
		"lat": 22.5431,
		"lng": 114.0579,
		"start_date": "2025-06",
		"end_date": "2025-09",
		"summary_zh": "参与核心系统数值与活动策划",
		"summary_en": "Contributed to live-ops progression and event design",
		"highlights_zh": ["完成 2 个版本活动策划"],
		"highlights_en": ["Shipped 2 live-ops events"],
		"tags": ["Game Ops", "Live-Service"],
		"sort_order": 1
	}`
	reqCreate := httptest.NewRequest(http.MethodPost, "/api/v1/admin/experiences", strings.NewReader(createWork))
	reqCreate.Header.Set("Authorization", authHeader)
	wCreate := httptest.NewRecorder()
	r.ServeHTTP(wCreate, reqCreate)
	if wCreate.Code != http.StatusCreated {
		t.Fatalf("create work expected 201, got %d: %s", wCreate.Code, wCreate.Body.String())
	}

	// Duplicate ID -> 409
	reqDup := httptest.NewRequest(http.MethodPost, "/api/v1/admin/experiences", strings.NewReader(createWork))
	reqDup.Header.Set("Authorization", authHeader)
	wDup := httptest.NewRecorder()
	r.ServeHTTP(wDup, reqDup)
	if wDup.Code != http.StatusConflict {
		t.Fatalf("duplicate create expected 409, got %d", wDup.Code)
	}

	// 4. GET /api/v1/experiences?category=work&lang=en returns 1 item
	wWork := httptest.NewRecorder()
	r.ServeHTTP(wWork, httptest.NewRequest(http.MethodGet, "/api/v1/experiences?category=work&lang=en", nil))
	if wWork.Code != http.StatusOK {
		t.Fatalf("list work expected 200, got %d", wWork.Code)
	}
	var listResp struct {
		Data []ExperienceResponse `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(wWork.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal list: %v", err)
	}
	if listResp.Meta.Total != 1 || len(listResp.Data) != 1 || listResp.Data[0].Org != "Tencent IEG" {
		t.Fatalf("unexpected work list: %+v", listResp)
	}

	// Category with no matches returns []
	wAward := httptest.NewRecorder()
	r.ServeHTTP(wAward, httptest.NewRequest(http.MethodGet, "/api/v1/experiences?category=award", nil))
	if wAward.Code != http.StatusOK || !strings.Contains(wAward.Body.String(), `"data":[]`) {
		t.Fatalf("award filter expected [], got %s", wAward.Body.String())
	}

	// 5. PUT update -> 200
	reqPut := httptest.NewRequest(http.MethodPut, "/api/v1/admin/experiences/tencent-intern", strings.NewReader(`{"role_en":"Senior Game Design Intern","end_date":"present"}`))
	reqPut.Header.Set("Authorization", authHeader)
	wPut := httptest.NewRecorder()
	r.ServeHTTP(wPut, reqPut)
	if wPut.Code != http.StatusOK || !strings.Contains(wPut.Body.String(), "Senior Game Design Intern") {
		t.Fatalf("update expected 200, got %d: %s", wPut.Code, wPut.Body.String())
	}

	// PUT non-existent -> 404
	reqPut404 := httptest.NewRequest(http.MethodPut, "/api/v1/admin/experiences/missing", strings.NewReader(`{"role_en":"x"}`))
	reqPut404.Header.Set("Authorization", authHeader)
	wPut404 := httptest.NewRecorder()
	r.ServeHTTP(wPut404, reqPut404)
	if wPut404.Code != http.StatusNotFound {
		t.Fatalf("update missing expected 404, got %d", wPut404.Code)
	}

	// 6. DELETE -> 200, then DELETE again -> 404
	reqDel := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/experiences/tencent-intern", nil)
	reqDel.Header.Set("Authorization", authHeader)
	wDel := httptest.NewRecorder()
	r.ServeHTTP(wDel, reqDel)
	if wDel.Code != http.StatusOK {
		t.Fatalf("delete expected 200, got %d", wDel.Code)
	}

	reqDel2 := httptest.NewRequest(http.MethodDelete, "/api/v1/admin/experiences/tencent-intern", nil)
	reqDel2.Header.Set("Authorization", authHeader)
	wDel2 := httptest.NewRecorder()
	r.ServeHTTP(wDel2, reqDel2)
	if wDel2.Code != http.StatusNotFound {
		t.Fatalf("second delete expected 404, got %d", wDel2.Code)
	}
}
