package mutate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/database/mysql"
	"github.com/db-manager/db-manager/internal/query"
	"github.com/db-manager/db-manager/internal/storage"
)

// ClassifiedWriteStatement captures normalized single-statement classification and risk flags.
type ClassifiedWriteStatement struct {
	CleanSQL            string
	StatementType       string
	IsDDL               bool
	MissingWhereWarning bool
}

// ClassifyWriteSQL validates a single supported DML or safe DDL statement for opt-in write SQL mode.
func ClassifyWriteSQL(rawSQL string, maxSQLBytes int) (ClassifiedWriteStatement, error) {
	if strings.ContainsRune(rawSQL, '\x00') {
		return ClassifiedWriteStatement{}, fmt.Errorf("%w: NUL bytes are not allowed in SQL", ErrInvalidMutation)
	}
	if maxSQLBytes > 0 && len(rawSQL) > maxSQLBytes {
		return ClassifiedWriteStatement{}, fmt.Errorf("%w: SQL exceeds maximum allowed length of %d bytes", ErrInvalidMutation, maxSQLBytes)
	}
	tokens, err := query.TokenizeMySQL(rawSQL)
	if err != nil {
		return ClassifiedWriteStatement{}, fmt.Errorf("%w: %v", ErrInvalidMutation, err)
	}
	if len(tokens) == 0 {
		return ClassifiedWriteStatement{}, fmt.Errorf("%w: SQL statement is empty", ErrInvalidMutation)
	}

	cleanSQL := strings.TrimSpace(rawSQL)
	if tokens[len(tokens)-1].Kind == query.TokSemicolon {
		semi := tokens[len(tokens)-1]
		tokens = tokens[:len(tokens)-1]
		cleanSQL = strings.TrimSpace(rawSQL[:semi.Start])
	}
	if len(tokens) == 0 || cleanSQL == "" {
		return ClassifiedWriteStatement{}, fmt.Errorf("%w: SQL statement is empty", ErrInvalidMutation)
	}

	for _, tok := range tokens {
		if tok.Kind == query.TokSemicolon {
			return ClassifiedWriteStatement{}, fmt.Errorf("%w: multi-statement SQL execution is disabled in write mode", ErrUnsupportedDDL)
		}
	}

	first := tokens[0]
	if first.Kind != query.TokWord {
		return ClassifiedWriteStatement{}, fmt.Errorf("%w: write SQL must start with INSERT, UPDATE, DELETE, REPLACE, or supported DDL", ErrUnsupportedDDL)
	}

	if err := validateNoDisallowedWriteConstructs(tokens); err != nil {
		return ClassifiedWriteStatement{}, err
	}

	switch first.Upper {
	case "INSERT", "REPLACE":
		return ClassifiedWriteStatement{
			CleanSQL:      cleanSQL,
			StatementType: first.Upper,
			IsDDL:         false,
		}, nil

	case "UPDATE":
		missingWhere := !hasTopLevelWhere(tokens[1:])
		return ClassifiedWriteStatement{
			CleanSQL:            cleanSQL,
			StatementType:       "UPDATE",
			IsDDL:               false,
			MissingWhereWarning: missingWhere,
		}, nil

	case "DELETE":
		missingWhere := !hasTopLevelWhere(tokens[1:])
		return ClassifiedWriteStatement{
			CleanSQL:            cleanSQL,
			StatementType:       "DELETE",
			IsDDL:               false,
			MissingWhereWarning: missingWhere,
		}, nil

	case "CREATE":
		if len(tokens) < 2 || tokens[1].Kind != query.TokWord {
			return ClassifiedWriteStatement{}, fmt.Errorf("%w: incomplete CREATE statement", ErrInvalidMutation)
		}
		switch tokens[1].Upper {
		case "TABLE", "INDEX":
			return ClassifiedWriteStatement{CleanSQL: cleanSQL, StatementType: "CREATE_" + tokens[1].Upper, IsDDL: true}, nil
		case "UNIQUE":
			if len(tokens) >= 3 && tokens[2].Kind == query.TokWord && tokens[2].Upper == "INDEX" {
				return ClassifiedWriteStatement{CleanSQL: cleanSQL, StatementType: "CREATE_INDEX", IsDDL: true}, nil
			}
			return ClassifiedWriteStatement{}, fmt.Errorf("%w: only CREATE [UNIQUE] INDEX and CREATE TABLE are supported", ErrUnsupportedDDL)
		default:
			return ClassifiedWriteStatement{}, fmt.Errorf("%w: CREATE %s is not permitted in SQL write mode", ErrUnsupportedDDL, tokens[1].Upper)
		}

	case "ALTER":
		if len(tokens) < 2 || tokens[1].Kind != query.TokWord || tokens[1].Upper != "TABLE" {
			return ClassifiedWriteStatement{}, fmt.Errorf("%w: only ALTER TABLE DDL is permitted in SQL write mode", ErrUnsupportedDDL)
		}
		return ClassifiedWriteStatement{CleanSQL: cleanSQL, StatementType: "ALTER_TABLE", IsDDL: true}, nil

	case "DROP":
		if len(tokens) < 2 || tokens[1].Kind != query.TokWord {
			return ClassifiedWriteStatement{}, fmt.Errorf("%w: incomplete DROP statement", ErrInvalidMutation)
		}
		switch tokens[1].Upper {
		case "TABLE", "INDEX":
			return ClassifiedWriteStatement{CleanSQL: cleanSQL, StatementType: "DROP_" + tokens[1].Upper, IsDDL: true}, nil
		default:
			return ClassifiedWriteStatement{}, fmt.Errorf("%w: DROP %s is not permitted in SQL write mode", ErrUnsupportedDDL, tokens[1].Upper)
		}

	default:
		return ClassifiedWriteStatement{}, fmt.Errorf("%w: statement %q requires read-only mode or is unsupported here", ErrUnsupportedDDL, first.Upper)
	}
}

