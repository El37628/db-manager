package jobs

import (
	"bufio"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/db-manager/db-manager/internal/database/mysql"
	mysqldriver "github.com/go-sql-driver/mysql"
)

const (
	importPreviewRows      = 5
	importPreviewCellBytes = 160
)

type csvInput struct {
	parser *csv.Reader
	source *csvRecordLimit
}

// The reader allows one byte past the logical record budget to distinguish an overlong
// record from a valid record ending at EOF. InputOffset discounts parser read-ahead.
type csvRecordLimit struct {
	source     io.Reader
	read, stop int64
	fields     int
	state      csvLexState
}

type csvLexState uint8

const (
	csvFieldStart csvLexState = iota
	csvUnquoted
	csvQuoted
	csvAfterQuote
)

func (r *csvRecordLimit) Read(p []byte) (int, error) {
	n := r.stop - r.read
	if n <= 0 {
		return 0, ErrRecordLimit
	}
	if int64(len(p)) > n {
		p = p[:n]
	}
	size, err := r.source.Read(p)
	// A malicious record made entirely of commas can exhaust the parser's
	// field allocations before reaching the byte budget.
	for i, b := range p[:size] {
		if r.state == csvQuoted {
			if b == '"' {
				r.state = csvAfterQuote
			}
			continue
		}
		switch b {
		case '"':
			switch r.state {
			case csvFieldStart, csvAfterQuote:
				r.state = csvQuoted
			}
		case ',':
			r.fields++
			if r.fields >= maxColumns {
				r.read += int64(i)
				return i, ErrRecordLimit
			}
			r.state = csvFieldStart
		case '\n':
			r.fields = 0
			r.state = csvFieldStart
		default:
			r.state = csvUnquoted
		}
	}
	r.read += int64(size)
	return size, err
}

func openCSV(input io.Reader, encoding string) (*csvInput, []string, error) {
	if encoding != "plain" && encoding != "raw" {
		return nil, nil, ErrCSV
	}
	source := bufio.NewReader(input)
	if prefix, _ := source.Peek(3); string(prefix) == "\ufeff" {
		_, _ = source.Discard(3)
	}
	limited := &csvRecordLimit{source: source}
	parser := csv.NewReader(limited)
	parser.FieldsPerRecord = -1
	file := &csvInput{parser: parser, source: limited}
	headers, _, err := file.read()
	if err != nil || len(headers) == 0 || len(headers) > maxColumns {
		if errors.Is(err, ErrRecordLimit) {
			return nil, nil, err
		}
		return nil, nil, ErrCSV
	}
	seen := make(map[string]bool, len(headers))
	for idx, header := range headers {
		value, err := decodeImportCell(header, encoding)
		name, isText := value.(string)
		if err != nil || !isText || strings.TrimSpace(name) == "" || len(name) > 256 ||
			strings.ContainsRune(name, 0) || seen[name] {
			return nil, nil, ErrCSV
		}
		seen[name] = true
		headers[idx] = name
	}
	parser.FieldsPerRecord = len(headers)
	return file, headers, nil
}

func (f *csvInput) read() ([]string, int, error) {
	start := f.parser.InputOffset()
	f.source.stop = start + maxRecordSize + 1
	record, err := f.parser.Read()
	var line int
	var parseErr *csv.ParseError
	switch {
	case errors.As(err, &parseErr):
		line = parseErr.StartLine
	case len(record) > 0:
		line, _ = f.parser.FieldPos(0)
	}
	if f.parser.InputOffset()-start > maxRecordSize {
		return nil, line, ErrRecordLimit
	}
	return record, line, err
}

func decodeImportCell(cell, encoding string) (any, error) {
	if !utf8.ValidString(cell) {
		return nil, ErrCSV
	}
	if encoding == "plain" || !strings.HasPrefix(cell, "\\") {
		return cell, nil
	}
	switch {
	case cell == `\N`:
		return nil, nil
	case cell == `\E`:
		return "", nil
	case strings.HasPrefix(cell, `\\`):
		return cell[1:], nil
	case strings.HasPrefix(cell, `\B`), strings.HasPrefix(cell, `\T`):
		data, err := base64.StdEncoding.Strict().DecodeString(cell[2:])
		if err != nil {
			return nil, ErrCSV
		}
		if cell[1] == 'B' {
			return data, nil
		}
		if utf8.Valid(data) {
			return string(data), nil
		}
	}
	return nil, ErrCSV
}

type importColumn struct {
	name, dataType, extra string
	nullable              bool
}

