package httpapi

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/auth"
	"github.com/db-manager/db-manager/internal/browse"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/jobs"
	"github.com/db-manager/db-manager/internal/mutate"
	"github.com/db-manager/db-manager/internal/observability"
	"github.com/db-manager/db-manager/internal/query"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/gin-gonic/gin"
)

// ReadyChecker verifies internal storage readiness for /api/v1/ready.
type ReadyChecker interface {
	Ping(ctx context.Context) error
}

// RouterOptions configures the HTTP API router and embedded static SPA handler.
type RouterOptions struct {
	Logger             *slog.Logger
	ReadyChecker       ReadyChecker
	StaticFS           fs.FS
	Version            string
	MaxBodyBytes       int64
	TrustedProxies     []string
	AllowedOrigin      string
	AuthService        *auth.Service
	ConnectionsService *connections.Service
	PoolRegistry       *connections.PoolRegistry
	SchemaService      *schema.Service
	BrowseService      *browse.Service
	QueryService       *query.Service
	MutateService      *mutate.Service
	JobService         *jobs.Service
	AuditRecorder      *audit.Recorder
	CookiePolicy       CookiePolicy
	RateLimiter        *auth.IPRateLimiter
	Admission          *Admission
	Metrics            *observability.HTTPMetrics
	Diagnostics        func(context.Context) (any, error)
}

