package mutate

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/database/mysql"
	"github.com/db-manager/db-manager/internal/storage"
)

var (
	numericDefaultPattern = regexp.MustCompile(`^[+-]?\d+(\.\d+)?$`)
)

// PreviewSchemaOp constructs validated DDL SQL, before/after diff, warnings, and a signed single-use confirmation token.
func (s *Service) PreviewSchemaOp(ctx context.Context, actor storage.User, connectionID string, req SchemaOpRequest) (SchemaPreviewResponse, error) {
	target, err := s.connSvc.ResolveWriteDialTarget(ctx, actor, connectionID)
	if err != nil {
		return SchemaPreviewResponse{}, err
	}
	dialect := database.Dialect(target.Profile.Dialect)

	built, err := s.buildSchemaPlan(ctx, actor, connectionID, dialect, target.Profile.IsProduction, req)
	if err != nil {
		return SchemaPreviewResponse{}, err
	}

	payload := profileConfirmation{target.Profile.UpdatedAt, normalizeSchemaReq(req)}
	tok, err := s.signer.Issue(actor.ID, connectionID, "schema."+string(built.op), built.target, payload)
	if err != nil {
		return SchemaPreviewResponse{}, err
	}

	return SchemaPreviewResponse{
		Operation:                built.op,
		Target:                   built.target,
		SQLPreview:               built.ddlSQL + ";",
		StructureDiff:            built.diff,
		Warnings:                 built.warnings,
		ImplicitCommit:           true,
		RequiredConfirmationText: built.target,
		ConfirmationToken:        tok,
	}, nil
}

// ApplySchemaOp verifies target confirmation + single-use token, runs DDL on PoolModeWrite, and invalidates schema cache.
func (s *Service) ApplySchemaOp(ctx context.Context, actor storage.User, connectionID, requestID string, req SchemaApplyRequest) (SchemaApplyResponse, error) {
	start := time.Now()
	db, target, err := s.poolReg.GetOrOpen(ctx, actor, connectionID, connections.PoolModeWrite)
	if err != nil {
		return SchemaApplyResponse{}, err
	}
	dialect := database.Dialect(target.Profile.Dialect)

	built, err := s.buildSchemaPlan(ctx, actor, connectionID, dialect, target.Profile.IsProduction, req.SchemaOpRequest)
	if err != nil {
		return SchemaApplyResponse{}, err
	}
	if strings.TrimSpace(req.ConfirmationText) != built.target {
		return SchemaApplyResponse{}, fmt.Errorf("%w: confirmation_text must equal %q", ErrInvalidConfirmation, built.target)
	}
	payload := profileConfirmation{target.Profile.UpdatedAt, normalizeSchemaReq(req.SchemaOpRequest)}
	if err := s.signer.VerifyAndConsume(req.ConfirmationToken, actor.ID, connectionID, "schema."+string(built.op), built.target, payload); err != nil {
		s.recordAudit(requestID, actor.ID, connectionID, built.schemaName, "schema."+string(built.op), "rejected", time.Since(start).Milliseconds())
		return SchemaApplyResponse{}, err
	}

	wCtx, cancel := context.WithTimeout(ctx, s.cfg.WriteTimeout)
	defer cancel()

	_, execErr := db.ExecContext(wCtx, built.ddlSQL)
	// Always invalidate cached explorer metadata after attempting DDL.
	if s.schemaSvc != nil {
		s.schemaSvc.InvalidateConnection(connectionID)
	}

	durMS := time.Since(start).Milliseconds()
	if execErr != nil {
		s.recordAudit(requestID, actor.ID, connectionID, built.schemaName, "schema."+string(built.op), "failed", durMS)
		return SchemaApplyResponse{}, mysql.ClassifyError(execErr)
	}

	s.recordAudit(requestID, actor.ID, connectionID, built.schemaName, "schema."+string(built.op), "ok", durMS)
	return SchemaApplyResponse{
		Operation:        built.op,
		Target:           built.target,
		SQLPreview:       built.ddlSQL + ";",
		ImplicitCommit:   true,
		CacheInvalidated: true,
		DurationMS:       durMS,
	}, nil
}

