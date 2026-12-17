package mutate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/database/mysql"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/google/uuid"
)

const ddlImplicitWarning = "Run DDL outside pinned transactions because it commits preceding writes."

type pinnedTx struct {
	id             string
	actorID        string
	connectionID   string
	profileVersion time.Time
	schema         string
	dialect        database.Dialect
	conn           *sql.Conn
	status         string // "open", "committed", "rolled_back", "expired", "unknown"
	statementCount int
	createdAt      time.Time
	lastUsedAt     time.Time
	idleTimeout    time.Duration
	maxExpiresAt   time.Time
	finishedAt     time.Time

	mu sync.Mutex
}

func (t *pinnedTx) snapshotLocked() TxSessionSnapshot {
	return TxSessionSnapshot{
		TxID:                     t.id,
		ConnectionID:             t.connectionID,
		Schema:                   t.schema,
		Status:                   t.status,
		StatementCount:           t.statementCount,
		DDLImplicitCommitWarning: ddlImplicitWarning,
		CreatedAt:                t.createdAt,
		LastUsedAt:               t.lastUsedAt,
		IdleExpiresAt:            t.lastUsedAt.Add(t.idleTimeout),
		MaxExpiresAt:             t.maxExpiresAt,
	}
}

// TxManager manages bounded pinned *sql.Conn write transactions with idle & absolute timeout reaping.
type TxManager struct {
	poolReg    *connections.PoolRegistry
	schemaSvc  *schema.Service
	auditRec   *audit.Recorder
	maxGlobal  int
	maxPerUser int
	idleTTL    time.Duration
	maxTTL     time.Duration
	now        func() time.Time

	mu       sync.Mutex
	sessions map[string]*pinnedTx
	closed   bool
	stopCh   chan struct{}
	doneCh   chan struct{}
}

// NewTxManager creates a bounded pinned transaction manager and starts its expiry sweeper.
func NewTxManager(poolReg *connections.PoolRegistry, schemaSvc *schema.Service, auditRec *audit.Recorder, cfg ServiceConfig) *TxManager {
	maxG := cfg.TxMaxActiveGlobal
	if maxG <= 0 {
		maxG = 8
	}
	maxU := cfg.TxMaxActivePerUser
	if maxU <= 0 {
		maxU = 2
	}
	idleTTL := cfg.TxIdleTimeout
	if idleTTL <= 0 {
		idleTTL = 2 * time.Minute
	}
	maxTTL := cfg.TxMaxLifetime
	if maxTTL <= 0 {
		maxTTL = 5 * time.Minute
	}
	m := &TxManager{
		poolReg:    poolReg,
		schemaSvc:  schemaSvc,
		auditRec:   auditRec,
		maxGlobal:  maxG,
		maxPerUser: maxU,
		idleTTL:    idleTTL,
		maxTTL:     maxTTL,
		now:        time.Now,
		sessions:   make(map[string]*pinnedTx),
		stopCh:     make(chan struct{}),
		doneCh:     make(chan struct{}),
	}
	go m.sweepLoop(10 * time.Second)
	return m
}

// Close stops the reaper and cleanly rolls back/closes every active pinned transaction.
func (m *TxManager) Close() {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.stopCh)
	open := make([]*pinnedTx, 0, len(m.sessions))
	for _, s := range m.sessions {
		open = append(open, s)
	}
	m.mu.Unlock()

	<-m.doneCh

	for _, s := range open {
		s.mu.Lock()
		if s.status == "open" && s.conn != nil {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_, _ = s.conn.ExecContext(cleanCtx, "ROLLBACK")
			discardWriteConn(s.conn)
			cancel()
			s.conn = nil
			s.status = "rolled_back"
			s.finishedAt = m.now().UTC()
		}
		s.mu.Unlock()
	}
}

// RevokeConnection rolls back transactions owned by a revoked database login.
func (s *Service) RevokeConnection(connectionID string) {
	m := s.txMgr
	m.mu.Lock()
	var open []*pinnedTx
	for id, session := range m.sessions {
		if session.connectionID == connectionID {
			open = append(open, session)
			delete(m.sessions, id)
		}
	}
	m.mu.Unlock()
	for _, session := range open {
		session.mu.Lock()
		if session.status == "open" {
			m.expireSessionLocked(session, m.now().UTC())
		}
		session.mu.Unlock()
	}
}

// BeginTx delegates opening a bounded pinned write session for Service consumers.
func (s *Service) BeginTx(ctx context.Context, actor storage.User, connectionID, requestID string, req BeginTxRequest) (TxSessionSnapshot, error) {
	return s.txMgr.Begin(ctx, actor, connectionID, requestID, req)
}

