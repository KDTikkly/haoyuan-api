package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// SuccessResponse is the standard JSON envelope for successful API responses.
type SuccessResponse struct {
	Data any `json:"data"`
	Meta any `json:"meta,omitempty"`
}

// ErrorDetail carries a machine-readable error code and human-readable message.
type ErrorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// ErrorResponse is the standard JSON envelope for API errors.
type ErrorResponse struct {
	Error ErrorDetail `json:"error"`
}

// OK writes a 200 JSON response wrapped in the standard success envelope.
func OK(c *gin.Context, data any, meta ...any) {
	var m any
	if len(meta) > 0 {
		m = meta[0]
	}
	c.JSON(http.StatusOK, SuccessResponse{
		Data: data,
		Meta: m,
	})
}

// JSONSuccess writes a custom HTTP status JSON response wrapped in the standard success envelope.
func JSONSuccess(c *gin.Context, status int, data any, meta ...any) {
	var m any
	if len(meta) > 0 {
		m = meta[0]
	}
	c.JSON(status, SuccessResponse{
		Data: data,
		Meta: m,
	})
}

// Error writes a JSON error response wrapped in the standard error envelope.
func Error(c *gin.Context, status int, code, message string) {
	c.JSON(status, ErrorResponse{
		Error: ErrorDetail{
			Code:    code,
			Message: message,
		},
	})
}
