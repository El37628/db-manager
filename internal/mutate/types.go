package mutate

import (
	"errors"
	"strings"
	"time"
)

var (
	ErrInvalidMutation      = errors.New("invalid mutation or schema request")
	ErrKeylessTableReadOnly = errors.New("table lacks a reliable primary or non-null unique key and remains read-only")
	ErrRowConflict          = errors.New("row was modified or deleted concurrently; reload before retrying")
	ErrAmbiguousRow         = errors.New("row identity matched multiple rows; mutation aborted")
	ErrInvalidConfirmation  = errors.New("confirmation token or target confirmation text is invalid")
	ErrConfirmationReplayed = errors.New("confirmation token was already consumed")
	ErrUnsupportedDDL       = errors.New("requested DDL operation or column definition is not supported")
	ErrTxNotFound           = errors.New("transaction session was not found or has expired")
	ErrTxForbidden          = errors.New("transaction session belongs to another user or connection")
	ErrTxCapacityExceeded   = errors.New("active transaction session limit reached")
	ErrTxClosed             = errors.New("transaction session is no longer open")
	ErrWriteOutcomeUnknown  = errors.New("write operation interrupted mid-flight; remote commit state is unknown")
)

// ConflictError wraps ErrRowConflict with the specific column names whose live values diverged.
type ConflictError struct {
	Columns []string
	Message string
}

func (e *ConflictError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if len(e.Columns) > 0 {
		return "row conflict on column(s): " + strings.Join(e.Columns, ", ")
	}
	return ErrRowConflict.Error()
}

func (e *ConflictError) Unwrap() error {
	return ErrRowConflict
}

// ServiceConfig tunes transaction session bounds, confirmation TTLs, and write limits.
type ServiceConfig struct {
	MaxSQLBytes        int
	WriteTimeout       time.Duration
	TxMaxActiveGlobal  int
	TxMaxActivePerUser int
	TxIdleTimeout      time.Duration
	TxMaxLifetime      time.Duration
	ConfirmTokenTTL    time.Duration
}

// CellInput carries an explicit value mode distinguishing SQL NULL, DEFAULT, and typed data.
type CellInput struct {
	Mode     string `json:"mode"` // "value", "null", "default"
	Value    string `json:"value"`
	Encoding string `json:"encoding"` // "text" (default) or "base64"
}

// RowMutationPreviewRequest builds a parameterized SQL preview and optional delete confirmation token.
type RowMutationPreviewRequest struct {
	Schema         string               `json:"schema"`
	Table          string               `json:"table"`
	Operation      string               `json:"operation"` // "insert", "update", "delete"
	Values         map[string]CellInput `json:"values"`
	Identity       map[string]CellInput `json:"identity"`
	OriginalValues map[string]CellInput `json:"original_values"`
}

// RowMutationPreviewResponse summarizes the planned mutation without executing it.
type RowMutationPreviewResponse struct {
	Operation                string   `json:"operation"`
	Target                   string   `json:"target"`
	SQLPreview               string   `json:"sql_preview"`
	Warnings                 []string `json:"warnings"`
	RequiresConfirmation     bool     `json:"requires_confirmation"`
	RequiredConfirmationText string   `json:"required_confirmation_text"`
	ConfirmationToken        string   `json:"confirmation_token,omitempty"`
}

// RowInsertRequest inserts one row using prepared placeholders and explicit NULL/DEFAULT modes.
type RowInsertRequest struct {
	Schema string               `json:"schema"`
	Table  string               `json:"table"`
	Values map[string]CellInput `json:"values"`
}

// RowUpdateRequest updates one uniquely keyed row after verifying optimistic original values under FOR UPDATE.
type RowUpdateRequest struct {
	Schema         string               `json:"schema"`
	Table          string               `json:"table"`
	Identity       map[string]CellInput `json:"identity"`
	OriginalValues map[string]CellInput `json:"original_values"`
	Values         map[string]CellInput `json:"values"`
}

// RowDeleteRequest deletes one uniquely keyed row with optimistic checks and single-use confirmation binding.
type RowDeleteRequest struct {
	Schema            string               `json:"schema"`
	Table             string               `json:"table"`
	Identity          map[string]CellInput `json:"identity"`
	OriginalValues    map[string]CellInput `json:"original_values"`
	ConfirmationToken string               `json:"confirmation_token"`
	ConfirmationText  string               `json:"confirmation_text"`
}

// RowMutationResult returns affected counts and rendered SQL summary after completion.
type RowMutationResult struct {
	Operation    string `json:"operation"`
	Target       string `json:"target"`
	AffectedRows int64  `json:"affected_rows"`
	LastInsertID *int64 `json:"last_insert_id,omitempty"`
	SQLPreview   string `json:"sql_preview"`
	DurationMS   int64  `json:"duration_ms"`
}

// SchemaOpType enumerates supported structured DDL actions.
type SchemaOpType string

const (
	SchemaOpCreateTable  SchemaOpType = "create_table"
	SchemaOpDropTable    SchemaOpType = "drop_table"
	SchemaOpAddColumn    SchemaOpType = "add_column"
	SchemaOpModifyColumn SchemaOpType = "modify_column"
	SchemaOpDropColumn   SchemaOpType = "drop_column"
	SchemaOpCreateIndex  SchemaOpType = "create_index"
	SchemaOpDropIndex    SchemaOpType = "drop_index"
)

