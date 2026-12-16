package httpapi

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// ErrorCode defines stable API error codes safe to expose to clients.
type ErrorCode string

const (
	ErrBadRequest            ErrorCode = "bad_request"
	ErrUnauthorized          ErrorCode = "unauthorized"
	ErrNotFound              ErrorCode = "not_found"
	ErrMethodNotAllowed      ErrorCode = "method_not_allowed"
	ErrConflict              ErrorCode = "conflict"
	ErrPayloadTooLarge       ErrorCode = "payload_too_large"
	ErrRateLimited           ErrorCode = "rate_limited"
	ErrPermissionDenied      ErrorCode = "permission_denied"
	ErrQueryTimeout          ErrorCode = "query_timeout"
	ErrResultLimit           ErrorCode = "result_limit"
	ErrStaleRow              ErrorCode = "stale_row"
	ErrUnsupportedFeature    ErrorCode = "unsupported_feature"
	ErrConnectionUnavailable ErrorCode = "connection_unavailable"
	ErrServiceUnavailable    ErrorCode = "service_unavailable"
	ErrInternal              ErrorCode = "internal_error"
)

// ErrorDetail is the structured body inside ErrorResponse.
type ErrorDetail struct {
	Code      ErrorCode `json:"code"`
	Message   string    `json:"message"`
	RequestID string    `json:"request_id"`
}

// ErrorResponse is the standard JSON envelope for all API error responses.
type ErrorResponse struct {
	Error ErrorDetail `json:"error"`
}

// WriteError emits a sanitized JSON error payload carrying the request correlation ID.
func WriteError(c *gin.Context, status int, code ErrorCode, message string) {
	reqID, _ := c.Get(ContextKeyRequestID)
	reqIDStr, _ := reqID.(string)
	c.AbortWithStatusJSON(status, ErrorResponse{
		Error: ErrorDetail{
			Code:      code,
			Message:   message,
			RequestID: reqIDStr,
		},
	})
}

// WriteJSONErrorOrMethodNotAllowed handles requests using unsupported methods.
func WriteMethodNotAllowed(c *gin.Context) {
	WriteError(c, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "HTTP method is not allowed for this endpoint")
}