type schemaPlan struct {
	op         SchemaOpType
	schemaName string
	target     string
	ddlSQL     string
	diff       StructureDiff
	warnings   []string
}

func (s *Service) buildSchemaPlan(
	ctx context.Context,
	actor storage.User,
	connectionID string,
	dialect database.Dialect,
	isProduction bool,
	req SchemaOpRequest,
) (schemaPlan, error) {
	cleanSchema := strings.TrimSpace(req.Schema)
	cleanTable := strings.TrimSpace(req.Table)
	if cleanSchema == "" || cleanTable == "" {
		return schemaPlan{}, fmt.Errorf("%w: schema and table are required", ErrInvalidMutation)
	}
	if len(cleanSchema) > 64 || len(cleanTable) > 64 {
		return schemaPlan{}, fmt.Errorf("%w: schema and table names must not exceed 64 characters", ErrInvalidMutation)
	}
	qTable, err := mysql.QuoteTable(cleanSchema, cleanTable)
	if err != nil {
		return schemaPlan{}, err
	}
	target := cleanSchema + "." + cleanTable

	warnings := []string{
		"DDL executes an implicit commit in MySQL/MariaDB and cannot be rolled back inside a transaction.",
	}
	if isProduction {
		warnings = append(warnings, "Target connection is marked Production — confirm schema change impact before applying.")
	}

	switch req.Operation {
	case SchemaOpCreateTable:
		engine := strings.TrimSpace(req.Engine)
		if engine == "" {
			engine = "InnoDB"
		}
		if !strings.EqualFold(engine, "InnoDB") {
			return schemaPlan{}, fmt.Errorf("%w: only InnoDB engine is supported in structured CREATE TABLE", ErrUnsupportedDDL)
		}
		if len(req.Columns) == 0 || len(req.Columns) > 64 {
			return schemaPlan{}, fmt.Errorf("%w: create_table requires 1 to 64 columns", ErrInvalidMutation)
		}
		seenCols := make(map[string]bool, len(req.Columns))
		defs := make([]string, 0, len(req.Columns)+1)
		pkCols := make([]string, 0, 2)
		for _, col := range req.Columns {
			key := strings.ToLower(strings.TrimSpace(col.Name))
			if seenCols[key] {
				return schemaPlan{}, fmt.Errorf("%w: duplicate column name %q", ErrInvalidMutation, col.Name)
			}
			seenCols[key] = true
			def, defErr := buildColumnDefinition(col, dialect)
			if defErr != nil {
				return schemaPlan{}, defErr
			}
			defs = append(defs, def)
			if col.PrimaryKey {
				qCol, _ := mysql.QuoteIdentifier(strings.TrimSpace(col.Name))
				pkCols = append(pkCols, qCol)
			}
		}
		if len(pkCols) > 0 {
			defs = append(defs, fmt.Sprintf("PRIMARY KEY (%s)", strings.Join(pkCols, ", ")))
		} else {
			warnings = append(warnings, "No primary key selected; keyless tables remain read-only for row editing.")
		}
		ddlSQL := fmt.Sprintf("CREATE TABLE %s (\n  %s\n) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci", qTable, strings.Join(defs, ",\n  "))
		return schemaPlan{
			op:         SchemaOpCreateTable,
			schemaName: cleanSchema,
			target:     target,
			ddlSQL:     ddlSQL,
			diff: StructureDiff{
				BeforeSummary: "Table does not exist",
				AfterSummary:  fmt.Sprintf("Table %s (%d column(s), InnoDB)", target, len(req.Columns)),
				Changes:       []string{fmt.Sprintf("Create table %s with %d column(s)", target, len(req.Columns))},
			},
			warnings: warnings,
		}, nil

	case SchemaOpDropTable:
		meta, _, err := s.schemaSvc.GetTableMetadata(ctx, actor, connectionID, cleanSchema, cleanTable, true)
		if err != nil {
			return schemaPlan{}, err
		}
		if strings.Contains(strings.ToUpper(meta.Table.Type), "VIEW") {
			return schemaPlan{}, fmt.Errorf("%w: drop_table applies only to base tables", ErrUnsupportedDDL)
		}
		if db, _, dbErr := s.poolReg.GetOrOpen(ctx, actor, connectionID, connections.PoolModeRead); dbErr == nil {
			refs, _ := listIncomingForeignKeyRefs(ctx, db, cleanSchema, cleanTable)
			if len(refs) > 0 {
				warnings = append(warnings, fmt.Sprintf("Referenced by foreign key(s) on %s; DROP TABLE may fail unless child constraints are removed.", strings.Join(refs, ", ")))
			}
		}
		ddlSQL := fmt.Sprintf("DROP TABLE %s", qTable)
		warnings = append(warnings, "DROP TABLE permanently deletes the table definition and all rows.")
		return schemaPlan{
			op:         SchemaOpDropTable,
			schemaName: cleanSchema,
			target:     target,
			ddlSQL:     ddlSQL,
			diff: StructureDiff{
				BeforeSummary: fmt.Sprintf("Existing table %s (%d columns, %d indexes)", target, len(meta.Columns), len(meta.Indexes)),
				AfterSummary:  "Table dropped",
				Changes:       []string{fmt.Sprintf("Drop table %s permanently", target)},
			},
			warnings: warnings,
		}, nil

	case SchemaOpAddColumn:
		if req.Column == nil {
			return schemaPlan{}, fmt.Errorf("%w: column definition is required", ErrInvalidMutation)
		}
		meta, _, err := s.schemaSvc.GetTableMetadata(ctx, actor, connectionID, cleanSchema, cleanTable, true)
		if err != nil {
			return schemaPlan{}, err
		}
		if strings.Contains(strings.ToUpper(meta.Table.Type), "VIEW") {
			return schemaPlan{}, fmt.Errorf("%w: views cannot be altered via add_column", ErrUnsupportedDDL)
		}
		newName := strings.TrimSpace(req.Column.Name)
		for _, c := range meta.Columns {
			if strings.EqualFold(c.Name, newName) {
				return schemaPlan{}, fmt.Errorf("%w: column %q already exists on %s", ErrInvalidMutation, newName, target)
			}
		}
		def, err := buildColumnDefinition(*req.Column, dialect)
		if err != nil {
			return schemaPlan{}, err
		}
		ddlSQL := fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s", qTable, def)
		return schemaPlan{
			op:         SchemaOpAddColumn,
			schemaName: cleanSchema,
			target:     target,
			ddlSQL:     ddlSQL,
			diff: StructureDiff{
				BeforeSummary: fmt.Sprintf("%d existing column(s)", len(meta.Columns)),
				AfterSummary:  fmt.Sprintf("%d column(s) (+%s)", len(meta.Columns)+1, newName),
				Changes:       []string{fmt.Sprintf("Add column %s", def)},
			},
			warnings: warnings,
		}, nil

	case SchemaOpModifyColumn:
		if req.Column == nil {
			return schemaPlan{}, fmt.Errorf("%w: column definition is required", ErrInvalidMutation)
		}
		meta, _, err := s.schemaSvc.GetTableMetadata(ctx, actor, connectionID, cleanSchema, cleanTable, true)
		if err != nil {
			return schemaPlan{}, err
		}
		targetColName := strings.TrimSpace(req.Column.Name)
		var existingCol *mysql.ColumnInfo
		for i := range meta.Columns {
			if meta.Columns[i].Name == targetColName {
				existingCol = &meta.Columns[i]
				break
			}
		}
		if existingCol == nil {
			return schemaPlan{}, fmt.Errorf("%w: column %q not found on %s", ErrInvalidMutation, targetColName, target)
		}
		def, err := buildColumnDefinition(*req.Column, dialect)
		if err != nil {
			return schemaPlan{}, err
		}
		warnings = append(warnings, "Modifying column types or nullability can fail if existing rows do not fit the target definition.")
		ddlSQL := fmt.Sprintf("ALTER TABLE %s MODIFY COLUMN %s", qTable, def)
		return schemaPlan{
			op:         SchemaOpModifyColumn,
			schemaName: cleanSchema,
			target:     target,
			ddlSQL:     ddlSQL,
			diff: StructureDiff{
				BeforeSummary: fmt.Sprintf("%s %s", existingCol.Name, existingCol.ColumnType),
				AfterSummary:  def,
				Changes:       []string{fmt.Sprintf("Modify column %s from %s", existingCol.Name, existingCol.ColumnType)},
			},
			warnings: warnings,
		}, nil

	case SchemaOpDropColumn:
		colName := strings.TrimSpace(req.ColumnName)
		if colName == "" {
			return schemaPlan{}, fmt.Errorf("%w: column_name is required", ErrInvalidMutation)
		}
		meta, _, err := s.schemaSvc.GetTableMetadata(ctx, actor, connectionID, cleanSchema, cleanTable, true)
		if err != nil {
			return schemaPlan{}, err
		}
		found := false
		for _, c := range meta.Columns {
			if c.Name == colName {
				found = true
				break
			}
		}
		if !found {
			return schemaPlan{}, fmt.Errorf("%w: column %q not found on %s", ErrInvalidMutation, colName, target)
		}
		if len(meta.Columns) <= 1 {
			return schemaPlan{}, fmt.Errorf("%w: cannot drop the sole column of a table; drop the table instead", ErrUnsupportedDDL)
		}
		for _, fk := range meta.ForeignKeys {
			for _, fkCol := range fk.Columns {
				if fkCol == colName {
					warnings = append(warnings, fmt.Sprintf("Column participates in foreign key %s; dropping it requires removing the constraint first.", fk.Name))
				}
			}
		}
		qCol, err := mysql.QuoteIdentifier(colName)
		if err != nil {
			return schemaPlan{}, err
		}
		warnings = append(warnings, fmt.Sprintf("Dropping column %s permanently destroys its stored data.", colName))
		ddlSQL := fmt.Sprintf("ALTER TABLE %s DROP COLUMN %s", qTable, qCol)
		return schemaPlan{
			op:         SchemaOpDropColumn,
			schemaName: cleanSchema,
			target:     target,
			ddlSQL:     ddlSQL,
			diff: StructureDiff{
				BeforeSummary: fmt.Sprintf("%d column(s) including %s", len(meta.Columns), colName),
				AfterSummary:  fmt.Sprintf("%d column(s)", len(meta.Columns)-1),
				Changes:       []string{fmt.Sprintf("Drop column %s", colName)},
			},
			warnings: warnings,
		}, nil

	case SchemaOpCreateIndex:
		idxName := strings.TrimSpace(req.IndexName)
		if idxName == "" || len(idxName) > 64 || strings.EqualFold(idxName, "PRIMARY") {
			return schemaPlan{}, fmt.Errorf("%w: index_name must be 1 to 64 characters and cannot be PRIMARY", ErrInvalidMutation)
		}
		if len(req.IndexColumns) == 0 || len(req.IndexColumns) > 16 {
			return schemaPlan{}, fmt.Errorf("%w: index_columns must contain 1 to 16 columns", ErrInvalidMutation)
		}
		meta, _, err := s.schemaSvc.GetTableMetadata(ctx, actor, connectionID, cleanSchema, cleanTable, true)
		if err != nil {
			return schemaPlan{}, err
		}
		validCol := make(map[string]bool, len(meta.Columns))
		for _, c := range meta.Columns {
			validCol[c.Name] = true
		}
		quotedCols := make([]string, 0, len(req.IndexColumns))
		for _, cn := range req.IndexColumns {
			cTrim := strings.TrimSpace(cn)
			if !validCol[cTrim] {
				return schemaPlan{}, fmt.Errorf("%w: unknown column %q in index definition", ErrInvalidMutation, cn)
			}
			qc, qErr := mysql.QuoteIdentifier(cTrim)
			if qErr != nil {
				return schemaPlan{}, qErr
			}
			quotedCols = append(quotedCols, qc)
		}
		qIdx, err := mysql.QuoteIdentifier(idxName)
		if err != nil {
			return schemaPlan{}, err
		}
		uniqPrefix := ""
		kindLabel := "index"
		if req.Unique {
			uniqPrefix = "UNIQUE "
			kindLabel = "unique index"
		}
		ddlSQL := fmt.Sprintf("CREATE %sINDEX %s ON %s (%s)", uniqPrefix, qIdx, qTable, strings.Join(quotedCols, ", "))
		return schemaPlan{
			op:         SchemaOpCreateIndex,
			schemaName: cleanSchema,
			target:     target,
			ddlSQL:     ddlSQL,
			diff: StructureDiff{
				BeforeSummary: fmt.Sprintf("%d existing index(es)", len(meta.Indexes)),
				AfterSummary:  fmt.Sprintf("%d index(es) (+%s)", len(meta.Indexes)+1, idxName),
				Changes:       []string{fmt.Sprintf("Create %s %s on (%s)", kindLabel, idxName, strings.Join(req.IndexColumns, ", "))},
			},
			warnings: warnings,
		}, nil

	case SchemaOpDropIndex:
		idxName := strings.TrimSpace(req.IndexName)
		if idxName == "" {
			return schemaPlan{}, fmt.Errorf("%w: index_name is required", ErrInvalidMutation)
		}
		meta, _, err := s.schemaSvc.GetTableMetadata(ctx, actor, connectionID, cleanSchema, cleanTable, true)
		if err != nil {
			return schemaPlan{}, err
		}
		found := false
		for _, idx := range meta.Indexes {
			if idx.Name == idxName {
				found = true
				break
			}
		}
		if !found {
			return schemaPlan{}, fmt.Errorf("%w: index %q not found on %s", ErrInvalidMutation, idxName, target)
		}
		var ddlSQL string
		if idxName == "PRIMARY" {
			warnings = append(warnings, "Dropping the PRIMARY KEY leaves this table read-only if no other non-null unique index exists.")
			ddlSQL = fmt.Sprintf("ALTER TABLE %s DROP PRIMARY KEY", qTable)
		} else {
			qIdx, qErr := mysql.QuoteIdentifier(idxName)
			if qErr != nil {
				return schemaPlan{}, qErr
			}
			ddlSQL = fmt.Sprintf("ALTER TABLE %s DROP INDEX %s", qTable, qIdx)
		}
		return schemaPlan{
			op:         SchemaOpDropIndex,
			schemaName: cleanSchema,
			target:     target,
			ddlSQL:     ddlSQL,
			diff: StructureDiff{
				BeforeSummary: fmt.Sprintf("%d index(es) including %s", len(meta.Indexes), idxName),
				AfterSummary:  fmt.Sprintf("%d index(es)", len(meta.Indexes)-1),
				Changes:       []string{fmt.Sprintf("Drop index %s", idxName)},
			},
			warnings: warnings,
		}, nil

	default:
		return schemaPlan{}, fmt.Errorf("%w: unknown schema operation %q", ErrUnsupportedDDL, req.Operation)
	}
}

