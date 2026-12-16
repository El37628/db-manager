package query

import (
	"errors"
	"time"

	"github.com/db-manager/db-manager/internal/browse"
	"github.com/db-manager/db-manager/internal/database"
)

var (
	// ErrInvalidQuery indicates empty, oversized, or syntactically malformed SQL input.
	ErrInvalidQuery = errors.New("invalid SQL query request")
	// ErrReadOnlyViolation indicates write or locking SQL rejected in read-only mode.
	ErrReadOnlyViolation = errors.New("write or locking SQL is not permitted in read-only mode")
	// ErrUnsupportedSQL indicates multi-statement, DDL, session-mutating, or disallowed SQL.
	ErrUnsupportedSQL = errors.New("unsupported or disallowed SQL statement")
	// ErrExplainUnsupported indicates EXPLAIN was requested on a non-EXPLAINable statement.
	ErrExplainUnsupported = errors.New("EXPLAIN is supported only for SELECT and WITH ... SELECT statements")
	// ErrQueryNotFound indicates the query reservation is missing or expired.
	ErrQueryNotFound = errors.New("query execution record not found or expired")
	// ErrQueryForbidden indicates the caller is neither the query owner nor an administrator.
	ErrQueryForbidden = errors.New("not authorized to access this query")
	// ErrQueryAlreadyAttached indicates a single-consumer stream was already attached.
	ErrQueryAlreadyAttached = errors.New("query stream is already attached or completed")
	// ErrCapacityExceeded indicates global, per-profile, per-user, or queue limits are saturated.
	ErrCapacityExceeded = errors.New("query execution capacity limit reached")
)

// QueryStatus captures explicit lifecycle and terminal states for streamed queries.
type QueryStatus string

const (
	StatusQueued    QueryStatus = "queued"
	StatusRunning   QueryStatus = "running"
	StatusCompleted QueryStatus = "completed"
	StatusTruncated QueryStatus = "truncated"
	StatusFailed    QueryStatus = "failed"
	StatusCancelled QueryStatus = "cancelled"
	StatusUnknown   QueryStatus = "unknown"
)

// CancelState distinguishes cancellation request and remote KILL QUERY outcomes honestly.
type CancelState string

const (
	CancelStateNone            CancelState = "none"
	CancelStateRequested       CancelState = "cancel_requested"
	CancelStateLocalStopped    CancelState = "local_stopped"
	CancelStateServerConfirmed CancelState = "server_confirmed"
	CancelStateUnknownOutcome  CancelState = "unknown_outcome"
)

// CreateRequest reserves bounded query execution capacity before stream attachment.
type CreateRequest struct {
	SQL       string `json:"sql"`
	Schema    string `json:"schema,omitempty"`
	MaxRows   int    `json:"max_rows,omitempty"`
	TimeoutMS int    `json:"timeout_ms,omitempty"`
}

// AppliedLimits reports the clamped enforcement budgets bound to a reserved query.
type AppliedLimits struct {
	MaxRows          int   `json:"max_rows"`
	MaxBytes         int64 `json:"max_bytes"`
	MaxColumns       int   `json:"max_columns"`
	CellPreviewBytes int   `json:"cell_preview_bytes"`
	TimeoutMS        int64 `json:"timeout_ms"`
}

// CreateResponse returns an opaque query handle and applied execution limits.
type CreateResponse struct {
	QueryID       string        `json:"query_id"`
	Status        QueryStatus   `json:"status"`
	StatementType string        `json:"statement_type"`
	CanExplain    bool          `json:"can_explain"`
	Limits        AppliedLimits `json:"limits"`
	ExpiresAt     time.Time     `json:"expires_at"`
}