func (c importColumn) spatial() bool {
	return mysql.IsBinaryDataType(c.dataType) && c.dataType != "bit" &&
		!strings.Contains(c.dataType, "blob") && c.dataType != "binary" && c.dataType != "varbinary"
}

func (c importColumn) writable() bool {
	extra := strings.ReplaceAll(strings.ToUpper(c.extra), "DEFAULT_GENERATED", "")
	return !strings.Contains(extra, "GENERATED") && !c.spatial()
}

type importMetadataReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func importColumns(ctx context.Context, db importMetadataReader, target Target) ([]importColumn, error) {
	const tableQuery = `SELECT TABLE_TYPE, COALESCE(ENGINE, '') FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?`
	var tableType, engine string
	err := db.QueryRowContext(ctx, tableQuery, target.Schema, target.Table).Scan(&tableType, &engine)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScope
	}
	if err != nil {
		return nil, mysql.ClassifyError(err)
	}
	if tableType != "BASE TABLE" || !strings.EqualFold(engine, "InnoDB") {
		return nil, ErrEngine
	}
	const columnQuery = `SELECT COLUMN_NAME, DATA_TYPE, COALESCE(EXTRA, ''), IS_NULLABLE
		FROM information_schema.COLUMNS WHERE TABLE_SCHEMA = ? AND TABLE_NAME = ?
		ORDER BY ORDINAL_POSITION LIMIT ?`
	rows, err := db.QueryContext(ctx, columnQuery, target.Schema, target.Table, maxColumns+1)
	if err != nil {
		return nil, mysql.ClassifyError(err)
	}
	defer rows.Close()
	columns := make([]importColumn, 0)
	for rows.Next() {
		var c importColumn
		var nullable string
		if err := rows.Scan(&c.name, &c.dataType, &c.extra, &nullable); err != nil {
			return nil, mysql.ClassifyError(err)
		}
		c.nullable = nullable == "YES"
		columns = append(columns, c)
	}
	if err := rows.Err(); err != nil {
		return nil, mysql.ClassifyError(err)
	}
	if len(columns) == 0 || len(columns) > maxColumns {
		return nil, ErrScope
	}
	return columns, nil
}

func previewImport(ctx context.Context, db *sql.DB, spec specification, input io.Reader) (Preview, error) {
	file, headers, err := openCSV(input, spec.CSVMode)
	if err != nil {
		return Preview{}, err
	}
	columns, err := importColumns(ctx, db, spec.Target)
	if err != nil {
		return Preview{}, err
	}
	preview := Preview{
		Headers: headers,
		Columns: make([]string, 0, len(columns)),
		Sample:  make([][]string, 0, importPreviewRows),
		Mapping: make(map[string]string),
	}
	for _, column := range columns {
		if column.writable() {
			preview.Columns = append(preview.Columns, column.name)
		}
	}
	for _, header := range headers {
		for _, column := range preview.Columns {
			if header == column {
				preview.Mapping[header] = column
				break
			}
		}
	}
	for range importPreviewRows {
		if err := ctx.Err(); err != nil {
			return Preview{}, err
		}
		row, _, err := file.read()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, ErrRecordLimit) {
			return Preview{}, err
		}
		if err != nil {
			return Preview{}, ErrCSV
		}
		for i, field := range row {
			if !utf8.ValidString(field) {
				return Preview{}, ErrCSV
			}
			if len(field) > importPreviewCellBytes {
				end := importPreviewCellBytes
				for !utf8.RuneStart(field[end]) {
					end--
				}
				row[i] = field[:end] + "…"
			}
		}
		preview.Sample = append(preview.Sample, row)
	}
	if len(preview.Sample) == 0 {
		return Preview{}, ErrNoRows
	}
	return preview, nil
}

type mappedImportColumn struct {
	index  int
	column importColumn
}

type importPlan struct {
	table     string
	statement string
	fields    []mappedImportColumn
}

