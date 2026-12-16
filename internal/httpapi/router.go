package httpapi

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

// ReadyChecker verifies internal storage readiness for /api/v1/ready.
type ReadyChecker interface {
	Ping(ctx context.Context) error
}

// RouterOptions configures the HTTP API router and embedded static SPA handler.
type RouterOptions struct {
	Logger         *slog.Logger
	ReadyChecker   ReadyChecker
	StaticFS       fs.FS
	Version        string
	MaxBodyBytes   int64
	TrustedProxies []string
	AllowedOrigin  string
}

// NewRouter constructs the configured Gin engine.
func NewRouter(opts RouterOptions) (*gin.Engine, error) {
	gin.SetMode(gin.ReleaseMode)

	r := gin.New()
	r.HandleMethodNotAllowed = true

	if err := r.SetTrustedProxies(opts.TrustedProxies); err != nil {
		return nil, err
	}

	r.Use(
		RequestIDMiddleware(),
		RecoveryMiddleware(opts.Logger),
		LoggingMiddleware(opts.Logger),
		SecurityHeadersMiddleware(),
		MethodAllowlistMiddleware(),
		BodyLimitMiddleware(opts.MaxBodyBytes),
		CORSMiddleware(opts.AllowedOrigin),
	)

	version := opts.Version
	if version == "" {
		version = "0.1.0"
	}

	v1 := r.Group("/api/v1")
	{
		v1.GET("/health", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"status":  "ok",
				"phase":   1,
				"version": version,
			})
		})

		v1.GET("/ready", func(c *gin.Context) {
			if opts.ReadyChecker == nil {
				WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "storage checker is not configured")
				return
			}
			ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
			defer cancel()

			if err := opts.ReadyChecker.Ping(ctx); err != nil {
				opts.Logger.WarnContext(c.Request.Context(), "readiness check failed", "error", err)
				WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "internal storage is unavailable")
				return
			}
			c.JSON(http.StatusOK, gin.H{
				"status":  "ready",
				"storage": "ok",
			})
		})
	}

	// API paths must never fall back to SPA index.html.
	spaHandler := NewSPAHandler(opts.StaticFS, opts.Logger)
	r.NoMethod(WriteMethodNotAllowed)
	r.NoRoute(func(c *gin.Context) {
		if c.Request.URL.Path == "/api" || strings.HasPrefix(c.Request.URL.Path, "/api/") {
			WriteError(c, http.StatusNotFound, ErrNotFound, "API endpoint not found")
			return
		}
		spaHandler(c)
	})

	return r, nil
}