// ColumnSpec validates structured column definitions without permitting raw arbitrary DDL fragments.
type ColumnSpec struct {
	Name          string `json:"name"`
	DataType      string `json:"data_type"`
	Length        int    `json:"length,omitempty"`
	Precision     int    `json:"precision,omitempty"`
	Scale         int    `json:"scale,omitempty"`
	Unsigned      bool   `json:"unsigned,omitempty"`
	Nullable      bool   `json:"nullable"`
	DefaultMode   string `json:"default_mode,omitempty"` // "", "none", "null", "literal", "current_timestamp"
	DefaultValue  string `json:"default_value,omitempty"`
	AutoIncrement bool   `json:"auto_increment,omitempty"`
	PrimaryKey    bool   `json:"primary_key,omitempty"`
	Comment       string `json:"comment,omitempty"`
}

// SchemaOpRequest describes a structured DDL operation for preview or execution.
type SchemaOpRequest struct {
	Schema       string       `json:"schema"`
	Table        string       `json:"table"`
	Operation    SchemaOpType `json:"operation"`
	Engine       string       `json:"engine,omitempty"`
	Columns      []ColumnSpec `json:"columns,omitempty"`
	Column       *ColumnSpec  `json:"column,omitempty"`
	ColumnName   string       `json:"column_name,omitempty"`
	IndexName    string       `json:"index_name,omitempty"`
	IndexColumns []string     `json:"index_columns,omitempty"`
	Unique       bool         `json:"unique,omitempty"`
}

// StructureDiff describes human-readable before/after metadata context for DDL review.
type StructureDiff struct {
	BeforeSummary string   `json:"before_summary"`
	AfterSummary  string   `json:"after_summary"`
	Changes       []string `json:"changes"`
}

// SchemaPreviewResponse renders DDL SQL, structural diff, implicit-commit warnings, and confirmation token.
type SchemaPreviewResponse struct {
	Operation                SchemaOpType  `json:"operation"`
	Target                   string        `json:"target"`
	SQLPreview               string        `json:"sql_preview"`
	StructureDiff            StructureDiff `json:"structure_diff"`
	Warnings                 []string      `json:"warnings"`
	ImplicitCommit           bool          `json:"implicit_commit"`
	RequiredConfirmationText string        `json:"required_confirmation_text"`
	ConfirmationToken        string        `json:"confirmation_token"`
}

// SchemaApplyRequest pairs structured DDL parameters with the signed single-use confirmation proof.
type SchemaApplyRequest struct {
	SchemaOpRequest
	ConfirmationToken string `json:"confirmation_token"`
	ConfirmationText  string `json:"confirmation_text"`
}

// SchemaApplyResponse returns execution status after invalidating explorer schema caches.
type SchemaApplyResponse struct {
	Operation        SchemaOpType `json:"operation"`
	Target           string       `json:"target"`
	SQLPreview       string       `json:"sql_preview"`
	ImplicitCommit   bool         `json:"implicit_commit"`
	CacheInvalidated bool         `json:"cache_invalidated"`
	DurationMS       int64        `json:"duration_ms"`
}

// WriteSQLPreviewRequest inspects a candidate single write/DDL SQL statement before confirmation.
type WriteSQLPreviewRequest struct {
	SQL    string `json:"sql"`
	Schema string `json:"schema"`
	TxID   string `json:"tx_id,omitempty"`
}

// WriteSQLPreviewResponse classifies risk and binds the exact SQL payload to a confirmation token.
type WriteSQLPreviewResponse struct {
	StatementType        string   `json:"statement_type"`
	IsDDL                bool     `json:"is_ddl"`
	MissingWhereWarning  bool     `json:"missing_where_warning"`
	Target               string   `json:"target"`
	SQLPreview           string   `json:"sql_preview"`
	Warnings             []string `json:"warnings"`
	RequiresConfirmation bool     `json:"requires_confirmation"`
	ConfirmationToken    string   `json:"confirmation_token"`
}

// WriteSQLExecuteRequest executes one confirmed single statement using PoolModeWrite or a pinned tx session.
type WriteSQLExecuteRequest struct {
	SQL               string `json:"sql"`
	Schema            string `json:"schema"`
	TxID              string `json:"tx_id,omitempty"`
	ConfirmationToken string `json:"confirmation_token"`
}

// WriteSQLExecuteResponse reports honest write/DDL status, transaction state, and potential ambiguity.
type WriteSQLExecuteResponse struct {
	Status                 string `json:"status"` // "completed", "failed", "unknown"
	StatementType          string `json:"statement_type"`
	IsDDL                  bool   `json:"is_ddl"`
	AffectedRows           int64  `json:"affected_rows"`
	LastInsertID           *int64 `json:"last_insert_id,omitempty"`
	DurationMS             int64  `json:"duration_ms"`
	TxID                   string `json:"tx_id,omitempty"`
	TxState                string `json:"tx_state"` // "none", "open", "committed", "rolled_back", "expired", "unknown"
	ImplicitCommitPossible bool   `json:"implicit_commit_possible"`
	ErrorCode              string `json:"error_code,omitempty"`
	ErrorMessage           string `json:"error_message,omitempty"`
}

// BeginTxRequest opens a bounded pinned write transaction on target schema.
type BeginTxRequest struct {
	Schema string `json:"schema"`
}

// TxSessionSnapshot describes state and deadlines of a pinned interactive transaction.
type TxSessionSnapshot struct {
	TxID                     string    `json:"tx_id"`
	ConnectionID             string    `json:"connection_id"`
	Schema                   string    `json:"schema"`
	Status                   string    `json:"status"` // "open", "committed", "rolled_back", "expired", "unknown"
	StatementCount           int       `json:"statement_count"`
	DDLImplicitCommitWarning string    `json:"ddl_implicit_commit_warning"`
	CreatedAt                time.Time `json:"created_at"`
	LastUsedAt               time.Time `json:"last_used_at"`
	IdleExpiresAt            time.Time `json:"idle_expires_at"`
	MaxExpiresAt             time.Time `json:"max_expires_at"`
}
