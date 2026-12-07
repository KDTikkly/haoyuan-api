package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestGeo_RegionDetection(t *testing.T) {
	r := gin.New()
	NewGeoHandler().RegisterRoutes(r.Group("/api/v1"))

	tests := []struct {
		name           string
		headerName     string
		headerVal      string
		wantEngine     string
		wantCountry    string
	}{
		{"CN via CF-IPCountry", "CF-IPCountry", "CN", "edge", "CN"},
		{"cn lowercase via X-Country-Code", "X-Country-Code", "cn", "edge", "CN"},
		{"US via CF-IPCountry", "CF-IPCountry", "US", "google", "US"},
		{"No header fallback", "", "", "google", "unknown"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/geo", nil)
			if tc.headerName != "" {
				req.Header.Set(tc.headerName, tc.headerVal)
			}
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d", w.Code)
			}
			if cc := w.Header().Get("Cache-Control"); cc != "public, max-age=3600" {
				t.Fatalf("expected Cache-Control public, max-age=3600, got %q", cc)
			}

			var resp struct {
				Data struct {
					Engine  string `json:"engine"`
					Country string `json:"country"`
				} `json:"data"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if resp.Data.Engine != tc.wantEngine || resp.Data.Country != tc.wantCountry {
				t.Fatalf("got (%s, %s), want (%s, %s)", resp.Data.Engine, resp.Data.Country, tc.wantEngine, tc.wantCountry)
			}
		})
	}
}
