package query

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/database/mysql"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
	mysqldriver "github.com/go-sql-driver/mysql"
)

// Flusher mirrors http.Flusher cleanly without importing framework-specific HTTP packages.
type Flusher interface {
	Flush()
}

// ServiceConfig bounds SQL execution time, stream sizes, concurrency, and cancellation.
type ServiceConfig struct {
	DefaultTimeout      time.Duration
	MaxTimeout          time.Duration
	DefaultMaxRows      int
	MaxRows             int
	MaxBytes            int64
	MaxColumns          int
	CellPreviewBytes    int
	MaxSQLBytes         int
	MaxActiveGlobal     int
	MaxActivePerProfile int
	MaxActivePerUser    int
	MaxQueued           int
	AttachTTL           time.Duration
	AllowServerKill     bool
	Now                 func() time.Time
}

// Service orchestrates read-only SQL validation, admission control, streaming execution, cancel, and EXPLAIN.
type Service struct {
	connSvc   *connections.Service
	poolReg   *connections.PoolRegistry
	schemaSvc *schema.Service
	auditRec  *audit.Recorder
	cfg       ServiceConfig
	registry  *Registry
}

// NewService constructs a configured query Service.
func NewService(connSvc *connections.Service, poolReg *connections.PoolRegistry, schemaSvc *schema.Service, auditRec *audit.Recorder, cfg ServiceConfig) *Service {
	if cfg.DefaultTimeout <= 0 {
		cfg.DefaultTimeout = 30 * time.Second
	}
	if cfg.MaxTimeout <= 0 {
		cfg.MaxTimeout = cfg.DefaultTimeout
	}
	if cfg.DefaultMaxRows <= 0 {
		cfg.DefaultMaxRows = 1000
	}
	if cfg.MaxRows <= 0 {
		cfg.MaxRows = 10000
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = 32 << 20
	}
	if cfg.MaxColumns <= 0 {
		cfg.MaxColumns = 256
	}
	if cfg.CellPreviewBytes <= 0 {
		cfg.CellPreviewBytes = 4096
	}
	if cfg.MaxSQLBytes <= 0 {
		cfg.MaxSQLBytes = 65536
	}
	if cfg.MaxActiveGlobal <= 0 {
		cfg.MaxActiveGlobal = 16
	}
	if cfg.MaxActivePerProfile <= 0 {
		cfg.MaxActivePerProfile = 4
	}
	if cfg.MaxActivePerUser <= 0 {
		cfg.MaxActivePerUser = 2
	}
	if cfg.MaxQueued <= 0 {
		cfg.MaxQueued = 32
	}
	if cfg.AttachTTL <= 0 {
		cfg.AttachTTL = 30 * time.Second
	}

	reg := NewRegistry(cfg, auditRec)
	return &Service{
		connSvc:   connSvc,
		poolReg:   poolReg,
		schemaSvc: schemaSvc,
		auditRec:  auditRec,
		cfg:       cfg,
		registry:  reg,
	}
}

// Registry returns the internal query lifecycle registry (for testing and diagnostics).
func (s *Service) Registry() *Registry {
	return s.registry
}

// Close releases background reaper resources and cancels active query streams.
func (s *Service) Close() {
	if s.registry != nil {
		s.registry.Close()
	}
}

// Create authorizes read access, classifies the SQL statement, clamps budgets, and reserves execution capacity.
func (s *Service) Create(ctx context.Context, actor storage.User, connectionID string, req CreateRequest) (CreateResponse, error) {
	target, err := s.connSvc.ResolveDialTarget(ctx, actor, connectionID)
	if err != nil {
		return CreateResponse{}, err
	}

	cls, err := ClassifyReadOnlySQL(req.SQL, s.cfg.MaxSQLBytes)
	if err != nil {
		return CreateResponse{}, err
	}

	cleanSchema := strings.TrimSpace(req.Schema)
	if cleanSchema != "" {
		if err := s.validateSchemaAllowed(ctx, actor, connectionID, cleanSchema); err != nil {
			return CreateResponse{}, err
		}
	}

	maxRows := req.MaxRows
	if maxRows <= 0 {
		maxRows = s.cfg.DefaultMaxRows
	}
	if maxRows > s.cfg.MaxRows {
		maxRows = s.cfg.MaxRows
	}

	timeout := s.cfg.DefaultTimeout
	if req.TimeoutMS > 0 {
		reqDur := time.Duration(req.TimeoutMS) * time.Millisecond
		if reqDur < time.Second {
			reqDur = time.Second
		}
		if reqDur > s.cfg.MaxTimeout {
			reqDur = s.cfg.MaxTimeout
		}
		timeout = reqDur
	}

	limits := AppliedLimits{
		MaxRows:          maxRows,
		MaxBytes:         s.cfg.MaxBytes,
		MaxColumns:       s.cfg.MaxColumns,
		CellPreviewBytes: s.cfg.CellPreviewBytes,
		TimeoutMS:        timeout.Milliseconds(),
	}

	dbName := cleanSchema
	if dbName == "" {
		dbName = target.Profile.DefaultDatabase
	}
	return s.registry.Reserve(actor, connectionID, dbName, cls, limits)
}

