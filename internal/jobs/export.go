package jobs

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/db-manager/db-manager/internal/database/mysql"
)

var (
	errSQLExportType     = &problem{"unsupported_export_type", "SQL data export does not support this table's spatial columns. Choose a schema-only or data file export."}
	errSQLExportEncoding = &problem{"unsupported_export_encoding", "SQL data export could not encode a text value. Choose a raw CSV or JSON Lines export."}
)

func runExport(ctx context.Context, db *sql.DB, spec specification, kind string, out io.Writer, maxRows int64, progress func(rows int64) error) error {
	meta, err := (mysql.Inspector{}).GetTableMetadata(ctx, db, spec.Schema, spec.Table)
	if err != nil {
		return err
	}
	table, err := mysql.QuoteTable(meta.Schema, meta.Table.Name)
	if err != nil {
		return ErrScope
	}
	columns := meta.Columns
	buf := bufio.NewWriterSize(out, 32<<10)
	var insertSQL string
	if kind == exportSQL {
		if meta.Table.Type != "BASE TABLE" {
			return ErrScope
		}
		columns = make([]mysql.ColumnInfo, 0, len(meta.Columns))
		for _, col := range meta.Columns {
			extra := strings.ToUpper(col.Extra)
			if strings.Contains(extra, "VIRTUAL GENERATED") || strings.Contains(extra, "STORED GENERATED") ||
				strings.Contains(extra, "PERSISTENT GENERATED") {
				continue
			}
			if spec.Scope == "schema_and_data" && isSpatialExportColumn(col.DataType) {
				return errSQLExportType
			}
			columns = append(columns, col)
		}
		if err := writeExportDDL(ctx, db, table, buf); err != nil {
			return err
		}
		if spec.Scope == "schema" {
			if err := buf.Flush(); err != nil {
				return err
			}
			return progress(0)
		}
		quotedTable, err := mysql.QuoteIdentifier(meta.Table.Name)
		if err != nil {
			return ErrScope
		}
		names := make([]string, 0, len(columns))
		for _, col := range columns {
			name, err := mysql.QuoteIdentifier(col.Name)
			if err != nil {
				return ErrScope
			}
			names = append(names, name)
		}
		insertSQL = "INSERT INTO " + quotedTable + " (" + strings.Join(names, ", ") + ") VALUES ("
		if _, err := buf.WriteString(sqlExportModeSetup); err != nil {
			return err
		}
	}

	if len(columns) == 0 || len(columns) > maxColumns {
		return ErrRecordLimit
	}

	statement, args, err := exportSelect(table, columns, maxRows+1)
	if err != nil {
		return err
	}
	rows, err := db.QueryContext(ctx, statement, args...)
	if err != nil {
		return mysql.ClassifyError(err)
	}
	defer rows.Close()

	csvOut := csv.NewWriter(buf)
	jsonOut := json.NewEncoder(buf)
	if err := writeExportHeader(kind, spec.CSVMode, columns, csvOut, jsonOut, buf); err != nil {
		return err
	}
	values := make([]sql.RawBytes, len(columns))
	lengths := make([]sql.NullInt64, len(columns))
	dest := make([]any, 0, len(columns)*2)
	for i := range columns {
		dest = append(dest, &values[i], &lengths[i])
	}
	var count int64
	drain := func() error {
		if kind == exportCSV && spec.CSVMode == "raw" {
			csvOut.Flush()
			if err := csvOut.Error(); err != nil {
				return err
			}
		}
		if err := buf.Flush(); err != nil {
			return err
		}
		return progress(count)
	}
	for rows.Next() {
		if count == maxRows {
			return ErrRowLimit
		}
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		for i, length := range lengths {
			if length.Valid {
				if length.Int64 != int64(len(values[i])) {
					return ErrRecordLimit
				}
				if values[i] == nil {
					values[i] = sql.RawBytes{}
				}
			}
		}
		if err := writeExportRow(kind, spec.CSVMode, columns, values, insertSQL, csvOut, jsonOut, buf); err != nil {
			return err
		}
		count++
		if count%250 == 0 {
			if err := drain(); err != nil {
				return err
			}
		}
	}
	if err := rows.Err(); err != nil {
		return mysql.ClassifyError(err)
	}
	if kind == exportSQL {
		if _, err := buf.WriteString("SET SESSION sql_mode = @dbm_export_sql_mode;\n"); err != nil {
			return err
		}
	}
	return drain()
}

func exportSelect(table string, columns []mysql.ColumnInfo, rowLimit int64) (string, []any, error) {
	parts := make([]string, 0, len(columns)*2)
	args := make([]any, 0, len(columns)+1)
	perColumn := maxRecordSize / len(columns)
	for _, col := range columns {
		name, err := mysql.QuoteIdentifier(col.Name)
		if err != nil {
			return "", nil, ErrScope
		}
		binaryExpr := "CAST(" + name + " AS BINARY)"
		if !mysql.IsBinaryDataType(col.DataType) {
			binaryExpr = "CAST(CAST(" + name + " AS CHAR CHARACTER SET utf8mb4) AS BINARY)"
		}
		parts = append(parts, "LEFT("+binaryExpr+", ?)", "OCTET_LENGTH("+binaryExpr+")")
		args = append(args, perColumn)
	}
	args = append(args, rowLimit)
	return "SELECT " + strings.Join(parts, ", ") + " FROM " + table + " LIMIT ?", args, nil
}

func writeExportDDL(ctx context.Context, db *sql.DB, table string, out io.Writer) error {
	var name, ddl string
	if err := db.QueryRowContext(ctx, "SHOW CREATE TABLE "+table).Scan(&name, &ddl); err != nil {
		return mysql.ClassifyError(err)
	}
	_, err := fmt.Fprintf(out, "-- DB Manager single-table export. Select the destination database before applying.\n%s;\n", ddl)
	return err
}

