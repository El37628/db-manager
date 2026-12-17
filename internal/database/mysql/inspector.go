package mysql

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/database"
)

// SchemaInfo describes a discovered database schema.
type SchemaInfo struct {
	Name             string `json:"name"`
	DefaultCharset   string `json:"default_charset"`
	DefaultCollation string `json:"default_collation"`
}

// TableSummary describes a table or view without scanning row contents or running COUNT(*).
type TableSummary struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	Engine        string `json:"engine"`
	EstimatedRows *int64 `json:"estimated_rows"`
	RowCountExact bool   `json:"row_count_exact"`
	DataBytes     int64  `json:"data_bytes"`
	IndexBytes    int64  `json:"index_bytes"`
	Collation     string `json:"collation"`
	Comment       string `json:"comment"`
}

// ColumnInfo describes a column from information_schema.COLUMNS.
type ColumnInfo struct {
	Ordinal      int     `json:"ordinal"`
	Name         string  `json:"name"`
	ColumnType   string  `json:"column_type"`
	DataType     string  `json:"data_type"`
	Nullable     bool    `json:"nullable"`
	DefaultValue *string `json:"default_value"`
	Key          string  `json:"key"`
	Extra        string  `json:"extra"`
	Collation    string  `json:"collation"`
	Comment      string  `json:"comment"`
}

// IndexInfo describes an index or primary/unique key constraint.
type IndexInfo struct {
	Name      string   `json:"name"`
	IsPrimary bool     `json:"is_primary"`
	IsUnique  bool     `json:"is_unique"`
	IndexType string   `json:"index_type"`
	Columns   []string `json:"columns"`
}

// ForeignKeyInfo describes a foreign key relationship.
type ForeignKeyInfo struct {
	Name              string   `json:"name"`
	Columns           []string `json:"columns"`
	ReferencedSchema  string   `json:"referenced_schema"`
	ReferencedTable   string   `json:"referenced_table"`
	ReferencedColumns []string `json:"referenced_columns"`
	UpdateRule        string   `json:"update_rule"`
	DeleteRule        string   `json:"delete_rule"`
}

// TableMetadata aggregates structure details for one table or view.
type TableMetadata struct {
	Schema      string           `json:"schema"`
	Table       TableSummary     `json:"table"`
	Columns     []ColumnInfo     `json:"columns"`
	Indexes     []IndexInfo      `json:"indexes"`
	ForeignKeys []ForeignKeyInfo `json:"foreign_keys"`
}

// Inspector executes privileges-aware read-only metadata discovery against information_schema.
type Inspector struct{}

// ListSchemas returns accessible non-system schemas ordered by name.
func (Inspector) ListSchemas(ctx context.Context, db *sql.DB) ([]SchemaInfo, error) {
	qCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	const q = `
SELECT SCHEMA_NAME, COALESCE(DEFAULT_CHARACTER_SET_NAME, ''), COALESCE(DEFAULT_COLLATION_NAME, '')
FROM information_schema.SCHEMATA
WHERE SCHEMA_NAME NOT IN ('information_schema', 'mysql', 'performance_schema', 'sys')
ORDER BY SCHEMA_NAME ASC`

	rows, err := db.QueryContext(qCtx, q)
	if err != nil {
		return nil, ClassifyError(err)
	}
	defer rows.Close()

	schemas := make([]SchemaInfo, 0)
	for rows.Next() {
		var s SchemaInfo
		if err := rows.Scan(&s.Name, &s.DefaultCharset, &s.DefaultCollation); err != nil {
			return nil, ClassifyError(err)
		}
		schemas = append(schemas, s)
	}
	if err := rows.Err(); err != nil {
		return nil, ClassifyError(err)
	}
	return schemas, nil
}

