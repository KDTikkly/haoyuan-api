package handler

import (
	"strings"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
)

// GeoHandler serves GET /api/v1/geo for search engine region detection.
type GeoHandler struct{}

// NewGeoHandler constructs a GeoHandler.
func NewGeoHandler() *GeoHandler {
	return &GeoHandler{}
}

// RegisterRoutes mounts geo endpoint onto the given router group (e.g. /api/v1).
func (h *GeoHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/geo", h.GetGeo)
}

// GetGeo handles GET /api/v1/geo.
func (h *GeoHandler) GetGeo(c *gin.Context) {
	c.Header("Cache-Control", "public, max-age=3600")

	country := strings.ToUpper(strings.TrimSpace(c.GetHeader("CF-IPCountry")))
	if country == "" {
		country = strings.ToUpper(strings.TrimSpace(c.GetHeader("X-Country-Code")))
	}

	engine := "google"
	if country == "CN" {
		engine = "edge"
	}
	if country == "" {
		country = "unknown"
	}

	middleware.OK(c, gin.H{
		"engine":  engine,
		"country": country,
	})
}
