package handler

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
	"portfolio/internal/store"
)

const maxSettingsPayloadBytes = 4 * 1024 // 4KB

// SettingsHandler exposes public site theme reads and JWT-protected admin updates.
type SettingsHandler struct {
	store     *store.SQLiteStore
	jwtSecret string
}

// NewSettingsHandler constructs a SettingsHandler.
func NewSettingsHandler(s *store.SQLiteStore, jwtSecret string) *SettingsHandler {
	return &SettingsHandler{
		store:     s,
		jwtSecret: strings.TrimSpace(jwtSecret),
	}
}

// RegisterRoutes mounts GET /settings/theme (public) and PUT /admin/settings/theme (JWT-protected).
func (h *SettingsHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/settings/theme", h.GetTheme)

	admin := rg.Group("/admin")
	admin.Use(middleware.RequireAdminJWT(h.jwtSecret))
	{
		admin.PUT("/settings/theme", h.UpdateTheme)
	}
}

// GetTheme handles GET /api/v1/settings/theme.
func (h *SettingsHandler) GetTheme(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	setting, err := h.store.GetSiteTheme(c.Request.Context())
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "DB_ERROR", "failed to load site theme")
		return
	}

	middleware.OK(c, gin.H{
		"theme":            setting.Theme,
		"available_themes": store.AvailableSiteThemes(),
		"updated_at":       setting.UpdatedAt,
	})
}

type updateThemeReq struct {
	Theme string `json:"theme"`
}

// UpdateTheme handles PUT /api/v1/admin/settings/theme.
func (h *SettingsHandler) UpdateTheme(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxSettingsPayloadBytes)
	var req updateThemeReq
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body")
		return
	}

	normalized := strings.ToLower(strings.TrimSpace(req.Theme))
	if !store.IsValidSiteTheme(normalized) {
		middleware.Error(c, http.StatusBadRequest, "INVALID_THEME", "theme must be 'default' or 'christmas'")
		return
	}

	updated, err := h.store.SetSiteTheme(c.Request.Context(), normalized)
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "DB_ERROR", "failed to update site theme")
		return
	}

	c.Header("Cache-Control", "no-store")
	middleware.OK(c, gin.H{
		"theme":            updated.Theme,
		"available_themes": store.AvailableSiteThemes(),
		"updated_at":       updated.UpdatedAt,
	})
}
