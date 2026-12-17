package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/auth"
	"github.com/db-manager/db-manager/internal/browse"
	"github.com/db-manager/db-manager/internal/config"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/httpapi"
	"github.com/db-manager/db-manager/internal/jobs"
	"github.com/db-manager/db-manager/internal/mutate"
	"github.com/db-manager/db-manager/internal/observability"
	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/query"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
)

// App encapsulates the configured server, internal SQLite store, target pool registry, and lifecycle state.
type App struct {
	cfg       config.Config
	logger    *slog.Logger
	store     *storage.Store
	repo      *storage.Repository
	authSvc   *auth.Service
	connSvc   *connections.Service
	poolReg   *connections.PoolRegistry
	schemaSvc *schema.Service
	querySvc  *query.Service
	mutateSvc *mutate.Service
	jobSvc    *jobs.Service
	jobPools  *connections.PoolRegistry
	auditRec  *audit.Recorder
	server    *http.Server
	admission *httpapi.Admission

	mu        sync.RWMutex
	listener  net.Listener
	closeOnce sync.Once
}

// New initializes storage, migrations, application services, and HTTP router wiring without binding a network socket yet.
func New(ctx context.Context, cfg config.Config, logger *slog.Logger, staticFS fs.FS) (*App, error) {
	if logger == nil {
		return nil, errors.New("logger is required")
	}
	store, err := storage.Open(ctx, cfg.DataDir)
	if err != nil {
		return nil, fmt.Errorf("initialize internal storage: %w", err)
	}
	repo := storage.NewRepository(store)
	auditRec := audit.NewRecorder(repo, logger)

	netPolicy, err := policy.NewNetworkPolicy(policy.NetworkPolicyOptions{
		AllowedHosts:  cfg.AllowedDBHosts,
		AllowedCIDRs:  cfg.AllowedDBCIDRs,
		AllowedPorts:  cfg.AllowedDBPorts,
		AllowLoopback: cfg.AllowLoopbackDB,
		DenyLoopback:  cfg.Production,
	})
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("initialize network policy: %w", err)
	}

	connSvc, err := connections.NewService(connections.ServiceOptions{
		Repo:               repo,
		NetPolicy:          netPolicy,
		MasterKey:          cfg.MasterKey,
		DataDir:            store.DataDir(),
		RequireVerifiedTLS: cfg.Production,
		DisableWrites:      cfg.Production && !cfg.ProductionAllowWrites,
	})
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("initialize connections service: %w", err)
	}
	var databaseLogin *connections.Service
	if cfg.AuthMode == "database" {
		databaseLogin = connSvc
		if err := repo.PruneDatabaseLoginState(ctx, time.Now().UTC()); err != nil {
			_ = store.Close()
			return nil, fmt.Errorf("prune expired database sign-ins: %w", err)
		}
	}
	authSvc, err := auth.NewService(auth.ServiceOptions{
		Repo:             repo,
		BootstrapSecret:  cfg.BootstrapSecret,
		SessionTTL:       cfg.SessionTTL,
		SessionIdleTTL:   cfg.SessionIdleTTL,
		LoginMaxFailures: cfg.LoginMaxFailures,
		DatabaseLogin:    databaseLogin,
	})
	if err != nil {
		_ = store.Close()
		return nil, fmt.Errorf("initialize auth service: %w", err)
	}
	if cfg.Production && databaseLogin == nil {
		bootstrapped, err := authSvc.IsBootstrapped(ctx)
		if err != nil {
			_ = store.Close()
			return nil, fmt.Errorf("initialize production bootstrap: %w", err)
		}
		if !bootstrapped && cfg.BootstrapSecret == "" {
			_ = store.Close()
			return nil, errors.New("fresh production state requires a mounted bootstrap secret")
		}
	}
	if databaseLogin == nil && cfg.ConnectionProfilesFile != "" {
		if err := connSvc.ProvisionFromFile(ctx, cfg.ConnectionProfilesFile); err != nil {
			_ = store.Close()
			return nil, fmt.Errorf("provision APP_CONNECTION_PROFILES_FILE: %w", err)
		}
	}

	poolReg := connections.NewPoolRegistry(connections.PoolRegistryOptions{
		Service:       connSvc,
		NetPolicy:     netPolicy,
		MaxPerProfile: cfg.PoolMaxOpenPerProfile,
		MaxGlobal:     cfg.PoolMaxGlobal,
		IdleTTL:       cfg.PoolIdleTTL,
	})

	schemaSvc := schema.NewService(poolReg, cfg.SchemaCacheTTL, nil)
	cursorSigner, err := browse.NewCursorSigner(cfg.MasterKey, nil)
	if err != nil {
		poolReg.CloseAll()
		_ = store.Close()
		return nil, fmt.Errorf("initialize browse cursor signer: %w", err)
	}
	browseSvc := browse.NewService(schemaSvc, poolReg, cursorSigner, browse.ServiceConfig{
		DefaultPageSize:    cfg.BrowseDefaultPageSize,
		MaxPageSize:        cfg.BrowseMaxPageSize,
		MaxPayloadBytes:    cfg.BrowseMaxPayloadBytes,
		CellPreviewBytes:   cfg.BrowseCellPreviewBytes,
		MaxCellDetailBytes: cfg.BrowseMaxCellDetailBytes,
		MaxOffset:          cfg.BrowseMaxOffset,
		BrowseTimeout:      cfg.BrowseTimeout,
		CountTimeout:       cfg.BrowseCountTimeout,
	})
	querySvc := query.NewService(connSvc, poolReg, schemaSvc, auditRec, query.ServiceConfig{
		DefaultTimeout:      cfg.QueryTimeout,
		MaxTimeout:          cfg.QueryTimeout,
		DefaultMaxRows:      1000,
		MaxRows:             cfg.QueryMaxRows,
		MaxBytes:            cfg.QueryMaxBytes,
		MaxColumns:          cfg.QueryMaxColumns,
		CellPreviewBytes:    cfg.QueryCellPreviewBytes,
		MaxSQLBytes:         cfg.QueryMaxSQLBytes,
		MaxActiveGlobal:     cfg.QueryMaxActiveGlobal,
		MaxActivePerProfile: cfg.QueryMaxActivePerProfile,
		MaxActivePerUser:    cfg.QueryMaxActivePerUser,
		MaxQueued:           cfg.QueryMaxQueued,
		AttachTTL:           cfg.QueryAttachTTL,
		AllowServerKill:     cfg.QueryAllowServerKill,
	})
	mutateSvc, err := mutate.NewService(connSvc, poolReg, schemaSvc, auditRec, cfg.MasterKey, mutate.ServiceConfig{
		MaxSQLBytes:        cfg.QueryMaxSQLBytes,
		WriteTimeout:       30 * time.Second,
		TxMaxActiveGlobal:  cfg.TxMaxActiveGlobal,
		TxMaxActivePerUser: cfg.TxMaxActivePerUser,
		TxIdleTimeout:      cfg.TxIdleTimeout,
		TxMaxLifetime:      cfg.TxMaxLifetime,
		ConfirmTokenTTL:    cfg.ConfirmTokenTTL,
	})
	if err != nil {
		querySvc.Close()
		poolReg.CloseAll()
		_ = store.Close()
		return nil, fmt.Errorf("initialize mutate service: %w", err)
	}
	jobPools := connections.NewPoolRegistry(connections.PoolRegistryOptions{
		Service: connSvc, NetPolicy: netPolicy, MaxPerProfile: 1, MaxGlobal: 16, IdleTTL: time.Minute,
	})
	if databaseLogin != nil {
		if err := databaseLogin.EnableDatabaseLogin(cfg.DatabaseServersFile, func(profileID string) {
			mutateSvc.RevokeConnection(profileID)
			poolReg.Evict(profileID)
			jobPools.Evict(profileID)
			schemaSvc.InvalidateConnection(profileID)
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			now := time.Now().UTC()
			if err := repo.RevokeAllUserSessions(cleanupCtx, profileID, now); err != nil {
				logger.Warn("failed to record database session revocation")
			}
			if err := repo.PruneDatabaseLoginState(cleanupCtx, now.Add(-24*time.Hour)); err != nil {
				logger.Warn("failed to prune expired database sign-ins")
			}
		}); err != nil {
			jobPools.CloseAll()
			mutateSvc.Close()
			querySvc.Close()
			poolReg.CloseAll()
			_ = store.Close()
			return nil, fmt.Errorf("initialize database sign-in: %w", err)
		}
	}
	jobSvc, err := jobs.NewService(ctx, repo, connSvc, jobPools, auditRec, logger, store.DataDir(), cfg.JobLimits)
	if err != nil {
		connSvc.CloseDatabaseSessions()
		jobPools.CloseAll()
		mutateSvc.Close()
		querySvc.Close()
		poolReg.CloseAll()
		_ = store.Close()
		return nil, fmt.Errorf("initialize jobs service: %w", err)
	}
	closeServices := func() {
		connSvc.CloseDatabaseSessions()
		jobSvc.Close()
		jobPools.CloseAll()
		mutateSvc.Close()
		querySvc.Close()
		poolReg.CloseAll()
		_ = store.Close()
	}

	rateLimiter := auth.NewIPRateLimiter(cfg.RateLimitRPS, cfg.RateLimitBurst, nil)
	cookiePolicy := httpapi.CookiePolicy{
		Secure:     cfg.SecureCookies,
		MaxAgeSecs: int(cfg.SessionTTL.Seconds()),
	}

	if cfg.HTTPRequests <= 0 {
		cfg.HTTPRequests = config.DefaultHTTPRequests
	}
	if cfg.HTTPStreams <= 0 {
		cfg.HTTPStreams = config.DefaultHTTPStreams
	}
	if cfg.AuthHashConcurrency <= 0 {
		cfg.AuthHashConcurrency = config.DefaultAuthHashConcurrency
	}
	if cfg.JobLimits == (jobs.Limits{}) {
		cfg.JobLimits = jobs.DefaultLimits()
	}
	admission := httpapi.NewAdmission(cfg.HTTPRequests, cfg.HTTPStreams, cfg.AuthHashConcurrency)
	metrics := observability.NewHTTPMetrics()
	startedAt := time.Now()
	collectDiagnostics := func(ctx context.Context) (any, error) {
		transferStats, err := jobSvc.Stats(ctx)
		if err != nil {
			return nil, err
		}
		return diagnostics{
			UptimeSeconds: int64(time.Since(startedAt).Seconds()),
			HTTP:          metrics.Snapshot(), Admission: admission.Stats(),
			InteractivePools: poolReg.Stats(), TransferPools: jobPools.Stats(),
			Queries: querySvc.Stats(), Jobs: transferStats, Limits: effectiveLimits(cfg),
		}, nil
	}

	router, err := httpapi.NewRouter(httpapi.RouterOptions{
		Logger:             logger,
		ReadyChecker:       store,
		StaticFS:           staticFS,
		Version:            cfg.Version,
		MaxBodyBytes:       cfg.MaxBodyBytes,
		TrustedProxies:     cfg.TrustedProxies,
		AllowedOrigin:      cfg.AllowedOrigin,
		AuthService:        authSvc,
		ConnectionsService: connSvc,
		PoolRegistry:       poolReg,
		SchemaService:      schemaSvc,
		BrowseService:      browseSvc,
		QueryService:       querySvc,
		MutateService:      mutateSvc,
		JobService:         jobSvc,
		AuditRecorder:      auditRec,
		CookiePolicy:       cookiePolicy,
		RateLimiter:        rateLimiter,
		Admission:          admission,
		Metrics:            metrics,
		Diagnostics:        collectDiagnostics,
	})
	if err != nil {
		closeServices()
		return nil, fmt.Errorf("initialize http router: %w", err)
	}

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           router,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
		ReadTimeout:       cfg.ReadTimeout,
		WriteTimeout:      cfg.WriteTimeout,
		IdleTimeout:       cfg.IdleTimeout,
	}

	return &App{
		cfg:       cfg,
		logger:    logger,
		store:     store,
		repo:      repo,
		authSvc:   authSvc,
		connSvc:   connSvc,
		poolReg:   poolReg,
		schemaSvc: schemaSvc,
		querySvc:  querySvc,
		mutateSvc: mutateSvc,
		jobSvc:    jobSvc,
		jobPools:  jobPools,
		auditRec:  auditRec,
		server:    srv,
		admission: admission,
	}, nil
}

