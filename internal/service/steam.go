package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"portfolio/internal/cache"
)

const (
	defaultSteamBaseURL = "https://api.steampowered.com"
	summaryTTL          = 5 * time.Minute
	ownedTTL            = 10 * time.Minute
	achievementsTTL     = 10 * time.Minute

	avgPriceCNY = 30.0
	ownRatio    = 0.5
)

var (
	// ErrSteamNotConfigured indicates missing STEAM_API_KEY or STEAM_ID.
	ErrSteamNotConfigured = errors.New("steam service not configured")
	// ErrSteamInvalidConfig indicates malformed STEAM_ID.
	ErrSteamInvalidConfig = errors.New("steam id must be a 17-digit SteamID64")
	// ErrSteamAuth indicates upstream 401/403 from Steam Web API.
	ErrSteamAuth = errors.New("steam API rejected credentials or profile is private")
	// ErrSteamBadRequest indicates upstream 400 (e.g., app has no achievements/stats).
	ErrSteamBadRequest = errors.New("steam API returned bad request")
	// ErrSteamUpstream indicates a network/timeout or non-2xx failure reaching Steam.
	ErrSteamUpstream = errors.New("failed to reach upstream steam API")

	steamID64Re = regexp.MustCompile(`^\d{17}$`)
)

// SteamGame mirrors the game card payload returned to the frontend.
type SteamGame struct {
	AppID                    int     `json:"appid"`
	Name                     string  `json:"name"`
	Playtime2Weeks           int     `json:"playtime_2weeks"`
	PlaytimeForever          int     `json:"playtime_forever"`
	RtimeLastPlayed          int64   `json:"rtime_last_played"`
	HasCommunityVisibleStats bool    `json:"has_community_visible_stats,omitempty"`
	Cover                    string  `json:"cover"`
	Icon                     *string `json:"icon,omitempty"`
}

// SteamOwnedStats summarizes total library metrics.
type SteamOwnedStats struct {
	TotalGames     int     `json:"totalGames"`
	TotalHours     float64 `json:"totalHours"`
	EstimatedValue int     `json:"estimatedValue"`
}

// SteamSummary is the response payload for GET /api/v1/steam/summary.
type SteamSummary struct {
	SteamID     string          `json:"steamId"`
	RecentGames []SteamGame     `json:"recentGames"`
	Total       int             `json:"total"`
	OwnedStats  SteamOwnedStats `json:"ownedStats"`
}

// SteamOwnedResponse is the response payload for GET /api/v1/steam/owned.
type SteamOwnedResponse struct {
	Games []SteamGame `json:"games"`
	Total int         `json:"total"`
}

// SteamAchievementItem represents a single player achievement entry.
type SteamAchievementItem struct {
	APIName    string `json:"apiname"`
	Achieved   bool   `json:"achieved"`
	UnlockTime int64  `json:"unlocktime,omitempty"`
}

// SteamAchievementsResponse is the response payload for GET /api/v1/steam/achievements.
type SteamAchievementsResponse struct {
	AppID        int                    `json:"appid"`
	Total        int                    `json:"total"`
	Unlocked     int                    `json:"unlocked"`
	Pct          int                    `json:"pct"`
	PlayerOK     bool                   `json:"playerOk"`
	Achievements []SteamAchievementItem `json:"achievements"`
}

// SteamService proxies Steam Web API with connection pooling, TTL caching, and singleflight.
type SteamService struct {
	apiKey  string
	steamID string
	baseURL string
	client  *http.Client

	summaryCache      *cache.TTLCache[SteamSummary]
	ownedCache        *cache.TTLCache[SteamOwnedResponse]
	achievementsCache *cache.TTLCache[SteamAchievementsResponse]
}

// NewSteamService creates a SteamService with a shared 10s-timeout HTTP client.
func NewSteamService(apiKey, steamID string) *SteamService {
	return NewSteamServiceWithClient(apiKey, steamID, defaultSteamBaseURL, &http.Client{
		Timeout: 10 * time.Second,
	})
}

