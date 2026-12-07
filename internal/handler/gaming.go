package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
	"portfolio/internal/store"
)

// GamingHandler serves read-only gaming profile and review endpoints.
type GamingHandler struct {
	store *store.SQLiteStore
}

// NewGamingHandler constructs a GamingHandler.
func NewGamingHandler(s *store.SQLiteStore) *GamingHandler {
	return &GamingHandler{store: s}
}

// RegisterRoutes mounts gaming endpoints onto the given router group (e.g. /api/v1).
func (h *GamingHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/gaming", h.ListGaming)
	rg.GET("/gaming/:id/review", h.GetGamingReview)
}

// ListGaming handles GET /api/v1/gaming
func (h *GamingHandler) ListGaming(c *gin.Context) {
	records, err := h.store.ListGamingProfiles(c.Request.Context())
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to load gaming profiles")
		return
	}

	items := make([]json.RawMessage, 0, len(records))
	for _, rec := range records {
		items = append(items, rec.Payload)
	}

	middleware.OK(c, items, gin.H{"total": len(items)})
}

// GetGamingReview handles GET /api/v1/gaming/:id/review
func (h *GamingHandler) GetGamingReview(c *gin.Context) {
	id := c.Param("id")

	rec, err := h.store.GetGamingProfileByID(c.Request.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		middleware.Error(c, http.StatusNotFound, "GAMING_PROFILE_NOT_FOUND", "gaming profile not found")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to load gaming review")
		return
	}

	if strings.TrimSpace(rec.ReviewMD) == "" {
		middleware.Error(c, http.StatusNotFound, "REVIEW_NOT_FOUND", "gaming review markdown not found")
		return
	}

	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(rec.ReviewMD))
}