// Stream attaches to a reserved query, pins a read-only database connection, and streams NDJSON results.
func (s *Service) Stream(ctx context.Context, actor storage.User, queryID, requestID string, w io.Writer, flusher Flusher) error {
	baseCtx, localCancel := context.WithCancel(context.Background())
	defer localCancel()

	attached, err := s.registry.Attach(actor, queryID, localCancel)
	if err != nil {
		return err
	}

	start := time.Now()
	timeout := time.Duration(attached.limits.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = s.cfg.DefaultTimeout
	}
	execCtx, execCancel := context.WithTimeout(baseCtx, timeout)
	defer execCancel()

	// Propagate HTTP client disconnect immediately while tracking disconnect vs explicit cancel.
	clientDisconnected := make(chan struct{})
	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-ctx.Done():
			close(clientDisconnected)
			localCancel()
		case <-stopWatch:
		}
	}()

	var (
		rowsReturned int64
		bytesSent    int64
		termStatus   = StatusFailed
		termCancel   = CancelStateNone
		truncated    bool
		truncReason  string
		errCode      string
		errMessage   string
		srvVerified  bool
		srvConnID    uint64
	)

	defer func() {
		snap := s.registry.Finish(queryID, termStatus, termCancel, rowsReturned, bytesSent, truncated, truncReason, errCode, errMessage)
		s.recordAudit(requestID, actor.ID, attached.connectionID, attached.databaseName, "sql.query", string(snap.Status), snap.DurationMS)
	}()

	db, target, err := s.poolReg.GetOrOpen(execCtx, actor, attached.connectionID, connections.PoolModeQueryRead)
	if err != nil {
		domErr := mysql.ClassifyError(err)
		errCode, errMessage = string(domErr.Code), domErr.Message
		_ = writeNDJSONTerminal(w, flusher, &bytesSent, StreamTerminalEvent{
			Type:         "terminal",
			Status:       StatusFailed,
			CancelState:  CancelStateNone,
			DurationMS:   time.Since(start).Milliseconds(),
			ErrorCode:    errCode,
			ErrorMessage: errMessage,
		})
		return nil
	}

	conn, err := db.Conn(execCtx)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			termStatus = StatusCancelled
			termCancel = CancelStateLocalStopped
			errCode, errMessage = "cancelled", "query cancelled before acquiring database connection"
		} else {
			domErr := mysql.ClassifyError(err)
			errCode, errMessage = string(domErr.Code), domErr.Message
		}
		_ = writeNDJSONTerminal(w, flusher, &bytesSent, StreamTerminalEvent{
			Type:         "terminal",
			Status:       termStatus,
			CancelState:  termCancel,
			DurationMS:   time.Since(start).Milliseconds(),
			ErrorCode:    errCode,
			ErrorMessage: errMessage,
		})
		return nil
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(cleanupCtx, "SET SESSION TRANSACTION READ WRITE"); err != nil {
			discardReadConnection(conn)
		}
		_ = conn.Close()
	}()

	version, connID, err := readConnVersionAndID(execCtx, conn)
	if err != nil {
		domErr := mysql.ClassifyError(err)
		errCode, errMessage = string(domErr.Code), domErr.Message
		_ = writeNDJSONTerminal(w, flusher, &bytesSent, StreamTerminalEvent{
			Type:         "terminal",
			Status:       StatusFailed,
			CancelState:  CancelStateNone,
			DurationMS:   time.Since(start).Milliseconds(),
			ErrorCode:    errCode,
			ErrorMessage: errMessage,
		})
		return nil
	}
	srvConnID = connID
	srvVerified = connID > 0
	if srvVerified {
		s.registry.MarkServerOwnership(queryID, srvConnID)
	}
	caps := mysql.CapabilitiesFromVersion(version)

	if attached.databaseName != "" && attached.databaseName != target.Profile.DefaultDatabase {
		restore, err := useReadSchema(execCtx, conn, attached.databaseName)
		if err != nil {
			domErr := mysql.ClassifyError(err)
			errCode, errMessage = string(domErr.Code), domErr.Message
			if errors.Is(err, mysql.ErrInvalidIdentifier) {
				errCode, errMessage = "bad_request", "invalid target schema identifier"
			}
			_ = writeNDJSONTerminal(w, flusher, &bytesSent, StreamTerminalEvent{
				Type:                    "terminal",
				Status:                  StatusFailed,
				CancelState:             CancelStateNone,
				DurationMS:              time.Since(start).Milliseconds(),
				ErrorCode:               errCode,
				ErrorMessage:            errMessage,
				ServerOwnershipVerified: srvVerified,
			})
			return nil
		}
		defer restore()
	}

	// Defense-in-depth session read-only guard and server-side query timeout.
	if _, err := conn.ExecContext(execCtx, "SET SESSION TRANSACTION READ ONLY"); err != nil && strings.HasPrefix(actor.ID, storage.DatabaseSessionPrefix) {
		discardReadConnection(conn)
		errCode, errMessage = "connection_unavailable", "could not set the database session to read-only"
		_ = writeNDJSONTerminal(w, flusher, &bytesSent, StreamTerminalEvent{
			Type: "terminal", Status: StatusFailed, CancelState: CancelStateNone,
			DurationMS: time.Since(start).Milliseconds(), ErrorCode: errCode, ErrorMessage: errMessage,
			ServerOwnershipVerified: srvVerified,
		})
		return nil
	}
	applySessionQueryTimeout(execCtx, conn, caps.Dialect, timeout)
	defer resetSessionQueryTimeout(conn, caps.Dialect)

	sqlRows, err := conn.QueryContext(execCtx, attached.cleanSQL)
	if err != nil {
		termStatus, termCancel, errCode, errMessage = s.handleExecutionInterruption(actor, attached.connectionID, queryID, srvConnID, srvVerified, clientDisconnected, err)
		_ = writeNDJSONTerminal(w, flusher, &bytesSent, StreamTerminalEvent{
			Type:                    "terminal",
			Status:                  termStatus,
			CancelState:             termCancel,
			DurationMS:              time.Since(start).Milliseconds(),
			ErrorCode:               errCode,
			ErrorMessage:            errMessage,
			ServerOwnershipVerified: srvVerified,
		})
		return nil
	}
	defer sqlRows.Close()

	colTypes, err := sqlRows.ColumnTypes()
	if err != nil {
		domErr := mysql.ClassifyError(err)
		errCode, errMessage = string(domErr.Code), domErr.Message
		_ = writeNDJSONTerminal(w, flusher, &bytesSent, StreamTerminalEvent{
			Type:                    "terminal",
			Status:                  StatusFailed,
			CancelState:             CancelStateNone,
			DurationMS:              time.Since(start).Milliseconds(),
			ErrorCode:               errCode,
			ErrorMessage:            errMessage,
			ServerOwnershipVerified: srvVerified,
		})
		return nil
	}
	if len(colTypes) > attached.limits.MaxColumns {
		errCode = string(database.ErrResultLimit)
		errMessage = fmt.Sprintf("result returned %d columns, exceeding maximum %d", len(colTypes), attached.limits.MaxColumns)
		_ = writeNDJSONTerminal(w, flusher, &bytesSent, StreamTerminalEvent{
			Type:                    "terminal",
			Status:                  StatusFailed,
			CancelState:             CancelStateNone,
			DurationMS:              time.Since(start).Milliseconds(),
			ErrorCode:               errCode,
			ErrorMessage:            errMessage,
			ServerOwnershipVerified: srvVerified,
		})
		return nil
	}

	cols := make([]ColumnMeta, len(colTypes))
	for i, ct := range colTypes {
		dbType := strings.ToLower(ct.DatabaseTypeName())
		nullable, _ := ct.Nullable()
		cols[i] = ColumnMeta{
			Ordinal:      i,
			Name:         ct.Name(),
			DatabaseType: ct.DatabaseTypeName(),
			IsBinary:     mysql.IsBinaryDataType(dbType),
			IsNumeric:    mysql.IsNumericDataType(dbType),
			Nullable:     nullable,
		}
	}

	meta, err := encodeNDJSONLine(StreamMetaEvent{
		Type:          "meta",
		QueryID:       queryID,
		StatementType: attached.stmtType,
		Columns:       cols,
		Limits:        attached.limits,
	})
	if err != nil || int64(len(meta))+streamTerminalReserve > attached.limits.MaxBytes {
		termStatus, truncated, truncReason = StatusTruncated, true, "byte_limit"
		_ = writeNDJSONTerminal(w, flusher, &bytesSent, StreamTerminalEvent{
			Type:                    "terminal",
			Status:                  termStatus,
			CancelState:             termCancel,
			Truncated:               truncated,
			TruncationReason:        truncReason,
			DurationMS:              time.Since(start).Milliseconds(),
			ServerOwnershipVerified: srvVerified,
		})
		return nil
	}
	if wErr := writeStreamFrame(w, &bytesSent, meta); wErr != nil {
		termStatus, termCancel, errCode, errMessage = s.stopAfterClientWriteFailure(actor, attached.connectionID, queryID, srvConnID, srvVerified, wErr)
		return nil
	}
	if flusher != nil {
		flusher.Flush()
	}

	// Keep target reads cancellable while the writer flushes a sparse batch on its own deadline.
	incoming := make(chan streamRow)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		scanStreamRows(execCtx, sqlRows, cols, attached.limits, incoming)
	}()
	defer func() {
		select {
		case <-readDone:
		default:
			execCancel()
			<-readDone
		}
	}()

	batch := streamBatch{rowLimit: streamMinBatchRows}
	timer := time.NewTimer(streamBatchDelay)
	timer.Stop()
	defer timer.Stop()
	var deadline <-chan time.Time
	flushBatch := func(full bool) error {
		if deadline != nil {
			timer.Stop()
			deadline = nil
		}
		return batch.flush(w, flusher, &rowsReturned, &bytesSent, full)
	}

	var readErr, writeErr error
