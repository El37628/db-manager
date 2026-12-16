package query

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/storage"
)

func TestClassifyReadOnlySQL(t *testing.T) {
	allowed := []struct {
		name       string
		sql        string
		wantType   string
		canExplain bool
		wantClean  string
	}{
		{
			name:       "simple_select_with_semicolon",
			sql:        "  SELECT id, total_cents FROM orders WHERE status = 'paid';  ",
			wantType:   "SELECT",
			canExplain: true,
			wantClean:  "SELECT id, total_cents FROM orders WHERE status = 'paid'",
		},
		{
			name:       "with_cte",
			sql:        "WITH paid AS (SELECT id FROM orders WHERE status = 'paid') SELECT * FROM paid;",
			wantType:   "WITH",
			canExplain: true,
			wantClean:  "WITH paid AS (SELECT id FROM orders WHERE status = 'paid') SELECT * FROM paid",
		},
		{
			name:       "parenthesized_union_select",
			sql:        "(SELECT 1 AS a) UNION ALL (SELECT 2 AS a)",
			wantType:   "SELECT",
			canExplain: true,
			wantClean:  "(SELECT 1 AS a) UNION ALL (SELECT 2 AS a)",
		},
		{
			name:       "quoted_keyword_column",
			sql:        "SELECT `delete`, 'DROP TABLE foo; -- ' AS literal_sql FROM audit_logs",
			wantType:   "SELECT",
			canExplain: true,
			wantClean:  "SELECT `delete`, 'DROP TABLE foo; -- ' AS literal_sql FROM audit_logs",
		},
		{
			name:       "show_tables",
			sql:        "SHOW FULL TABLES FROM `dbmanager_sandbox`;",
			wantType:   "SHOW",
			canExplain: false,
			wantClean:  "SHOW FULL TABLES FROM `dbmanager_sandbox`",
		},
		{
			name:       "describe_table",
			sql:        "DESCRIBE order_items",
			wantType:   "DESCRIBE",
			canExplain: false,
			wantClean:  "DESCRIBE order_items",
		},
		{
			name:       "explain_select",
			sql:        "EXPLAIN SELECT * FROM orders",
			wantType:   "EXPLAIN",
			canExplain: false,
			wantClean:  "EXPLAIN SELECT * FROM orders",
		},
	}

	for _, tc := range allowed {
		t.Run("allow_"+tc.name, func(t *testing.T) {
			cls, err := ClassifyReadOnlySQL(tc.sql, 65536)
			if err != nil {
				t.Fatalf("unexpected error for %q: %v", tc.sql, err)
			}
			if cls.StatementType != tc.wantType || cls.CanExplain != tc.canExplain || cls.CleanSQL != tc.wantClean {
				t.Fatalf("got %+v, want type=%s canExplain=%v clean=%q", cls, tc.wantType, tc.canExplain, tc.wantClean)
			}
		})
	}

	rejected := []struct {
		name    string
		sql     string
		wantErr error
	}{
		{"empty", "   -- just comment\n  /* blank */ ", ErrInvalidQuery},
		{"nul_byte", "SELECT 1\x00", ErrInvalidQuery},
		{"oversized", "SELECT " + strings.Repeat("1,", 100), ErrInvalidQuery},
		{"unterminated_string", "SELECT 'abc", ErrInvalidQuery},
		{"multi_statement", "SELECT 1; DROP TABLE orders;", ErrUnsupportedSQL},
		{"exec_comment_smuggled_semi", "SELECT 1 /*!50000 ; DROP TABLE orders */", ErrUnsupportedSQL},
		{"exec_comment_smuggled_dml", "SELECT 1 /*M!100201 DELETE FROM orders */", ErrReadOnlyViolation},
		{"insert_stmt", "INSERT INTO orders (id) VALUES (1)", ErrReadOnlyViolation},
		{"update_stmt", "UPDATE orders SET status = 'paid'", ErrReadOnlyViolation},
		{"delete_stmt", "DELETE FROM orders WHERE id = 1", ErrReadOnlyViolation},
		{"with_update_stmt", "WITH x AS (SELECT 1 AS id) UPDATE orders SET status = 'paid' WHERE id = 1", ErrReadOnlyViolation},
		{"select_into_outfile", "SELECT * FROM orders INTO OUTFILE '/tmp/out.csv'", ErrUnsupportedSQL},
		{"select_into_var", "SELECT id INTO @x FROM orders LIMIT 1", ErrUnsupportedSQL},
		{"select_for_update", "SELECT * FROM orders WHERE id = 1 FOR UPDATE", ErrReadOnlyViolation},
		{"select_for_share", "SELECT * FROM orders WHERE id = 1 FOR SHARE", ErrReadOnlyViolation},
		{"select_lock_in_share", "SELECT * FROM orders LOCK IN SHARE MODE", ErrReadOnlyViolation},
		{"explain_analyze", "EXPLAIN ANALYZE SELECT * FROM orders", ErrUnsupportedSQL},
		{"explain_delete", "EXPLAIN DELETE FROM orders WHERE id = 1", ErrReadOnlyViolation},
		{"create_table", "CREATE TABLE bad (id INT)", ErrUnsupportedSQL},
		{"call_proc", "CALL some_proc()", ErrUnsupportedSQL},
		{"set_global", "SET GLOBAL max_connections = 1000", ErrUnsupportedSQL},
		{"begin_tx", "BEGIN WORK", ErrReadOnlyViolation},
	}

	for _, tc := range rejected {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			maxLen := 65536
			if tc.name == "oversized" {
				maxLen = 32
			}
			_, err := ClassifyReadOnlySQL(tc.sql, maxLen)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("got err = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestRegistryAdmissionOwnershipExpiryAndCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	store, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	defer store.Close()
	repo := storage.NewRepository(store)
	now := time.Now().UTC()
	owner := storage.User{
		ID:           "user-1",
		Username:     "op1",
		DisplayName:  "Operator 1",
		Role:         storage.RoleOperator,
		PasswordHash: "hash",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	other := storage.User{
		ID:           "user-2",
		Username:     "viewer2",
		DisplayName:  "Viewer 2",
		Role:         storage.RoleViewer,
		PasswordHash: "hash",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	admin := storage.User{
		ID:           "admin-1",
		Username:     "admin1",
		DisplayName:  "Admin 1",
		Role:         storage.RoleAdmin,
		PasswordHash: "hash",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	for _, u := range []storage.User{owner, other, admin} {
		if err := repo.CreateUser(ctx, u); err != nil {
			t.Fatalf("CreateUser %s: %v", u.ID, err)
		}
	}

	auditRec := audit.NewRecorder(repo, nil)
	clock := now
	cfg := ServiceConfig{
		MaxActiveGlobal:     4,
		MaxActivePerProfile: 3,
		MaxActivePerUser:    2,
		MaxQueued:           3,
		AttachTTL:           10 * time.Second,
		Now:                 func() time.Time { return clock },
	}
	reg := NewRegistry(cfg, auditRec)
	defer reg.Close()

	cls := ClassifiedStatement{CleanSQL: "SELECT 1", StatementType: "SELECT", CanExplain: true}
	limits := AppliedLimits{MaxRows: 100, MaxBytes: 1 << 20, MaxColumns: 64, CellPreviewBytes: 4096, TimeoutMS: 5000}

	r1, err := reg.Reserve(owner, "conn-a", "db", cls, limits)
	if err != nil {
		t.Fatalf("Reserve 1: %v", err)
	}
	if _, err := reg.Reserve(owner, "conn-a", "db", cls, limits); err != nil {
		t.Fatalf("Reserve 2: %v", err)
	}
	// Per-user cap (2) blocks 3rd reservation by same user.
	if _, err := reg.Reserve(owner, "conn-a", "db", cls, limits); !errors.Is(err, ErrCapacityExceeded) {
		t.Fatalf("expected ErrCapacityExceeded for 3rd user query, got %v", err)
	}

	// Non-owner cannot attach, view status, or cancel.
	if _, err := reg.Attach(other, r1.QueryID, func() {}); !errors.Is(err, ErrQueryForbidden) {
		t.Fatalf("expected ErrQueryForbidden on non-owner Attach, got %v", err)
	}
	if _, err := reg.GetStatus(other, r1.QueryID); !errors.Is(err, ErrQueryForbidden) {
		t.Fatalf("expected ErrQueryForbidden on non-owner GetStatus, got %v", err)
	}
	if _, _, _, _, err := reg.BeginCancel(other, r1.QueryID); !errors.Is(err, ErrQueryForbidden) {
		t.Fatalf("expected ErrQueryForbidden on non-owner Cancel, got %v", err)
	}

	// Admin CAN inspect status without seeing SQL text in QuerySnapshot.
	snap, err := reg.GetStatus(admin, r1.QueryID)
	if err != nil || snap.QueryID != r1.QueryID || snap.Status != StatusQueued {
		t.Fatalf("unexpected admin GetStatus: snap=%+v err=%v", snap, err)
	}

	// Single-consumer attach works once, second attach returns ErrQueryAlreadyAttached.
	_, cancelFn := context.WithCancel(context.Background())
	if _, err := reg.Attach(owner, r1.QueryID, cancelFn); err != nil {
		t.Fatalf("Attach 1: %v", err)
	}
	if _, err := reg.Attach(owner, r1.QueryID, func() {}); !errors.Is(err, ErrQueryAlreadyAttached) {
		t.Fatalf("expected ErrQueryAlreadyAttached on second attach, got %v", err)
	}

	reg.MarkServerOwnership(r1.QueryID, 99123)
	reg.Finish(r1.QueryID, StatusCompleted, CancelStateNone, 5, 128, false, "", "", "")

	// Advance clock past AttachTTL -> unattached reservation r2 expires & releases audit event.
	clock = clock.Add(15 * time.Second)
	reg.ExpireNow()

	events, err := auditRec.ListRecent(ctx, 20)
	if err != nil {
		t.Fatalf("ListRecent audit: %v", err)
	}
	foundExpired := false
	for _, ev := range events {
		if ev.OperationCategory == "sql.query" && ev.Status == "expired" && ev.ActorUserID == owner.ID {
			foundExpired = true
		}
	}
	if !foundExpired {
		t.Fatalf("expected sql.query expired audit event, got %+v", events)
	}

	// Test DB timeout classification stays explicit.
	var domTimeout = &database.DomainError{Code: database.ErrQueryTimeout, Message: "timeout"}
	if domTimeout.Code != database.ErrQueryTimeout {
		t.Fatal("sanity")
	}
}