const sqlExportModeSetup = `SET @dbm_export_sql_mode = @@SESSION.sql_mode;
SET SESSION sql_mode = IF(FIND_IN_SET('NO_AUTO_VALUE_ON_ZERO', @@SESSION.sql_mode),
    @@SESSION.sql_mode, CONCAT_WS(',', NULLIF(@@SESSION.sql_mode, ''), 'NO_AUTO_VALUE_ON_ZERO'));
`

func writeExportHeader(kind, mode string, columns []mysql.ColumnInfo, csvOut *csv.Writer, jsonOut *json.Encoder, out io.Writer) error {
	switch kind {
	case exportCSV:
		names := make([]string, len(columns))
		for i, col := range columns {
			names[i] = exportCSVCell(mode, []byte(col.Name), false)
		}
		return writeExportCSVRecord(mode, names, csvOut, out)
	case exportJSONL:
		type column struct {
			Name   string `json:"name"`
			Type   string `json:"type"`
			Binary bool   `json:"binary"`
		}
		metadata := make([]column, len(columns))
		for i, col := range columns {
			metadata[i] = column{col.Name, col.ColumnType, mysql.IsBinaryDataType(col.DataType)}
		}
		return jsonOut.Encode(struct {
			Columns []column `json:"columns"`
		}{metadata})
	default:
		return nil
	}
}

func writeExportRow(kind, mode string, columns []mysql.ColumnInfo, values []sql.RawBytes, insertSQL string, csvOut *csv.Writer, jsonOut *json.Encoder, out io.Writer) error {
	switch kind {
	case exportCSV:
		fields := make([]string, len(values))
		for i, value := range values {
			fields[i] = exportCSVCell(mode, value, mysql.IsBinaryDataType(columns[i].DataType))
		}
		return writeExportCSVRecord(mode, fields, csvOut, out)
	case exportJSONL:
		cells := make([]any, len(values))
		for i, value := range values {
			switch {
			case value == nil:
				cells[i] = nil
			case mysql.IsBinaryDataType(columns[i].DataType) || !utf8.Valid(value):
				cells[i] = struct {
					Base64 string `json:"base64"`
				}{base64.StdEncoding.EncodeToString(value)}
			default:
				cells[i] = string(value)
			}
		}
		return jsonOut.Encode(cells)
	case exportSQL:
		fields := make([]string, len(values))
		for i, value := range values {
			field, err := exportSQLCell(value, columns[i].DataType)
			if err != nil {
				return err
			}
			fields[i] = field
		}
		_, err := fmt.Fprintln(out, insertSQL+strings.Join(fields, ", ")+");")
		return err
	default:
		return ErrScope
	}
}

func exportCSVCell(mode string, value []byte, binary bool) string {
	if mode == "spreadsheet" {
		if binary || !utf8.Valid(value) {
			if value == nil {
				return ""
			}
			return "base64:" + base64.StdEncoding.EncodeToString(value)
		}
		text := string(value)
		trimmed := strings.TrimLeftFunc(text, func(r rune) bool {
			return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
		})
		first, _ := utf8.DecodeRuneInString(trimmed)
		if strings.ContainsRune("=+-@＝＋－＠", first) || strings.ContainsAny(text, "\t\r\n\x00") && trimmed != text {
			return "[text] " + text
		}
		return text
	}
	switch {
	case value == nil:
		return `\N`
	case binary || !utf8.Valid(value):
		return `\B` + base64.StdEncoding.EncodeToString(value)
	case len(value) == 0:
		return `\E`
	}
	text := string(value)
	if strings.ContainsRune(text, '\r') || strings.HasPrefix(text, "\uFEFF") {
		return `\T` + base64.StdEncoding.EncodeToString(value)
	}
	if strings.HasPrefix(text, `\`) {
		return `\` + text
	}
	return text
}

func writeExportCSVRecord(mode string, fields []string, csvOut *csv.Writer, out io.Writer) error {
	// Allow raw files to fit the importer's encoded-record bound, including CSV framing.
	size := len(fields)
	for _, field := range fields {
		size += len(field) + strings.Count(field, `"`) + 2
	}
	if size > maxRecordSize {
		return ErrRecordLimit
	}
	if mode == "raw" {
		return csvOut.Write(fields)
	}
	for i, field := range fields {
		if i != 0 {
			if _, err := io.WriteString(out, ","); err != nil {
				return err
			}
		}
		if _, err := io.WriteString(out, `"`+strings.ReplaceAll(field, `"`, `""`)+`"`); err != nil {
			return err
		}
	}
	_, err := io.WriteString(out, "\n")
	return err
}

func exportSQLCell(value []byte, dataType string) (string, error) {
	if value == nil {
		return "NULL", nil
	}
	if dataType == "bit" {
		if len(value) > 8 {
			return "", ErrRecordLimit
		}
		var bits uint64
		for _, b := range value {
			bits = bits<<8 | uint64(b)
		}
		return "b'" + strconv.FormatUint(bits, 2) + "'", nil
	}
	literal := "X'" + hex.EncodeToString(value) + "'"
	if mysql.IsBinaryDataType(dataType) {
		return literal, nil
	}
	if !utf8.Valid(value) {
		return "", errSQLExportEncoding
	}
	return "CONVERT(" + literal + " USING utf8mb4)", nil
}

func isSpatialExportColumn(dataType string) bool {
	switch dataType {
	case "geometry", "point", "linestring", "polygon", "multipoint", "multilinestring", "multipolygon", "geometrycollection":
		return true
	default:
		return false
	}
}