readLoop:
	for {
		select {
		case <-execCtx.Done():
			readErr = execCtx.Err()
			break readLoop
		case <-deadline:
			if writeErr = flushBatch(false); writeErr != nil {
				break readLoop
			}
		case event, ok := <-incoming:
			if !ok {
				readErr = execCtx.Err()
				break readLoop
			}
			if event.err != nil {
				readErr = event.err
				break readLoop
			}
			if event.limit != "" {
				truncated, truncReason = true, event.limit
				break readLoop
			}
			if len(batch.rows) > 0 && batch.lengthWith(event.data, rowsReturned, bytesSent) > streamBatchBytes {
				if writeErr = flushBatch(true); writeErr != nil {
					break readLoop
				}
			}
			if bytesSent+batch.lengthWith(event.data, rowsReturned, bytesSent)+streamTerminalReserve > attached.limits.MaxBytes {
				truncated, truncReason = true, "byte_limit"
				break readLoop
			}
			batch.append(event.data)
			if len(batch.rows) >= batch.rowLimit || batch.lengthWith(nil, rowsReturned, bytesSent) >= streamBatchBytes {
				if writeErr = flushBatch(true); writeErr != nil {
					break readLoop
				}
			} else if deadline == nil {
				timer.Reset(streamBatchDelay)
				deadline = timer.C
			}
		}
	}

	if writeErr == nil && ctx.Err() == nil {
		writeErr = flushBatch(false)
	}
	if writeErr != nil || ctx.Err() != nil {
		termStatus, termCancel, errCode, errMessage = s.stopAfterClientWriteFailure(actor, attached.connectionID, queryID, srvConnID, srvVerified, errors.Join(writeErr, ctx.Err()))
		return nil
	}
	if readErr != nil {
		termStatus, termCancel, errCode, errMessage = s.handleExecutionInterruption(actor, attached.connectionID, queryID, srvConnID, srvVerified, clientDisconnected, readErr)
		_ = writeNDJSONTerminal(w, flusher, &bytesSent, StreamTerminalEvent{
			Type:                    "terminal",
			Status:                  termStatus,
			CancelState:             termCancel,
			RowsReturned:            rowsReturned,
			BytesSent:               bytesSent,
			DurationMS:              time.Since(start).Milliseconds(),
			ErrorCode:               errCode,
			ErrorMessage:            errMessage,
			ServerOwnershipVerified: srvVerified,
		})
		return nil
	}

	if truncated {
		termStatus = StatusTruncated
	} else {
		termStatus = StatusCompleted
	}
	termCancel = CancelStateNone
	_ = writeNDJSONTerminal(w, flusher, &bytesSent, StreamTerminalEvent{
		Type:                    "terminal",
		Status:                  termStatus,
		CancelState:             termCancel,
		RowsReturned:            rowsReturned,
		BytesSent:               bytesSent,
		Truncated:               truncated,
		TruncationReason:        truncReason,
		DurationMS:              time.Since(start).Milliseconds(),
		ServerOwnershipVerified: srvVerified,
	})
	return nil
}

