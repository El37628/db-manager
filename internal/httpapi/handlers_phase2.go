package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/auth"
	"github.com/db-manager/db-manager/internal/browse"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/jobs"
	"github.com/db-manager/db-manager/internal/mutate"
	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/query"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/gin-gonic/gin"
)

type phase2Deps struct {
	authSvc   *auth.Service
	connSvc   *connections.Service
	poolReg   *connections.PoolRegistry
	schemaSvc *schema.Service
	browseSvc *browse.Service
	querySvc  *query.Service
	mutateSvc *mutate.Service
	jobSvc    *jobs.Service
	auditRec  *audit.Recorder
	cookies   CookiePolicy
}

type userView struct {
	ID          string           `json:"id"`
	Username    string           `json:"username"`
	DisplayName string           `json:"display_name"`
	Role        storage.UserRole `json:"role"`
	IsActive    bool             `json:"is_active"`
	CreatedAt   time.Time        `json:"created_at"`
}

func toUserView(u storage.User) userView {
	username := u.Username
	if strings.HasPrefix(u.ID, storage.DatabaseSessionPrefix) {
		username = u.DisplayName
	}
	return userView{
		ID:          u.ID,
		Username:    username,
		DisplayName: u.DisplayName,
		Role:        u.Role,
		IsActive:    u.IsActive,
		CreatedAt:   u.CreatedAt,
	}
}

func bindJSONBody(c *gin.Context, dst any) bool {
	if err := c.ShouldBindJSON(dst); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteError(c, http.StatusRequestEntityTooLarge, ErrPayloadTooLarge, "request body exceeds maximum allowed size")
			return false
		}
		WriteError(c, http.StatusBadRequest, ErrBadRequest, "invalid JSON request body")
		return false
	}
	return true
}

func (d *phase2Deps) recordAudit(c *gin.Context, actorID, connID, dbName, category, status string, start time.Time) {
	if d.auditRec == nil {
		return
	}
	reqID, _ := c.Get(ContextKeyRequestID)
	reqIDStr, _ := reqID.(string)
	d.auditRec.Record(c.Request.Context(), audit.EventInput{
		RequestID:         reqIDStr,
		ActorUserID:       actorID,
		ConnectionID:      connID,
		DatabaseName:      dbName,
		OperationCategory: category,
		Status:            status,
		DurationMS:        time.Since(start).Milliseconds(),
	})
}

func (d *phase2Deps) handleAuthStatus(c *gin.Context) {
	if d.authSvc == nil {
		WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "authentication service unavailable")
		return
	}
	bootstrapped, err := d.authSvc.IsBootstrapped(c.Request.Context())
	if err != nil {
		WriteError(c, http.StatusInternalServerError, ErrInternal, "failed to read bootstrap status")
		return
	}
	status := gin.H{"bootstrapped": bootstrapped}
	if d.connSvc != nil && d.connSvc.DatabaseLoginEnabled() {
		status["database_servers"] = d.connSvc.DatabaseLoginServers()
	}
	c.JSON(http.StatusOK, status)
}

func (d *phase2Deps) handleAuthCSRF(c *gin.Context) {
	if tok, err := c.Cookie(d.cookies.csrfCookieName()); err == nil && len(tok) >= 16 {
		c.JSON(http.StatusOK, gin.H{"csrf_token": tok})
		return
	}
	tok, err := auth.GenerateRandomToken()
	if err != nil {
		WriteError(c, http.StatusInternalServerError, ErrInternal, "failed to issue CSRF token")
		return
	}
	d.cookies.setCSRFCookie(c, tok)
	c.JSON(http.StatusOK, gin.H{"csrf_token": tok})
}

func (d *phase2Deps) handleSetup(c *gin.Context) {
	start := time.Now()
	var req struct {
		BootstrapSecret string `json:"bootstrap_secret"`
		Username        string `json:"username"`
		DisplayName     string `json:"display_name"`
		Password        string `json:"password"`
	}
	if !bindJSONBody(c, &req) {
		return
	}
	res, err := d.authSvc.Bootstrap(
		c.Request.Context(),
		req.BootstrapSecret,
		req.Username,
		req.DisplayName,
		req.Password,
		c.ClientIP(),
		c.Request.UserAgent(),
	)
	if err != nil {
		d.recordAudit(c, "", "", "", "auth.setup", "failed", start)
		writeDomainError(c, err)
		return
	}
	d.cookies.setSessionCookies(c, res.SessionToken, res.CSRFToken)
	d.recordAudit(c, res.User.ID, "", "", "auth.setup", "ok", start)
	c.JSON(http.StatusCreated, gin.H{
		"user":       toUserView(res.User),
		"csrf_token": res.CSRFToken,
	})
}

