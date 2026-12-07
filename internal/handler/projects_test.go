package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
	"portfolio/internal/seed"
	"portfolio/internal/store"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func setupSeededTestRouter(t *testing.T) (*gin.Engine, *store.SQLiteStore) {
	t.Helper()
	s, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	data, err := seed.LoadDefault()
	if err != nil {
		t.Fatalf("seed.LoadDefault: %v", err)
	}
	if err := s.SeedIfEmpty(context.Background(), data); err != nil {
		t.Fatalf("SeedIfEmpty: %v", err)
	}

	r := gin.New()
	v1 := r.Group("/api/v1")
	NewProjectsHandler(s).RegisterRoutes(v1)
	NewGamingHandler(s).RegisterRoutes(v1)
	return r, s
}

func TestProjects_ListAllAndFeaturedFilter(t *testing.T) {
	r, _ := setupSeededTestRouter(t)

	// 1. List all projects (expect 5 from embedded seed)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/projects?lang=en", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var listResp struct {
		Data []ProjectResponse `json:"data"`
		Meta struct {
			Total int `json:"total"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if listResp.Meta.Total != 5 || len(listResp.Data) != 5 {
		t.Fatalf("expected 5 seeded projects, got len=%d total=%d", len(listResp.Data), listResp.Meta.Total)
	}

	// Verify location object serialized properly on seeded project
	first := listResp.Data[0]
	if first.Location == nil || first.Location.Lat == nil || first.Location.Lng == nil {
		t.Fatalf("expected location with lat/lng on %q, got %+v", first.ID, first.Location)
	}
	if first.Location.Name == "" {
		t.Fatalf("expected non-empty location name on %q", first.ID)
	}

	// 2. Filter featured=true (4 of 5 seeded projects are featured)
	wf := httptest.NewRecorder()
	r.ServeHTTP(wf, httptest.NewRequest(http.MethodGet, "/api/v1/projects?featured=true", nil))
	if wf.Code != http.StatusOK {
		t.Fatalf("featured=true expected 200, got %d", wf.Code)
	}
	if err := json.Unmarshal(wf.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal featured=true: %v", err)
	}
	if len(listResp.Data) != 4 || listResp.Meta.Total != 4 {
		t.Fatalf("expected 4 featured projects, got %d", len(listResp.Data))
	}
	for _, p := range listResp.Data {
		if !p.Featured {
			t.Fatalf("expected only featured projects, got %q with featured=false", p.ID)
		}
	}

	// 3. Filter featured=false (1 project: lstm-stock)
	wnf := httptest.NewRecorder()
	r.ServeHTTP(wnf, httptest.NewRequest(http.MethodGet, "/api/v1/projects?featured=false", nil))
	if err := json.Unmarshal(wnf.Body.Bytes(), &listResp); err != nil {
		t.Fatalf("unmarshal featured=false: %v", err)
	}
	if len(listResp.Data) != 1 || listResp.Data[0].ID != "lstm-stock" {
		t.Fatalf("expected 1 non-featured project (lstm-stock), got %+v", listResp.Data)
	}
}

func TestProjects_EmptyListReturnsEmptyArrayNotNull(t *testing.T) {
	r, _ := setupSeededTestRouter(t)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/projects?tag=NonExistentTag", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	body := w.Body.String()
	if !strings.Contains(body, `"data":[]`) {
		t.Fatalf("expected empty JSON array \"data\":[], got %s", body)
	}
}

func TestProjects_LocationOmittedWhenCoordinatesNull(t *testing.T) {
	s, err := store.OpenSQLite(":memory:")
	if err != nil {
		t.Fatalf("OpenSQLite: %v", err)
	}
	defer s.Close()

	err = s.SeedIfEmpty(context.Background(), seed.InitialData{
		Projects: []seed.ProjectSeed{
			{
				ID:      "no-loc",
				TitleZh: "无坐标项目",
				TitleEn: "No Location Project",
			},
		},
	})
	if err != nil {
		t.Fatalf("SeedIfEmpty: %v", err)
	}

	r := gin.New()
	NewProjectsHandler(s).RegisterRoutes(r.Group("/api/v1"))

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/projects/no-loc", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), `"location"`) {
		t.Fatalf("expected location field to be omitted when lat/lng are nil, got %s", w.Body.String())
	}
}

func TestProjects_GetByID_NotFound(t *testing.T) {
	r, _ := setupSeededTestRouter(t)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/projects/does-not-exist", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
	var errResp middleware.ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if errResp.Error.Code != "PROJECT_NOT_FOUND" {
		t.Fatalf("expected PROJECT_NOT_FOUND, got %q", errResp.Error.Code)
	}
}

func TestProjects_ContentBilingualAndFallback(t *testing.T) {
	r, s := setupSeededTestRouter(t)

	// 1. Seeded zh & en markdown both return text/markdown
	for _, lang := range []string{"zh", "en"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/projects/cosmolyra/content?lang="+lang, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("lang=%s: expected 200, got %d", lang, w.Code)
		}
		if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/markdown") {
			t.Fatalf("lang=%s: expected text/markdown content-type, got %q", lang, ct)
		}
		if strings.TrimSpace(w.Body.String()) == "" {
			t.Fatalf("lang=%s: expected non-empty markdown", lang)
		}
	}

	// 2. Fallback: insert a project with only zh markdown, request lang=en
	_, err := s.DB().Exec(`
		INSERT INTO projects (id, title_zh, title_en, content_zh, content_en)
		VALUES ('zh-only', '仅中文', 'ZH Only', '# 仅中文正文', '')
	`)
	if err != nil {
		t.Fatalf("insert zh-only: %v", err)
	}
	wf := httptest.NewRecorder()
	r.ServeHTTP(wf, httptest.NewRequest(http.MethodGet, "/api/v1/projects/zh-only/content?lang=en", nil))
	if wf.Code != http.StatusOK {
		t.Fatalf("fallback expected 200, got %d", wf.Code)
	}
	if !strings.Contains(wf.Body.String(), "# 仅中文正文") {
		t.Fatalf("expected zh fallback content, got %q", wf.Body.String())
	}

	// 3. 404 for unknown project
	w404 := httptest.NewRecorder()
	r.ServeHTTP(w404, httptest.NewRequest(http.MethodGet, "/api/v1/projects/missing/content", nil))
	if w404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing project content, got %d", w404.Code)
	}
}