// Cancel requests cancellation of an active or queued query and performs scoped KILL QUERY when safe.
func (s *Service) Cancel(ctx context.Context, actor storage.User, queryID, requestID string) (CancelResponse, error) {
	snap, srvID, verified, signalled, err := s.registry.BeginCancel(actor, queryID)
	if err != nil {
		return CancelResponse{}, err
	}
	if !signalled {
		return CancelResponse{
			QueryID:             queryID,
			Status:              snap.Status,
			CancelState:         snap.CancelState,
			LocalStopped:        true,
			ServerKillAttempted: false,
			ServerKillConfirmed: snap.CancelState == CancelStateServerConfirmed,
			Message:             fmt.Sprintf("query is already in terminal state %q", snap.Status),
		}, nil
	}
	if snap.Status == StatusCancelled {
		s.recordAudit(requestID, actor.ID, snap.ConnectionID, snap.DatabaseName, "sql.cancel", string(CancelStateLocalStopped), snap.DurationMS)
		return CancelResponse{
			QueryID:             queryID,
			Status:              StatusCancelled,
			CancelState:         CancelStateLocalStopped,
			LocalStopped:        true,
			ServerKillAttempted: false,
			ServerKillConfirmed: false,
			Message:             "queued query reservation cancelled before execution",
		}, nil
	}

	resp := CancelResponse{
		QueryID:      queryID,
		Status:       snap.Status,
		CancelState:  CancelStateLocalStopped,
		LocalStopped: true,
		Message:      "local stream cancellation signalled",
	}

	if s.cfg.AllowServerKill && verified && srvID > 0 {
		resp.ServerKillAttempted = true
		killState, confirmed, msg := s.tryServerKill(actor, snap.ConnectionID, srvID)
		s.registry.SetCancelOutcome(queryID, killState)
		resp.CancelState = killState
		resp.ServerKillConfirmed = confirmed
		resp.Message = msg
	} else if !s.cfg.AllowServerKill || !verified {
		s.registry.SetCancelOutcome(queryID, CancelStateLocalStopped)
		resp.Message = "local query stream cancelled; server thread ownership unavailable for remote KILL QUERY"
	}

	s.recordAudit(requestID, actor.ID, snap.ConnectionID, snap.DatabaseName, "sql.cancel", string(resp.CancelState), snap.DurationMS)
	return resp, nil
}