func (d *phase2Deps) handleLogin(c *gin.Context) {
	start := time.Now()
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		ServerID string `json:"server_id"`
	}
	if !bindJSONBody(c, &req) {
		return
	}
	ctx := c.Request.Context()
	var res auth.AuthResult
	var err error
	if d.connSvc != nil && d.connSvc.DatabaseLoginEnabled() {
		res, err = d.authSvc.LoginDatabase(ctx, req.ServerID, req.Username, req.Password, c.ClientIP(), c.Request.UserAgent())
	} else {
		res, err = d.authSvc.Login(ctx, req.Username, req.Password, c.ClientIP(), c.Request.UserAgent())
	}
	if err != nil {
		d.recordAudit(c, "", "", "", "auth.login", "failed", start)
		writeDomainError(c, err)
		return
	}
	d.cookies.setSessionCookies(c, res.SessionToken, res.CSRFToken)
	d.recordAudit(c, res.User.ID, "", "", "auth.login", "ok", start)
	c.JSON(http.StatusOK, gin.H{
		"user":       toUserView(res.User),
		"csrf_token": res.CSRFToken,
	})
}

func (d *phase2Deps) handleLogout(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	if err := d.authSvc.LogoutAll(c.Request.Context(), user.ID); err != nil {
		WriteError(c, http.StatusInternalServerError, ErrInternal, "failed to revoke active sessions")
		return
	}
	d.cookies.clearSessionCookies(c)
	d.recordAudit(c, user.ID, "", "", "auth.logout", "ok", start)
	c.JSON(http.StatusOK, gin.H{"status": "signed_out"})
}

func (d *phase2Deps) handleMe(c *gin.Context) {
	user, _ := currentAuthUser(c)
	csrfTok := c.GetString(contextKeyRotatedCSRF)
	if csrfTok == "" {
		csrfTok, _ = c.Cookie(d.cookies.csrfCookieName())
	}
	c.JSON(http.StatusOK, gin.H{
		"user":       toUserView(user),
		"csrf_token": csrfTok,
	})
}

func (d *phase2Deps) handleListConnections(c *gin.Context) {
	user, _ := currentAuthUser(c)
	items, err := d.connSvc.ListForActor(c.Request.Context(), user)
	if err != nil {
		writeDomainError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"connections": items})
}

func (d *phase2Deps) handleGetConnection(c *gin.Context) {
	user, _ := currentAuthUser(c)
	item, err := d.connSvc.GetForActor(c.Request.Context(), user, c.Param("id"))
	if err != nil {
		writeDomainError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"connection": item})
}

func (d *phase2Deps) handleCreateConnection(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	var req struct {
		Name            string `json:"name"`
		Dialect         string `json:"dialect"`
		Host            string `json:"host"`
		Port            int    `json:"port"`
		DefaultDatabase string `json:"default_database"`
		TLSMode         string `json:"tls_mode"`
		SSLCAPath       string `json:"ssl_ca_path"`
		Username        string `json:"username"`
		Password        string `json:"password"`
		WriteUsername   string `json:"write_username"`
		WritePassword   string `json:"write_password"`
		ReadOnly        *bool  `json:"read_only"`
		IsProduction    bool   `json:"is_production"`
	}
	if !bindJSONBody(c, &req) {
		return
	}
	readOnly := true
	if req.ReadOnly != nil {
		readOnly = *req.ReadOnly
	}
	item, err := d.connSvc.Create(c.Request.Context(), user, connections.CreateInput{
		Name:            req.Name,
		Dialect:         req.Dialect,
		Host:            req.Host,
		Port:            req.Port,
		DefaultDatabase: req.DefaultDatabase,
		TLSMode:         req.TLSMode,
		SSLCAPath:       req.SSLCAPath,
		Username:        req.Username,
		Password:        req.Password,
		WriteUsername:   req.WriteUsername,
		WritePassword:   req.WritePassword,
		ReadOnly:        readOnly,
		IsProduction:    req.IsProduction,
	})
	if err != nil {
		d.recordAudit(c, user.ID, "", req.DefaultDatabase, "connections.create", "failed", start)
		writeDomainError(c, err)
		return
	}
	d.recordAudit(c, user.ID, item.ID, item.DefaultDatabase, "connections.create", "ok", start)
	c.JSON(http.StatusCreated, gin.H{"connection": item})
}