func planImport(spec specification, headers []string, columns []importColumn) (importPlan, error) {
	byName := make(map[string]importColumn, len(columns))
	for _, col := range columns {
		if col.writable() {
			byName[col.name] = col
		}
	}
	table, err := mysql.QuoteTable(spec.Schema, spec.Table)
	if err != nil {
		return importPlan{}, ErrScope
	}
	plan := importPlan{table: table}
	used := make(map[string]bool, len(spec.Mapping))
	var names, placeholders []string
	for index, header := range headers {
		targetName, mapped := spec.Mapping[header]
		if !mapped {
			continue
		}
		col, ok := byName[targetName]
		if !ok || used[targetName] {
			return importPlan{}, ErrMapping
		}
		used[targetName] = true
		name, err := mysql.QuoteIdentifier(col.name)
		if err != nil {
			return importPlan{}, ErrMapping
		}
		placeholder := "?"
		if col.dataType == "bit" {
			placeholder = "CAST(? AS UNSIGNED)"
		} else if mysql.IsBinaryDataType(col.dataType) {
			placeholder = "UNHEX(?)"
		}
		names = append(names, name)
		placeholders = append(placeholders, placeholder)
		plan.fields = append(plan.fields, mappedImportColumn{index: index, column: col})
	}
	if len(used) == 0 || len(used) != len(spec.Mapping) {
		return importPlan{}, ErrMapping
	}
	plan.statement = "INSERT INTO " + table + " (" + strings.Join(names, ", ") +
		") VALUES (" + strings.Join(placeholders, ", ") + ")"
	return plan, nil
}

func validateImport(ctx context.Context, db *sql.DB, spec specification, input io.Reader) error {
	if spec.Consistency != "transactional" && spec.Consistency != "partial" {
		return ErrScope
	}
	_, headers, err := openCSV(input, spec.CSVMode)
	if err != nil {
		return err
	}
	columns, err := importColumns(ctx, db, spec.Target)
	if err != nil {
		return err
	}
	_, err = planImport(spec, headers, columns)
	return err
}

func importArgument(field string, col importColumn, encoding string) (any, string) {
	value, err := decodeImportCell(field, encoding)
	if err != nil {
		return nil, "invalid_encoding"
	}
	if value == nil {
		if !col.nullable && !strings.Contains(strings.ToLower(col.extra), "auto_increment") {
			return nil, "null_not_allowed"
		}
		return nil, ""
	}
	if col.dataType == "bit" {
		switch v := value.(type) {
		case []byte:
			if len(v) == 0 || len(v) > 8 {
				return nil, "invalid_bit"
			}
			var number uint64
			for _, b := range v {
				number = number<<8 | uint64(b)
			}
			return strconv.FormatUint(number, 10), ""
		case string:
			number, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return nil, "invalid_bit"
			}
			return strconv.FormatUint(number, 10), ""
		}
	}
	if mysql.IsBinaryDataType(col.dataType) {
		switch v := value.(type) {
		case []byte:
			return hex.EncodeToString(v), ""
		case string:
			return hex.EncodeToString([]byte(v)), ""
		}
	}
	if _, binaryValue := value.([]byte); binaryValue {
		return nil, "unexpected_binary"
	}
	return value, ""
}

type importRowError struct {
	Line   int    `json:"line,omitempty"`
	Column string `json:"column,omitempty"`
	Code   string `json:"code"`
}

type importProgress struct {
	processed, bytes, committed, rejected int64
	report                                *json.Encoder
}

func (p *importProgress) reject(line int, column, code string) error {
	p.rejected++
	if p.rejected <= maxErrors {
		return p.report.Encode(importRowError{Line: line, Column: column, Code: code})
	}
	return nil
}

func importRowIssue(err error) string {
	var target *mysqldriver.MySQLError
	if !errors.As(err, &target) {
		return ""
	}
	switch target.Number {
	case 1022, 1062:
		return "duplicate_key"
	case 1048, 1138:
		return "null_not_allowed"
	case 1264, 1265, 1292, 1364, 1366, 1406, 1690, 3140, 3141:
		return "invalid_value"
	case 1216, 1217, 1451, 1452:
		return "foreign_key"
	case 3819, 4025:
		return "check_constraint"
	default:
		return ""
	}
}

func restoreImportMode(conn *sql.Conn, before string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := conn.ExecContext(ctx, "SET SESSION sql_mode = ?", before); err != nil {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	}
}

