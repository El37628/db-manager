package mutate

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/browse"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/database/mysql"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
)

// Service orchestrates write-mode mutations, structured DDL, and pinned write transactions.
type Service struct {
	connSvc   *connections.Service
	poolReg   *connections.PoolRegistry
	schemaSvc *schema.Service
	auditRec  *audit.Recorder
	signer    *ConfirmationSigner
	cfg       ServiceConfig
	txMgr     *TxManager
}

// NewService constructs a mutate Service along with its bounded pinned TxManager.
func NewService(connSvc *connections.Service, poolReg *connections.PoolRegistry, schemaSvc *schema.Service, auditRec *audit.Recorder, masterKey []byte, cfg ServiceConfig) (*Service, error) {
	if cfg.MaxSQLBytes <= 0 {
		cfg.MaxSQLBytes = 65536
	}
	if cfg.WriteTimeout <= 0 {
		cfg.WriteTimeout = 30 * time.Second
	}
	if cfg.ConfirmTokenTTL <= 0 {
		cfg.ConfirmTokenTTL = 5 * time.Minute
	}
	signer, err := NewConfirmationSigner(masterKey, cfg.ConfirmTokenTTL, nil)
	if err != nil {
		return nil, err
	}
	txMgr := NewTxManager(poolReg, schemaSvc, auditRec, cfg)
	return &Service{
		connSvc:   connSvc,
		poolReg:   poolReg,
		schemaSvc: schemaSvc,
		auditRec:  auditRec,
		signer:    signer,
		cfg:       cfg,
		txMgr:     txMgr,
	}, nil
}

// Close releases active pinned transaction sessions and background reapers.
func (s *Service) Close() {
	if s.txMgr != nil {
		s.txMgr.Close()
	}
}

type rowConfirmPayload struct {
	Schema         string               `json:"schema"`
	Table          string               `json:"table"`
	Operation      string               `json:"operation"`
	Identity       map[string]CellInput `json:"identity"`
	OriginalValues map[string]CellInput `json:"original_values"`
}

type profileConfirmation struct {
	Version time.Time `json:"profile_version"`
	Request any       `json:"request"`
}