// GetStatus returns current metadata and counters for queryID after owner/admin authorization.
func (s *Service) GetStatus(_ context.Context, actor storage.User, queryID string) (QuerySnapshot, error) {
	return s.registry.GetStatus(actor, queryID)
}

// Explain runs plain EXPLAIN on SELECT / WITH ... SELECT statements without executing the query itself.
func (s *Service) Explain(ctx context.Context, actor storage.User, connectionID, requestID string, req ExplainRequest) (ExplainResponse, error) {
	start := time.Now()
	target, err := s.connSvc.ResolveDialTarget(ctx, actor, connectionID)
	if err != nil {
		return ExplainResponse{}, err
	}
	cls, err := ClassifyReadOnlySQL(req.SQL, s.cfg.MaxSQLBytes)
	if err != nil {
		return ExplainResponse{}, err
	}
	if !cls.CanExplain {
		return ExplainResponse{}, ErrExplainUnsupported
	}

	cleanSchema := strings.TrimSpace(req.Schema)
	if cleanSchema != "" {
		if err := s.validateSchemaAllowed(ctx, actor, connectionID, cleanSchema); err != nil {
			return ExplainResponse{}, err
		}
	}

	qCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	db, _, err := s.poolReg.GetOrOpen(qCtx, actor, connectionID, connections.PoolModeRead)
	if err != nil {
		return ExplainResponse{}, err
	}
	conn, err := db.Conn(qCtx)
	if err != nil {
		return ExplainResponse{}, mysql.ClassifyError(err)
	}
	defer func() {
		cleanupCtx, cCancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cCancel()
		if _, err := conn.ExecContext(cleanupCtx, "SET SESSION TRANSACTION READ WRITE"); err != nil {
			discardReadConnection(conn)
		}
		_ = conn.Close()
	}()

	version, _, err := readConnVersionAndID(qCtx, conn)
	if err != nil {
		return ExplainResponse{}, mysql.ClassifyError(err)
	}
	caps := mysql.CapabilitiesFromVersion(version)

	dbName := cleanSchema
	if dbName == "" {
		dbName = target.Profile.DefaultDatabase
	}
	if cleanSchema != "" && cleanSchema != target.Profile.DefaultDatabase {
		restore, err := useReadSchema(qCtx, conn, cleanSchema)
		if err != nil {
			if errors.Is(err, mysql.ErrInvalidIdentifier) {
				return ExplainResponse{}, err
			}
			return ExplainResponse{}, mysql.ClassifyError(err)
		}
		defer restore()
	}

	if _, err := conn.ExecContext(qCtx, "SET SESSION TRANSACTION READ ONLY"); err != nil && strings.HasPrefix(actor.ID, storage.DatabaseSessionPrefix) {
		discardReadConnection(conn)
		return ExplainResponse{}, &database.DomainError{Code: database.ErrConnectionUnavailable, Message: "could not set the database session to read-only"}
	}
	applySessionQueryTimeout(qCtx, conn, caps.Dialect, 10*time.Second)
	defer resetSessionQueryTimeout(conn, caps.Dialect)

	sqlRows, err := conn.QueryContext(qCtx, "EXPLAIN "+cls.CleanSQL)
	if err != nil {
		domErr := mysql.ClassifyError(err)
		s.recordAudit(requestID, actor.ID, connectionID, dbName, "sql.explain", "failed", time.Since(start).Milliseconds())
		return ExplainResponse{}, domErr
	}
	defer sqlRows.Close()

	colNames, err := sqlRows.Columns()
	if err != nil {
		return ExplainResponse{}, mysql.ClassifyError(err)
	}

	planRows := make([]ExplainPlanRow, 0, 4)
	warnings := make([]string, 0, 4)
	seenWarnings := make(map[string]bool)
	addWarning := func(msg string) {
		if !seenWarnings[msg] {
			seenWarnings[msg] = true
			warnings = append(warnings, msg)
		}
	}

	var maxEstRows int64
	for sqlRows.Next() {
		raws := make([]sql.RawBytes, len(colNames))
		dests := make([]any, len(colNames))
		for i := range raws {
			dests[i] = &raws[i]
		}
		if err := sqlRows.Scan(dests...); err != nil {
			return ExplainResponse{}, mysql.ClassifyError(err)
		}
		var pr ExplainPlanRow
		for i, name := range colNames {
			val := string(raws[i])
			switch strings.ToLower(name) {
			case "id":
				pr.ID = val
			case "select_type":
				pr.SelectType = val
			case "table":
				pr.Table = val
			case "partitions":
				pr.Partitions = val
			case "type":
				pr.Type = val
			case "possible_keys":
				pr.PossibleKeys = val
			case "key":
				pr.Key = val
			case "key_len":
				pr.KeyLen = val
			case "ref":
				pr.Ref = val
			case "rows":
				if n, pErr := strconv.ParseInt(strings.TrimSpace(val), 10, 64); pErr == nil {
					pr.Rows = n
				}
			case "filtered":
				pr.Filtered = val
			case "extra":
				pr.Extra = val
			}
		}
		if pr.Rows > maxEstRows {
			maxEstRows = pr.Rows
		}
		if strings.EqualFold(pr.Type, "ALL") && pr.Table != "" {
			addWarning(fmt.Sprintf("Full table scan (type=ALL) on %s (~%d estimated rows)", pr.Table, pr.Rows))
		}
		if strings.Contains(pr.Extra, "Using filesort") {
			addWarning("Optimizer requires filesort (`Using filesort`)")
		}
		if strings.Contains(pr.Extra, "Using temporary") {
			addWarning("Optimizer creates an intermediate temporary table (`Using temporary`)")
		}
		if pr.Rows > 100000 {
			addWarning(fmt.Sprintf("Large estimated row scan (~%d rows); consider tightening WHERE filters or adding LIMIT", pr.Rows))
		}
		planRows = append(planRows, pr)
	}
	if err := sqlRows.Err(); err != nil {
		return ExplainResponse{}, mysql.ClassifyError(err)
	}

	durMS := time.Since(start).Milliseconds()
	s.recordAudit(requestID, actor.ID, connectionID, dbName, "sql.explain", "ok", durMS)
	return ExplainResponse{
		Dialect:          caps.Dialect,
		Version:          caps.Version,
		Rows:             planRows,
		Warnings:         warnings,
		EstimatedRowsMax: maxEstRows,
		DurationMS:       durMS,
	}, nil
}