func validateNoDisallowedWriteConstructs(tokens []query.Token) error {
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if tok.Kind != query.TokWord {
			continue
		}
		switch tok.Upper {
		case "GRANT", "REVOKE", "SHUTDOWN", "KILL", "FLUSH", "RESET", "PURGE",
			"INSTALL", "UNINSTALL", "CALL", "PREPARE", "EXECUTE", "DEALLOCATE",
			"LOAD", "IMPORT", "HANDLER", "LOCK", "UNLOCK", "XA",
			"BEGIN", "START", "COMMIT", "ROLLBACK", "SAVEPOINT", "CHANGE", "USE":
			return fmt.Errorf("%w: %s is disabled inside write SQL statements (use dedicated transaction controls)", ErrUnsupportedDDL, tok.Upper)
		case "SET":
			// Reject standalone session/global SET statements at index 0; allow SET clauses in UPDATE/CREATE/ALTER statements.
			if i == 0 {
				return fmt.Errorf("%w: SET statements are disabled in write SQL mode", ErrUnsupportedDDL)
			}
			if tokens[0].Upper != "UPDATE" && tokens[0].Upper != "CREATE" && tokens[0].Upper != "ALTER" {
				return fmt.Errorf("%w: SET clause is only valid inside UPDATE, CREATE, or ALTER statements", ErrUnsupportedDDL)
			}
		case "INTO":
			if i+1 < len(tokens) {
				next := tokens[i+1]
				if next.Kind == query.TokVar {
					return fmt.Errorf("%w: INTO user variable is disabled", ErrUnsupportedDDL)
				}
				if next.Kind == query.TokWord && (next.Upper == "OUTFILE" || next.Upper == "DUMPFILE") {
					return fmt.Errorf("%w: INTO %s is disabled", ErrUnsupportedDDL, next.Upper)
				}
			}
		}
	}
	return nil
}

func hasTopLevelWhere(tokens []query.Token) bool {
	depth := 0
	for i, tok := range tokens {
		switch tok.Kind {
		case query.TokLParen:
			depth++
		case query.TokRParen:
			if depth > 0 {
				depth--
			}
		case query.TokWord:
			if depth == 0 && tok.Upper == "WHERE" && i+1 < len(tokens) {
				return true
			}
		}
	}
	return false
}

type writeSQLConfirmPayload struct {
	Schema   string `json:"schema"`
	CleanSQL string `json:"clean_sql"`
	TxID     string `json:"tx_id"`
}