// PreviewRowMutation generates an exact SQL preview and single-use confirmation token for destructive deletes.
func (s *Service) PreviewRowMutation(ctx context.Context, actor storage.User, connectionID string, req RowMutationPreviewRequest) (RowMutationPreviewResponse, error) {
	cleanSchema, cleanTable, op, err := normalizeRowOpTarget(req.Schema, req.Table, req.Operation)
	if err != nil {
		return RowMutationPreviewResponse{}, err
	}
	target, err := s.connSvc.ResolveWriteDialTarget(ctx, actor, connectionID)
	if err != nil {
		return RowMutationPreviewResponse{}, err
	}

	meta, colByName, keyCols, err := s.loadEditableTableMeta(ctx, actor, connectionID, cleanSchema, cleanTable, op != "insert")
	if err != nil {
		return RowMutationPreviewResponse{}, err
	}
	qTable, err := mysql.QuoteTable(cleanSchema, cleanTable)
	if err != nil {
		return RowMutationPreviewResponse{}, err
	}

	warnings := make([]string, 0, 3)
	if target.Profile.IsProduction {
		warnings = append(warnings, "Target connection is marked Production — review values carefully before applying.")
	}

	var previewSQL string
	var tok string
	requiresConfirm := false

	switch op {
	case "insert":
		colsSQL, placeholdersSQL, _, buildErr := buildInsertParts(colByName, req.Values)
		if buildErr != nil {
			return RowMutationPreviewResponse{}, buildErr
		}
		previewSQL = fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s);", qTable, strings.Join(colsSQL, ", "), strings.Join(placeholdersSQL, ", "))
	case "update":
		if len(req.OriginalValues) == 0 {
			return RowMutationPreviewResponse{}, fmt.Errorf("%w: original_values are required for optimistic concurrency check", ErrInvalidMutation)
		}
		setParts, _, buildErr := buildUpdateSetParts(colByName, req.Values)
		if buildErr != nil {
			return RowMutationPreviewResponse{}, buildErr
		}
		whereParts, _, idErr := buildIdentityWhereParts(keyCols, colByName, req.Identity)
		if idErr != nil {
			return RowMutationPreviewResponse{}, idErr
		}
		previewSQL = fmt.Sprintf("UPDATE %s SET %s WHERE %s LIMIT 1;", qTable, strings.Join(setParts, ", "), strings.Join(whereParts, " AND "))
	case "delete":
		if len(req.OriginalValues) == 0 {
			return RowMutationPreviewResponse{}, fmt.Errorf("%w: original_values are required before deleting a row", ErrInvalidMutation)
		}
		whereParts, _, idErr := buildIdentityWhereParts(keyCols, colByName, req.Identity)
		if idErr != nil {
			return RowMutationPreviewResponse{}, idErr
		}
		if len(meta.ForeignKeys) > 0 {
			warnings = append(warnings, "Table participates in foreign-key constraints; child rows may block or cascade delete.")
		}
		db, _, dbErr := s.poolReg.GetOrOpen(ctx, actor, connectionID, connections.PoolModeRead)
		if dbErr == nil {
			refs, _ := listIncomingForeignKeyRefs(ctx, db, cleanSchema, cleanTable)
			if len(refs) > 0 {
				warnings = append(warnings, fmt.Sprintf("Referenced by foreign key(s) on %s; deletion may fail or cascade.", strings.Join(refs, ", ")))
			}
		}
		requiresConfirm = true
		payload := rowConfirmPayload{
			Schema:         cleanSchema,
			Table:          cleanTable,
			Operation:      "delete",
			Identity:       req.Identity,
			OriginalValues: req.OriginalValues,
		}
		tok, err = s.signer.Issue(actor.ID, connectionID, "row.delete", cleanSchema+"."+cleanTable, profileConfirmation{target.Profile.UpdatedAt, payload})
		if err != nil {
			return RowMutationPreviewResponse{}, err
		}
		previewSQL = fmt.Sprintf("DELETE FROM %s WHERE %s LIMIT 1;", qTable, strings.Join(whereParts, " AND "))
	}

	return RowMutationPreviewResponse{
		Operation:                op,
		Target:                   cleanSchema + "." + cleanTable,
		SQLPreview:               previewSQL,
		Warnings:                 warnings,
		RequiresConfirmation:     requiresConfirm,
		RequiredConfirmationText: cleanSchema + "." + cleanTable,
		ConfirmationToken:        tok,
	}, nil
}