// NewSteamServiceWithClient allows injecting a custom base URL and HTTP client for testing.
func NewSteamServiceWithClient(apiKey, steamID, baseURL string, client *http.Client) *SteamService {
	if baseURL == "" {
		baseURL = defaultSteamBaseURL
	}
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	return &SteamService{
		apiKey:            strings.TrimSpace(apiKey),
		steamID:           strings.TrimSpace(steamID),
		baseURL:           strings.TrimRight(baseURL, "/"),
		client:            client,
		summaryCache:      cache.NewTTLCache[SteamSummary](),
		ownedCache:        cache.NewTTLCache[SteamOwnedResponse](),
		achievementsCache: cache.NewTTLCache[SteamAchievementsResponse](),
	}
}

func (s *SteamService) checkConfigured() error {
	if s.apiKey == "" || s.steamID == "" {
		return ErrSteamNotConfigured
	}
	if !steamID64Re.MatchString(s.steamID) {
		return ErrSteamInvalidConfig
	}
	return nil
}

// GetSummary fetches recent games and owned stats concurrently (5-minute TTL + singleflight).
func (s *SteamService) GetSummary(ctx context.Context) (SteamSummary, bool, error) {
	if err := s.checkConfigured(); err != nil {
		return SteamSummary{}, false, err
	}

	return s.summaryCache.GetOrLoad("summary:"+s.steamID, summaryTTL, func() (SteamSummary, error) {
		return s.fetchSummary(ctx)
	})
}

// GetOwned fetches the full Steam library sorted by playtime descending (10-minute TTL + singleflight).
func (s *SteamService) GetOwned(ctx context.Context) (SteamOwnedResponse, bool, error) {
	if err := s.checkConfigured(); err != nil {
		return SteamOwnedResponse{}, false, err
	}

	return s.ownedCache.GetOrLoad("owned:"+s.steamID, ownedTTL, func() (SteamOwnedResponse, error) {
		return s.fetchOwned(ctx)
	})
}

// GetAchievements fetches achievement schema and player progress for a single appID (10-minute TTL + singleflight).
func (s *SteamService) GetAchievements(ctx context.Context, appID int) (SteamAchievementsResponse, bool, error) {
	if err := s.checkConfigured(); err != nil {
		return SteamAchievementsResponse{}, false, err
	}

	key := fmt.Sprintf("ach:%s:%d", s.steamID, appID)
	return s.achievementsCache.GetOrLoad(key, achievementsTTL, func() (SteamAchievementsResponse, error) {
		return s.fetchAchievements(ctx, appID)
	})
}

// ── Upstream HTTP helpers (strictly sanitized: never leak apiKey in errors) ──

func (s *SteamService) doGetJSON(ctx context.Context, endpointPath string, params url.Values, out any) (int, error) {
	u := fmt.Sprintf("%s%s?%s", s.baseURL, endpointPath, params.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, ErrSteamUpstream
	}

	resp, err := s.client.Do(req)
	if err != nil {
		// Never return raw *url.Error because it contains the query string with apiKey.
		return 0, ErrSteamUpstream
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return resp.StatusCode, ErrSteamAuth
	}
	if resp.StatusCode == http.StatusBadRequest {
		return resp.StatusCode, ErrSteamBadRequest
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("%w: status %d", ErrSteamUpstream, resp.StatusCode)
	}

	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp.StatusCode, fmt.Errorf("decode steam response: %w", err)
		}
	}
	return resp.StatusCode, nil
}

type steamRawGame struct {
	AppID                    int    `json:"appid"`
	Name                     string `json:"name"`
	Playtime2Weeks           int    `json:"playtime_2weeks"`
	PlaytimeForever          int    `json:"playtime_forever"`
	RtimeLastPlayed          int64  `json:"rtime_last_played"`
	ImgIconURL               string `json:"img_icon_url"`
	HasCommunityVisibleStats bool   `json:"has_community_visible_stats"`
}

