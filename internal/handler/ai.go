package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
	"portfolio/internal/service"
)

const (
	maxChatBodyBytes   = 256 * 1024      // 256KB
	maxVisionBodyBytes = 4 * 1024 * 1024 // 4MB
)

// AIHandler serves POST /api/v1/ai/chat (SSE) and POST /api/v1/ai/vision.
type AIHandler struct {
	svc           *service.AIService
	chatLimiter   *middleware.RateLimiter
	visionLimiter *middleware.RateLimiter
}

// NewAIHandler constructs an AIHandler with dedicated per-endpoint rate limiters.
func NewAIHandler(svc *service.AIService, chatLimiter, visionLimiter *middleware.RateLimiter) *AIHandler {
	return &AIHandler{
		svc:           svc,
		chatLimiter:   chatLimiter,
		visionLimiter: visionLimiter,
	}
}

// RegisterRoutes mounts AI routes onto the given router group (e.g. /api/v1).
func (h *AIHandler) RegisterRoutes(rg *gin.RouterGroup) {
	ai := rg.Group("/ai")
	{
		if h.chatLimiter != nil {
			ai.POST("/chat", h.chatLimiter.Middleware(), h.Chat)
		} else {
			ai.POST("/chat", h.Chat)
		}

		if h.visionLimiter != nil {
			ai.POST("/vision", h.visionLimiter.Middleware(), h.Vision)
		} else {
			ai.POST("/vision", h.Vision)
		}
	}
}

// Chat handles POST /api/v1/ai/chat with SSE streaming.
func (h *AIHandler) Chat(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxChatBodyBytes)

	var req service.ChatRequest
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			middleware.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "chat request body exceeds 256KB limit")
			return
		}
		middleware.Error(c, http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body")
		return
	}

	if _, err := service.BuildChatContents(req); err != nil {
		middleware.Error(c, http.StatusBadRequest, "EMPTY_MESSAGE", "message or messages is required")
		return
	}

	if !h.svc.HasGeminiKey() {
		middleware.Error(c, http.StatusServiceUnavailable, "AI_NOT_CONFIGURED", "AI chat provider is not configured")
		return
	}

	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		middleware.Error(c, http.StatusInternalServerError, "STREAMING_UNSUPPORTED", "streaming unsupported by response writer")
		return
	}

	c.Header("Content-Type", "text/event-stream; charset=utf-8")
	c.Header("Cache-Control", "no-cache, no-transform")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Status(http.StatusOK)
	flusher.Flush()

	writeSSE := func(payload any) error {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(c.Writer, "data: %s\n\n", b); err != nil {
			return err
		}
		flusher.Flush()
		return nil
	}

	err := h.svc.StreamChat(c.Request.Context(), req, func(text string) error {
		return writeSSE(map[string]string{"text": text})
	})

	if err != nil && !errors.Is(err, context.Canceled) {
		code, msg := mapAIErrorCode(err)
		_ = writeSSE(map[string]string{"error": msg, "code": code})
	}

	_, _ = fmt.Fprint(c.Writer, "data: [DONE]\n\n")
	flusher.Flush()
}

type visionRequest struct {
	Image string `json:"image"`
	Model string `json:"model"`
}

// Vision handles POST /api/v1/ai/vision with strict 4MB body limit and multi-model routing.
func (h *AIHandler) Vision(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxVisionBodyBytes)

	var req visionRequest
	if err := json.NewDecoder(c.Request.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			middleware.Error(c, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "vision image exceeds 4MB limit")
			return
		}
		middleware.Error(c, http.StatusBadRequest, "INVALID_JSON", "invalid JSON request body")
		return
	}

	res, err := h.svc.AnalyzeVision(c.Request.Context(), req.Image, req.Model)
	if err != nil {
		writeVisionError(c, err)
		return
	}

	middleware.OK(c, res)
}

func mapAIErrorCode(err error) (string, string) {
	switch {
	case errors.Is(err, service.ErrAITimeout):
		return "TIMEOUT", "AI response timed out, please try again later"
	case errors.Is(err, service.ErrAIRateLimit):
		return "OVER_QUOTA", "AI provider rate limit or quota exceeded"
	case errors.Is(err, service.ErrAIAuth):
		return "AUTH_ERROR", "AI provider authentication failed"
	default:
		return "GENERATION_ERROR", "failed to generate AI response"
	}
}

func writeVisionError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, service.ErrInvalidImage):
		middleware.Error(c, http.StatusBadRequest, "INVALID_IMAGE", "image must be a valid base64 data URL")
	case errors.Is(err, service.ErrInvalidModel):
		middleware.Error(c, http.StatusBadRequest, "UNSUPPORTED_MODEL", "unsupported vision model")
	case errors.Is(err, service.ErrAINotConfigured):
		middleware.Error(c, http.StatusServiceUnavailable, "AI_NOT_CONFIGURED", "requested AI provider is not configured")
	case errors.Is(err, service.ErrAIRateLimit):
		middleware.Error(c, http.StatusTooManyRequests, "OVER_QUOTA", "AI provider rate limit exceeded")
	case errors.Is(err, service.ErrAIAuth):
		middleware.Error(c, http.StatusBadGateway, "AUTH_ERROR", "AI provider authentication failed")
	case errors.Is(err, service.ErrAITimeout):
		middleware.Error(c, http.StatusGatewayTimeout, "TIMEOUT", "AI vision request timed out")
	default:
		middleware.Error(c, http.StatusBadGateway, "AI_UPSTREAM_ERROR", "failed to reach upstream AI provider")
	}
}
