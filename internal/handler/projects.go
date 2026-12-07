package handler

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
	"portfolio/internal/store"
)

// LocationDTO represents optional geographic coordinates for a project.
type LocationDTO struct {
	Name string   `json:"name,omitempty"`
	Lat  *float64 `json:"lat,omitempty"`
	Lng  *float64 `json:"lng,omitempty"`
}

// ProjectResponse is the locale-resolved wire representation of a project.
type ProjectResponse struct {
	ID            string               `json:"id"`
	Title         string               `json:"title"`
	Subtitle      string               `json:"subtitle"`
	Tags          []string             `json:"tags"`
	Cover         string               `json:"cover"`
	Description   string               `json:"description"`
	ContentType   string               `json:"content_type"`
	Media         []store.MediaItem    `json:"media"`
	ExternalLinks []store.ExternalLink `json:"external_links"`
	Location      *LocationDTO         `json:"location,omitempty"`
	Featured      bool                 `json:"featured"`
	Date          string               `json:"date"`
}

// ProjectsHandler serves read-only project endpoints backed by SQLiteStore.
type ProjectsHandler struct {
	store *store.SQLiteStore
}

// NewProjectsHandler constructs a ProjectsHandler.
func NewProjectsHandler(s *store.SQLiteStore) *ProjectsHandler {
	return &ProjectsHandler{store: s}
}

// RegisterRoutes mounts project endpoints onto the given router group (e.g. /api/v1).
func (h *ProjectsHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/projects", h.ListProjects)
	rg.GET("/projects/:id", h.GetProjectByID)
	rg.GET("/projects/:id/content", h.GetProjectContent)
}

// ListProjects handles GET /api/v1/projects?tag=&featured=&lang=
func (h *ProjectsHandler) ListProjects(c *gin.Context) {
	lang := resolveLang(c)
	filter := store.ProjectFilter{
		Tag: strings.TrimSpace(c.Query("tag")),
	}

	if rawFeatured := strings.TrimSpace(c.Query("featured")); rawFeatured != "" {
		switch strings.ToLower(rawFeatured) {
		case "true", "1":
			v := true
			filter.Featured = &v
		case "false", "0":
			v := false
			filter.Featured = &v
		}
	}

	records, err := h.store.ListProjects(c.Request.Context(), filter)
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to load projects")
		return
	}

	result := make([]ProjectResponse, 0, len(records))
	for _, rec := range records {
		result = append(result, toProjectResponse(rec, lang))
	}

	middleware.OK(c, result, gin.H{"total": len(result)})
}

// GetProjectByID handles GET /api/v1/projects/:id?lang=
func (h *ProjectsHandler) GetProjectByID(c *gin.Context) {
	id := c.Param("id")
	lang := resolveLang(c)

	rec, err := h.store.GetProjectByID(c.Request.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		middleware.Error(c, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to load project")
		return
	}

	middleware.OK(c, toProjectResponse(rec, lang))
}

// GetProjectContent handles GET /api/v1/projects/:id/content?lang=
func (h *ProjectsHandler) GetProjectContent(c *gin.Context) {
	id := c.Param("id")
	lang := resolveLang(c)

	rec, err := h.store.GetProjectByID(c.Request.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		middleware.Error(c, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to load project content")
		return
	}

	var md string
	if lang == "en" {
		md = rec.ContentEn
		if strings.TrimSpace(md) == "" {
			md = rec.ContentZh
		}
	} else {
		md = rec.ContentZh
		if strings.TrimSpace(md) == "" {
			md = rec.ContentEn
		}
	}

	if strings.TrimSpace(md) == "" {
		middleware.Error(c, http.StatusNotFound, "CONTENT_NOT_FOUND", "project markdown content not found")
		return
	}

	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(md))
}

func resolveLang(c *gin.Context) string {
	if strings.ToLower(strings.TrimSpace(c.Query("lang"))) == "en" {
		return "en"
	}
	return "zh"
}

func pickLocale(zh, en, lang string) string {
	if lang == "en" {
		if strings.TrimSpace(en) != "" {
			return en
		}
		return zh
	}
	if strings.TrimSpace(zh) != "" {
		return zh
	}
	return en
}

func toProjectResponse(rec store.ProjectRecord, lang string) ProjectResponse {
	tags := rec.Tags
	if tags == nil {
		tags = make([]string, 0)
	}
	media := rec.Media
	if media == nil {
		media = make([]store.MediaItem, 0)
	}
	links := rec.ExternalLinks
	if links == nil {
		links = make([]store.ExternalLink, 0)
	}

	var loc *LocationDTO
	if rec.Lat != nil && rec.Lng != nil {
		loc = &LocationDTO{
			Name: rec.LocationName,
			Lat:  rec.Lat,
			Lng:  rec.Lng,
		}
	}

	return ProjectResponse{
		ID:            rec.ID,
		Title:         pickLocale(rec.TitleZh, rec.TitleEn, lang),
		Subtitle:      pickLocale(rec.SubtitleZh, rec.SubtitleEn, lang),
		Tags:          tags,
		Cover:         rec.CoverURL,
		Description:   pickLocale(rec.DescriptionZh, rec.DescriptionEn, lang),
		ContentType:   rec.ContentType,
		Media:         media,
		ExternalLinks: links,
		Location:      loc,
		Featured:      rec.Featured,
		Date:          rec.Date,
	}
}