func normalizeSchemaReq(req SchemaOpRequest) SchemaOpRequest {
	out := SchemaOpRequest{
		Schema:       strings.TrimSpace(req.Schema),
		Table:        strings.TrimSpace(req.Table),
		Operation:    req.Operation,
		Engine:       strings.TrimSpace(req.Engine),
		ColumnName:   strings.TrimSpace(req.ColumnName),
		IndexName:    strings.TrimSpace(req.IndexName),
		IndexColumns: append([]string(nil), req.IndexColumns...),
		Unique:       req.Unique,
	}
	if len(req.Columns) > 0 {
		out.Columns = make([]ColumnSpec, len(req.Columns))
		for i, c := range req.Columns {
			out.Columns[i] = normalizeColSpec(c)
		}
	}
	if req.Column != nil {
		nc := normalizeColSpec(*req.Column)
		out.Column = &nc
	}
	return out
}

func normalizeColSpec(c ColumnSpec) ColumnSpec {
	return ColumnSpec{
		Name:          strings.TrimSpace(c.Name),
		DataType:      strings.ToUpper(strings.TrimSpace(c.DataType)),
		Length:        c.Length,
		Precision:     c.Precision,
		Scale:         c.Scale,
		Unsigned:      c.Unsigned,
		Nullable:      c.Nullable,
		DefaultMode:   strings.ToLower(strings.TrimSpace(c.DefaultMode)),
		DefaultValue:  c.DefaultValue,
		AutoIncrement: c.AutoIncrement,
		PrimaryKey:    c.PrimaryKey,
		Comment:       strings.TrimSpace(c.Comment),
	}
}