// PreviewWriteSQL classifies a single write/DDL statement, flags risks, and issues a single-use confirmation token.
func (s *Service) PreviewWriteSQL(ctx context.Context, actor storage.User, connectionID string, req WriteSQLPreviewRequest) (WriteSQLPreviewResponse, error) {
	target, err := s.connSvc.ResolveWriteDialTarget(ctx, actor, connectionID)
	if err != nil {
		return WriteSQLPreviewResponse{}, err
	}
	cls, err := ClassifyWriteSQL(req.SQL, s.cfg.MaxSQLBytes)
	if err != nil {
		return WriteSQLPreviewResponse{}, err
	}
	txID := strings.TrimSpace(req.TxID)
	dbName, err := s.writeSQLSchema(actor, connectionID, txID, req.Schema, target.Profile.DefaultDatabase, cls)
	if err != nil {
		return WriteSQLPreviewResponse{}, err
	}

	warnings := make([]string, 0, 4)
	if target.Profile.IsProduction {
		warnings = append(warnings, "Target connection is marked Production — confirm write SQL carefully.")
	}
	if cls.MissingWhereWarning {
		warnings = append(warnings, fmt.Sprintf("%s statement has no top-level WHERE clause and may affect every row in the target table.", cls.StatementType))
	}
	if cls.IsDDL {
		warnings = append(warnings, "DDL triggers an implicit commit in MySQL/MariaDB and cannot be rolled back.")
	}

	targetDesc := target.Profile.Name
	if dbName != "" {
		targetDesc += " (" + dbName + ")"
	}
	payload := profileConfirmation{target.Profile.UpdatedAt, writeSQLConfirmPayload{
		Schema:   dbName,
		CleanSQL: cls.CleanSQL,
		TxID:     txID,
	}}
	tok, err := s.signer.Issue(actor.ID, connectionID, "sql.write", dbName, payload)
	if err != nil {
		return WriteSQLPreviewResponse{}, err
	}

	return WriteSQLPreviewResponse{
		StatementType:        cls.StatementType,
		IsDDL:                cls.IsDDL,
		MissingWhereWarning:  cls.MissingWhereWarning,
		Target:               targetDesc,
		SQLPreview:           cls.CleanSQL + ";",
		Warnings:             warnings,
		RequiresConfirmation: true,
		ConfirmationToken:    tok,
	}, nil
}