// GetTx returns owner-checked pinned transaction status and remaining lifetime.
func (s *Service) GetTx(actor storage.User, connectionID, txID string) (TxSessionSnapshot, error) {
	return s.txMgr.Get(actor, connectionID, txID)
}

// CommitTx commits an active pinned transaction and releases the database connection.
func (s *Service) CommitTx(ctx context.Context, actor storage.User, connectionID, requestID, txID string) (TxSessionSnapshot, error) {
	return s.txMgr.Finish(ctx, actor, connectionID, requestID, txID, true)
}

// RollbackTx rolls back an active pinned transaction and releases the database connection.
func (s *Service) RollbackTx(ctx context.Context, actor storage.User, connectionID, requestID, txID string) (TxSessionSnapshot, error) {
	return s.txMgr.Finish(ctx, actor, connectionID, requestID, txID, false)
}

func (m *TxManager) Begin(ctx context.Context, actor storage.User, connectionID, requestID string, req BeginTxRequest) (TxSessionSnapshot, error) {
	start := time.Now()
	db, target, err := m.poolReg.GetOrOpen(ctx, actor, connectionID, connections.PoolModeWrite)
	if err != nil {
		return TxSessionSnapshot{}, err
	}

	dbName := strings.TrimSpace(req.Schema)
	if dbName == "" {
		dbName = target.Profile.DefaultDatabase
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return TxSessionSnapshot{}, ErrTxClosed
	}
	if m.atCapacityLocked(actor.ID) {
		m.mu.Unlock()
		return TxSessionSnapshot{}, ErrTxCapacityExceeded
	}
	m.mu.Unlock()

	pCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	conn, err := db.Conn(pCtx)
	if err != nil {
		return TxSessionSnapshot{}, mysql.ClassifyError(err)
	}

	if dbName != "" && dbName != target.Profile.DefaultDatabase {
		qSchema, qErr := mysql.QuoteIdentifier(dbName)
		if qErr != nil {
			discardWriteConn(conn)
			return TxSessionSnapshot{}, qErr
		}
		if _, err := conn.ExecContext(pCtx, "USE "+qSchema); err != nil {
			discardWriteConn(conn)
			return TxSessionSnapshot{}, mysql.ClassifyError(err)
		}
	}

	if _, err := conn.ExecContext(pCtx, "SET SESSION TRANSACTION READ WRITE"); err != nil {
		discardWriteConn(conn)
		return TxSessionSnapshot{}, mysql.ClassifyError(err)
	}
	if _, err := conn.ExecContext(pCtx, "START TRANSACTION"); err != nil {
		discardWriteConn(conn)
		return TxSessionSnapshot{}, mysql.ClassifyError(err)
	}

	now := m.now().UTC()
	sess := &pinnedTx{
		id:             uuid.NewString(),
		actorID:        actor.ID,
		connectionID:   connectionID,
		profileVersion: target.Profile.UpdatedAt,
		schema:         dbName,
		dialect:        database.Dialect(target.Profile.Dialect),
		conn:           conn,
		status:         "open",
		createdAt:      now,
		lastUsedAt:     now,
		idleTimeout:    m.idleTTL,
		maxExpiresAt:   now.Add(m.maxTTL),
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		discardWriteConn(conn)
		return TxSessionSnapshot{}, ErrTxClosed
	}
	if strings.HasPrefix(actor.ID, storage.DatabaseSessionPrefix) {
		if _, err := m.poolReg.WriteProfileVersion(pCtx, actor, connectionID); err != nil {
			discardWriteConn(conn)
			return TxSessionSnapshot{}, err
		}
	}
	// Re-check limits atomically under mutex in case of concurrent Begin calls.
	if m.atCapacityLocked(actor.ID) {
		cleanCtx, cCancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = conn.ExecContext(cleanCtx, "ROLLBACK")
		cCancel()
		discardWriteConn(conn)
		return TxSessionSnapshot{}, ErrTxCapacityExceeded
	}
	m.sessions[sess.id] = sess
	m.recordAudit(requestID, actor.ID, connectionID, dbName, "sql.tx_begin", "ok", time.Since(start).Milliseconds())
	return sess.snapshotLocked(), nil
}

func (m *TxManager) atCapacityLocked(actorID string) bool {
	activeGlobal, activeUser := 0, 0
	for _, sess := range m.sessions {
		// Treat busy sessions as active without queuing other users behind their SQL.
		open := true
		if sess.mu.TryLock() {
			open = sess.status == "open"
			sess.mu.Unlock()
		}
		if open {
			activeGlobal++
			if sess.actorID == actorID {
				activeUser++
			}
		}
	}
	return activeGlobal >= m.maxGlobal || activeUser >= m.maxPerUser
}

