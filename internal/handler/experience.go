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

const maxExperiencePayloadBytes = 512 * 1024 // 512KB

var validExperienceCategories = map[string]struct{}{
	"work":      {},
	"education": {},
	"research":  {},
	"award":     {},
}

// ExperienceResponse is the wire representation returned by GET /api/v1/experiences and Admin CRUD.
type ExperienceResponse struct {
	ID           string   `json:"id"`
	Category     string   `json:"category"`
	Org          string   `json:"org"`
	OrgZh        string   `json:"org_zh"`
	OrgEn        string   `json:"org_en"`
	Role         string   `json:"role"`
	RoleZh       string   `json:"role_zh"`
	RoleEn       string   `json:"role_en"`
	Location     string   `json:"location"`
	LocationZh   string   `json:"location_zh"`
	LocationEn   string   `json:"location_en"`
	Lat          *float64 `json:"lat,omitempty"`
	Lng          *float64 `json:"lng,omitempty"`
	StartDate    string   `json:"start_date"`
	EndDate      string   `json:"end_date"`
	Summary      string   `json:"summary"`
	SummaryZh    string   `json:"summary_zh"`
	SummaryEn    string   `json:"summary_en"`
	Highlights   []string `json:"highlights"`
	HighlightsZh []string `json:"highlights_zh"`
	HighlightsEn []string `json:"highlights_en"`
	Tags         []string `json:"tags"`
	SortOrder    int      `json:"sort_order"`
	UpdatedAt    string   `json:"updated_at"`
}

// ExperienceHandler serves public read-only and JWT-protected admin experience endpoints.
type ExperienceHandler struct {
	store     *store.SQLiteStore
	jwtSecret string
}

// NewExperienceHandler constructs an ExperienceHandler.
func NewExperienceHandler(s *store.SQLiteStore, jwtSecret string) *ExperienceHandler {
	return &ExperienceHandler{
		store:     s,
		jwtSecret: strings.TrimSpace(jwtSecret),
	}
}

// RegisterRoutes mounts /experiences (public) and /admin/experiences* (JWT-protected) onto rg (e.g. /api/v1).
func (h *ExperienceHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.GET("/experiences", h.ListExperiences)

	admin := rg.Group("/admin")
	admin.Use(middleware.RequireAdminJWT(h.jwtSecret))
	{
		admin.POST("/experiences", h.CreateExperience)
		admin.PUT("/experiences/:id", h.UpdateExperience)
		admin.DELETE("/experiences/:id", h.DeleteExperience)
	}
}

// ListExperiences handles GET /api/v1/experiences?category=&lang=
func (h *ExperienceHandler) ListExperiences(c *gin.Context) {
	lang := resolveLang(c)
	category := strings.ToLower(strings.TrimSpace(c.Query("category")))

	records, err := h.store.ListExperiences(c.Request.Context(), category)
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to load experiences")
		return
	}

	result := make([]ExperienceResponse, 0, len(records))
	for _, rec := range records {
		result = append(result, toExperienceResponse(rec, lang))
	}

	middleware.OK(c, result, gin.H{"total": len(result)})
}

type adminExperiencePayload struct {
	ID           string    `json:"id"`
	Category     *string   `json:"category"`
	OrgZh        *string   `json:"org_zh"`
	OrgEn        *string   `json:"org_en"`
	RoleZh       *string   `json:"role_zh"`
	RoleEn       *string   `json:"role_en"`
	LocationZh   *string   `json:"location_zh"`
	LocationEn   *string   `json:"location_en"`
	Lat          *float64  `json:"lat"`
	Lng          *float64  `json:"lng"`
	StartDate    *string   `json:"start_date"`
	EndDate      *string   `json:"end_date"`
	SummaryZh    *string   `json:"summary_zh"`
	SummaryEn    *string   `json:"summary_en"`
	HighlightsZh *[]string `json:"highlights_zh"`
	HighlightsEn *[]string `json:"highlights_en"`
	Tags         *[]string `json:"tags"`
	SortOrder    *int      `json:"sort_order"`
}

// CreateExperience handles POST /api/v1/admin/experiences.
func (h *ExperienceHandler) CreateExperience(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxExperiencePayloadBytes)
	var req adminExperiencePayload
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body")
		return
	}

	id := strings.TrimSpace(req.ID)
	if !projectIDRe.MatchString(id) {
		middleware.Error(c, http.StatusBadRequest, "INVALID_EXPERIENCE_ID", "id must match ^[a-z0-9-]+$")
		return
	}

	cat := ""
	if req.Category != nil {
		cat = strings.ToLower(strings.TrimSpace(*req.Category))
	}
	if _, ok := validExperienceCategories[cat]; !ok {
		middleware.Error(c, http.StatusBadRequest, "INVALID_CATEGORY", "category must be one of: work, education, research, award")
		return
	}

	if err := validateExperienceCoords(req.Lat, req.Lng); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_LOCATION", err.Error())
		return
	}

	rec := store.ExperienceRecord{
		ID:           id,
		Category:     cat,
		EndDate:      "present",
		HighlightsZh: make([]string, 0),
		HighlightsEn: make([]string, 0),
		Tags:         make([]string, 0),
	}
	applyExperiencePayload(&rec, req)

	if strings.TrimSpace(rec.StartDate) == "" {
		middleware.Error(c, http.StatusBadRequest, "MISSING_START_DATE", "start_date is required")
		return
	}

	created, err := h.store.CreateExperience(c.Request.Context(), rec)
	if errors.Is(err, store.ErrConflict) {
		middleware.Error(c, http.StatusConflict, "EXPERIENCE_ALREADY_EXISTS", "experience id already exists")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to create experience")
		return
	}

	middleware.JSONSuccess(c, http.StatusCreated, toExperienceResponse(created, "zh"))
}