// ListTables returns accessible tables and views inside schemaName using metadata only.
func (Inspector) ListTables(ctx context.Context, db *sql.DB, schemaName string) ([]TableSummary, error) {
	qCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	const q = `
SELECT
	TABLE_NAME,
	TABLE_TYPE,
	COALESCE(ENGINE, ''),
	TABLE_ROWS,
	COALESCE(DATA_LENGTH, 0),
	COALESCE(INDEX_LENGTH, 0),
	COALESCE(TABLE_COLLATION, ''),
	COALESCE(TABLE_COMMENT, '')
FROM information_schema.TABLES
WHERE TABLE_SCHEMA = ?
ORDER BY TABLE_NAME ASC`

	rows, err := db.QueryContext(qCtx, q, schemaName)
	if err != nil {
		return nil, ClassifyError(err)
	}
	defer rows.Close()

	tables := make([]TableSummary, 0)
	for rows.Next() {
		var t TableSummary
		var tableRows sql.NullInt64
		var dataLen, indexLen sql.NullInt64
		if err := rows.Scan(
			&t.Name, &t.Type, &t.Engine, &tableRows, &dataLen, &indexLen, &t.Collation, &t.Comment,
		); err != nil {
			return nil, ClassifyError(err)
		}
		if tableRows.Valid {
			v := tableRows.Int64
			t.EstimatedRows = &v
		}
		t.RowCountExact = false
		if dataLen.Valid {
			t.DataBytes = dataLen.Int64
		}
		if indexLen.Valid {
			t.IndexBytes = indexLen.Int64
		}
		tables = append(tables, t)
	}
	if err := rows.Err(); err != nil {
		return nil, ClassifyError(err)
	}
	return tables, nil
}

// GetTableMetadata fetches columns, indexes, and foreign keys for schemaName.tableName without scanning rows.
func (Inspector) GetTableMetadata(ctx context.Context, db *sql.DB, schemaName, tableName string) (TableMetadata, error) {
	qCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	const tableSQL = `
SELECT
	TABLE_NAME,
	TABLE_TYPE,
	COALESCE(ENGINE, ''),
	TABLE_ROWS,
	COALESCE(DATA_LENGTH, 0),
	COALESCE(INDEX_LENGTH, 0),
	COALESCE(TABLE_COLLATION, ''),
	COALESCE(TABLE_COMMENT, '')
FROM information_schema.TABLES
WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`

	var summary TableSummary
	var tableRows, dataLen, indexLen sql.NullInt64
	err := db.QueryRowContext(qCtx, tableSQL, schemaName, tableName).Scan(
		&summary.Name, &summary.Type, &summary.Engine, &tableRows, &dataLen, &indexLen, &summary.Collation, &summary.Comment,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return TableMetadata{}, &database.DomainError{
			Code:    database.ErrConnectionUnavailable,
			Message: "table or view was not found or is not accessible",
		}
	}
	if err != nil {
		return TableMetadata{}, ClassifyError(err)
	}
	if tableRows.Valid {
		v := tableRows.Int64
		summary.EstimatedRows = &v
	}
	if dataLen.Valid {
		summary.DataBytes = dataLen.Int64
	}
	if indexLen.Valid {
		summary.IndexBytes = indexLen.Int64
	}

	columns, err := queryColumns(qCtx, db, schemaName, tableName)
	if err != nil {
		return TableMetadata{}, err
	}
	indexes, err := queryIndexes(qCtx, db, schemaName, tableName)
	if err != nil {
		return TableMetadata{}, err
	}
	fks, err := queryForeignKeys(qCtx, db, schemaName, tableName)
	if err != nil {
		return TableMetadata{}, err
	}

	return TableMetadata{
		Schema:      schemaName,
		Table:       summary,
		Columns:     columns,
		Indexes:     indexes,
		ForeignKeys: fks,
	}, nil
}

func queryColumns(ctx context.Context, db *sql.DB, schemaName, tableName string) ([]ColumnInfo, error) {
	const q = `
SELECT
	ORDINAL_POSITION,
	COLUMN_NAME,
	COALESCE(COLUMN_TYPE, ''),
	COALESCE(DATA_TYPE, ''),
	IS_NULLABLE,
	COLUMN_DEFAULT,
	COALESCE(COLUMN_KEY, ''),
	COALESCE(EXTRA, ''),
	COALESCE(COLLATION_NAME, ''),
	COALESCE(COLUMN_COMMENT, '')
FROM information_schema.COLUMNS
WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
ORDER BY ORDINAL_POSITION ASC`

	rows, err := db.QueryContext(ctx, q, schemaName, tableName)
	if err != nil {
		return nil, ClassifyError(err)
	}
	defer rows.Close()

	cols := make([]ColumnInfo, 0)
	for rows.Next() {
		var c ColumnInfo
		var isNullable string
		var defVal sql.NullString
		if err := rows.Scan(
			&c.Ordinal, &c.Name, &c.ColumnType, &c.DataType, &isNullable,
			&defVal, &c.Key, &c.Extra, &c.Collation, &c.Comment,
		); err != nil {
			return nil, ClassifyError(err)
		}
		c.Nullable = strings.EqualFold(isNullable, "YES")
		if defVal.Valid {
			v := defVal.String
			c.DefaultValue = &v
		}
		cols = append(cols, c)
	}
	if err := rows.Err(); err != nil {
		return nil, ClassifyError(err)
	}
	return cols, nil
}

