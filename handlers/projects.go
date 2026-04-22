package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"

	"github.com/gin-gonic/gin"
)

// ── Raw bilingual types (mirrors projects.json) ──────────────────────

type I18nString struct {
	Zh string `json:"zh"`
	En string `json:"en"`
}

type I18nPath struct {
	Zh string `json:"zh"`
	En string `json:"en"`
}

type MediaItem struct {
	Type string `json:"type"`
	URL  string `json:"url"`
}

type ExternalLink struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// ProjectRaw is the on-disk representation (bilingual fields as objects)
type ProjectRaw struct {
	ID            string        `json:"id"`
	Title         I18nString    `json:"title"`
	Subtitle      I18nString    `json:"subtitle"`
	Tags          []string      `json:"tags"`
	Cover         string        `json:"cover"`
	Description   I18nString    `json:"description"`
	ContentType   string        `json:"content_type"`
	ContentPath   I18nPath      `json:"content_path"`
	Media         []MediaItem   `json:"media"`
	ExternalLinks []ExternalLink `json:"external_links"`
	Featured      bool          `json:"featured"`
	Date          string        `json:"date"`
}

// ProjectResponse is the wire format sent to the frontend (flat, locale-resolved)
type ProjectResponse struct {
	ID            string        `json:"id"`
	Title         string        `json:"title"`
	Subtitle      string        `json:"subtitle"`
	Tags          []string      `json:"tags"`
	Cover         string        `json:"cover"`
	Description   string        `json:"description"`
	ContentType   string        `json:"content_type"`
	Media         []MediaItem   `json:"media"`
	ExternalLinks []ExternalLink `json:"external_links"`
	Featured      bool          `json:"featured"`
	Date          string        `json:"date"`
}

// ── Helpers ───────────────────────────────────────────────────────────

func loadProjectsRaw() ([]ProjectRaw, error) {
	f, err := os.Open(filepath.Join("data", "projects.json"))
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var projects []ProjectRaw
	if err := json.NewDecoder(f).Decode(&projects); err != nil {
		return nil, err
	}
	return projects, nil
}

func pick(s I18nString, lang string) string {
	if lang == "en" {
		return s.En
	}
	return s.Zh
}

func pickPath(p I18nPath, lang string) string {
	if lang == "en" {
		return p.En
	}
	return p.Zh
}

func resolveLocale(c *gin.Context) string {
	lang := c.Query("lang")
	if lang == "en" {
		return "en"
	}
	return "zh"
}

func toResponse(raw ProjectRaw, lang string) ProjectResponse {
	return ProjectResponse{
		ID:            raw.ID,
		Title:         pick(raw.Title, lang),
		Subtitle:      pick(raw.Subtitle, lang),
		Tags:          raw.Tags,
		Cover:         raw.Cover,
		Description:   pick(raw.Description, lang),
		ContentType:   raw.ContentType,
		Media:         raw.Media,
		ExternalLinks: raw.ExternalLinks,
		Featured:      raw.Featured,
		Date:          raw.Date,
	}
}

// ── Route handlers ────────────────────────────────────────────────────

// GET /api/projects?tag=AI&featured=true&lang=en
func GetProjects(c *gin.Context) {
	lang := resolveLocale(c)
	projects, err := loadProjectsRaw()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "cannot load projects"})
		return
	}

	// Optional filter by tag
	tag := c.Query("tag")
	var result []ProjectResponse
	for _, p := range projects {
		if tag != "" && tag != "All" {
			match := false
			for _, t := range p.Tags {
				if t == tag {
					match = true
					break
				}
			}
			if !match {
				continue
			}
		}
		result = append(result, toResponse(p, lang))
	}

	c.JSON(http.StatusOK, gin.H{"data": result, "total": len(result)})
}

// GET /api/projects/:id?lang=en
func GetProjectByID(c *gin.Context) {
	id := c.Param("id")
	lang := resolveLocale(c)
	projects, err := loadProjectsRaw()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "cannot load projects"})
		return
	}
	for _, p := range projects {
		if p.ID == id {
			c.JSON(http.StatusOK, toResponse(p, lang))
			return
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "project not found"})
}

// GET /api/projects/:id/content?lang=en  — returns raw Markdown
func GetProjectContent(c *gin.Context) {
	id := c.Param("id")
	lang := resolveLocale(c)
	projects, err := loadProjectsRaw()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "cannot load projects"})
		return
	}
	for _, p := range projects {
		if p.ID == id {
			path := pickPath(p.ContentPath, lang)
			if path == "" {
				c.JSON(http.StatusNotFound, gin.H{"error": "no content file"})
				return
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				// Fallback: try the other language
				fallbackLang := "zh"
				if lang == "zh" {
					fallbackLang = "en"
				}
				fallbackPath := pickPath(p.ContentPath, fallbackLang)
				raw, err = os.ReadFile(fallbackPath)
				if err != nil {
					c.JSON(http.StatusNotFound, gin.H{"error": fmt.Sprintf("content file not found: %s", path)})
					return
				}
			}
			c.Data(http.StatusOK, "text/markdown; charset=utf-8", raw)
			return
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "project not found"})
}
