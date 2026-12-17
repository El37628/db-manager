package query

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/google/uuid"
)

const (
	finishedRetention = 15 * time.Minute
	maxQueryRecords   = 2048
)

type executionRecord struct {
	id            string
	connectionID  string
	databaseName  string
	actorUserID   string
	actorRole     storage.UserRole
	cleanSQL      string
	statementType string
	canExplain    bool
	limits        AppliedLimits

	status           QueryStatus
	cancelState      CancelState
	rowsReturned     int64
	bytesSent        int64
	truncated        bool
	truncationReason string
	errorCode        string
	errorMessage     string

	serverConnID            uint64
	serverOwnershipVerified bool

	createdAt  time.Time
	startedAt  *time.Time
	finishedAt *time.Time
	expiresAt  time.Time
	cancelFn   context.CancelFunc
}

type attachedExecution struct {
	id           string
	connectionID string
	databaseName string
	cleanSQL     string
	stmtType     string
	limits       AppliedLimits
}

// Registry tracks active and queued queries, enforces concurrency caps, and reaps stale reservations.
type Registry struct {
	cfg      ServiceConfig
	auditRec *audit.Recorder
	now      func() time.Time

	mu      sync.Mutex
	entries map[string]*executionRecord
	closed  bool
	stopCh  chan struct{}
	doneCh  chan struct{}
}

// NewRegistry initializes the bounded query execution registry and starts its background reaper.
func NewRegistry(cfg ServiceConfig, auditRec *audit.Recorder) *Registry {
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	r := &Registry{
		cfg:      cfg,
		auditRec: auditRec,
		now:      nowFn,
		entries:  make(map[string]*executionRecord),
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
	go r.reapLoop()
	return r
}

// Reserve allocates bounded query execution capacity before single-consumer stream attachment.
func (r *Registry) Reserve(actor storage.User, connID, dbName string, cls ClassifiedStatement, limits AppliedLimits) (CreateResponse, error) {
	now := r.now().UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return CreateResponse{}, ErrCapacityExceeded
	}
	r.reapLocked(now)

	var totalLive, totalQueued, profileLive, userLive int
	for _, rec := range r.entries {
		if rec.status != StatusQueued && rec.status != StatusRunning {
			continue
		}
		totalLive++
		if rec.status == StatusQueued {
			totalQueued++
		}
		if rec.connectionID == connID {
			profileLive++
		}
		if rec.actorUserID == actor.ID {
			userLive++
		}
	}

	if totalQueued >= r.cfg.MaxQueued {
		return CreateResponse{}, fmt.Errorf("%w: query queue is full (%d queued)", ErrCapacityExceeded, r.cfg.MaxQueued)
	}
	if totalLive >= r.cfg.MaxActiveGlobal {
		return CreateResponse{}, fmt.Errorf("%w: global active query limit (%d) reached", ErrCapacityExceeded, r.cfg.MaxActiveGlobal)
	}
	if profileLive >= r.cfg.MaxActivePerProfile {
		return CreateResponse{}, fmt.Errorf("%w: connection active query limit (%d) reached", ErrCapacityExceeded, r.cfg.MaxActivePerProfile)
	}
	if userLive >= r.cfg.MaxActivePerUser {
		return CreateResponse{}, fmt.Errorf("%w: per-user active query limit (%d) reached", ErrCapacityExceeded, r.cfg.MaxActivePerUser)
	}

	if len(r.entries) >= maxQueryRecords {
		var oldest *executionRecord
		for _, candidate := range r.entries {
			if candidate.finishedAt != nil && (oldest == nil || candidate.finishedAt.Before(*oldest.finishedAt)) {
				oldest = candidate
			}
		}
		if oldest == nil {
			return CreateResponse{}, ErrCapacityExceeded
		}
		delete(r.entries, oldest.id)
	}

	id := uuid.NewString()
	exp := now.Add(r.cfg.AttachTTL)
	r.entries[id] = &executionRecord{
		id:            id,
		connectionID:  connID,
		databaseName:  dbName,
		actorUserID:   actor.ID,
		actorRole:     actor.Role,
		cleanSQL:      cls.CleanSQL,
		statementType: cls.StatementType,
		canExplain:    cls.CanExplain,
		limits:        limits,
		status:        StatusQueued,
		cancelState:   CancelStateNone,
		createdAt:     now,
		expiresAt:     exp,
	}
	return CreateResponse{
		QueryID:       id,
		Status:        StatusQueued,
		StatementType: cls.StatementType,
		CanExplain:    cls.CanExplain,
		Limits:        limits,
		ExpiresAt:     exp,
	}, nil
}

