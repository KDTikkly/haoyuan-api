package handler

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"portfolio/internal/middleware"
	"portfolio/internal/service"
	"portfolio/internal/store"
)

const (
	maxAdminLoginBytes       = 4 * 1024        // 4KB
	maxGoogleAdminLoginBytes = 16 * 1024       // 16KB (Google ID token JWT + JSON wrapper)
	maxAdminProjectBytes     = 2 * 1024 * 1024 // 2MB (allows rich bilingual Markdown)
)

var projectIDRe = regexp.MustCompile(`^[a-z0-9-]+$`)

// AdminHandler manages admin login (bcrypt + Google ID Token + JWT), session verification, and protected project CRUD endpoints.
type AdminHandler struct {
	store               *store.SQLiteStore
	username            string
	passwordHash        string
	jwtSecret           string
	loginLimiter        *middleware.RateLimiter
	googleClientID      string
	allowedGoogleEmails map[string]struct{}
	googleVerifier      service.GoogleTokenVerifier
	googleLoginLimiter  *middleware.RateLimiter
	now                 func() time.Time
}

// NewAdminHandler constructs an AdminHandler.
func NewAdminHandler(s *store.SQLiteStore, username, passwordHash, jwtSecret string, loginLimiter *middleware.RateLimiter) *AdminHandler {
	u := strings.TrimSpace(username)
	if u == "" {
		u = "haoyuan"
	}
	return &AdminHandler{
		store:        s,
		username:     u,
		passwordHash: strings.TrimSpace(passwordHash),
		jwtSecret:    strings.TrimSpace(jwtSecret),
		loginLimiter: loginLimiter,
		now:          time.Now,
	}
}

// WithGoogleAuth configures Google ID Token login with an exact-match email whitelist and dedicated rate limiter.
func (h *AdminHandler) WithGoogleAuth(
	clientID string,
	allowedEmails []string,
	verifier service.GoogleTokenVerifier,
	limiter *middleware.RateLimiter,
) *AdminHandler {
	h.googleClientID = strings.TrimSpace(clientID)
	h.googleVerifier = verifier
	h.googleLoginLimiter = limiter
	h.allowedGoogleEmails = make(map[string]struct{}, len(allowedEmails))
	for _, raw := range allowedEmails {
		normalized := strings.ToLower(strings.TrimSpace(raw))
		if normalized != "" {
			h.allowedGoogleEmails[normalized] = struct{}{}
		}
	}
	return h
}

// RegisterRoutes mounts /admin/login, /admin/google-login, /admin/me, and JWT-protected /admin/projects CRUD onto rg (e.g. /api/v1).
func (h *AdminHandler) RegisterRoutes(rg *gin.RouterGroup) {
	admin := rg.Group("/admin")
	{
		if h.loginLimiter != nil {
			admin.POST("/login", h.loginLimiter.Middleware(), h.Login)
		} else {
			admin.POST("/login", h.Login)
		}

		if h.googleLoginLimiter != nil {
			admin.POST("/google-login", h.googleLoginLimiter.Middleware(), h.GoogleLogin)
		} else {
			admin.POST("/google-login", h.GoogleLogin)
		}

		protected := admin.Group("")
		protected.Use(middleware.RequireAdminJWT(h.jwtSecret))
		{
			protected.GET("/me", h.Me)
			protected.POST("/projects", h.CreateProject)
			protected.PUT("/projects/:id", h.UpdateProject)
			protected.DELETE("/projects/:id", h.DeleteProject)
		}
	}
}

func (h *AdminHandler) isConfigured() bool {
	return h.passwordHash != "" && len(h.jwtSecret) >= middleware.MinJWTSecretLen
}

func (h *AdminHandler) isGoogleConfigured() bool {
	return h.googleClientID != "" &&
		len(h.jwtSecret) >= middleware.MinJWTSecretLen &&
		h.googleVerifier != nil
}

func (h *AdminHandler) isAllowedGoogleEmail(email string) bool {
	normalized := strings.ToLower(strings.TrimSpace(email))
	if normalized == "" || len(h.allowedGoogleEmails) == 0 {
		return false
	}
	_, ok := h.allowedGoogleEmails[normalized]
	return ok
}

type adminLoginReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type adminGoogleLoginReq struct {
	Credential string `json:"credential"`
}

// Login handles POST /api/v1/admin/login.
func (h *AdminHandler) Login(c *gin.Context) {
	if !h.isConfigured() {
		middleware.Error(c, http.StatusServiceUnavailable, "ADMIN_NOT_CONFIGURED", "admin authentication is not configured")
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAdminLoginBytes)
	var req adminLoginReq
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body")
		return
	}

	if u := strings.TrimSpace(req.Username); u != "" {
		if subtle.ConstantTimeCompare([]byte(u), []byte(h.username)) != 1 {
			middleware.Error(c, http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid admin credentials")
			return
		}
	}

	if req.Password == "" || bcrypt.CompareHashAndPassword([]byte(h.passwordHash), []byte(req.Password)) != nil {
		middleware.Error(c, http.StatusUnauthorized, "INVALID_CREDENTIALS", "invalid admin credentials")
		return
	}

	token, expiresIn, err := middleware.IssueAdminJWT(h.jwtSecret, h.username, h.now())
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "TOKEN_ISSUE_FAILED", "failed to issue admin token")
		return
	}

	middleware.OK(c, gin.H{
		"token":      token,
		"username":   h.username,
		"expires_in": expiresIn,
	})
}

// GoogleLogin handles POST /api/v1/admin/google-login.
func (h *AdminHandler) GoogleLogin(c *gin.Context) {
	if !h.isGoogleConfigured() {
		middleware.Error(c, http.StatusServiceUnavailable, "GOOGLE_AUTH_NOT_CONFIGURED", "google admin authentication is not configured")
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxGoogleAdminLoginBytes)
	var req adminGoogleLoginReq
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body")
		return
	}

	credential := strings.TrimSpace(req.Credential)
	if credential == "" {
		middleware.Error(c, http.StatusBadRequest, "MISSING_CREDENTIAL", "credential is required")
		return
	}

	identity, err := h.googleVerifier.Verify(c.Request.Context(), credential)
	if err != nil || identity == nil || !identity.EmailVerified {
		middleware.Error(c, http.StatusUnauthorized, "INVALID_GOOGLE_TOKEN", "invalid or unverified google credential")
		return
	}

	email := strings.ToLower(strings.TrimSpace(identity.Email))
	if email == "" {
		middleware.Error(c, http.StatusUnauthorized, "INVALID_GOOGLE_TOKEN", "invalid or unverified google credential")
		return
	}

	if !h.isAllowedGoogleEmail(email) {
		middleware.Error(c, http.StatusForbidden, "ADMIN_FORBIDDEN", "account does not have administrator privileges")
		return
	}

	token, expiresIn, err := middleware.IssueAdminJWT(h.jwtSecret, email, h.now())
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "TOKEN_ISSUE_FAILED", "failed to issue admin token")
		return
	}

	middleware.OK(c, gin.H{
		"token":      token,
		"expires_in": expiresIn,
		"username":   email,
		"provider":   "google",
	})
}

// Me handles GET /api/v1/admin/me to verify and restore active developer sessions.
func (h *AdminHandler) Me(c *gin.Context) {
	username, _ := c.Get("admin_subject")
	expiresAt, _ := c.Get("admin_expires_at")

	middleware.OK(c, gin.H{
		"authenticated": true,
		"username":      username,
		"expires_at":    expiresAt,
	})
}

type adminProjectPayload struct {
	ID            string               `json:"id"`
	TitleZh       *string              `json:"title_zh"`
	TitleEn       *string              `json:"title_en"`
	SubtitleZh    *string              `json:"subtitle_zh"`
	SubtitleEn    *string              `json:"subtitle_en"`
	DescriptionZh *string              `json:"description_zh"`
	DescriptionEn *string              `json:"description_en"`
	Tags          *[]string            `json:"tags"`
	CoverURL      *string              `json:"cover_url"`
	ContentType   *string              `json:"content_type"`
	Media         *[]store.MediaItem   `json:"media"`
	ExternalLinks *[]store.ExternalLink `json:"external_links"`
	Location      *LocationDTO         `json:"location"`
	Featured      *bool                `json:"featured"`
	SortOrder     *int                 `json:"sort_order"`
	Date          *string              `json:"date"`
	ContentZh     *string              `json:"content_zh"`
	ContentEn     *string              `json:"content_en"`
}