func (d *phase2Deps) handleUpdateConnection(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	var req struct {
		Name               *string `json:"name"`
		Dialect            *string `json:"dialect"`
		Host               *string `json:"host"`
		Port               *int    `json:"port"`
		DefaultDatabase    *string `json:"default_database"`
		TLSMode            *string `json:"tls_mode"`
		SSLCAPath          *string `json:"ssl_ca_path"`
		Username           *string `json:"username"`
		Password           *string `json:"password"`
		ClearPassword      bool    `json:"clear_password"`
		WriteUsername      *string `json:"write_username"`
		WritePassword      *string `json:"write_password"`
		ClearWritePassword bool    `json:"clear_write_password"`
		ReadOnly           *bool   `json:"read_only"`
		IsProduction       *bool   `json:"is_production"`
	}
	if !bindJSONBody(c, &req) {
		return
	}
	item, err := d.connSvc.Update(c.Request.Context(), user, connID, connections.UpdateInput{
		Name:               req.Name,
		Dialect:            req.Dialect,
		Host:               req.Host,
		Port:               req.Port,
		DefaultDatabase:    req.DefaultDatabase,
		TLSMode:            req.TLSMode,
		SSLCAPath:          req.SSLCAPath,
		Username:           req.Username,
		Password:           req.Password,
		ClearPassword:      req.ClearPassword,
		WriteUsername:      req.WriteUsername,
		WritePassword:      req.WritePassword,
		ClearWritePassword: req.ClearWritePassword,
		ReadOnly:           req.ReadOnly,
		IsProduction:       req.IsProduction,
	})
	if err != nil {
		d.recordAudit(c, user.ID, connID, "", "connections.update", "failed", start)
		writeDomainError(c, err)
		return
	}
	if d.poolReg != nil {
		d.poolReg.Evict(connID)
	}
	if d.schemaSvc != nil {
		d.schemaSvc.InvalidateConnection(connID)
	}
	d.recordAudit(c, user.ID, connID, item.DefaultDatabase, "connections.update", "ok", start)
	c.JSON(http.StatusOK, gin.H{"connection": item})
}