func (s *Service) handleExecutionInterruption(actor storage.User, connID, queryID string, srvConnID uint64, srvVerified bool, clientDisconnected <-chan struct{}, execErr error) (QueryStatus, CancelState, string, string) {
	select {
	case <-clientDisconnected:
		return s.stopAfterClientWriteFailure(actor, connID, queryID, srvConnID, srvVerified, execErr)
	default:
	}

	snap, snapErr := s.registry.GetStatus(actor, queryID)
	wasCancelRequested := snapErr == nil && (snap.CancelState == CancelStateRequested || snap.CancelState == CancelStateServerConfirmed || snap.CancelState == CancelStateUnknownOutcome)

	if errors.Is(execErr, context.Canceled) || wasCancelRequested {
		if snapErr == nil && (snap.CancelState == CancelStateServerConfirmed || snap.CancelState == CancelStateUnknownOutcome) {
			return StatusCancelled, snap.CancelState, "cancelled", "query cancelled"
		}
		state := CancelStateLocalStopped
		if s.cfg.AllowServerKill && srvVerified && srvConnID > 0 {
			state, _, _ = s.tryServerKill(actor, connID, srvConnID)
		}
		return StatusCancelled, state, "cancelled", "query cancelled"
	}

	if errors.Is(execErr, context.DeadlineExceeded) {
		state := CancelStateLocalStopped
		if s.cfg.AllowServerKill && srvVerified && srvConnID > 0 {
			state, _, _ = s.tryServerKill(actor, connID, srvConnID)
		}
		return StatusFailed, state, string(database.ErrQueryTimeout), "query execution timed out"
	}

	domErr := mysql.ClassifyError(execErr)
	if domErr.Code == database.ErrQueryTimeout {
		return StatusFailed, CancelStateLocalStopped, string(domErr.Code), domErr.Message
	}
	return StatusFailed, CancelStateNone, string(domErr.Code), domErr.Message
}

