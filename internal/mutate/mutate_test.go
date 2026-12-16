package mutate

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/storage"
)

func TestConfirmationSignerBindingAndReplayProtection(t *testing.T) {
	now := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)
	signer, err := NewConfirmationSigner(
		[]byte("0123456789abcdef0123456789abcdef"),
		5*time.Minute,
		func() time.Time { return now },
	)
	if err != nil {
		t.Fatalf("NewConfirmationSigner: %v", err)
	}

	payload := map[string]any{"schema": "dbmanager_sandbox", "table": "customers"}
	tok, err := signer.Issue("u-1", "conn-1", "row.delete", "dbmanager_sandbox.customers", payload)
	if err != nil {
		t.Fatalf("Issue: %v", err)
	}

	// Tampering actor, connection, target, or payload must fail before consuming nonce.
	if err := signer.VerifyAndConsume(tok, "u-2", "conn-1", "row.delete", "dbmanager_sandbox.customers", payload); !errors.Is(err, ErrInvalidConfirmation) {
		t.Fatalf("expected actor mismatch ErrInvalidConfirmation, got %v", err)
	}
	if err := signer.VerifyAndConsume(tok, "u-1", "conn-2", "row.delete", "dbmanager_sandbox.customers", payload); !errors.Is(err, ErrInvalidConfirmation) {
		t.Fatalf("expected connection mismatch ErrInvalidConfirmation, got %v", err)
	}
	if err := signer.VerifyAndConsume(tok, "u-1", "conn-1", "row.delete", "dbmanager_sandbox.orders", payload); !errors.Is(err, ErrInvalidConfirmation) {
		t.Fatalf("expected target mismatch ErrInvalidConfirmation, got %v", err)
	}
	if err := signer.VerifyAndConsume(tok, "u-1", "conn-1", "row.delete", "dbmanager_sandbox.customers", map[string]any{"schema": "other", "table": "customers"}); !errors.Is(err, ErrInvalidConfirmation) {
		t.Fatalf("expected payload mismatch ErrInvalidConfirmation, got %v", err)
	}

	// First valid verification succeeds and consumes nonce.
	if err := signer.VerifyAndConsume(tok, "u-1", "conn-1", "row.delete", "dbmanager_sandbox.customers", payload); err != nil {
		t.Fatalf("valid VerifyAndConsume failed: %v", err)
	}
	// Replay must fail cleanly with ErrConfirmationReplayed.
	if err := signer.VerifyAndConsume(tok, "u-1", "conn-1", "row.delete", "dbmanager_sandbox.customers", payload); !errors.Is(err, ErrConfirmationReplayed) {
		t.Fatalf("expected ErrConfirmationReplayed on second use, got %v", err)
	}

	// Expired token must fail.
	tokExp, err := signer.Issue("u-1", "conn-1", "row.delete", "dbmanager_sandbox.customers", payload)
	if err != nil {
		t.Fatalf("Issue expiry token: %v", err)
	}
	now = now.Add(6 * time.Minute)
	if err := signer.VerifyAndConsume(tokExp, "u-1", "conn-1", "row.delete", "dbmanager_sandbox.customers", payload); !errors.Is(err, ErrInvalidConfirmation) {
		t.Fatalf("expected expired ErrInvalidConfirmation, got %v", err)
	}
}

func TestClassifyWriteSQL(t *testing.T) {
	allowed := []struct {
		name        string
		sql         string
		wantType    string
		wantDDL     bool
		wantNoWhere bool
	}{
		{
			name:        "insert_with_semicolon",
			sql:         "INSERT INTO customers (account_code, display_name) VALUES ('A-1', 'Test');",
			wantType:    "INSERT",
			wantDDL:     false,
			wantNoWhere: false,
		},
		{
			name:        "update_with_where",
			sql:         "UPDATE orders SET status = 'paid' WHERE id = 4;",
			wantType:    "UPDATE",
			wantDDL:     false,
			wantNoWhere: false,
		},
		{
			name:        "update_without_where_flags_warning",
			sql:         "UPDATE orders SET status = 'cancelled'",
			wantType:    "UPDATE",
			wantDDL:     false,
			wantNoWhere: true,
		},
		{
			name:        "delete_without_where_flags_warning",
			sql:         "DELETE FROM keyless_events",
			wantType:    "DELETE",
			wantDDL:     false,
			wantNoWhere: true,
		},
		{
			name:        "alter_table_ddl",
			sql:         "ALTER TABLE items ADD COLUMN note VARCHAR(64) NULL",
			wantType:    "ALTER_TABLE",
			wantDDL:     true,
			wantNoWhere: false,
		},
		{
			name:        "create_unique_index_ddl",
			sql:         "CREATE UNIQUE INDEX uq_items_code ON items (code)",
			wantType:    "CREATE_INDEX",
			wantDDL:     true,
			wantNoWhere: false,
		},
	}

	for _, tc := range allowed {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			got, err := ClassifyWriteSQL(tc.sql, 65536)
			if err != nil {
				t.Fatalf("ClassifyWriteSQL(%q) failed: %v", tc.sql, err)
			}
			if got.StatementType != tc.wantType || got.IsDDL != tc.wantDDL || got.MissingWhereWarning != tc.wantNoWhere {
				t.Fatalf("unexpected result: %+v", got)
			}
		})
	}

	blocked := []string{
		"",
		"SELECT * FROM customers",
		"INSERT INTO customers (account_code) VALUES ('a'); DELETE FROM customers;",
		"GRANT ALL PRIVILEGES ON dbmanager_sandbox.* TO 'dbm_viewer'@'%'",
		"DROP DATABASE dbmanager_sandbox",
		"CREATE USER 'evil'@'%' IDENTIFIED BY 'pw'",
		"/*!50000 GRANT ALL ON *.* TO 'a'@'%' */",
		"START TRANSACTION",
		"COMMIT",
		"ROLLBACK",
		"UPDATE customers SET display_name = 'x' WHERE id = 1; DROP TABLE orders",
		"DELETE FROM orders INTO OUTFILE '/tmp/pwn'",
	}

	for _, sqlStr := range blocked {
		if _, err := ClassifyWriteSQL(sqlStr, 65536); err == nil {
			t.Fatalf("expected ClassifyWriteSQL to reject %q", sqlStr)
		}
	}
}