func queryIndexes(ctx context.Context, db *sql.DB, schemaName, tableName string) ([]IndexInfo, error) {
	const q = `
SELECT
	INDEX_NAME,
	NON_UNIQUE,
	COALESCE(INDEX_TYPE, ''),
	COALESCE(COLUMN_NAME, '')
FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
ORDER BY (INDEX_NAME = 'PRIMARY') DESC, INDEX_NAME ASC, SEQ_IN_INDEX ASC`

	rows, err := db.QueryContext(ctx, q, schemaName, tableName)
	if err != nil {
		return nil, ClassifyError(err)
	}
	defer rows.Close()

	indexes := make([]IndexInfo, 0)
	indexPos := make(map[string]int)
	for rows.Next() {
		var name, idxType, colName string
		var nonUnique int
		if err := rows.Scan(&name, &nonUnique, &idxType, &colName); err != nil {
			return nil, ClassifyError(err)
		}
		pos, ok := indexPos[name]
		if !ok {
			pos = len(indexes)
			indexPos[name] = pos
			indexes = append(indexes, IndexInfo{
				Name:      name,
				IsPrimary: name == "PRIMARY",
				IsUnique:  nonUnique == 0,
				IndexType: idxType,
			})
		}
		if colName != "" {
			indexes[pos].Columns = append(indexes[pos].Columns, colName)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, ClassifyError(err)
	}
	return indexes, nil
}

func queryForeignKeys(ctx context.Context, db *sql.DB, schemaName, tableName string) ([]ForeignKeyInfo, error) {
	const q = `
SELECT
	kcu.CONSTRAINT_NAME,
	kcu.COLUMN_NAME,
	COALESCE(kcu.REFERENCED_TABLE_SCHEMA, ''),
	COALESCE(kcu.REFERENCED_TABLE_NAME, ''),
	COALESCE(kcu.REFERENCED_COLUMN_NAME, ''),
	COALESCE(rc.UPDATE_RULE, ''),
	COALESCE(rc.DELETE_RULE, '')
FROM information_schema.KEY_COLUMN_USAGE kcu
LEFT JOIN information_schema.REFERENTIAL_CONSTRAINTS rc
	ON rc.CONSTRAINT_SCHEMA = kcu.CONSTRAINT_SCHEMA
	AND rc.CONSTRAINT_NAME = kcu.CONSTRAINT_NAME
	AND rc.TABLE_NAME = kcu.TABLE_NAME
WHERE kcu.TABLE_SCHEMA = ?
	AND kcu.TABLE_NAME = ?
	AND kcu.REFERENCED_TABLE_NAME IS NOT NULL
ORDER BY kcu.CONSTRAINT_NAME ASC, kcu.ORDINAL_POSITION ASC`

	rows, err := db.QueryContext(ctx, q, schemaName, tableName)
	if err != nil {
		return nil, ClassifyError(err)
	}
	defer rows.Close()

	fks := make([]ForeignKeyInfo, 0)
	fkPos := make(map[string]int)
	for rows.Next() {
		var name, col, refSchema, refTable, refCol, updateRule, deleteRule string
		if err := rows.Scan(&name, &col, &refSchema, &refTable, &refCol, &updateRule, &deleteRule); err != nil {
			return nil, ClassifyError(err)
		}
		pos, ok := fkPos[name]
		if !ok {
			pos = len(fks)
			fkPos[name] = pos
			fks = append(fks, ForeignKeyInfo{
				Name:             name,
				ReferencedSchema: refSchema,
				ReferencedTable:  refTable,
				UpdateRule:       updateRule,
				DeleteRule:       deleteRule,
			})
		}
		fks[pos].Columns = append(fks[pos].Columns, col)
		fks[pos].ReferencedColumns = append(fks[pos].ReferencedColumns, refCol)
	}
	if err := rows.Err(); err != nil {
		return nil, ClassifyError(err)
	}
	return fks, nil
}