func (m *TxManager) lookupAuthorized(actor storage.User, connectionID, txID string) (*pinnedTx, error) {
	m.mu.Lock()
	sess, ok := m.sessions[strings.TrimSpace(txID)]
	m.mu.Unlock()
	if !ok {
		return nil, ErrTxNotFound
	}
	if sess.connectionID != connectionID || (sess.actorID != actor.ID && actor.Role != storage.RoleAdmin) {
		return nil, ErrTxForbidden
	}
	return sess, nil
}

func (m *TxManager) Get(actor storage.User, connectionID, txID string) (TxSessionSnapshot, error) {
	sess, err := m.lookupAuthorized(actor, connectionID, txID)
	if err != nil {
		return TxSessionSnapshot{}, err
	}
	sess.mu.Lock()
	defer sess.mu.Unlock()
	return sess.snapshotLocked(), nil
}

func (m *TxManager) Finish(ctx context.Context, actor storage.User, connectionID, requestID, txID string, commit bool) (TxSessionSnapshot, error) {
	start := time.Now()
	sess, err := m.lookupAuthorized(actor, connectionID, txID)
	if err != nil {
		return TxSessionSnapshot{}, err
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.status != "open" || sess.conn == nil {
		return TxSessionSnapshot{}, fmt.Errorf("%w: transaction is %q", ErrTxClosed, sess.status)
	}

	if commit {
		if err := m.checkWriteAuthority(ctx, actor, sess); err != nil {
			return TxSessionSnapshot{}, err
		}
	}

	fCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	sqlStmt := "ROLLBACK"
	cat := "sql.tx_rollback"
	nextStatus := "rolled_back"
	if commit {
		sqlStmt = "COMMIT"
		cat = "sql.tx_commit"
		nextStatus = "committed"
	}

	_, execErr := sess.conn.ExecContext(fCtx, sqlStmt)
	discardWriteConn(sess.conn)
	sess.conn = nil
	sess.finishedAt = m.now().UTC()
	sess.lastUsedAt = sess.finishedAt

	if execErr != nil {
		if commit && isUncertainWriteErr(execErr) {
			sess.status = "unknown"
			m.recordAudit(requestID, actor.ID, connectionID, sess.schema, cat, "unknown", time.Since(start).Milliseconds())
			return sess.snapshotLocked(), ErrWriteOutcomeUnknown
		}
		sess.status = "unknown"
		if !commit {
			sess.status = "expired"
		}
		m.recordAudit(requestID, actor.ID, connectionID, sess.schema, cat, "failed", time.Since(start).Milliseconds())
		return sess.snapshotLocked(), mysql.ClassifyError(execErr)
	}

	sess.status = nextStatus
	m.recordAudit(requestID, actor.ID, connectionID, sess.schema, cat, "ok", time.Since(start).Milliseconds())
	return sess.snapshotLocked(), nil
}

func (m *TxManager) ExecuteStatement(ctx context.Context, actor storage.User, connectionID, requestID, txID, dbName string, cls ClassifiedWriteStatement, writeTimeout time.Duration) (WriteSQLExecuteResponse, error) {
	start := time.Now()
	sess, err := m.lookupAuthorized(actor, connectionID, txID)
	if err != nil {
		return WriteSQLExecuteResponse{}, err
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()

	if sess.status != "open" || sess.conn == nil {
		return WriteSQLExecuteResponse{}, fmt.Errorf("%w: transaction is %q", ErrTxClosed, sess.status)
	}
	if err := validatePinnedStatement(dbName, sess.schema, cls); err != nil {
		return WriteSQLExecuteResponse{}, err
	}
	if err := m.checkWriteAuthority(ctx, actor, sess); err != nil {
		return WriteSQLExecuteResponse{}, err
	}

	wCtx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()

	applyWriteTimeout(wCtx, sess.conn, sess.dialect, writeTimeout)
	res, execErr := sess.conn.ExecContext(wCtx, cls.CleanSQL)
	if cls.IsDDL && m.schemaSvc != nil {
		m.schemaSvc.InvalidateConnection(connectionID)
	}

	durMS := time.Since(start).Milliseconds()
	cat := "sql.write_dml"
	if cls.IsDDL {
		cat = "sql.write_ddl"
	}

	if execErr != nil {
		if isUncertainWriteErr(execErr) {
			discardWriteConn(sess.conn)
			sess.conn = nil
			sess.status = "unknown"
			sess.finishedAt = m.now().UTC()
			m.recordAudit(requestID, actor.ID, connectionID, sess.schema, cat, "unknown", durMS)
			return WriteSQLExecuteResponse{
				Status:                 "unknown",
				StatementType:          cls.StatementType,
				IsDDL:                  cls.IsDDL,
				DurationMS:             durMS,
				TxID:                   sess.id,
				TxState:                "unknown",
				ImplicitCommitPossible: cls.IsDDL,
				ErrorCode:              "write_outcome_unknown",
				ErrorMessage:           ErrWriteOutcomeUnknown.Error(),
			}, nil
		}
		domErr := mysql.ClassifyError(execErr)
		m.recordAudit(requestID, actor.ID, connectionID, sess.schema, cat, "failed", durMS)
		return WriteSQLExecuteResponse{}, domErr
	}

	sess.statementCount++
	sess.lastUsedAt = m.now().UTC()
	aff, _ := res.RowsAffected()
	var lastIDPtr *int64
	if lid, lidErr := res.LastInsertId(); lidErr == nil && lid > 0 {
		lastIDPtr = &lid
	}
	m.recordAudit(requestID, actor.ID, connectionID, sess.schema, cat, "ok", durMS)
	return WriteSQLExecuteResponse{
		Status:                 "completed",
		StatementType:          cls.StatementType,
		IsDDL:                  cls.IsDDL,
		AffectedRows:           aff,
		LastInsertID:           lastIDPtr,
		DurationMS:             durMS,
		TxID:                   sess.id,
		TxState:                sess.status,
		ImplicitCommitPossible: cls.IsDDL,
	}, nil
}

func (m *TxManager) checkWriteAuthority(ctx context.Context, actor storage.User, sess *pinnedTx) error {
	now := m.now().UTC()
	if !now.Before(sess.maxExpiresAt) || !now.Before(sess.lastUsedAt.Add(sess.idleTimeout)) {
		m.expireSessionLocked(sess, now)
		return ErrTxClosed
	}
	version, err := m.poolReg.WriteProfileVersion(ctx, actor, sess.connectionID)
	if err != nil || !version.Equal(sess.profileVersion) {
		m.expireSessionLocked(sess, now)
		return connections.ErrWriteAccessDenied
	}
	return nil
}

func (m *TxManager) sweepOnce(now time.Time) {
	m.mu.Lock()
	list := make([]*pinnedTx, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.Unlock()

	var pruneIDs []string
	for _, sess := range list {
		sess.mu.Lock()
		if sess.status == "open" && (now.After(sess.maxExpiresAt) || now.After(sess.lastUsedAt.Add(sess.idleTimeout))) {
			m.expireSessionLocked(sess, now)
		} else if sess.status != "open" && !sess.finishedAt.IsZero() && now.Sub(sess.finishedAt) > 10*time.Minute {
			pruneIDs = append(pruneIDs, sess.id)
		}
		sess.mu.Unlock()
	}

	if len(pruneIDs) > 0 {
		m.mu.Lock()
		for _, id := range pruneIDs {
			delete(m.sessions, id)
		}
		m.mu.Unlock()
	}
}

func (m *TxManager) expireSessionLocked(sess *pinnedTx, now time.Time) {
	if sess.conn != nil {
		cleanCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_, _ = sess.conn.ExecContext(cleanCtx, "ROLLBACK")
		cancel()
		discardWriteConn(sess.conn)
		sess.conn = nil
	}
	sess.status = "expired"
	sess.finishedAt = now
}

func discardWriteConn(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

func validatePinnedStatement(requestSchema, transactionSchema string, cls ClassifiedWriteStatement) error {
	if requestSchema != transactionSchema {
		return fmt.Errorf("%w: schema must match the pinned transaction", ErrInvalidMutation)
	}
	if cls.IsDDL {
		return fmt.Errorf("%w: run DDL outside a pinned transaction", ErrInvalidMutation)
	}
	return nil
}

func (m *TxManager) sweepLoop(interval time.Duration) {
	defer close(m.doneCh)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.sweepOnce(m.now().UTC())
		}
	}
}

func (m *TxManager) recordAudit(requestID, actorID, connID, dbName, category, status string, durMS int64) {
	if m.auditRec == nil {
		return
	}
	m.auditRec.Record(context.Background(), audit.EventInput{
		RequestID:         requestID,
		ActorUserID:       actorID,
		ConnectionID:      connID,
		DatabaseName:      dbName,
		OperationCategory: category,
		Status:            status,
		DurationMS:        durMS,
	})
}