func (d *phase2Deps) handleDeleteConnection(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	if d.poolReg != nil {
		d.poolReg.Evict(connID)
	}
	if d.schemaSvc != nil {
		d.schemaSvc.InvalidateConnection(connID)
	}
	if err := d.connSvc.Delete(c.Request.Context(), user, connID); err != nil {
		d.recordAudit(c, user.ID, connID, "", "connections.delete", "failed", start)
		writeDomainError(c, err)
		return
	}
	d.recordAudit(c, user.ID, connID, "", "connections.delete", "ok", start)
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func (d *phase2Deps) handleCheckConnection(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	mode := connections.PoolModeRead
	auditCat := "connections.check"
	if strings.EqualFold(strings.TrimSpace(c.Query("mode")), "write") {
		mode = connections.PoolModeWrite
		auditCat = "connections.check_write"
	}
	res, err := d.poolReg.DiagnoseMode(c.Request.Context(), user, connID, mode)
	if err != nil {
		d.recordAudit(c, user.ID, connID, "", auditCat, "failed", start)
		writeDomainError(c, err)
		return
	}
	d.recordAudit(c, user.ID, connID, "", auditCat, "ok", start)
	c.JSON(http.StatusOK, gin.H{"diagnostic": res})
}

func (d *phase2Deps) handleListGrants(c *gin.Context) {
	user, _ := currentAuthUser(c)
	grants, err := d.connSvc.ListGrants(c.Request.Context(), user, c.Param("id"))
	if err != nil {
		writeDomainError(c, err)
		return
	}
	if grants == nil {
		grants = make([]storage.ConnectionGrant, 0)
	}
	c.JSON(http.StatusOK, gin.H{"grants": grants})
}

func (d *phase2Deps) handleUpsertGrant(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	var req struct {
		UserID      string `json:"user_id"`
		AccessLevel string `json:"access_level"`
		AllowWrite  bool   `json:"allow_write"`
	}
	if !bindJSONBody(c, &req) {
		return
	}
	grant, err := d.connSvc.GrantAccess(c.Request.Context(), user, connID, req.UserID, req.AccessLevel, req.AllowWrite)
	if err != nil {
		d.recordAudit(c, user.ID, connID, "", "connections.grant", "failed", start)
		writeDomainError(c, err)
		return
	}
	d.recordAudit(c, user.ID, connID, "", "connections.grant", "ok", start)
	c.JSON(http.StatusOK, gin.H{"grant": grant})
}

func (d *phase2Deps) handleDeleteGrant(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	targetUserID := c.Param("userId")
	if err := d.connSvc.RevokeGrant(c.Request.Context(), user, connID, targetUserID); err != nil {
		d.recordAudit(c, user.ID, connID, "", "connections.revoke_grant", "failed", start)
		writeDomainError(c, err)
		return
	}
	if d.schemaSvc != nil {
		d.schemaSvc.InvalidateConnection(connID)
	}
	d.recordAudit(c, user.ID, connID, "", "connections.revoke_grant", "ok", start)
	c.JSON(http.StatusOK, gin.H{"status": "revoked"})
}

func (d *phase2Deps) handleListSchemas(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	refresh := strings.EqualFold(c.Query("refresh"), "true")
	schemas, cached, err := d.schemaSvc.ListSchemas(c.Request.Context(), user, connID, refresh)
	if err != nil {
		d.recordAudit(c, user.ID, connID, "", "schema.list_schemas", "failed", start)
		writeDomainError(c, err)
		return
	}
	d.recordAudit(c, user.ID, connID, "", "schema.list_schemas", "ok", start)
	c.JSON(http.StatusOK, gin.H{"schemas": schemas, "cached": cached})
}

func (d *phase2Deps) handleListTables(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	schemaName := c.Query("schema")
	refresh := strings.EqualFold(c.Query("refresh"), "true")
	tables, cached, err := d.schemaSvc.ListTables(c.Request.Context(), user, connID, schemaName, refresh)
	if err != nil {
		d.recordAudit(c, user.ID, connID, schemaName, "schema.list_tables", "failed", start)
		writeDomainError(c, err)
		return
	}
	d.recordAudit(c, user.ID, connID, schemaName, "schema.list_tables", "ok", start)
	c.JSON(http.StatusOK, gin.H{"schema": schemaName, "tables": tables, "cached": cached})
}

func (d *phase2Deps) handleTableMetadata(c *gin.Context) {
	start := time.Now()
	user, _ := currentAuthUser(c)
	connID := c.Param("id")
	schemaName := c.Query("schema")
	tableName := c.Query("table")
	refresh := strings.EqualFold(c.Query("refresh"), "true")
	meta, cached, err := d.schemaSvc.GetTableMetadata(c.Request.Context(), user, connID, schemaName, tableName, refresh)
	if err != nil {
		d.recordAudit(c, user.ID, connID, schemaName, "schema.table_metadata", "failed", start)
		writeDomainError(c, err)
		return
	}
	d.recordAudit(c, user.ID, connID, schemaName, "schema.table_metadata", "ok", start)
	c.JSON(http.StatusOK, gin.H{"metadata": meta, "cached": cached})
}

func (d *phase2Deps) handleListUsers(c *gin.Context) {
	users, err := d.authSvc.ListUsers(c.Request.Context())
	if err != nil {
		writeDomainError(c, err)
		return
	}
	out := make([]userView, 0, len(users))
	for _, u := range users {
		out = append(out, toUserView(u))
	}
	c.JSON(http.StatusOK, gin.H{"users": out})
}

func (d *phase2Deps) handleCreateUser(c *gin.Context) {
	start := time.Now()
	actor, _ := currentAuthUser(c)
	var req struct {
		Username    string           `json:"username"`
		DisplayName string           `json:"display_name"`
		Role        storage.UserRole `json:"role"`
		Password    string           `json:"password"`
	}
	if !bindJSONBody(c, &req) {
		return
	}
	created, err := d.authSvc.CreateUser(c.Request.Context(), req.Username, req.DisplayName, req.Role, req.Password)
	if err != nil {
		d.recordAudit(c, actor.ID, "", "", "users.create", "failed", start)
		writeDomainError(c, err)
		return
	}
	d.recordAudit(c, actor.ID, "", "", "users.create", "ok", start)
	c.JSON(http.StatusCreated, gin.H{"user": toUserView(created)})
}

func (d *phase2Deps) handleUpdateUser(c *gin.Context) {
	start := time.Now()
	actor, _ := currentAuthUser(c)
	targetID := c.Param("id")
	var req struct {
		DisplayName string           `json:"display_name"`
		Role        storage.UserRole `json:"role"`
		IsActive    *bool            `json:"is_active"`
	}
	if !bindJSONBody(c, &req) {
		return
	}
	isActive := true
	if req.IsActive != nil {
		isActive = *req.IsActive
	}
	updated, err := d.authSvc.UpdateUser(c.Request.Context(), targetID, req.DisplayName, req.Role, isActive)
	if err != nil {
		d.recordAudit(c, actor.ID, "", "", "users.update", "failed", start)
		writeDomainError(c, err)
		return
	}
	d.recordAudit(c, actor.ID, "", "", "users.update", "ok", start)
	c.JSON(http.StatusOK, gin.H{"user": toUserView(updated)})
}

func (d *phase2Deps) handleListAudit(c *gin.Context) {
	limit := 100
	if raw := c.Query("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	events, err := d.auditRec.ListRecent(c.Request.Context(), limit)
	if err != nil {
		WriteError(c, http.StatusInternalServerError, ErrInternal, "failed to load audit events")
		return
	}
	if events == nil {
		events = make([]storage.AuditEvent, 0)
	}
	c.JSON(http.StatusOK, gin.H{"events": events})
}

func writeDomainError(c *gin.Context, err error) {
	if domErr, ok := database.AsDomainError(err); ok {
		switch domErr.Code {
		case database.ErrPermissionDenied:
			WriteError(c, http.StatusForbidden, ErrPermissionDenied, domErr.Message)
		case database.ErrQueryTimeout:
			WriteError(c, http.StatusGatewayTimeout, ErrQueryTimeout, domErr.Message)
		case database.ErrResultLimit:
			WriteError(c, http.StatusUnprocessableEntity, ErrResultLimit, domErr.Message)
		case database.ErrUnsupportedFeature:
			WriteError(c, http.StatusBadRequest, ErrUnsupportedFeature, domErr.Message)
		default:
			WriteError(c, http.StatusBadGateway, ErrConnectionUnavailable, domErr.Message)
		}
		return
	}

	switch {
	case errors.Is(err, auth.ErrRateLimited):
		WriteError(c, http.StatusTooManyRequests, ErrRateLimited, "too many failed login attempts; wait before retrying")
	case errors.Is(err, auth.ErrInvalidCredentials):
		WriteError(c, http.StatusUnauthorized, ErrUnauthorized, "invalid username or password")
	case errors.Is(err, auth.ErrUnauthenticated):
		WriteError(c, http.StatusUnauthorized, ErrUnauthorized, "authentication required")
	case errors.Is(err, auth.ErrInvalidBootstrapSecret), errors.Is(err, auth.ErrBootstrapDisabled):
		WriteError(c, http.StatusForbidden, ErrPermissionDenied, "bootstrap secret is missing or invalid")
	case errors.Is(err, auth.ErrAlreadyBootstrapped):
		WriteError(c, http.StatusConflict, ErrConflict, "instance setup has already completed")
	case errors.Is(err, auth.ErrWeakPassword), errors.Is(err, auth.ErrInvalidInput), errors.Is(err, connections.ErrInvalidProfile), errors.Is(err, schema.ErrInvalidIdentifier):
		WriteError(c, http.StatusBadRequest, ErrBadRequest, err.Error())
	case errors.Is(err, connections.ErrAccessDenied), errors.Is(err, connections.ErrWriteAccessDenied), errors.Is(err, policy.ErrNetworkBlocked), errors.Is(err, policy.ErrPortNotAllowed):
		WriteError(c, http.StatusForbidden, ErrPermissionDenied, err.Error())
	case errors.Is(err, connections.ErrWriteIdentityRequired):
		WriteError(c, http.StatusUnprocessableEntity, ErrUnsupportedFeature, err.Error())
	case errors.Is(err, policy.ErrInvalidHostOrPort), errors.Is(err, policy.ErrDNSResolutionEmpty):
		WriteError(c, http.StatusBadRequest, ErrBadRequest, err.Error())
	case errors.Is(err, connections.ErrMasterKeyRequired), errors.Is(err, connections.ErrSecretDecrypt):
		WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "master encryption key is unavailable or invalid for saved credentials")
	case errors.Is(err, connections.ErrProfileNotFound), errors.Is(err, storage.ErrNotFound):
		WriteError(c, http.StatusNotFound, ErrNotFound, "requested resource was not found")
	case errors.Is(err, connections.ErrPoolCapacityReached):
		WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "database connection pool capacity reached; retry shortly")
	case errors.Is(err, connections.ErrDatabaseLoginCapacity):
		WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "database sign-in capacity reached; retry shortly")
	case errors.Is(err, connections.ErrDatabaseLoginUnavailable):
		WriteError(c, http.StatusBadGateway, ErrConnectionUnavailable, "could not connect to the configured database server")
	case strings.Contains(err.Error(), "UNIQUE constraint failed"):
		WriteError(c, http.StatusConflict, ErrConflict, "a record with that unique name already exists")
	default:
		WriteError(c, http.StatusInternalServerError, ErrInternal, "request failed")
	}
}