// InsertRow inserts a single row using PoolModeWrite, explicit NULL/DEFAULT handling, and metadata-only auditing.
func (s *Service) InsertRow(ctx context.Context, actor storage.User, connectionID, requestID string, req RowInsertRequest) (RowMutationResult, error) {
	start := time.Now()
	cleanSchema, cleanTable, _, err := normalizeRowOpTarget(req.Schema, req.Table, "insert")
	if err != nil {
		return RowMutationResult{}, err
	}
	db, _, err := s.poolReg.GetOrOpen(ctx, actor, connectionID, connections.PoolModeWrite)
	if err != nil {
		return RowMutationResult{}, err
	}
	meta, colByName, _, err := s.loadEditableTableMeta(ctx, actor, connectionID, cleanSchema, cleanTable, false)
	if err != nil {
		return RowMutationResult{}, err
	}
	_ = meta
	colsSQL, placeholdersSQL, args, err := buildInsertParts(colByName, req.Values)
	if err != nil {
		return RowMutationResult{}, err
	}
	qTable, err := mysql.QuoteTable(cleanSchema, cleanTable)
	if err != nil {
		return RowMutationResult{}, err
	}

	stmtSQL := fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", qTable, strings.Join(colsSQL, ", "), strings.Join(placeholdersSQL, ", "))
	wCtx, cancel := context.WithTimeout(ctx, s.cfg.WriteTimeout)
	defer cancel()

	tx, err := db.BeginTx(wCtx, nil)
	if err != nil {
		return RowMutationResult{}, mysql.ClassifyError(err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(wCtx, stmtSQL, args...)
	if err != nil {
		s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_insert", "failed", time.Since(start).Milliseconds())
		return RowMutationResult{}, mysql.ClassifyError(err)
	}
	aff, err := res.RowsAffected()
	if err != nil {
		return RowMutationResult{}, fmt.Errorf("%w: unable to confirm inserted row count", ErrWriteOutcomeUnknown)
	}
	if aff != 1 {
		s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_insert", "conflict", time.Since(start).Milliseconds())
		return RowMutationResult{}, ErrAmbiguousRow
	}
	var lastIDPtr *int64
	if lid, lidErr := res.LastInsertId(); lidErr == nil && lid > 0 {
		lastIDPtr = &lid
	}
	if err := tx.Commit(); err != nil {
		return RowMutationResult{}, mysql.ClassifyError(err)
	}

	durMS := time.Since(start).Milliseconds()
	s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_insert", "ok", durMS)
	return RowMutationResult{
		Operation:    "insert",
		Target:       cleanSchema + "." + cleanTable,
		AffectedRows: aff,
		LastInsertID: lastIDPtr,
		SQLPreview:   stmtSQL + ";",
		DurationMS:   durMS,
	}, nil
}

// UpdateRow updates a single keyed row after verifying optimistic original_values under SELECT ... FOR UPDATE.
func (s *Service) UpdateRow(ctx context.Context, actor storage.User, connectionID, requestID string, req RowUpdateRequest) (RowMutationResult, error) {
	start := time.Now()
	cleanSchema, cleanTable, _, err := normalizeRowOpTarget(req.Schema, req.Table, "update")
	if err != nil {
		return RowMutationResult{}, err
	}
	if len(req.OriginalValues) == 0 {
		return RowMutationResult{}, fmt.Errorf("%w: original_values must be supplied for optimistic concurrency protection", ErrInvalidMutation)
	}
	db, _, err := s.poolReg.GetOrOpen(ctx, actor, connectionID, connections.PoolModeWrite)
	if err != nil {
		return RowMutationResult{}, err
	}
	_, colByName, keyCols, err := s.loadEditableTableMeta(ctx, actor, connectionID, cleanSchema, cleanTable, true)
	if err != nil {
		return RowMutationResult{}, err
	}
	whereParts, whereArgs, err := buildIdentityWhereParts(keyCols, colByName, req.Identity)
	if err != nil {
		return RowMutationResult{}, err
	}
	setParts, setArgs, err := buildUpdateSetParts(colByName, req.Values)
	if err != nil {
		return RowMutationResult{}, err
	}
	qTable, err := mysql.QuoteTable(cleanSchema, cleanTable)
	if err != nil {
		return RowMutationResult{}, err
	}

	wCtx, cancel := context.WithTimeout(ctx, s.cfg.WriteTimeout)
	defer cancel()

	tx, err := db.BeginTx(wCtx, nil)
	if err != nil {
		return RowMutationResult{}, mysql.ClassifyError(err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := lockAndVerifyOptimisticRow(wCtx, tx, qTable, whereParts, whereArgs, colByName, req.OriginalValues); err != nil {
		s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_update", "conflict", time.Since(start).Milliseconds())
		return RowMutationResult{}, err
	}

	stmtSQL := fmt.Sprintf("UPDATE %s SET %s WHERE %s LIMIT 2", qTable, strings.Join(setParts, ", "), strings.Join(whereParts, " AND "))
	allArgs := make([]any, 0, len(setArgs)+len(whereArgs))
	allArgs = append(allArgs, setArgs...)
	allArgs = append(allArgs, whereArgs...)

	res, err := tx.ExecContext(wCtx, stmtSQL, allArgs...)
	if err != nil {
		s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_update", "failed", time.Since(start).Milliseconds())
		return RowMutationResult{}, mysql.ClassifyError(err)
	}
	aff, err := res.RowsAffected()
	if err != nil {
		return RowMutationResult{}, fmt.Errorf("%w: unable to verify updated row count", ErrWriteOutcomeUnknown)
	}
	if aff > 1 {
		s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_update", "ambiguous", time.Since(start).Milliseconds())
		return RowMutationResult{}, ErrAmbiguousRow
	}
	if err := tx.Commit(); err != nil {
		return RowMutationResult{}, mysql.ClassifyError(err)
	}

	durMS := time.Since(start).Milliseconds()
	s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_update", "ok", durMS)
	return RowMutationResult{
		Operation:    "update",
		Target:       cleanSchema + "." + cleanTable,
		AffectedRows: aff,
		SQLPreview:   fmt.Sprintf("UPDATE %s SET %s WHERE %s LIMIT 1;", qTable, strings.Join(setParts, ", "), strings.Join(whereParts, " AND ")),
		DurationMS:   durMS,
	}, nil
}

// DeleteRow verifies single-use target confirmation + optimistic values, then deletes exactly 1 row.
func (s *Service) DeleteRow(ctx context.Context, actor storage.User, connectionID, requestID string, req RowDeleteRequest) (RowMutationResult, error) {
	start := time.Now()
	cleanSchema, cleanTable, _, err := normalizeRowOpTarget(req.Schema, req.Table, "delete")
	if err != nil {
		return RowMutationResult{}, err
	}
	expectedTarget := cleanSchema + "." + cleanTable
	if strings.TrimSpace(req.ConfirmationText) != expectedTarget {
		return RowMutationResult{}, fmt.Errorf("%w: confirmation_text must equal %q", ErrInvalidConfirmation, expectedTarget)
	}
	if len(req.OriginalValues) == 0 {
		return RowMutationResult{}, fmt.Errorf("%w: original_values must be supplied before row deletion", ErrInvalidMutation)
	}
	// Authorize write access BEFORE consuming single-use confirmation token.
	db, target, err := s.poolReg.GetOrOpen(ctx, actor, connectionID, connections.PoolModeWrite)
	if err != nil {
		return RowMutationResult{}, err
	}
	payload := rowConfirmPayload{
		Schema:         cleanSchema,
		Table:          cleanTable,
		Operation:      "delete",
		Identity:       req.Identity,
		OriginalValues: req.OriginalValues,
	}
	if err := s.signer.VerifyAndConsume(req.ConfirmationToken, actor.ID, connectionID, "row.delete", expectedTarget, profileConfirmation{target.Profile.UpdatedAt, payload}); err != nil {
		s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_delete", "rejected", time.Since(start).Milliseconds())
		return RowMutationResult{}, err
	}

	_, colByName, keyCols, err := s.loadEditableTableMeta(ctx, actor, connectionID, cleanSchema, cleanTable, true)
	if err != nil {
		return RowMutationResult{}, err
	}
	whereParts, whereArgs, err := buildIdentityWhereParts(keyCols, colByName, req.Identity)
	if err != nil {
		return RowMutationResult{}, err
	}
	qTable, err := mysql.QuoteTable(cleanSchema, cleanTable)
	if err != nil {
		return RowMutationResult{}, err
	}

	wCtx, cancel := context.WithTimeout(ctx, s.cfg.WriteTimeout)
	defer cancel()

	tx, err := db.BeginTx(wCtx, nil)
	if err != nil {
		return RowMutationResult{}, mysql.ClassifyError(err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := lockAndVerifyOptimisticRow(wCtx, tx, qTable, whereParts, whereArgs, colByName, req.OriginalValues); err != nil {
		s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_delete", "conflict", time.Since(start).Milliseconds())
		return RowMutationResult{}, err
	}

	stmtSQL := fmt.Sprintf("DELETE FROM %s WHERE %s LIMIT 2", qTable, strings.Join(whereParts, " AND "))
	res, err := tx.ExecContext(wCtx, stmtSQL, whereArgs...)
	if err != nil {
		s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_delete", "failed", time.Since(start).Milliseconds())
		return RowMutationResult{}, mysql.ClassifyError(err)
	}
	aff, err := res.RowsAffected()
	if err != nil {
		return RowMutationResult{}, fmt.Errorf("%w: unable to verify deleted row count", ErrWriteOutcomeUnknown)
	}
	if aff == 0 {
		return RowMutationResult{}, ErrRowConflict
	}
	if aff > 1 {
		s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_delete", "ambiguous", time.Since(start).Milliseconds())
		return RowMutationResult{}, ErrAmbiguousRow
	}
	if err := tx.Commit(); err != nil {
		return RowMutationResult{}, mysql.ClassifyError(err)
	}

	durMS := time.Since(start).Milliseconds()
	s.recordAudit(requestID, actor.ID, connectionID, cleanSchema, "mutate.row_delete", "ok", durMS)
	return RowMutationResult{
		Operation:    "delete",
		Target:       expectedTarget,
		AffectedRows: aff,
		SQLPreview:   fmt.Sprintf("DELETE FROM %s WHERE %s LIMIT 1;", qTable, strings.Join(whereParts, " AND ")),
		DurationMS:   durMS,
	}, nil
}

func (s *Service) loadEditableTableMeta(ctx context.Context, actor storage.User, connectionID, schemaName, tableName string, requireKey bool) (mysql.TableMetadata, map[string]mysql.ColumnInfo, []string, error) {
	meta, _, err := s.schemaSvc.GetTableMetadata(ctx, actor, connectionID, schemaName, tableName, false)
	if err != nil {
		return mysql.TableMetadata{}, nil, nil, err
	}
	if strings.Contains(strings.ToUpper(meta.Table.Type), "VIEW") {
		return mysql.TableMetadata{}, nil, nil, fmt.Errorf("%w: views cannot be directly mutated", ErrKeylessTableReadOnly)
	}
	keyCols, hasKey := browse.SelectDeterministicKey(meta)
	if requireKey && !hasKey {
		return mysql.TableMetadata{}, nil, nil, ErrKeylessTableReadOnly
	}
	colByName := make(map[string]mysql.ColumnInfo, len(meta.Columns))
	for _, c := range meta.Columns {
		colByName[c.Name] = c
	}
	return meta, colByName, keyCols, nil
}

func normalizeRowOpTarget(schemaName, tableName, op string) (string, string, string, error) {
	s := strings.TrimSpace(schemaName)
	t := strings.TrimSpace(tableName)
	o := strings.ToLower(strings.TrimSpace(op))
	if s == "" || t == "" {
		return "", "", "", fmt.Errorf("%w: schema and table are required", ErrInvalidMutation)
	}
	switch o {
	case "insert", "update", "delete":
	default:
		return "", "", "", fmt.Errorf("%w: operation must be insert, update, or delete", ErrInvalidMutation)
	}
	return s, t, o, nil
}

func sortedColumnKeys(m map[string]CellInput) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func isGeneratedColumn(col mysql.ColumnInfo) bool {
	// MySQL 8.0+ marks expression defaults (e.g. DEFAULT CURRENT_TIMESTAMP) with
	// DEFAULT_GENERATED in EXTRA, which is writable/defaultable unlike computed
	// VIRTUAL/STORED/PERSISTENT GENERATED columns.
	cleaned := strings.ReplaceAll(strings.ToUpper(col.Extra), "DEFAULT_GENERATED", "")
	return strings.Contains(cleaned, "GENERATED")
}

func encodeCellInput(col mysql.ColumnInfo, in CellInput) (arg any, useDefault bool, err error) {
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = "value"
	}
	switch mode {
	case "default":
		return nil, true, nil
	case "null":
		if !col.Nullable && !strings.Contains(strings.ToLower(col.Extra), "auto_increment") {
			return nil, false, fmt.Errorf("%w: column %q is NOT NULL", ErrInvalidMutation, col.Name)
		}
		return nil, false, nil
	case "value":
		if strings.EqualFold(in.Encoding, "base64") {
			b, decErr := base64.StdEncoding.DecodeString(in.Value)
			if decErr != nil {
				return nil, false, fmt.Errorf("%w: invalid base64 payload for %q", ErrInvalidMutation, col.Name)
			}
			return b, false, nil
		}
		return in.Value, false, nil
	default:
		return nil, false, fmt.Errorf("%w: unsupported mode %q for column %q", ErrInvalidMutation, in.Mode, col.Name)
	}
}

func buildInsertParts(colByName map[string]mysql.ColumnInfo, values map[string]CellInput) (colsSQL []string, placeholders []string, args []any, err error) {
	if len(values) == 0 {
		return nil, nil, nil, fmt.Errorf("%w: at least one column value or default must be specified for insert", ErrInvalidMutation)
	}
	keys := sortedColumnKeys(values)
	for _, colName := range keys {
		col, ok := colByName[colName]
		if !ok {
			return nil, nil, nil, fmt.Errorf("%w: unknown column %q", ErrInvalidMutation, colName)
		}
		if isGeneratedColumn(col) {
			return nil, nil, nil, fmt.Errorf("%w: generated column %q cannot be inserted explicitly", ErrInvalidMutation, colName)
		}
		in := values[colName]
		arg, useDef, encErr := encodeCellInput(col, in)
		if encErr != nil {
			return nil, nil, nil, encErr
		}
		if useDef {
			continue
		}
		qCol, qErr := mysql.QuoteIdentifier(colName)
		if qErr != nil {
			return nil, nil, nil, qErr
		}
		colsSQL = append(colsSQL, qCol)
		placeholders = append(placeholders, "?")
		args = append(args, arg)
	}
	if len(colsSQL) == 0 {
		return nil, nil, nil, fmt.Errorf("%w: insert requires at least one non-default value or use default values explicitly", ErrInvalidMutation)
	}
	return colsSQL, placeholders, args, nil
}

func buildUpdateSetParts(colByName map[string]mysql.ColumnInfo, values map[string]CellInput) (setParts []string, args []any, err error) {
	if len(values) == 0 {
		return nil, nil, fmt.Errorf("%w: at least one column update is required", ErrInvalidMutation)
	}
	keys := sortedColumnKeys(values)
	for _, colName := range keys {
		col, ok := colByName[colName]
		if !ok {
			return nil, nil, fmt.Errorf("%w: unknown column %q", ErrInvalidMutation, colName)
		}
		if isGeneratedColumn(col) {
			return nil, nil, fmt.Errorf("%w: generated column %q cannot be updated", ErrInvalidMutation, colName)
		}
		in := values[colName]
		qCol, qErr := mysql.QuoteIdentifier(colName)
		if qErr != nil {
			return nil, nil, qErr
		}
		arg, useDef, encErr := encodeCellInput(col, in)
		if encErr != nil {
			return nil, nil, encErr
		}
		if useDef {
			setParts = append(setParts, qCol+" = DEFAULT")
			continue
		}
		setParts = append(setParts, qCol+" = ?")
		args = append(args, arg)
	}
	return setParts, args, nil
}

func buildIdentityWhereParts(keyCols []string, colByName map[string]mysql.ColumnInfo, identity map[string]CellInput) ([]string, []any, error) {
	if len(keyCols) == 0 {
		return nil, nil, ErrKeylessTableReadOnly
	}
	parts := make([]string, 0, len(keyCols))
	args := make([]any, 0, len(keyCols))
	for _, kc := range keyCols {
		in, ok := identity[kc]
		if !ok {
			return nil, nil, fmt.Errorf("%w: missing key column %q in identity", ErrInvalidMutation, kc)
		}
		col := colByName[kc]
		arg, useDef, err := encodeCellInput(col, in)
		if err != nil || useDef || arg == nil {
			return nil, nil, fmt.Errorf("%w: identity key column %q must provide a concrete non-null value", ErrInvalidMutation, kc)
		}
		qCol, qErr := mysql.QuoteIdentifier(kc)
		if qErr != nil {
			return nil, nil, qErr
		}
		parts = append(parts, qCol+" = ?")
		args = append(args, arg)
	}
	return parts, args, nil
}

func lockAndVerifyOptimisticRow(
	ctx context.Context,
	tx *sql.Tx,
	qTable string,
	whereParts []string,
	whereArgs []any,
	colByName map[string]mysql.ColumnInfo,
	original map[string]CellInput,
) error {
	checkCols := sortedColumnKeys(original)
	selectCols := make([]string, 0, len(checkCols))
	colInfos := make([]mysql.ColumnInfo, 0, len(checkCols))
	for _, name := range checkCols {
		col, ok := colByName[name]
		if !ok {
			return fmt.Errorf("%w: unknown column %q in original_values", ErrInvalidMutation, name)
		}
		qCol, err := mysql.QuoteIdentifier(name)
		if err != nil {
			return err
		}
		selectCols = append(selectCols, qCol)
		colInfos = append(colInfos, col)
	}

	lockSQL := fmt.Sprintf("SELECT %s FROM %s WHERE %s LIMIT 2 FOR UPDATE", strings.Join(selectCols, ", "), qTable, strings.Join(whereParts, " AND "))
	rows, err := tx.QueryContext(ctx, lockSQL, whereArgs...)
	if err != nil {
		return mysql.ClassifyError(err)
	}
	defer rows.Close()

	if !rows.Next() {
		if rErr := rows.Err(); rErr != nil {
			return mysql.ClassifyError(rErr)
		}
		return &ConflictError{Message: "target row no longer exists or key changed; reload the table before editing"}
	}

	rawVals := make([]sql.RawBytes, len(colInfos))
	dests := make([]any, len(colInfos))
	for i := range rawVals {
		dests[i] = &rawVals[i]
	}
	if err := rows.Scan(dests...); err != nil {
		return mysql.ClassifyError(err)
	}
	if rows.Next() {
		return ErrAmbiguousRow
	}
	if err := rows.Err(); err != nil {
		return mysql.ClassifyError(err)
	}

	const maxCompareBytes = 64 << 20
	var conflicts []string
	for i, col := range colInfos {
		var rawCopy []byte
		if rawVals[i] != nil {
			rawCopy = make([]byte, len(rawVals[i]))
			copy(rawCopy, rawVals[i])
		}
		liveCell, _ := browse.FormatRawCell(rawCopy, mysql.IsBinaryDataType(col.DataType), int64(len(rawCopy)), maxCompareBytes, false)
		if !cellMatchesOriginal(liveCell, original[col.Name]) {
			conflicts = append(conflicts, col.Name)
		}
	}
	if len(conflicts) > 0 {
		return &ConflictError{Columns: conflicts}
	}
	return nil
}

func cellMatchesOriginal(live browse.CellPayload, expected CellInput) bool {
	mode := strings.ToLower(strings.TrimSpace(expected.Mode))
	if mode == "" {
		mode = "value"
	}
	if mode == "null" {
		return live.IsNull
	}
	if mode != "value" {
		return false
	}
	if live.IsNull {
		return false
	}
	if live.IsBinary || strings.EqualFold(expected.Encoding, "base64") {
		expBytes, err := base64.StdEncoding.DecodeString(expected.Value)
		if err != nil {
			return false
		}
		liveBytes, err := base64.StdEncoding.DecodeString(live.BinaryBase64)
		if err != nil {
			return false
		}
		return bytes.Equal(liveBytes, expBytes)
	}
	return live.Text == expected.Value
}

func (s *Service) recordAudit(requestID, actorID, connID, dbName, category, status string, durMS int64) {
	if s.auditRec == nil {
		return
	}
	s.auditRec.Record(context.Background(), audit.EventInput{
		RequestID:         requestID,
		ActorUserID:       actorID,
		ConnectionID:      connID,
		DatabaseName:      dbName,
		OperationCategory: category,
		Status:            status,
		DurationMS:        durMS,
	})
}