// AdminProjectDTO returns full bilingual + content fields for admin management.
type AdminProjectDTO struct {
	ID            string               `json:"id"`
	TitleZh       string               `json:"title_zh"`
	TitleEn       string               `json:"title_en"`
	SubtitleZh    string               `json:"subtitle_zh"`
	SubtitleEn    string               `json:"subtitle_en"`
	DescriptionZh string               `json:"description_zh"`
	DescriptionEn string               `json:"description_en"`
	Tags          []string             `json:"tags"`
	CoverURL      string               `json:"cover_url"`
	ContentType   string               `json:"content_type"`
	Media         []store.MediaItem    `json:"media"`
	ExternalLinks []store.ExternalLink `json:"external_links"`
	Location      *LocationDTO         `json:"location,omitempty"`
	Featured      bool                 `json:"featured"`
	SortOrder     int                  `json:"sort_order"`
	Date          string               `json:"date"`
	ContentZh     string               `json:"content_zh"`
	ContentEn     string               `json:"content_en"`
	UpdatedAt     string               `json:"updated_at"`
}

// CreateProject handles POST /api/v1/admin/projects.
func (h *AdminHandler) CreateProject(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAdminProjectBytes)
	var req adminProjectPayload
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			middleware.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "project payload exceeds 2MB limit")
			return
		}
		middleware.Error(c, http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body")
		return
	}

	id := strings.TrimSpace(req.ID)
	if !projectIDRe.MatchString(id) {
		middleware.Error(c, http.StatusBadRequest, "INVALID_PROJECT_ID", "id must match ^[a-z0-9-]+$")
		return
	}

	if err := validateLocation(req.Location); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_LOCATION", err.Error())
		return
	}

	rec := store.ProjectRecord{
		ID:            id,
		Tags:          make([]string, 0),
		Media:         make([]store.MediaItem, 0),
		ExternalLinks: make([]store.ExternalLink, 0),
		ContentType:   "markdown",
	}
	applyAdminPayload(&rec, req)

	if strings.TrimSpace(rec.TitleZh) == "" && strings.TrimSpace(rec.TitleEn) == "" {
		middleware.Error(c, http.StatusBadRequest, "MISSING_TITLE", "title_zh or title_en is required")
		return
	}

	created, err := h.store.CreateProject(c.Request.Context(), rec)
	if errors.Is(err, store.ErrConflict) {
		middleware.Error(c, http.StatusConflict, "PROJECT_ALREADY_EXISTS", "project id already exists")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to create project")
		return
	}

	middleware.JSONSuccess(c, http.StatusCreated, toAdminProjectDTO(created))
}