// Attach transitions a queued reservation owned by actor into an active single-consumer stream.
func (r *Registry) Attach(actor storage.User, queryID string, cancelFn context.CancelFunc) (attachedExecution, error) {
	now := r.now().UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reapLocked(now)

	rec, ok := r.entries[queryID]
	if !ok {
		return attachedExecution{}, ErrQueryNotFound
	}
	if rec.actorUserID != actor.ID {
		return attachedExecution{}, ErrQueryForbidden
	}
	if rec.status != StatusQueued {
		return attachedExecution{}, ErrQueryAlreadyAttached
	}
	if now.After(rec.expiresAt) {
		r.expireLocked(rec, now)
		return attachedExecution{}, ErrQueryNotFound
	}

	rec.status = StatusRunning
	rec.startedAt = &now
	rec.cancelFn = cancelFn
	return attachedExecution{
		id:           rec.id,
		connectionID: rec.connectionID,
		databaseName: rec.databaseName,
		cleanSQL:     rec.cleanSQL,
		stmtType:     rec.statementType,
		limits:       rec.limits,
	}, nil
}

// MarkServerOwnership records the verified pinned server CONNECTION_ID() for scoped KILL QUERY.
func (r *Registry) MarkServerOwnership(queryID string, serverConnID uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rec, ok := r.entries[queryID]; ok && rec.status == StatusRunning && serverConnID > 0 {
		rec.serverConnID = serverConnID
		rec.serverOwnershipVerified = true
	}
}

// BeginCancel validates ownership/admin access, invokes the local cancelFn, and returns pinned server info if active.
func (r *Registry) BeginCancel(actor storage.User, queryID string) (QuerySnapshot, uint64, bool, bool, error) {
	now := r.now().UTC()
	r.mu.Lock()
	rec, ok := r.entries[queryID]
	if !ok {
		r.mu.Unlock()
		return QuerySnapshot{}, 0, false, false, ErrQueryNotFound
	}
	if rec.actorUserID != actor.ID && actor.Role != storage.RoleAdmin {
		r.mu.Unlock()
		return QuerySnapshot{}, 0, false, false, ErrQueryForbidden
	}

	// Still queued and never started: cancel immediately without remote KILL.
	if rec.status == StatusQueued {
		rec.status = StatusCancelled
		rec.cancelState = CancelStateLocalStopped
		rec.finishedAt = &now
		rec.cleanSQL = ""
		snap := rec.snapshotLocked(now)
		r.mu.Unlock()
		return snap, 0, false, true, nil
	}

	if rec.status != StatusRunning {
		snap := rec.snapshotLocked(now)
		r.mu.Unlock()
		return snap, 0, false, false, nil
	}

	rec.cancelState = CancelStateRequested
	cancelFn := rec.cancelFn
	srvID := rec.serverConnID
	verified := rec.serverOwnershipVerified
	snap := rec.snapshotLocked(now)
	r.mu.Unlock()

	if cancelFn != nil {
		cancelFn()
	}
	return snap, srvID, verified, true, nil
}

// ServerKillTarget returns current running server connection ownership details if still active.
func (r *Registry) ServerKillTarget(queryID string) (string, uint64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.entries[queryID]
	if !ok || rec.status != StatusRunning || !rec.serverOwnershipVerified || rec.serverConnID == 0 {
		return "", 0, false
	}
	return rec.connectionID, rec.serverConnID, true
}

// SetCancelOutcome updates cancel_state atomically during execution teardown.
func (r *Registry) SetCancelOutcome(queryID string, state CancelState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if rec, ok := r.entries[queryID]; ok {
		rec.cancelState = state
	}
}

