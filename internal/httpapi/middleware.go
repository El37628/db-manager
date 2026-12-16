package httpapi

import (
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/observability"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	// ContextKeyRequestID stores the request correlation ID on Gin context.
	ContextKeyRequestID = "request_id"
	// HeaderRequestID is the HTTP header carrying the request correlation ID.
	HeaderRequestID = "X-Request-ID"
)

var validRequestIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

const strictCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// RequestIDMiddleware attaches or generates a validated request correlation ID.
func RequestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		reqID := strings.TrimSpace(c.GetHeader(HeaderRequestID))
		if !validRequestIDPattern.MatchString(reqID) {
			reqID = uuid.NewString()
		}
		c.Set(ContextKeyRequestID, reqID)
		c.Writer.Header().Set(HeaderRequestID, reqID)
		c.Request = c.Request.WithContext(observability.WithRequestID(c.Request.Context(), reqID))
		c.Next()
	}
}

// RecoveryMiddleware catches panics without exposing internal stack traces to callers.
func RecoveryMiddleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if rec := recover(); rec != nil {
				reqID, _ := c.Get(ContextKeyRequestID)
				logger.ErrorContext(c.Request.Context(), "http panic recovered",
					"request_id", reqID,
					"method", c.Request.Method,
					"path", c.Request.URL.Path,
					"panic", rec,
				)
				if !c.Writer.Written() {
					WriteError(c, http.StatusInternalServerError, ErrInternal, "internal server error")
				} else {
					c.Abort()
				}
			}
		}()
		c.Next()
	}
}

// LoggingMiddleware emits structured access logs for every HTTP request.
func LoggingMiddleware(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		reqID, _ := c.Get(ContextKeyRequestID)
		logger.InfoContext(c.Request.Context(), "http request",
			"request_id", reqID,
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", c.Writer.Status(),
			"duration_ms", time.Since(start).Milliseconds(),
			"bytes", c.Writer.Size(),
		)
	}
}

// SecurityHeadersMiddleware applies baseline defense-in-depth HTTP response headers.
func SecurityHeadersMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("Content-Security-Policy", strictCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")

		if strings.HasPrefix(c.Request.URL.Path, "/api/") || c.Request.URL.Path == "/api" {
			h.Set("Cache-Control", "no-store")
		}
		c.Next()
	}
}

// MethodAllowlistMiddleware rejects unexpected HTTP methods such as TRACE or CONNECT.
func MethodAllowlistMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPatch, http.MethodDelete, http.MethodOptions:
			c.Next()
		default:
			WriteMethodNotAllowed(c)
		}
	}
}

// BodyLimitMiddleware caps incoming request bodies to prevent unbounded memory consumption.
func BodyLimitMiddleware(maxBytes, jobUploadBytes int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		limit := maxBytes
		if jobUploadBytes > 0 && c.Request.Method == http.MethodPost &&
			(c.Request.URL.Path == "/api/v1/imports" || c.Request.URL.Path == "/api/v1/imports/preview") {
			limit = jobUploadBytes + importMultipartExtra
		}
		if limit > 0 && c.Request.Body != nil {
			if c.Request.ContentLength > limit {
				WriteError(c, http.StatusRequestEntityTooLarge, ErrPayloadTooLarge, "request body exceeds maximum allowed size")
				return
			}
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}

// CORSMiddleware permits cross-origin browser requests strictly from one configured origin.
func CORSMiddleware(allowedOrigin string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if allowedOrigin == "" {
			if c.Request.Method == http.MethodOptions {
				WriteError(c, http.StatusMethodNotAllowed, ErrMethodNotAllowed, "preflight requests are not enabled")
				return
			}
			c.Next()
			return
		}

		origin := c.GetHeader("Origin")
		if origin == allowedOrigin {
			h := c.Writer.Header()
			h.Set("Access-Control-Allow-Origin", allowedOrigin)
			h.Set("Vary", "Origin")
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type, X-CSRF-Token, X-Request-ID")
		}

		if c.Request.Method == http.MethodOptions {
			if origin != allowedOrigin {
				WriteError(c, http.StatusForbidden, ErrPermissionDenied, "origin not allowed")
				return
			}
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// TODO(security): Phase 2 must add Argon2id user authentication, server-side sessions
// using __Host- HttpOnly Secure SameSite=Lax cookies, CSRF synchronizer/double-submit
// verification on state-changing requests, and per-route rate limiting before exposing
// any non-health endpoints.