// Listen binds the configured TCP listener synchronously so callers can inspect the port before Serve.
func (a *App) Listen() (net.Listener, error) {
	ln, err := net.Listen("tcp", a.cfg.ListenAddr)
	if err != nil {
		return nil, fmt.Errorf("listen on %q: %w", a.cfg.ListenAddr, err)
	}
	a.mu.Lock()
	a.listener = ln
	a.mu.Unlock()
	return ln, nil
}

// Serve accepts HTTP requests on ln until Shutdown or fatal error.
func (a *App) Serve(ln net.Listener) error {
	a.logger.Info("db-manager server listening",
		"addr", ln.Addr().String(),
		"data_dir", a.store.DataDir(),
		"version", a.cfg.Version,
	)
	if err := a.server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("http server error: %w", err)
	}
	return nil
}

// Start binds the TCP listener and serves HTTP requests until Shutdown or fatal error.
func (a *App) Start() error {
	ln, err := a.Listen()
	if err != nil {
		return err
	}
	return a.Serve(ln)
}

// ListenAddress returns the bound listener address once Listen or Start has succeeded.
func (a *App) ListenAddress() string {
	a.mu.RLock()
	ln := a.listener
	a.mu.RUnlock()
	if ln == nil {
		return a.cfg.ListenAddr
	}
	return ln.Addr().String()
}