func buildColumnDefinition(raw ColumnSpec, dialect database.Dialect) (string, error) {
	c := normalizeColSpec(raw)
	if c.Name == "" || len(c.Name) > 64 {
		return "", fmt.Errorf("%w: column name must be 1 to 64 characters", ErrInvalidMutation)
	}
	qName, err := mysql.QuoteIdentifier(c.Name)
	if err != nil {
		return "", err
	}
	if strings.ContainsRune(c.Comment, '\x00') {
		return "", fmt.Errorf("%w: NUL bytes are prohibited in comments", ErrInvalidMutation)
	}

	var typeSQL string
	isInteger := false
	isNumeric := false
	isTemporal := false
	forbidDefault := false

	switch c.DataType {
	case "TINYINT", "SMALLINT", "MEDIUMINT", "INT", "BIGINT":
		isInteger = true
		isNumeric = true
		typeSQL = c.DataType
	case "DECIMAL":
		isNumeric = true
		prec := c.Precision
		if prec == 0 {
			prec = 12
		}
		scale := c.Scale
		if prec < 1 || prec > 65 || scale < 0 || scale > 30 || scale > prec {
			return "", fmt.Errorf("%w: DECIMAL precision (1..65) and scale (0..30 <= precision) are invalid", ErrInvalidMutation)
		}
		typeSQL = fmt.Sprintf("DECIMAL(%d, %d)", prec, scale)
	case "VARCHAR":
		if c.Length < 1 || c.Length > 16383 {
			return "", fmt.Errorf("%w: VARCHAR requires length between 1 and 16383", ErrInvalidMutation)
		}
		typeSQL = fmt.Sprintf("VARCHAR(%d)", c.Length)
	case "CHAR":
		if c.Length < 1 || c.Length > 255 {
			return "", fmt.Errorf("%w: CHAR requires length between 1 and 255", ErrInvalidMutation)
		}
		typeSQL = fmt.Sprintf("CHAR(%d)", c.Length)
	case "VARBINARY":
		if c.Length < 1 || c.Length > 16383 {
			return "", fmt.Errorf("%w: VARBINARY requires length between 1 and 16383", ErrInvalidMutation)
		}
		typeSQL = fmt.Sprintf("VARBINARY(%d)", c.Length)
	case "TEXT", "MEDIUMTEXT", "LONGTEXT", "BLOB":
		forbidDefault = true
		typeSQL = c.DataType
	case "JSON":
		forbidDefault = true
		typeSQL = "JSON"
	case "BOOLEAN":
		typeSQL = "BOOLEAN"
	case "DATE":
		typeSQL = "DATE"
	case "DATETIME", "TIMESTAMP":
		isTemporal = true
		typeSQL = c.DataType
	default:
		_ = dialect
		return "", fmt.Errorf("%w: column type %q is not in supported DDL allowlist", ErrUnsupportedDDL, c.DataType)
	}

	if c.Unsigned {
		if !isNumeric {
			return "", fmt.Errorf("%w: UNSIGNED is only supported on numeric types", ErrUnsupportedDDL)
		}
		typeSQL += " UNSIGNED"
	}

	if c.AutoIncrement {
		if !isInteger {
			return "", fmt.Errorf("%w: AUTO_INCREMENT is only supported on integer columns", ErrUnsupportedDDL)
		}
		if c.Nullable {
			return "", fmt.Errorf("%w: AUTO_INCREMENT columns must be NOT NULL", ErrInvalidMutation)
		}
	}

	nullSQL := "NOT NULL"
	if c.Nullable {
		nullSQL = "NULL"
	}

	parts := []string{qName, typeSQL, nullSQL}

	switch c.DefaultMode {
	case "", "none":
	case "null":
		if !c.Nullable {
			return "", fmt.Errorf("%w: DEFAULT NULL requires nullable column %q", ErrInvalidMutation, c.Name)
		}
		parts = append(parts, "DEFAULT NULL")
	case "current_timestamp":
		if !isTemporal {
			return "", fmt.Errorf("%w: DEFAULT CURRENT_TIMESTAMP is only supported on DATETIME or TIMESTAMP columns", ErrUnsupportedDDL)
		}
		parts = append(parts, "DEFAULT CURRENT_TIMESTAMP")
	case "literal":
		if forbidDefault {
			return "", fmt.Errorf("%w: literal defaults are not allowed on %s columns", ErrUnsupportedDDL, c.DataType)
		}
		if isNumeric || c.DataType == "BOOLEAN" {
			v := strings.TrimSpace(c.DefaultValue)
			if c.DataType == "BOOLEAN" && (strings.EqualFold(v, "true") || strings.EqualFold(v, "false")) {
				parts = append(parts, "DEFAULT "+strings.ToUpper(v))
			} else if numericDefaultPattern.MatchString(v) {
				parts = append(parts, "DEFAULT "+v)
			} else {
				return "", fmt.Errorf("%w: numeric/boolean default value %q is invalid", ErrInvalidMutation, c.DefaultValue)
			}
		} else {
			if strings.ContainsRune(c.DefaultValue, '\x00') || len(c.DefaultValue) > 512 {
				return "", fmt.Errorf("%w: invalid default literal", ErrInvalidMutation)
			}
			parts = append(parts, "DEFAULT "+quoteSQLLiteral(c.DefaultValue))
		}
	default:
		return "", fmt.Errorf("%w: unsupported default_mode %q", ErrInvalidMutation, c.DefaultMode)
	}

	if c.AutoIncrement {
		parts = append(parts, "AUTO_INCREMENT")
	}
	if c.Comment != "" {
		if len(c.Comment) > 512 {
			return "", fmt.Errorf("%w: column comment exceeds 512 characters", ErrInvalidMutation)
		}
		parts = append(parts, "COMMENT "+quoteSQLLiteral(c.Comment))
	}
	return strings.Join(parts, " "), nil
}

func quoteSQLLiteral(s string) string {
	esc := strings.ReplaceAll(s, `\`, `\\`)
	esc = strings.ReplaceAll(esc, `'`, `''`)
	return "'" + esc + "'"
}

func listIncomingForeignKeyRefs(ctx context.Context, db *sql.DB, schemaName, tableName string) ([]string, error) {
	const q = `
SELECT DISTINCT CONCAT(TABLE_SCHEMA, '.', TABLE_NAME)
FROM information_schema.KEY_COLUMN_USAGE
WHERE REFERENCED_TABLE_SCHEMA = ? AND REFERENCED_TABLE_NAME = ?
ORDER BY 1 ASC
LIMIT 16`
	qCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	rows, err := db.QueryContext(qCtx, q, schemaName, tableName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var refs []string
	for rows.Next() {
		var r string
		if scanErr := rows.Scan(&r); scanErr == nil && r != "" {
			refs = append(refs, r)
		}
	}
	return refs, rows.Err()
}
