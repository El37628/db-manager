package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/db-manager/db-manager/internal/observability"
	"github.com/gin-gonic/gin"
)

type admissionClass struct {
	slots    chan struct{}
	rejected atomic.Uint64
}

type AdmissionStats struct {
	InUse    int    `json:"in_use"`
	Limit    int    `json:"limit"`
	Rejected uint64 `json:"rejected"`
}

// Admission keeps long operations and expensive password verification from
// occupying the capacity reserved for status, cancellation, and session checks.
type Admission struct {
	requests  admissionClass
	streams   admissionClass
	passwords admissionClass
	control   admissionClass
	draining  atomic.Bool
}

func NewAdmission(requests, streams, passwords int) *Admission {
	return &Admission{
		requests:  admissionClass{slots: make(chan struct{}, requests)},
		streams:   admissionClass{slots: make(chan struct{}, streams)},
		passwords: admissionClass{slots: make(chan struct{}, passwords)},
		control:   admissionClass{slots: make(chan struct{}, 8)},
	}
}

func (a *Admission) Drain() { a.draining.Store(true) }

func (a *Admission) Stats() map[string]AdmissionStats {
	return map[string]AdmissionStats{
		"requests": a.requests.stats(), "streams": a.streams.stats(), "passwords": a.passwords.stats(), "control": a.control.stats(),
	}
}

func (a *admissionClass) stats() AdmissionStats {
	return AdmissionStats{InUse: len(a.slots), Limit: cap(a.slots), Rejected: a.rejected.Load()}
}

func (a *Admission) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		route := c.FullPath()
		if route == "/api/v1/health" {
			c.Next()
			return
		}
		if a.draining.Load() && route != "/api/v1/ready" {
			writeOverload(c, "The server is restarting. Try again shortly.")
			return
		}
		if route == "/api/v1/users" && c.Request.Method == http.MethodPost {
			a.passwords.withSlot(c)
			return
		}
		switch route {
		case "/api/v1/setup", "/api/v1/auth/login":
			a.passwords.withSlot(c)
		case "/api/v1/queries/:id/stream", "/api/v1/jobs/:id/events", "/api/v1/jobs/:id/download",
			"/api/v1/imports", "/api/v1/imports/preview":
			a.streams.withSlot(c)
		case "/api/v1/ready", "/api/v1/jobs/:id/cancel", "/api/v1/queries/:id/cancel", "/api/v1/auth/logout",
			"/api/v1/connections/:id/transactions/:txId/rollback":
			a.control.withSlot(c)
		default:
			a.requests.withSlot(c)
		}
	}
}

func (a *admissionClass) withSlot(c *gin.Context) {
	select {
	case a.slots <- struct{}{}:
		defer func() { <-a.slots }()
		c.Next()
	default:
		a.rejected.Add(1)
		writeOverload(c, "The server is busy. Try again shortly.")
	}
}

func writeOverload(c *gin.Context, message string) {
	c.Header("Retry-After", "1")
	WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, message)
}

func metricsMiddleware(m *observability.HTTPMetrics) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		if !strings.HasPrefix(c.Request.URL.Path, "/api/") && c.Request.URL.Path != "/api" {
			return
		}
		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		method := c.Request.Method
		switch method {
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPatch, http.MethodDelete, http.MethodOptions:
		default:
			method = "OTHER"
		}
		m.Observe(route, method, c.Writer.Status(), time.Since(start))
	}
}

type operationChecks struct {
	storage   ReadyChecker
	admission *Admission
}

func (o operationChecks) ready(c *gin.Context) {
	if o.admission != nil && o.admission.draining.Load() {
		writeOverload(c, "The server is restarting. Try again shortly.")
		return
	}
	if o.storage == nil {
		WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "storage checker is not configured")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()
	if err := o.storage.Ping(ctx); err != nil {
		WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "internal storage is unavailable")
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ready", "storage": "ok"})
}

func diagnosticsHandler(collect func(context.Context) (any, error)) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		result, err := collect(ctx)
		if errors.Is(err, context.DeadlineExceeded) {
			writeOverload(c, "Diagnostics are busy. Try again shortly.")
			return
		}
		if err != nil {
			WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "Diagnostics are unavailable.")
			return
		}
		c.JSON(http.StatusOK, result)
	}
}
