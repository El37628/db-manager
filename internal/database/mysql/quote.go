package mysql

import (
	"errors"
	"strings"
)

// ErrInvalidIdentifier indicates an unsafe or empty SQL identifier.
var ErrInvalidIdentifier = errors.New("invalid SQL identifier")

// QuoteIdentifier safely quotes a single MySQL/MariaDB identifier using backticks.
func QuoteIdentifier(ident string) (string, error) {
	if ident == "" || strings.ContainsRune(ident, '\x00') {
		return "", ErrInvalidIdentifier
	}
	escaped := strings.ReplaceAll(ident, "`", "``")
	return "`" + escaped + "`", nil
}

// QuoteTable safely quotes a schema-qualified MySQL/MariaDB table or view reference.
func QuoteTable(schema, table string) (string, error) {
	qSchema, err := QuoteIdentifier(schema)
	if err != nil {
		return "", err
	}
	qTable, err := QuoteIdentifier(table)
	if err != nil {
		return "", err
	}
	return qSchema + "." + qTable, nil
}

// IsBinaryDataType reports whether a MySQL/MariaDB DATA_TYPE stores opaque or spatial binary bytes.
func IsBinaryDataType(dataType string) bool {
	switch strings.ToLower(strings.TrimSpace(dataType)) {
	case "blob", "tinyblob", "mediumblob", "longblob",
		"binary", "varbinary", "bit",
		"geometry", "point", "linestring", "polygon",
		"multipoint", "multilinestring", "multipolygon", "geometrycollection":
		return true
	default:
		return false
	}
}

// NeedsPreviewTruncation reports whether a DATA_TYPE can carry multi-kilobyte or binary values
// that require bounded SQL preview projection during table browsing.
func NeedsPreviewTruncation(dataType string) bool {
	if IsBinaryDataType(dataType) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(dataType)) {
	case "text", "tinytext", "mediumtext", "longtext", "json", "varchar", "char":
		return true
	default:
		return false
	}
}

// IsNumericDataType reports whether a DATA_TYPE holds exact or approximate numeric values.
func IsNumericDataType(dataType string) bool {
	switch strings.ToLower(strings.TrimSpace(dataType)) {
	case "tinyint", "smallint", "mediumint", "int", "integer", "bigint",
		"decimal", "numeric", "float", "double", "real":
		return true
	default:
		return false
	}
}
