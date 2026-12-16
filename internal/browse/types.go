package browse

import (
	"errors"

	"github.com/db-manager/db-manager/internal/database"
)

var (
	// ErrInvalidBrowseRequest indicates malformed pagination, sort, filter, or projection input.
	ErrInvalidBrowseRequest = errors.New("invalid table browse request")
	// ErrInvalidCursor indicates a tampered, expired, or mismatched pagination cursor.
	ErrInvalidCursor = errors.New("invalid or expired pagination cursor")
	// ErrCellLookupUnsupported indicates cell detail lookup requires a non-nullable primary or unique key.
	ErrCellLookupUnsupported = errors.New("cell inspection requires a non-nullable primary or unique key")
)

const (
	DirectionNext = "next"
	DirectionPrev = "prev"

	StrategyKeyset = "keyset"
	StrategyOffset = "offset"
)

// FilterCondition specifies one validated parameterized column filter.
type FilterCondition struct {
	Column   string   `json:"column"`
	Operator string   `json:"operator"`
	Value    string   `json:"value"`
	Values   []string `json:"values,omitempty"`
}

// SortSpec specifies ordering by a single column.
type SortSpec struct {
	Column    string `json:"column"`
	Direction string `json:"direction"`
}

// PageRequest configures a bounded paginated table or view read.
type PageRequest struct {
	Schema    string            `json:"schema"`
	Table     string            `json:"table"`
	PageSize  int               `json:"page_size"`
	Sort      []SortSpec        `json:"sort"`
	Filters   []FilterCondition `json:"filters"`
	Cursor    string            `json:"cursor"`
	Direction string            `json:"direction"`
	Columns   []string          `json:"columns"`
}

// ColumnDescriptor carries UI grid metadata for one projected column.
type ColumnDescriptor struct {
	Ordinal      int    `json:"ordinal"`
	Name         string `json:"name"`
	ColumnType   string `json:"column_type"`
	DataType     string `json:"data_type"`
	Nullable     bool   `json:"nullable"`
	IsPrimaryKey bool   `json:"is_primary_key"`
	IsBinary     bool   `json:"is_binary"`
	IsNumeric    bool   `json:"is_numeric"`
	Sortable     bool   `json:"sortable"`
	Filterable   bool   `json:"filterable"`
}

// CellPayload represents a single lossless or safely truncated preview cell.
type CellPayload struct {
	IsNull       bool   `json:"is_null"`
	IsBinary     bool   `json:"is_binary"`
	Truncated    bool   `json:"truncated"`
	Text         string `json:"text,omitempty"`
	BinaryBase64 string `json:"binary_base64,omitempty"`
	ByteLength   int64  `json:"byte_length"`
}

// RowPayload holds ordered projected cells and an optional deterministic row identity.
type RowPayload struct {
	Cells  []CellPayload     `json:"cells"`
	RowKey map[string]string `json:"row_key,omitempty"`
}

// PaginationInfo describes cursor/offset state and strategy transparency.
type PaginationInfo struct {
	Strategy        string   `json:"strategy"`
	NextCursor      string   `json:"next_cursor,omitempty"`
	PrevCursor      string   `json:"prev_cursor,omitempty"`
	HasNext         bool     `json:"has_next"`
	HasPrev         bool     `json:"has_prev"`
	PageSize        int      `json:"page_size"`
	Offset          int64    `json:"offset"`
	MaxOffset       int64    `json:"max_offset"`
	KeysetSupported bool     `json:"keyset_supported"`
	SortIndexed     bool     `json:"sort_indexed"`
	KeyColumns      []string `json:"key_columns"`
	Warning         string   `json:"warning,omitempty"`
}

// PageResponse returns bounded rows and explicit estimation/truncation status.
type PageResponse struct {
	Schema           string                `json:"schema"`
	Table            string                `json:"table"`
	Columns          []ColumnDescriptor    `json:"columns"`
	Rows             []RowPayload          `json:"rows"`
	Pagination       PaginationInfo        `json:"pagination"`
	EstimatedRows    *int64                `json:"estimated_rows"`
	RowCountExact    bool                  `json:"row_count_exact"`
	PayloadTruncated bool                  `json:"payload_truncated"`
	PayloadBytes     int64                 `json:"payload_bytes"`
	DurationMS       int64                 `json:"duration_ms"`
	Capabilities     database.Capabilities `json:"capabilities"`
}

// CellRequest identifies a single cell for authorized lazy detail loading.
type CellRequest struct {
	Schema string            `json:"schema"`
	Table  string            `json:"table"`
	Column string            `json:"column"`
	RowKey map[string]string `json:"row_key"`
}

// CellResponse returns bounded full cell contents on explicit user action.
type CellResponse struct {
	Column   string      `json:"column"`
	Cell     CellPayload `json:"cell"`
	MaxBytes int64       `json:"max_bytes"`
}

// CountRequest requests an estimated or explicit exact count for a table/filter scope.
type CountRequest struct {
	Schema  string            `json:"schema"`
	Table   string            `json:"table"`
	Mode    string            `json:"mode"`
	Filters []FilterCondition `json:"filters"`
}

// CountResponse reports estimated or exact counts with explicit accuracy metadata.
type CountResponse struct {
	Schema     string `json:"schema"`
	Table      string `json:"table"`
	Mode       string `json:"mode"`
	Count      *int64 `json:"count"`
	Exact      bool   `json:"exact"`
	DurationMS int64  `json:"duration_ms"`
}

// ExplainRow summarizes a database EXPLAIN plan row for internal benchmark verification.
type ExplainRow struct {
	SelectType   string `json:"select_type"`
	Table        string `json:"table"`
	Type         string `json:"type"`
	PossibleKeys string `json:"possible_keys"`
	Key          string `json:"key"`
	Rows         int64  `json:"rows"`
	Extra        string `json:"extra"`
}