type steamRecentResp struct {
	Response struct {
		TotalCount int            `json:"total_count"`
		Games      []steamRawGame `json:"games"`
	} `json:"response"`
}

type steamOwnedResp struct {
	Response struct {
		GameCount int            `json:"game_count"`
		Games     []steamRawGame `json:"games"`
	} `json:"response"`
}

func (s *SteamService) fetchSummary(ctx context.Context) (SteamSummary, error) {
	var (
		recentData steamRecentResp
		ownedData  steamOwnedResp
		recentErr  error
		ownedErr   error
		wg         sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		q := url.Values{
			"key":     {s.apiKey},
			"steamid": {s.steamID},
			"count":   {"10"},
			"format":  {"json"},
		}
		_, recentErr = s.doGetJSON(ctx, "/IPlayerService/GetRecentlyPlayedGames/v1/", q, &recentData)
	}()

	go func() {
		defer wg.Done()
		q := url.Values{
			"key":                       {s.apiKey},
			"steamid":                   {s.steamID},
			"include_played_free_games": {"1"},
			"format":                    {"json"},
		}
		_, ownedErr = s.doGetJSON(ctx, "/IPlayerService/GetOwnedGames/v1/", q, &ownedData)
	}()
	wg.Wait()

	if errors.Is(recentErr, ErrSteamAuth) || errors.Is(ownedErr, ErrSteamAuth) {
		return SteamSummary{}, ErrSteamAuth
	}
	if recentErr != nil && ownedErr != nil {
		return SteamSummary{}, ErrSteamUpstream
	}

	recentGames := make([]SteamGame, 0, len(recentData.Response.Games))
	for _, g := range recentData.Response.Games {
		var icon *string
		if g.ImgIconURL != "" {
			v := fmt.Sprintf("https://media.steampowered.com/steamcommunity/public/images/apps/%d/%s.jpg", g.AppID, g.ImgIconURL)
			icon = &v
		}
		recentGames = append(recentGames, SteamGame{
			AppID:                    g.AppID,
			Name:                     g.Name,
			Playtime2Weeks:           g.Playtime2Weeks,
			PlaytimeForever:          g.PlaytimeForever,
			RtimeLastPlayed:          g.RtimeLastPlayed,
			HasCommunityVisibleStats: g.HasCommunityVisibleStats,
			Cover:                    fmt.Sprintf("https://cdn.cloudflare.steamstatic.com/steam/apps/%d/header.jpg", g.AppID),
			Icon:                     icon,
		})
	}

	ownedList := ownedData.Response.Games
	totalGames := ownedData.Response.GameCount
	if totalGames == 0 {
		totalGames = len(ownedList)
	}
	totalMins := 0
	for _, g := range ownedList {
		totalMins += g.PlaytimeForever
	}
	totalHours := math.Round(float64(totalMins)/60.0*10) / 10
	estimatedValue := int(math.Round(float64(totalGames)*avgPriceCNY*ownRatio/10.0)) * 10

	return SteamSummary{
		SteamID:     s.steamID,
		RecentGames: recentGames,
		Total:       recentData.Response.TotalCount,
		OwnedStats: SteamOwnedStats{
			TotalGames:     totalGames,
			TotalHours:     totalHours,
			EstimatedValue: estimatedValue,
		},
	}, nil
}