// UpdateExperience handles PUT /api/v1/admin/experiences/:id.
func (h *ExperienceHandler) UpdateExperience(c *gin.Context) {
	id := c.Param("id")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxExperiencePayloadBytes)
	var req adminExperiencePayload
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body")
		return
	}

	if req.Category != nil {
		cat := strings.ToLower(strings.TrimSpace(*req.Category))
		if _, ok := validExperienceCategories[cat]; !ok {
			middleware.Error(c, http.StatusBadRequest, "INVALID_CATEGORY", "category must be one of: work, education, research, award")
			return
		}
		req.Category = &cat
	}

	if err := validateExperienceCoords(req.Lat, req.Lng); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_LOCATION", err.Error())
		return
	}

	existing, err := h.store.GetExperience(c.Request.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		middleware.Error(c, http.StatusNotFound, "EXPERIENCE_NOT_FOUND", "experience not found")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to load experience")
		return
	}

	applyExperiencePayload(&existing, req)

	updated, err := h.store.UpdateExperience(c.Request.Context(), existing)
	if errors.Is(err, store.ErrNotFound) {
		middleware.Error(c, http.StatusNotFound, "EXPERIENCE_NOT_FOUND", "experience not found")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to update experience")
		return
	}

	middleware.OK(c, toExperienceResponse(updated, "zh"))
}

// DeleteExperience handles DELETE /api/v1/admin/experiences/:id.
func (h *ExperienceHandler) DeleteExperience(c *gin.Context) {
	id := c.Param("id")
	err := h.store.DeleteExperience(c.Request.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		middleware.Error(c, http.StatusNotFound, "EXPERIENCE_NOT_FOUND", "experience not found")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to delete experience")
		return
	}

	middleware.OK(c, gin.H{"deleted": id})
}

func validateExperienceCoords(lat, lng *float64) error {
	if (lat == nil) != (lng == nil) {
		return errors.New("lat and lng must both be provided or both omitted")
	}
	if lat != nil && (*lat < -90 || *lat > 90) {
		return errors.New("lat must be between -90 and 90")
	}
	if lng != nil && (*lng < -180 || *lng > 180) {
		return errors.New("lng must be between -180 and 180")
	}
	return nil
}

func applyExperiencePayload(dst *store.ExperienceRecord, p adminExperiencePayload) {
	if p.Category != nil {
		dst.Category = *p.Category
	}
	if p.OrgZh != nil {
		dst.OrgZh = *p.OrgZh
	}
	if p.OrgEn != nil {
		dst.OrgEn = *p.OrgEn
	}
	if p.RoleZh != nil {
		dst.RoleZh = *p.RoleZh
	}
	if p.RoleEn != nil {
		dst.RoleEn = *p.RoleEn
	}
	if p.LocationZh != nil {
		dst.LocationZh = *p.LocationZh
	}
	if p.LocationEn != nil {
		dst.LocationEn = *p.LocationEn
	}
	if p.Lat != nil && p.Lng != nil {
		dst.Lat = p.Lat
		dst.Lng = p.Lng
	}
	if p.StartDate != nil {
		dst.StartDate = strings.TrimSpace(*p.StartDate)
	}
	if p.EndDate != nil {
		dst.EndDate = strings.TrimSpace(*p.EndDate)
	}
	if p.SummaryZh != nil {
		dst.SummaryZh = *p.SummaryZh
	}
	if p.SummaryEn != nil {
		dst.SummaryEn = *p.SummaryEn
	}
	if p.HighlightsZh != nil {
		dst.HighlightsZh = *p.HighlightsZh
	}
	if p.HighlightsEn != nil {
		dst.HighlightsEn = *p.HighlightsEn
	}
	if p.Tags != nil {
		dst.Tags = *p.Tags
	}
	if p.SortOrder != nil {
		dst.SortOrder = *p.SortOrder
	}
}

func toExperienceResponse(rec store.ExperienceRecord, lang string) ExperienceResponse {
	hl := rec.HighlightsZh
	if lang == "en" && len(rec.HighlightsEn) > 0 {
		hl = rec.HighlightsEn
	} else if len(hl) == 0 && len(rec.HighlightsEn) > 0 {
		hl = rec.HighlightsEn
	}
	if hl == nil {
		hl = make([]string, 0)
	}

	return ExperienceResponse{
		ID:           rec.ID,
		Category:     rec.Category,
		Org:          pickLocale(rec.OrgZh, rec.OrgEn, lang),
		OrgZh:        rec.OrgZh,
		OrgEn:        rec.OrgEn,
		Role:         pickLocale(rec.RoleZh, rec.RoleEn, lang),
		RoleZh:       rec.RoleZh,
		RoleEn:       rec.RoleEn,
		Location:     pickLocale(rec.LocationZh, rec.LocationEn, lang),
		LocationZh:   rec.LocationZh,
		LocationEn:   rec.LocationEn,
		Lat:          rec.Lat,
		Lng:          rec.Lng,
		StartDate:    rec.StartDate,
		EndDate:      rec.EndDate,
		Summary:      pickLocale(rec.SummaryZh, rec.SummaryEn, lang),
		SummaryZh:    rec.SummaryZh,
		SummaryEn:    rec.SummaryEn,
		Highlights:   hl,
		HighlightsZh: rec.HighlightsZh,
		HighlightsEn: rec.HighlightsEn,
		Tags:         rec.Tags,
		SortOrder:    rec.SortOrder,
		UpdatedAt:    rec.UpdatedAt,
	}
}