func TestBuildColumnDefinitionSafety(t *testing.T) {
	def, err := buildColumnDefinition(ColumnSpec{
		Name:         "entry id",
		DataType:     "VARCHAR",
		Length:       120,
		Nullable:     false,
		DefaultMode:  "literal",
		DefaultValue: "it's ok",
		Comment:      "user note",
	}, database.DialectMySQL)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(def, "`entry id` VARCHAR(120) NOT NULL DEFAULT 'it''s ok' COMMENT 'user note'") {
		t.Fatalf("unexpected column definition: %q", def)
	}

	// Reject unsupported DDL fragments / type mismatches.
	badSpecs := []ColumnSpec{
		{Name: "", DataType: "INT"},
		{Name: "x", DataType: "VARCHAR", Length: 0},
		{Name: "x", DataType: "VARCHAR", Unsigned: true, Length: 32},
		{Name: "x", DataType: "VARCHAR", Length: 32, AutoIncrement: true},
		{Name: "x", DataType: "INT; DROP TABLE orders", Nullable: true},
		{Name: "x", DataType: "INT", Nullable: false, DefaultMode: "null"},
		{Name: "x", DataType: "INT", DefaultMode: "literal", DefaultValue: "1); DROP TABLE orders--"},
		{Name: "x", DataType: "TEXT", Nullable: true, DefaultMode: "literal", DefaultValue: "abc"},
	}
	for _, spec := range badSpecs {
		if _, err := buildColumnDefinition(spec, database.DialectMySQL); err == nil {
			t.Fatalf("expected buildColumnDefinition to reject %+v", spec)
		}
	}
}

func TestTxManagerOwnershipAndIdleReap(t *testing.T) {
	now := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC)
	mgr := NewTxManager(nil, nil, nil, ServiceConfig{
		TxMaxActiveGlobal:  4,
		TxMaxActivePerUser: 2,
		TxIdleTimeout:      30 * time.Second,
		TxMaxLifetime:      2 * time.Minute,
	})
	defer mgr.Close()
	mgr.now = func() time.Time { return now }

	sess := &pinnedTx{
		id:           "tx-1",
		actorID:      "u-op",
		connectionID: "conn-1",
		schema:       "dbmanager_sandbox",
		status:       "open",
		createdAt:    now,
		lastUsedAt:   now,
		idleTimeout:  30 * time.Second,
		maxExpiresAt: now.Add(2 * time.Minute),
	}
	mgr.mu.Lock()
	mgr.sessions[sess.id] = sess
	mgr.mu.Unlock()

	if _, err := mgr.Get(storage.User{ID: "u-other", Role: storage.RoleOperator}, "conn-1", "tx-1"); !errors.Is(err, ErrTxForbidden) {
		t.Fatalf("expected cross-user ErrTxForbidden, got %v", err)
	}
	if _, err := mgr.Get(storage.User{ID: "u-op", Role: storage.RoleOperator}, "conn-2", "tx-1"); !errors.Is(err, ErrTxForbidden) {
		t.Fatalf("expected cross-conn ErrTxForbidden, got %v", err)
	}

	// Idle expiration must transition status to expired.
	mgr.sweepOnce(now.Add(45 * time.Second))
	snap, err := mgr.Get(storage.User{ID: "u-op", Role: storage.RoleOperator}, "conn-1", "tx-1")
	if err != nil {
		t.Fatalf("Get after sweep: %v", err)
	}
	if snap.Status != "expired" {
		t.Fatalf("expected expired status after idle sweep, got %q", snap.Status)
	}
}