// UpdateProject handles PUT /api/v1/admin/projects/:id.
func (h *AdminHandler) UpdateProject(c *gin.Context) {
	id := c.Param("id")
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxAdminProjectBytes)

	var req adminProjectPayload
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			middleware.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "project payload exceeds 2MB limit")
			return
		}
		middleware.Error(c, http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body")
		return
	}

	if err := validateLocation(req.Location); err != nil {
		middleware.Error(c, http.StatusBadRequest, "INVALID_LOCATION", err.Error())
		return
	}

	existing, err := h.store.GetProjectByID(c.Request.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		middleware.Error(c, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to load project")
		return
	}

	applyAdminPayload(&existing, req)

	updated, err := h.store.UpdateProject(c.Request.Context(), existing)
	if errors.Is(err, store.ErrNotFound) {
		middleware.Error(c, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to update project")
		return
	}

	middleware.OK(c, toAdminProjectDTO(updated))
}

// DeleteProject handles DELETE /api/v1/admin/projects/:id.
func (h *AdminHandler) DeleteProject(c *gin.Context) {
	id := c.Param("id")
	err := h.store.DeleteProject(c.Request.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		middleware.Error(c, http.StatusNotFound, "PROJECT_NOT_FOUND", "project not found")
		return
	}
	if err != nil {
		middleware.Error(c, http.StatusInternalServerError, "INTERNAL_ERROR", "failed to delete project")
		return
	}

	middleware.OK(c, gin.H{"deleted": id})
}

func validateLocation(loc *LocationDTO) error {
	if loc == nil {
		return nil
	}
	if (loc.Lat == nil) != (loc.Lng == nil) {
		return errors.New("lat and lng must both be provided or both omitted")
	}
	if loc.Lat != nil && (*loc.Lat < -90 || *loc.Lat > 90) {
		return errors.New("lat must be between -90 and 90")
	}
	if loc.Lng != nil && (*loc.Lng < -180 || *loc.Lng > 180) {
		return errors.New("lng must be between -180 and 180")
	}
	return nil
}

func applyAdminPayload(dst *store.ProjectRecord, p adminProjectPayload) {
	if p.TitleZh != nil {
		dst.TitleZh = *p.TitleZh
	}
	if p.TitleEn != nil {
		dst.TitleEn = *p.TitleEn
	}
	if p.SubtitleZh != nil {
		dst.SubtitleZh = *p.SubtitleZh
	}
	if p.SubtitleEn != nil {
		dst.SubtitleEn = *p.SubtitleEn
	}
	if p.DescriptionZh != nil {
		dst.DescriptionZh = *p.DescriptionZh
	}
	if p.DescriptionEn != nil {
		dst.DescriptionEn = *p.DescriptionEn
	}
	if p.Tags != nil {
		dst.Tags = *p.Tags
	}
	if p.CoverURL != nil {
		dst.CoverURL = *p.CoverURL
	}
	if p.ContentType != nil && strings.TrimSpace(*p.ContentType) != "" {
		dst.ContentType = *p.ContentType
	}
	if p.Media != nil {
		dst.Media = *p.Media
	}
	if p.ExternalLinks != nil {
		dst.ExternalLinks = *p.ExternalLinks
	}
	if p.Location != nil {
		dst.LocationName = p.Location.Name
		dst.Lat = p.Location.Lat
		dst.Lng = p.Location.Lng
	}
	if p.Featured != nil {
		dst.Featured = *p.Featured
	}
	if p.SortOrder != nil {
		dst.SortOrder = *p.SortOrder
	}
	if p.Date != nil {
		dst.Date = *p.Date
	}
	if p.ContentZh != nil {
		dst.ContentZh = *p.ContentZh
	}
	if p.ContentEn != nil {
		dst.ContentEn = *p.ContentEn
	}
}

func toAdminProjectDTO(rec store.ProjectRecord) AdminProjectDTO {
	var loc *LocationDTO
	if rec.Lat != nil && rec.Lng != nil {
		loc = &LocationDTO{
			Name: rec.LocationName,
			Lat:  rec.Lat,
			Lng:  rec.Lng,
		}
	}
	return AdminProjectDTO{
		ID:            rec.ID,
		TitleZh:       rec.TitleZh,
		TitleEn:       rec.TitleEn,
		SubtitleZh:    rec.SubtitleZh,
		SubtitleEn:    rec.SubtitleEn,
		DescriptionZh: rec.DescriptionZh,
		DescriptionEn: rec.DescriptionEn,
		Tags:          rec.Tags,
		CoverURL:      rec.CoverURL,
		ContentType:   rec.ContentType,
		Media:         rec.Media,
		ExternalLinks: rec.ExternalLinks,
		Location:      loc,
		Featured:      rec.Featured,
		SortOrder:     rec.SortOrder,
		Date:          rec.Date,
		ContentZh:     rec.ContentZh,
		ContentEn:     rec.ContentEn,
		UpdatedAt:     rec.UpdatedAt,
	}
}