// ExecuteWriteSQL executes a confirmed write/DDL statement via PoolModeWrite or an open pinned transaction session.
func (s *Service) ExecuteWriteSQL(ctx context.Context, actor storage.User, connectionID, requestID string, req WriteSQLExecuteRequest) (WriteSQLExecuteResponse, error) {
	start := time.Now()
	db, target, err := s.poolReg.GetOrOpen(ctx, actor, connectionID, connections.PoolModeWrite)
	if err != nil {
		return WriteSQLExecuteResponse{}, err
	}
	cls, err := ClassifyWriteSQL(req.SQL, s.cfg.MaxSQLBytes)
	if err != nil {
		return WriteSQLExecuteResponse{}, err
	}

	txID := strings.TrimSpace(req.TxID)
	dbName, err := s.writeSQLSchema(actor, connectionID, txID, req.Schema, target.Profile.DefaultDatabase, cls)
	if err != nil {
		return WriteSQLExecuteResponse{}, err
	}

	payload := profileConfirmation{target.Profile.UpdatedAt, writeSQLConfirmPayload{
		Schema:   dbName,
		CleanSQL: cls.CleanSQL,
		TxID:     txID,
	}}
	if err := s.signer.VerifyAndConsume(req.ConfirmationToken, actor.ID, connectionID, "sql.write", dbName, payload); err != nil {
		s.recordAudit(requestID, actor.ID, connectionID, dbName, "sql.write", "rejected", time.Since(start).Milliseconds())
		return WriteSQLExecuteResponse{}, err
	}

	if txID != "" {
		return s.txMgr.ExecuteStatement(ctx, actor, connectionID, requestID, txID, dbName, cls, s.cfg.WriteTimeout)
	}

	wCtx, cancel := context.WithTimeout(ctx, s.cfg.WriteTimeout)
	defer cancel()

	conn, err := db.Conn(wCtx)
	if err != nil {
		s.recordAudit(requestID, actor.ID, connectionID, dbName, "sql.write", "failed", time.Since(start).Milliseconds())
		return WriteSQLExecuteResponse{}, mysql.ClassifyError(err)
	}
	defer func() {
		_ = conn.Close()
	}()

	if dbName != "" && dbName != target.Profile.DefaultDatabase {
		qSchema, qErr := mysql.QuoteIdentifier(dbName)
		if qErr != nil {
			return WriteSQLExecuteResponse{}, qErr
		}
		// Release the physical connection so a different schema cannot carry into the next request.
		defer discardWriteConn(conn)
		if _, useErr := conn.ExecContext(wCtx, "USE "+qSchema); useErr != nil {
			return WriteSQLExecuteResponse{}, mysql.ClassifyError(useErr)
		}
	}

	_, _ = conn.ExecContext(wCtx, "SET SESSION TRANSACTION READ WRITE")
	applyWriteTimeout(wCtx, conn, database.Dialect(target.Profile.Dialect), s.cfg.WriteTimeout)

	res, execErr := conn.ExecContext(wCtx, cls.CleanSQL)
	if cls.IsDDL && s.schemaSvc != nil {
		s.schemaSvc.InvalidateConnection(connectionID)
	}

	durMS := time.Since(start).Milliseconds()
	cat := "sql.write_dml"
	if cls.IsDDL {
		cat = "sql.write_ddl"
	}

	if execErr != nil {
		if isUncertainWriteErr(execErr) {
			s.recordAudit(requestID, actor.ID, connectionID, dbName, cat, "unknown", durMS)
			return WriteSQLExecuteResponse{
				Status:                 "unknown",
				StatementType:          cls.StatementType,
				IsDDL:                  cls.IsDDL,
				DurationMS:             durMS,
				TxState:                "unknown",
				ImplicitCommitPossible: cls.IsDDL,
				ErrorCode:              "write_outcome_unknown",
				ErrorMessage:           ErrWriteOutcomeUnknown.Error(),
			}, nil
		}
		domErr := mysql.ClassifyError(execErr)
		s.recordAudit(requestID, actor.ID, connectionID, dbName, cat, "failed", durMS)
		return WriteSQLExecuteResponse{}, domErr
	}

	aff, _ := res.RowsAffected()
	var lastIDPtr *int64
	if lid, lidErr := res.LastInsertId(); lidErr == nil && lid > 0 {
		lastIDPtr = &lid
	}
	s.recordAudit(requestID, actor.ID, connectionID, dbName, cat, "ok", durMS)
	return WriteSQLExecuteResponse{
		Status:                 "completed",
		StatementType:          cls.StatementType,
		IsDDL:                  cls.IsDDL,
		AffectedRows:           aff,
		LastInsertID:           lastIDPtr,
		DurationMS:             durMS,
		TxState:                "none",
		ImplicitCommitPossible: cls.IsDDL,
	}, nil
}

func (s *Service) writeSQLSchema(actor storage.User, connectionID, txID, requested, fallback string, cls ClassifiedWriteStatement) (string, error) {
	dbName := strings.TrimSpace(requested)
	if txID == "" {
		if dbName == "" {
			dbName = fallback
		}
		return dbName, nil
	}
	tx, err := s.txMgr.Get(actor, connectionID, txID)
	if err != nil {
		return "", err
	}
	if tx.Status != "open" {
		return "", ErrTxClosed
	}
	if dbName == "" {
		dbName = tx.Schema
	}
	return dbName, validatePinnedStatement(dbName, tx.Schema, cls)
}

func applyWriteTimeout(ctx context.Context, conn *sql.Conn, dialect database.Dialect, d time.Duration) {
	if dialect == database.DialectMariaDB {
		secs := d.Seconds()
		if secs < 1 {
			secs = 1
		}
		_, _ = conn.ExecContext(ctx, "SET SESSION max_statement_time = ?", secs)
	}
}

func isUncertainWriteErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	domErr := mysql.ClassifyError(err)
	return domErr.Code == database.ErrQueryTimeout || domErr.Code == database.ErrConnectionUnavailable
}