// QuerySnapshot exposes bounded execution status without SQL text or row payloads.
type QuerySnapshot struct {
	QueryID                 string        `json:"query_id"`
	ConnectionID            string        `json:"connection_id"`
	DatabaseName            string        `json:"database_name"`
	StatementType           string        `json:"statement_type"`
	Status                  QueryStatus   `json:"status"`
	CancelState             CancelState   `json:"cancel_state"`
	Limits                  AppliedLimits `json:"limits"`
	RowsReturned            int64         `json:"rows_returned"`
	BytesSent               int64         `json:"bytes_sent"`
	Truncated               bool          `json:"truncated"`
	TruncationReason        string        `json:"truncation_reason,omitempty"`
	ErrorCode               string        `json:"error_code,omitempty"`
	ErrorMessage            string        `json:"error_message,omitempty"`
	ServerOwnershipVerified bool          `json:"server_ownership_verified"`
	CreatedAt               time.Time     `json:"created_at"`
	StartedAt               *time.Time    `json:"started_at,omitempty"`
	FinishedAt              *time.Time    `json:"finished_at,omitempty"`
	DurationMS              int64         `json:"duration_ms"`
}

// CancelResponse describes local stream stop vs scoped server KILL QUERY verification.
type CancelResponse struct {
	QueryID             string      `json:"query_id"`
	Status              QueryStatus `json:"status"`
	CancelState         CancelState `json:"cancel_state"`
	LocalStopped        bool        `json:"local_stopped"`
	ServerKillAttempted bool        `json:"server_kill_attempted"`
	ServerKillConfirmed bool        `json:"server_kill_confirmed"`
	Message             string      `json:"message"`
}

// ExplainRequest asks the database optimizer for an advisory plan without executing the query.
type ExplainRequest struct {
	SQL    string `json:"sql"`
	Schema string `json:"schema,omitempty"`
}

// ExplainPlanRow captures standard MySQL/MariaDB EXPLAIN tabular output columns.
type ExplainPlanRow struct {
	ID           string `json:"id"`
	SelectType   string `json:"select_type"`
	Table        string `json:"table"`
	Partitions   string `json:"partitions,omitempty"`
	Type         string `json:"type"`
	PossibleKeys string `json:"possible_keys"`
	Key          string `json:"key"`
	KeyLen       string `json:"key_len"`
	Ref          string `json:"ref"`
	Rows         int64  `json:"rows"`
	Filtered     string `json:"filtered"`
	Extra        string `json:"extra"`
}

// ExplainResponse returns optimizer plan rows alongside advisory scan warnings.
type ExplainResponse struct {
	Dialect          database.Dialect `json:"dialect"`
	Version          string           `json:"version"`
	Rows             []ExplainPlanRow `json:"rows"`
	Warnings         []string         `json:"warnings"`
	EstimatedRowsMax int64            `json:"estimated_rows_max"`
	DurationMS       int64            `json:"duration_ms"`
}

// ColumnMeta describes one result-set column keyed strictly by zero-based ordinal.
type ColumnMeta struct {
	Ordinal      int    `json:"ordinal"`
	Name         string `json:"name"`
	DatabaseType string `json:"database_type"`
	IsBinary     bool   `json:"is_binary"`
	IsNumeric    bool   `json:"is_numeric"`
	Nullable     bool   `json:"nullable"`
}

// StreamMetaEvent is emitted once when result metadata is ready.
type StreamMetaEvent struct {
	Type          string        `json:"type"`
	QueryID       string        `json:"query_id"`
	StatementType string        `json:"statement_type"`
	Columns       []ColumnMeta  `json:"columns"`
	Limits        AppliedLimits `json:"limits"`
}

// StreamRowsEvent emits bounded batches of ordered cell rows.
type StreamRowsEvent struct {
	Type       string                 `json:"type"`
	Rows       [][]browse.CellPayload `json:"rows"`
	RowsSoFar  int64                  `json:"rows_so_far"`
	BytesSoFar int64                  `json:"bytes_so_far"`
}

// StreamTerminalEvent marks explicit stream completion, truncation, failure, cancellation, or unknown outcome.
type StreamTerminalEvent struct {
	Type                    string      `json:"type"`
	Status                  QueryStatus `json:"status"`
	CancelState             CancelState `json:"cancel_state"`
	RowsReturned            int64       `json:"rows_returned"`
	BytesSent               int64       `json:"bytes_sent"`
	Truncated               bool        `json:"truncated"`
	TruncationReason        string      `json:"truncation_reason,omitempty"`
	DurationMS              int64       `json:"duration_ms"`
	ErrorCode               string      `json:"error_code,omitempty"`
	ErrorMessage            string      `json:"error_message,omitempty"`
	ServerOwnershipVerified bool        `json:"server_ownership_verified"`
}