func (s *Service) stopAfterClientWriteFailure(actor storage.User, connID, queryID string, srvConnID uint64, srvVerified bool, writeErr error) (QueryStatus, CancelState, string, string) {
	state := CancelStateLocalStopped
	if s.cfg.AllowServerKill && srvVerified && srvConnID > 0 {
		state, _, _ = s.tryServerKill(actor, connID, srvConnID)
	}
	return StatusCancelled, state, "client_disconnected", fmt.Sprintf("client disconnected while streaming (%v)", writeErr != nil)
}

func (s *Service) tryServerKill(actor storage.User, connectionID string, serverConnID uint64) (CancelState, bool, string) {
	if serverConnID == 0 {
		return CancelStateLocalStopped, false, "server connection ID unavailable; local stream stopped"
	}
	killCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	db, _, err := s.poolReg.GetOrOpen(killCtx, actor, connectionID, connections.PoolModeRead)
	if err != nil {
		return CancelStateUnknownOutcome, false, "local stream stopped, but failed to acquire connection to run KILL QUERY"
	}

	// serverConnID is an unsigned integer retrieved directly from SELECT CONNECTION_ID().
	killSQL := fmt.Sprintf("KILL QUERY %d", serverConnID)
	if _, err := db.ExecContext(killCtx, killSQL); err != nil {
		var mErr *mysqldriver.MySQLError
		if errors.As(err, &mErr) {
			if mErr.Number == 1094 {
				// Unknown thread id means the statement finished cleanly before KILL QUERY arrived.
				return CancelStateLocalStopped, false, "local stream stopped; server query already finished"
			}
			if mErr.Number == 1095 || mErr.Number == 1227 {
				return CancelStateUnknownOutcome, false, fmt.Sprintf("local stream stopped, but server rejected KILL QUERY (code %d)", mErr.Number)
			}
		}
		return CancelStateUnknownOutcome, false, "local stream stopped; server cancellation status is unknown"
	}
	return CancelStateServerConfirmed, true, "server confirmed KILL QUERY for pinned connection"
}

