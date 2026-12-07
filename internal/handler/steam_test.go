package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
	"portfolio/internal/service"
)

const (
	testSteamKey = "SUPER_SECRET_STEAM_API_KEY_DO_NOT_LEAK"
	testSteamID  = "76561198000000001"
)

func setupSteamTestRouter(baseURL string, client *http.Client, apiKey, steamID string) *gin.Engine {
	svc := service.NewSteamServiceWithClient(apiKey, steamID, baseURL, client)
	r := gin.New()
	NewSteamHandler(svc).RegisterRoutes(r.Group("/api/v1"))
	return r
}

func TestSteam_NotConfiguredReturns503(t *testing.T) {
	r := setupSteamTestRouter("http://127.0.0.1:1", nil, "", "")

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/steam/summary", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
	}

	var errResp middleware.ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if errResp.Error.Code != "STEAM_NOT_CONFIGURED" {
		t.Fatalf("expected STEAM_NOT_CONFIGURED, got %q", errResp.Error.Code)
	}
}

func TestSteam_SummaryAndCacheHit(t *testing.T) {
	var recentHits, ownedHits atomic.Int32

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/IPlayerService/GetRecentlyPlayedGames/v1/":
			recentHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"response":{"total_count":1,"games":[{"appid":730,"name":"CS2","playtime_2weeks":120,"playtime_forever":600,"rtime_last_played":1700000000}]}}`))
		case "/IPlayerService/GetOwnedGames/v1/":
			ownedHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"response":{"game_count":2,"games":[{"appid":730,"playtime_forever":600},{"appid":570,"playtime_forever":300}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()

	r := setupSteamTestRouter(mock.URL, mock.Client(), testSteamKey, testSteamID)

	// 1st call -> cache miss (cached: false)
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, httptest.NewRequest(http.MethodGet, "/api/v1/steam/summary", nil))
	if w1.Code != http.StatusOK {
		t.Fatalf("call 1 expected 200, got %d: %s", w1.Code, w1.Body.String())
	}
	var resp1 struct {
		Data service.SteamSummary `json:"data"`
		Meta struct {
			Cached bool `json:"cached"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(w1.Body.Bytes(), &resp1); err != nil {
		t.Fatalf("unmarshal 1: %v", err)
	}
	if resp1.Meta.Cached {
		t.Fatalf("expected first call cached=false")
	}
	if resp1.Data.OwnedStats.TotalGames != 2 || resp1.Data.OwnedStats.TotalHours != 15.0 {
		t.Fatalf("unexpected ownedStats: %+v", resp1.Data.OwnedStats)
	}

	// 2nd call -> cache hit (cached: true), upstream hit count stays 1
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, httptest.NewRequest(http.MethodGet, "/api/v1/steam/summary", nil))
	if w2.Code != http.StatusOK {
		t.Fatalf("call 2 expected 200, got %d", w2.Code)
	}
	var resp2 struct {
		Meta struct {
			Cached bool `json:"cached"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &resp2); err != nil {
		t.Fatalf("unmarshal 2: %v", err)
	}
	if !resp2.Meta.Cached {
		t.Fatalf("expected second call cached=true")
	}
	if recentHits.Load() != 1 || ownedHits.Load() != 1 {
		t.Fatalf("expected 1 upstream call each, got recent=%d owned=%d", recentHits.Load(), ownedHits.Load())
	}
}

func TestSteam_OwnedSingleflightCoalescing(t *testing.T) {
	var hits atomic.Int32

	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(60 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"response":{"game_count":2,"games":[{"appid":10,"name":"Low","playtime_forever":10},{"appid":20,"name":"High","playtime_forever":500}]}}`))
	}))
	defer mock.Close()

	r := setupSteamTestRouter(mock.URL, mock.Client(), testSteamKey, testSteamID)

	const concurrency = 10
	var wg sync.WaitGroup
	wg.Add(concurrency)
	for i := 0; i < concurrency; i++ {
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/steam/owned", nil))
			if w.Code != http.StatusOK {
				t.Errorf("expected 200, got %d", w.Code)
			}
		}()
	}
	wg.Wait()

	if got := hits.Load(); got != 1 {
		t.Fatalf("expected singleflight to coalesce %d concurrent requests into 1 upstream hit, got %d", concurrency, got)
	}
}

func TestSteam_AchievementsValidationAndPrivateGracefulEmpty(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Simulate a game with no achievements / private stats (Steam returns 400 or success=false)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"playerstats":{"error":"Requested app has no stats","success":false}}`))
	}))
	defer mock.Close()

	r := setupSteamTestRouter(mock.URL, mock.Client(), testSteamKey, testSteamID)

	// Invalid appids -> 400
	for _, bad := range []string{"", "abc", "0", "-42", "12.3"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/steam/achievements?appid="+bad, nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("appid=%q: expected 400, got %d", bad, w.Code)
		}
	}

	// Valid appid with no achievements -> 200 with empty achievements array (never 500)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/steam/achievements?appid=12345", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 for game without achievements, got %d: %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data service.SteamAchievementsResponse `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Data.PlayerOK || len(resp.Data.Achievements) != 0 || resp.Data.Total != 0 {
		t.Fatalf("expected empty achievements, got %+v", resp.Data)
	}
}

func TestSteam_UpstreamTimeoutDoesNotLeakKey(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(250 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer mock.Close()

	shortClient := &http.Client{Timeout: 50 * time.Millisecond}
	r := setupSteamTestRouter(mock.URL, shortClient, testSteamKey, testSteamID)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/steam/owned", nil))
	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected 502 on upstream timeout, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), testSteamKey) {
		t.Fatalf("SECURITY FAILURE: STEAM_API_KEY leaked in error response: %s", w.Body.String())
	}
}