func (s *SteamService) fetchOwned(ctx context.Context) (SteamOwnedResponse, error) {
	var ownedData steamOwnedResp
	q := url.Values{
		"key":                       {s.apiKey},
		"steamid":                   {s.steamID},
		"include_appinfo":           {"1"},
		"include_played_free_games": {"1"},
		"format":                    {"json"},
	}
	if _, err := s.doGetJSON(ctx, "/IPlayerService/GetOwnedGames/v1/", q, &ownedData); err != nil {
		return SteamOwnedResponse{}, err
	}

	raw := ownedData.Response.Games
	sort.Slice(raw, func(i, j int) bool {
		return raw[i].PlaytimeForever > raw[j].PlaytimeForever
	})

	games := make([]SteamGame, 0, len(raw))
	for _, g := range raw {
		name := g.Name
		if name == "" {
			name = fmt.Sprintf("App %d", g.AppID)
		}
		games = append(games, SteamGame{
			AppID:           g.AppID,
			Name:            name,
			PlaytimeForever: g.PlaytimeForever,
			Playtime2Weeks:  g.Playtime2Weeks,
			RtimeLastPlayed: g.RtimeLastPlayed,
			Cover:           fmt.Sprintf("https://cdn.cloudflare.steamstatic.com/steam/apps/%d/header.jpg", g.AppID),
		})
	}

	total := ownedData.Response.GameCount
	if total == 0 {
		total = len(games)
	}

	return SteamOwnedResponse{
		Games: games,
		Total: total,
	}, nil
}

type steamSchemaResp struct {
	Game struct {
		AvailableGameStats struct {
			Achievements []struct {
				Name string `json:"name"`
			} `json:"achievements"`
		} `json:"availableGameStats"`
	} `json:"game"`
}

type steamPlayerAchResp struct {
	PlayerStats struct {
		Success      bool `json:"success"`
		Achievements []struct {
			APIName    string `json:"apiname"`
			Achieved   int    `json:"achieved"`
			UnlockTime int64  `json:"unlocktime"`
		} `json:"achievements"`
	} `json:"playerstats"`
}

func (s *SteamService) fetchAchievements(ctx context.Context, appID int) (SteamAchievementsResponse, error) {
	appIDStr := strconv.Itoa(appID)
	var (
		schemaData steamSchemaResp
		playerData steamPlayerAchResp
		schemaErr  error
		playerErr  error
		wg         sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		q := url.Values{
			"key":    {s.apiKey},
			"appid":  {appIDStr},
			"format": {"json"},
		}
		_, schemaErr = s.doGetJSON(ctx, "/ISteamUserStats/GetSchemaForGame/v2/", q, &schemaData)
	}()

	go func() {
		defer wg.Done()
		q := url.Values{
			"key":     {s.apiKey},
			"steamid": {s.steamID},
			"appid":   {appIDStr},
			"format":  {"json"},
		}
		_, playerErr = s.doGetJSON(ctx, "/ISteamUserStats/GetPlayerAchievements/v1/", q, &playerData)
	}()
	wg.Wait()

	// If both upstream calls failed due to network/timeout (not 400/403 private game), surface upstream error.
	if errors.Is(schemaErr, ErrSteamUpstream) && errors.Is(playerErr, ErrSteamUpstream) {
		return SteamAchievementsResponse{}, ErrSteamUpstream
	}

	total := len(schemaData.Game.AvailableGameStats.Achievements)
	unlocked := 0
	playerOK := false
	items := make([]SteamAchievementItem, 0)

	if playerErr == nil && playerData.PlayerStats.Success {
		playerOK = true
		items = make([]SteamAchievementItem, 0, len(playerData.PlayerStats.Achievements))
		for _, a := range playerData.PlayerStats.Achievements {
			isAchieved := a.Achieved == 1
			if isAchieved {
				unlocked++
			}
			items = append(items, SteamAchievementItem{
				APIName:    a.APIName,
				Achieved:   isAchieved,
				UnlockTime: a.UnlockTime,
			})
		}
		if total == 0 {
			total = len(playerData.PlayerStats.Achievements)
		}
	}

	pct := 0
	if total > 0 {
		pct = int(math.Round(float64(unlocked) / float64(total) * 100))
	}

	return SteamAchievementsResponse{
		AppID:        appID,
		Total:        total,
		Unlocked:     unlocked,
		Pct:          pct,
		PlayerOK:     playerOK,
		Achievements: items,
	}, nil
}