func (s *Service) validateSchemaAllowed(ctx context.Context, actor storage.User, connectionID, targetSchema string) error {
	schemas, _, err := s.schemaSvc.ListSchemas(ctx, actor, connectionID, false)
	if err != nil {
		return err
	}
	for _, sc := range schemas {
		if sc.Name == targetSchema {
			return nil
		}
	}
	return fmt.Errorf("%w: unknown schema %q for this connection", ErrInvalidQuery, targetSchema)
}

func (s *Service) recordAudit(requestID, actorID, connID, dbName, category, status string, durMS int64) {
	if s.auditRec == nil {
		return
	}
	s.auditRec.Record(context.Background(), audit.EventInput{
		RequestID:         requestID,
		ActorUserID:       actorID,
		ConnectionID:      connID,
		DatabaseName:      dbName,
		OperationCategory: category,
		Status:            status,
		DurationMS:        durMS,
	})
}

func readConnVersionAndID(ctx context.Context, conn *sql.Conn) (string, uint64, error) {
	var ver string
	var cid uint64
	if err := conn.QueryRowContext(ctx, "SELECT VERSION(), CONNECTION_ID()").Scan(&ver, &cid); err != nil {
		return "", 0, err
	}
	return ver, cid, nil
}

func useReadSchema(ctx context.Context, conn *sql.Conn, schema string) (restore func(), err error) {
	quotedSchema, err := mysql.QuoteIdentifier(schema)
	if err != nil {
		return nil, err
	}
	var previous sql.NullString
	if err := conn.QueryRowContext(ctx, "SELECT DATABASE()").Scan(&previous); err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "USE "+quotedSchema); err != nil {
		discardReadConnection(conn)
		return nil, err
	}
	return func() {
		// USE cannot restore a session that started without a default schema.
		if !previous.Valid {
			discardReadConnection(conn)
			return
		}
		quotedPrevious, err := mysql.QuoteIdentifier(previous.String)
		if err != nil {
			discardReadConnection(conn)
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if _, err := conn.ExecContext(cleanupCtx, "USE "+quotedPrevious); err != nil {
			discardReadConnection(conn)
		}
	}, nil
}

func discardReadConnection(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

func applySessionQueryTimeout(ctx context.Context, conn *sql.Conn, dialect database.Dialect, d time.Duration) {
	if dialect == database.DialectMariaDB {
		secs := d.Seconds()
		if secs < 1 {
			secs = 1
		}
		_, _ = conn.ExecContext(ctx, "SET SESSION max_statement_time = ?", secs)
		return
	}
	ms := d.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	_, _ = conn.ExecContext(ctx, "SET SESSION max_execution_time = ?", ms)
}

func resetSessionQueryTimeout(conn *sql.Conn, dialect database.Dialect) {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	stmt := "SET SESSION max_execution_time = 0"
	if dialect == database.DialectMariaDB {
		stmt = "SET SESSION max_statement_time = 0"
	}
	if _, err := conn.ExecContext(cleanupCtx, stmt); err != nil {
		discardReadConnection(conn)
	}
}

func encodeNDJSONLine(payload any) ([]byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}

func writeNDJSONLine(w io.Writer, bytesSent *int64, payload any) error {
	frame, err := encodeNDJSONLine(payload)
	if err != nil {
		return err
	}
	return writeStreamFrame(w, bytesSent, frame)
}

func writeNDJSONTerminal(w io.Writer, flusher Flusher, bytesSent *int64, ev StreamTerminalEvent) error {
	ev.BytesSent = *bytesSent
	err := writeNDJSONLine(w, bytesSent, ev)
	if flusher != nil {
		flusher.Flush()
	}
	return err
}