// NewRouter constructs the configured Gin engine.
func NewRouter(opts RouterOptions) (*gin.Engine, error) {
	gin.SetMode(gin.ReleaseMode)

	r := gin.New()
	r.HandleMethodNotAllowed = true

	r.RemoteIPHeaders = []string{"X-Forwarded-For"}
	if err := r.SetTrustedProxies(opts.TrustedProxies); err != nil {
		return nil, err
	}

	r.TrustedPlatform = ""

	var uploadLimit int64
	if opts.JobService != nil {
		uploadLimit = opts.JobService.UploadLimit()
	}

	if opts.Metrics != nil {
		r.Use(metricsMiddleware(opts.Metrics))
	}
	r.Use(
		RequestIDMiddleware(),
		RecoveryMiddleware(opts.Logger),
		LoggingMiddleware(opts.Logger),
		SecurityHeadersMiddleware(),
		MethodAllowlistMiddleware(),
		BodyLimitMiddleware(opts.MaxBodyBytes, uploadLimit),
		CORSMiddleware(opts.AllowedOrigin),
	)

	version := opts.Version
	if version == "" {
		version = "1.0.0-rc.1"
	}

	deps := &phase2Deps{
		authSvc:   opts.AuthService,
		connSvc:   opts.ConnectionsService,
		poolReg:   opts.PoolRegistry,
		schemaSvc: opts.SchemaService,
		browseSvc: opts.BrowseService,
		querySvc:  opts.QueryService,
		mutateSvc: opts.MutateService,
		jobSvc:    opts.JobService,
		auditRec:  opts.AuditRecorder,
		cookies:   opts.CookiePolicy,
	}

	v1 := r.Group("/api/v1")
	v1.Use(RateLimitMiddleware(opts.RateLimiter))
	if opts.Admission != nil {
		v1.Use(opts.Admission.Middleware())
	}
	{
		v1.GET("/health", func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{
				"status":  "ok",
				"phase":   8,
				"version": version,
			})
		})

		checks := operationChecks{storage: opts.ReadyChecker, admission: opts.Admission}
		v1.GET("/ready", checks.ready)

		// Phase 2 authentication lifecycle (unauthenticated bootstrap/login protected by pre-auth CSRF + throttling).
		if opts.AuthService != nil {
			v1.GET("/auth/status", deps.handleAuthStatus)
			v1.GET("/auth/csrf", deps.handleAuthCSRF)
			if opts.ConnectionsService == nil || !opts.ConnectionsService.DatabaseLoginEnabled() {
				v1.POST("/setup", RequirePreAuthCSRF(opts.CookiePolicy), deps.handleSetup)
			}
			v1.POST("/auth/login", RequirePreAuthCSRF(opts.CookiePolicy), deps.handleLogin)

			authed := v1.Group("")
			authed.Use(RequireAuth(opts.AuthService, opts.CookiePolicy))
			{
				authed.POST("/auth/logout", deps.handleLogout)
				authed.GET("/auth/me", deps.handleMe)

				if opts.ConnectionsService != nil {
					authed.GET("/connections", deps.handleListConnections)
					authed.GET("/connections/:id", deps.handleGetConnection)

					adminOnly := authed.Group("")
					adminOnly.Use(RequireRole(storage.RoleAdmin))
					{
						adminOnly.POST("/connections", deps.handleCreateConnection)
						adminOnly.PATCH("/connections/:id", deps.handleUpdateConnection)
						adminOnly.DELETE("/connections/:id", deps.handleDeleteConnection)
						adminOnly.GET("/connections/:id/grants", deps.handleListGrants)
						adminOnly.POST("/connections/:id/grants", deps.handleUpsertGrant)
						adminOnly.DELETE("/connections/:id/grants/:userId", deps.handleDeleteGrant)
					}
				}

				if opts.PoolRegistry != nil {
					authed.POST("/connections/:id/check", deps.handleCheckConnection)
				}

				if opts.SchemaService != nil {
					authed.GET("/connections/:id/schemas", deps.handleListSchemas)
					authed.GET("/connections/:id/tables", deps.handleListTables)
					authed.GET("/connections/:id/table-metadata", deps.handleTableMetadata)
				}

				if opts.BrowseService != nil {
					authed.POST("/connections/:id/browse", deps.handleBrowsePage)
					authed.POST("/connections/:id/browse/cell", deps.handleBrowseCell)
					authed.POST("/connections/:id/browse/count", deps.handleBrowseCount)
				}

				if opts.QueryService != nil {
					authed.POST("/connections/:id/queries", deps.handleCreateQuery)
					authed.POST("/connections/:id/explain", deps.handleExplainQuery)
					authed.GET("/queries/:id/stream", deps.handleStreamQuery)
					authed.GET("/queries/:id", deps.handleGetQueryStatus)
					authed.POST("/queries/:id/cancel", deps.handleCancelQuery)
				}

				if opts.MutateService != nil {
					authed.POST("/connections/:id/mutations/preview", deps.handlePreviewRowMutation)
					authed.POST("/connections/:id/rows/insert", deps.handleInsertRow)
					authed.POST("/connections/:id/rows/update", deps.handleUpdateRow)
					authed.POST("/connections/:id/rows/delete", deps.handleDeleteRow)
					authed.POST("/connections/:id/schema/preview", deps.handlePreviewSchemaOp)
					authed.POST("/connections/:id/schema/apply", deps.handleApplySchemaOp)
					authed.POST("/connections/:id/sql/write/preview", deps.handlePreviewWriteSQL)
					authed.POST("/connections/:id/sql/write/execute", deps.handleExecuteWriteSQL)
					authed.POST("/connections/:id/transactions", deps.handleBeginTx)
					authed.GET("/connections/:id/transactions/:txId", deps.handleGetTx)
					authed.POST("/connections/:id/transactions/:txId/commit", deps.handleCommitTx)
					authed.POST("/connections/:id/transactions/:txId/rollback", deps.handleRollbackTx)
				}

				if opts.JobService != nil {
					authed.POST("/exports", deps.handleExport)
					authed.POST("/imports", deps.handleImport)
					authed.POST("/imports/preview", deps.handleImportPreview)
					authed.GET("/jobs", deps.handleListJobs)
					authed.GET("/jobs/:id", deps.handleGetJob)
					authed.GET("/jobs/:id/events", deps.handleJobEvents)
					authed.POST("/jobs/:id/cancel", deps.handleCancelJob)
					authed.GET("/jobs/:id/download", deps.handleJobDownload)
				}

				adminUsers := authed.Group("")
				adminUsers.Use(RequireRole(storage.RoleAdmin))
				{
					adminUsers.GET("/users", deps.handleListUsers)
					adminUsers.POST("/users", deps.handleCreateUser)
					adminUsers.PATCH("/users/:id", deps.handleUpdateUser)
					if opts.Diagnostics != nil {
						adminUsers.GET("/diagnostics", diagnosticsHandler(opts.Diagnostics))
					}
					if opts.AuditRecorder != nil {
						adminUsers.GET("/audit", deps.handleListAudit)
					}
				}
			}
		}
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
