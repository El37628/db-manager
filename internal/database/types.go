package database

import (
	"context"
	"errors"
	"fmt"
)

// Dialect identifies the target SQL engine without hiding vendor semantics.
type Dialect string

const (
	DialectMySQL   Dialect = "mysql"
	DialectMariaDB Dialect = "mariadb"
)

// TypedErrorCode classifies domain errors safely without leaking raw DB secrets.
type TypedErrorCode string

const (
	ErrPermissionDenied      TypedErrorCode = "permission_denied"
	ErrQueryTimeout          TypedErrorCode = "query_timeout"
	ErrResultLimit           TypedErrorCode = "result_limit"
	ErrStaleRow              TypedErrorCode = "stale_row"
	ErrUnsupportedFeature    TypedErrorCode = "unsupported_feature"
	ErrConnectionUnavailable TypedErrorCode = "connection_unavailable"
)

// DomainError carries a safe, typed error category across package boundaries.
type DomainError struct {
	Code    TypedErrorCode
	Message string
	Cause   error
}

func (e *DomainError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return string(e.Code)
}

func (e *DomainError) Unwrap() error {
	return e.Cause
}

// Capabilities captures explicit dialect-specific behavior flags.
type Capabilities struct {
	Dialect                   Dialect
	Version                   string
	SupportsMaxExecutionTime  bool
	SupportsKillQuery         bool
	SupportsEstimatedRowCount bool
	SupportsTransactionalDDL  bool
}

// Actor identifies the authenticated operator executing a database request.
type Actor struct {
	UserID string
	Role   string
}

// ConnectionTarget identifies a registered connection profile and access mode.
type ConnectionTarget struct {
	ConnectionID string
	Dialect      Dialect
	ReadOnly     bool
}

// ColumnMeta preserves database column metadata and lossless type descriptors.
type ColumnMeta struct {
	Ordinal      int
	Name         string
	DatabaseType string
	Nullable     bool
	IsBinary     bool
}

// CellValue distinguishes SQL NULL, empty text, binary payloads, and truncated previews.
type CellValue struct {
	IsNull       bool
	IsBinary     bool
	Truncated    bool
	Text         string
	BinaryBase64 string
}

// Row represents a single result row with ordered cells matching ColumnMeta ordinals.
type Row struct {
	Cells []CellValue
}

// ErrNotImplemented indicates a Phase 2+ target database feature is intentionally disabled.
var ErrNotImplemented = &DomainError{
	Code:    ErrUnsupportedFeature,
	Message: "target database operations are disabled in Phase 1",
}

// AsDomainError extracts a DomainError from an error chain if present.
func AsDomainError(err error) (*DomainError, bool) {
	var target *DomainError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// SchemaInspector discovers target database schemas and table structures without scanning row data.
type SchemaInspector interface {
	Capabilities(ctx context.Context, target ConnectionTarget) (Capabilities, error)
	ListSchemas(ctx context.Context, actor Actor, target ConnectionTarget) ([]string, error)
}

// TableBrowser reads bounded, paginated table slices.
type TableBrowser interface {
	Browse(ctx context.Context, actor Actor, target ConnectionTarget, schemaName, tableName string, limit int) ([]ColumnMeta, []Row, error)
}

// QueryExecutor runs bounded single-statement SQL queries.
type QueryExecutor interface {
	Execute(ctx context.Context, actor Actor, target ConnectionTarget, sqlText string) error
}

// RowMutator performs explicitly authorized row writes with optimistic concurrency checks.
type RowMutator interface {
	DeleteRow(ctx context.Context, actor Actor, target ConnectionTarget, schemaName, tableName string) error
}