// Handler returns the underlying HTTP handler.
func (a *App) Handler() http.Handler {
	return a.server.Handler
}

// Store returns the initialized internal SQLite store.
func (a *App) Store() *storage.Store {
	return a.store
}

// Repository returns the internal persistence repository.
func (a *App) Repository() *storage.Repository {
	return a.repo
}

// PoolRegistry returns the managed database pool registry.
func (a *App) PoolRegistry() *connections.PoolRegistry {
	return a.poolReg
}

// Shutdown gracefully stops HTTP serving, closes managed target DB pools, and closes internal storage.
func (a *App) Shutdown(ctx context.Context) error {
	var shutdownErr error
	a.closeOnce.Do(func() {
		a.logger.Info("shutting down db-manager server")
		a.admission.Drain()
		a.connSvc.CloseDatabaseSessions()
		if a.jobSvc != nil {
			a.jobSvc.Stop()
		}
		if a.server != nil {
			if err := a.server.Shutdown(ctx); err != nil {
				shutdownErr = errors.Join(shutdownErr, fmt.Errorf("shutdown http server: %w", err), a.server.Close())
			}
		}
		if a.jobSvc != nil {
			a.jobSvc.Close()
			a.jobPools.CloseAll()
		}
		if a.mutateSvc != nil {
			a.mutateSvc.Close()
		}
		if a.querySvc != nil {
			a.querySvc.Close()
		}
		if a.poolReg != nil {
			a.poolReg.CloseAll()
		}
		if a.store != nil {
			if err := a.store.Close(); err != nil {
				shutdownErr = errors.Join(shutdownErr, fmt.Errorf("close internal storage: %w", err))
			}
		}
	})
	return shutdownErr
}