// Finish records terminal metrics and clears SQL text from in-memory tracking.
func (r *Registry) Finish(queryID string, status QueryStatus, cancelState CancelState, rowsReturned, bytesSent int64, truncated bool, truncReason, errCode, errMsg string) QuerySnapshot {
	now := r.now().UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.entries[queryID]
	if !ok {
		return QuerySnapshot{QueryID: queryID, Status: status}
	}
	rec.status = status
	if cancelState != "" && cancelState != CancelStateNone {
		rec.cancelState = cancelState
	} else if rec.cancelState == CancelStateRequested && status == StatusCancelled {
		rec.cancelState = CancelStateLocalStopped
	}
	rec.rowsReturned = rowsReturned
	rec.bytesSent = bytesSent
	rec.truncated = truncated
	rec.truncationReason = truncReason
	rec.errorCode = errCode
	rec.errorMessage = errMsg
	rec.finishedAt = &now
	rec.cancelFn = nil
	rec.cleanSQL = "" // Never retain arbitrary SQL text in long-lived status records.
	return rec.snapshotLocked(now)
}

// GetStatus returns current metadata for a query visible to its owner or an administrator.
func (r *Registry) GetStatus(actor storage.User, queryID string) (QuerySnapshot, error) {
	now := r.now().UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reapLocked(now)
	rec, ok := r.entries[queryID]
	if !ok {
		return QuerySnapshot{}, ErrQueryNotFound
	}
	if rec.actorUserID != actor.ID && actor.Role != storage.RoleAdmin {
		return QuerySnapshot{}, ErrQueryForbidden
	}
	return rec.snapshotLocked(now), nil
}

// ExpireNow triggers deterministic reaping for tests.
func (r *Registry) ExpireNow() {
	now := r.now().UTC()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reapLocked(now)
}

// Close stops background reaping and cancels any running queries during graceful shutdown.
func (r *Registry) Close() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	close(r.stopCh)
	var cancels []context.CancelFunc
	for _, rec := range r.entries {
		if rec.cancelFn != nil {
			cancels = append(cancels, rec.cancelFn)
		}
	}
	r.mu.Unlock()

	for _, fn := range cancels {
		fn()
	}
	<-r.doneCh
}

func (r *Registry) reapLoop() {
	defer close(r.doneCh)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.stopCh:
			return
		case <-ticker.C:
			r.ExpireNow()
		}
	}
}

func (r *Registry) reapLocked(now time.Time) {
	for id, rec := range r.entries {
		if rec.status == StatusQueued && now.After(rec.expiresAt) {
			r.expireLocked(rec, now)
			continue
		}
		if rec.finishedAt != nil && now.Sub(*rec.finishedAt) >= finishedRetention {
			delete(r.entries, id)
		}
	}
}

func (r *Registry) expireLocked(rec *executionRecord, now time.Time) {
	rec.status = StatusCancelled
	rec.cancelState = CancelStateLocalStopped
	rec.errorCode = "expired"
	rec.errorMessage = "query stream was not attached before expiration"
	rec.finishedAt = &now
	rec.cleanSQL = ""
	if r.auditRec != nil {
		r.auditRec.Record(context.Background(), audit.EventInput{
			ActorUserID:       rec.actorUserID,
			ConnectionID:      rec.connectionID,
			DatabaseName:      rec.databaseName,
			OperationCategory: "sql.query",
			Status:            "expired",
			DurationMS:        now.Sub(rec.createdAt).Milliseconds(),
		})
	}
}

func (rec *executionRecord) snapshotLocked(now time.Time) QuerySnapshot {
	var dur int64
	if rec.startedAt != nil {
		end := now
		if rec.finishedAt != nil {
			end = *rec.finishedAt
		}
		dur = end.Sub(*rec.startedAt).Milliseconds()
		if dur < 0 {
			dur = 0
		}
	}
	return QuerySnapshot{
		QueryID:                 rec.id,
		ConnectionID:            rec.connectionID,
		DatabaseName:            rec.databaseName,
		StatementType:           rec.statementType,
		Status:                  rec.status,
		CancelState:             rec.cancelState,
		Limits:                  rec.limits,
		RowsReturned:            rec.rowsReturned,
		BytesSent:               rec.bytesSent,
		Truncated:               rec.truncated,
		TruncationReason:        rec.truncationReason,
		ErrorCode:               rec.errorCode,
		ErrorMessage:            rec.errorMessage,
		ServerOwnershipVerified: rec.serverOwnershipVerified,
		CreatedAt:               rec.createdAt,
		StartedAt:               rec.startedAt,
		FinishedAt:              rec.finishedAt,
		DurationMS:              dur,
	}
}
