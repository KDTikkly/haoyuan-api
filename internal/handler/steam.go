package handler

import (
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
	"portfolio/internal/service"
)

var positiveIntRe = regexp.MustCompile(`^[1-9]\d*$`)

// SteamHandler exposes cached Steam proxy endpoints under /api/v1/steam/*.
type SteamHandler struct {
	svc *service.SteamService
}

// NewSteamHandler constructs a SteamHandler.
func NewSteamHandler(svc *service.SteamService) *SteamHandler {
	return &SteamHandler{svc: svc}
}

// RegisterRoutes mounts Steam routes onto the given router group (e.g. /api/v1).
func (h *SteamHandler) RegisterRoutes(rg *gin.RouterGroup) {
	steam := rg.Group("/steam")
	{
		steam.GET("/summary", h.GetSummary)
		steam.GET("/owned", h.GetOwned)
		steam.GET("/achievements", h.GetAchievements)
	}
}

// GetSummary handles GET /api/v1/steam/summary
func (h *SteamHandler) GetSummary(c *gin.Context) {
	data, cached, err := h.svc.GetSummary(c.Request.Context())
	if err != nil {
		writeSteamError(c, err)
		return
	}
	middleware.OK(c, data, gin.H{"cached": cached})
}

// GetOwned handles GET /api/v1/steam/owned
func (h *SteamHandler) GetOwned(c *gin.Context) {
	data, cached, err := h.svc.GetOwned(c.Request.Context())
	if err != nil {
		writeSteamError(c, err)
		return
	}
	middleware.OK(c, data, gin.H{"cached": cached})
}

// GetAchievements handles GET /api/v1/steam/achievements?appid=<id>
func (h *SteamHandler) GetAchievements(c *gin.Context) {
	rawAppID := strings.TrimSpace(c.Query("appid"))
	if !positiveIntRe.MatchString(rawAppID) {
		middleware.Error(c, http.StatusBadRequest, "INVALID_APPID", "appid must be a positive integer")
		return
	}
	appID, err := strconv.Atoi(rawAppID)
	if err != nil || appID <= 0 {
		middleware.Error(c, http.StatusBadRequest, "INVALID_APPID", "appid must be a positive integer")
		return
	}

	data, cached, err := h.svc.GetAchievements(c.Request.Context(), appID)
	if err != nil {
		writeSteamError(c, err)
		return
	}
	middleware.OK(c, data, gin.H{"cached": cached})
}

func writeSteamError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrSteamNotConfigured):
		middleware.Error(c, http.StatusServiceUnavailable, "STEAM_NOT_CONFIGURED", "steam service is not configured")
	case errors.Is(err, service.ErrSteamInvalidConfig):
		middleware.Error(c, http.StatusServiceUnavailable, "STEAM_INVALID_CONFIG", "steam id configuration is invalid")
	case errors.Is(err, service.ErrSteamAuth):
		middleware.Error(c, http.StatusBadGateway, "STEAM_AUTH_ERROR", "steam API rejected credentials or profile is private")
	case errors.Is(err, service.ErrSteamUpstream):
		middleware.Error(c, http.StatusBadGateway, "STEAM_UPSTREAM_ERROR", "failed to reach upstream steam API")
	default:
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "unexpected steam service error")
	}
}