func runImport(
	ctx context.Context, db *sql.DB, spec specification, input io.Reader, report io.Writer, limits Limits,
	authorize func() error, progress func(processed, bytes, committed, rejected int64) error,
) error {
	file, headers, err := openCSV(input, spec.CSVMode)
	if err != nil {
		return err
	}
	transactional := spec.Consistency == "transactional"
	if !transactional && spec.Consistency != "partial" {
		return ErrScope
	}

	// Read metadata before reserving the single job connection.
	columns, err := importColumns(ctx, db, spec.Target)
	if err != nil {
		return err
	}
	plan, err := planImport(spec, headers, columns)
	if err != nil {
		return err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return mysql.ClassifyError(err)
	}
	defer conn.Close()
	var before string
	if err := conn.QueryRowContext(ctx, "SELECT @@SESSION.sql_mode").Scan(&before); err != nil {
		return mysql.ClassifyError(err)
	}
	mode := "STRICT_ALL_TABLES,NO_AUTO_VALUE_ON_ZERO"
	if before != "" {
		mode = before + "," + mode
	}
	if _, err := conn.ExecContext(ctx, "SET SESSION sql_mode = ?", mode); err != nil {
		return mysql.ClassifyError(err)
	}
	defer restoreImportMode(conn, before)

	state := importProgress{report: json.NewEncoder(report)}
	maxRows := limits.MaxRows
	if transactional {
		maxRows = min(maxRows, limits.TransactionRows)
	}
	for {
		if err := authorize(); err != nil {
			return err
		}
		done, err := runImportBatch(ctx, conn, spec, headers, plan, file, &state, transactional, maxRows, authorize, progress)
		progressErr := progress(state.processed, state.bytes, state.committed, state.rejected)
		if err != nil {
			return err
		}
		if progressErr != nil {
			return progressErr
		}
		if done {
			break
		}
	}
	if state.processed == 0 {
		return ErrNoRows
	}
	if state.rejected != 0 {
		return ErrRows
	}
	return nil
}

func runImportBatch(
	ctx context.Context, conn *sql.Conn, spec specification, headers []string, plan importPlan, file *csvInput,
	state *importProgress, transactional bool, maxRows int64, authorize func() error, progress func(processed, bytes, committed, rejected int64) error,
) (done bool, err error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return false, mysql.ClassifyError(err)
	}
	defer tx.Rollback()

	// Lock the target's metadata for the transaction before rechecking its engine and columns.
	rows, err := tx.QueryContext(ctx, "SELECT 1 FROM "+plan.table+" LIMIT 0")
	if err != nil {
		return false, mysql.ClassifyError(err)
	}
	if err := rows.Close(); err != nil {
		return false, mysql.ClassifyError(err)
	}
	columns, err := importColumns(ctx, tx, spec.Target)
	if err != nil {
		return false, err
	}
	lockedPlan, err := planImport(spec, headers, columns)
	if err != nil {
		return false, err
	}
	stmt, err := tx.PrepareContext(ctx, lockedPlan.statement)
	if err != nil {
		return false, mysql.ClassifyError(err)
	}
	defer stmt.Close()

	args := make([]any, len(lockedPlan.fields))
	var written int64
	for batchRows := 0; transactional || batchRows < batchSize; batchRows++ {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		if transactional && batchRows > 0 && batchRows%batchSize == 0 {
			if err := progress(state.processed, state.bytes, state.committed, state.rejected); err != nil {
				return false, err
			}
			if err := authorize(); err != nil {
				return false, err
			}
		}
		record, line, readErr := file.read()
		state.bytes = file.parser.InputOffset()
		if errors.Is(readErr, io.EOF) {
			done = true
			break
		}
		if state.processed >= maxRows {
			return false, ErrRowLimit
		}
		state.processed++
		if readErr != nil {
			code := "malformed_csv"
			if errors.Is(readErr, csv.ErrFieldCount) {
				if err := state.reject(line, "", "field_count"); err != nil {
					return false, err
				}
				continue
			}
			result := ErrCSV
			if errors.Is(readErr, ErrRecordLimit) {
				code = "record_limit"
				result = ErrRecordLimit
			}
			if err := state.reject(line, "", code); err != nil {
				return false, err
			}
			return false, result
		}

		if !validUTF8Record(record) {
			if err := state.reject(line, "", "invalid_encoding"); err != nil {
				return false, err
			}
			continue
		}

		var issue, column string
		for i, mapping := range lockedPlan.fields {
			args[i], issue = importArgument(record[mapping.index], mapping.column, spec.CSVMode)
			if issue != "" {
				column = mapping.column.name
				break
			}
		}
		if issue == "" {
			if _, err := stmt.ExecContext(ctx, args...); err != nil {
				issue = importRowIssue(err)
				if issue == "" {
					return false, mysql.ClassifyError(err)
				}
			}
		}
		if issue != "" {
			if err := state.reject(line, column, issue); err != nil {
				return false, err
			}
			continue
		}
		written++
	}
	if written == 0 || (transactional && state.rejected != 0) {
		return done, nil
	}
	if err := authorize(); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, errCommitUnknown
	}
	state.committed += written
	return done, nil
}

func validUTF8Record(record []string) bool {
	for _, field := range record {
		if !utf8.ValidString(field) {
			return false
		}
	}
	return true
}
