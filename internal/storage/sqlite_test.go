package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSQLiteRefusesIncompatibleHistory(t *testing.T) {
	for _, tc := range []struct {
		name string
		sql  string
		args []any
		want string
	}{
		{"future", "INSERT INTO schema_migrations VALUES (?, ?, ?)", []any{5, "0005_future.sql", "2030-01-01"}, "newer"},
		{"missing", "DELETE FROM schema_migrations WHERE version = ?", []any{2}, "does not match"},
		{"renamed", "UPDATE schema_migrations SET name = ? WHERE version = ?", []any{"0002_other.sql", 2}, "does not match"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			state := t.TempDir()
			store, err := Open(ctx, state)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.ExecContext(ctx, tc.sql, tc.args...); err != nil {
				_ = store.Close()
				t.Fatal(err)
			}
			if err := store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := Open(ctx, state)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				_ = reopened.Close()
				t.Fatalf("Open error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSQLiteRollsBackFailedMigration(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	// Simulate a Phase 5 state with a conflicting local index introduced out of band.
	for _, stmt := range []string{
		"ALTER TABLE sessions DROP COLUMN rotated_at",
		"DROP INDEX idx_jobs_status_created",
		"DROP INDEX idx_jobs_owner_created",
		"ALTER TABLE jobs DROP COLUMN specification",
		"ALTER TABLE jobs DROP COLUMN request_id",
		"ALTER TABLE jobs DROP COLUMN committed_rows",
		"ALTER TABLE jobs DROP COLUMN rejected_rows",
		"ALTER TABLE jobs DROP COLUMN cancel_requested",
		"CREATE INDEX idx_jobs_owner_created ON jobs(kind)",
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM schema_migrations WHERE version IN (?, ?)", 3, 4); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(ctx, store.db); err == nil || !strings.Contains(err.Error(), "execute migration 0003") {
		t.Fatalf("apply error = %v", err)
	}
	var count int
	if err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM pragma_table_info('jobs') WHERE name = ?", "specification").Scan(&count); err != nil || count != 0 {
		t.Fatalf("failed migration left column count %d, query error %v", count, err)
	}
	applied, err := store.AppliedMigrations(ctx)
	if err != nil || len(applied) != 2 {
		t.Fatalf("applied migrations after failure = %+v, error %v", applied, err)
	}
	if _, err := store.db.ExecContext(ctx, "DROP INDEX idx_jobs_owner_created"); err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(ctx, store.db); err != nil {
		t.Fatalf("retry after repairing fixture: %v", err)
	}
}

func TestSessionRotationMigrationBackfillsLegacyRows(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	user := User{ID: "operator", Username: "operator", DisplayName: "Operator", Role: RoleOperator, IsActive: true,
		PasswordHash: "test-only-hash", CreatedAt: now, UpdatedAt: now}
	repo := NewRepository(store)
	if err := repo.CreateUser(ctx, user); err != nil {
		t.Fatal(err)
	}

	if _, err := store.db.ExecContext(ctx, "ALTER TABLE sessions DROP COLUMN rotated_at"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx, "DELETE FROM schema_migrations WHERE version = ?", 4); err != nil {
		t.Fatal(err)
	}
	lastSeenAt := now.Add(5 * time.Minute)
	expiresAt := now.Add(time.Hour)
	const insert = `INSERT INTO sessions
		(id, user_id, token_hash, csrf_token_hash, expires_at, last_seen_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`
	if _, err := store.db.ExecContext(ctx, insert, "session", user.ID, "token", "csrf",
		formatTS(expiresAt), formatTS(lastSeenAt), formatTS(now)); err != nil {
		t.Fatal(err)
	}
	if err := applyMigrations(ctx, store.db); err != nil {
		t.Fatal(err)
	}
	session, err := repo.GetSessionByTokenHash(ctx, "token")
	if err != nil || !session.RotatedAt.Equal(now) || !session.LastSeenAt.Equal(lastSeenAt) || !session.ExpiresAt.Equal(expiresAt) {
		t.Fatalf("migrated session rotation=%s last seen=%s expires=%s err=%v", session.RotatedAt, session.LastSeenAt, session.ExpiresAt, err)
	}
}

func TestEnsurePrivateDirAndResolveUnderDir(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "state")

	priv, err := EnsurePrivateDir(dataDir)
	if err != nil {
		t.Fatalf("EnsurePrivateDir failed: %v", err)
	}
	info, err := os.Stat(priv)
	if err != nil {
		t.Fatalf("stat private dir: %v", err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("dir perm = %o, want 0700", info.Mode().Perm())
	}

	okPath, err := ResolveUnderDir(priv, "exports/sample.csv")
	if err != nil {
		t.Fatalf("expected valid subpath, got %v", err)
	}
	if filepath.Base(okPath) != "sample.csv" {
		t.Fatalf("unexpected resolved path: %q", okPath)
	}

	// Create sibling directory with matching prefix (/state-evil vs /state).
	siblingDir := priv + "-evil"
	if err := os.MkdirAll(siblingDir, 0o700); err != nil {
		t.Fatalf("create sibling dir: %v", err)
	}

	blocked := []string{
		"",
		"../secret.txt",
		"exports/../../escape.txt",
		"/etc/passwd",
		`..\escape.txt`,
		"../state-evil/payload.txt",
		".",
	}
	for _, rel := range blocked {
		if _, err := ResolveUnderDir(priv, rel); err == nil {
			t.Fatalf("expected ResolveUnderDir to reject %q", rel)
		}
	}
}

func TestSQLiteMigrationsAndPersistenceAcrossRestart(t *testing.T) {
	ctx := context.Background()
	stateDir := filepath.Join(t.TempDir(), "appstate")

	store, err := Open(ctx, stateDir)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if err := store.Ping(ctx); err != nil {
		t.Fatalf("Ping failed: %v", err)
	}

	dbInfo, err := os.Stat(store.DBPath())
	if err != nil {
		t.Fatalf("stat db file: %v", err)
	}
	if dbInfo.Mode().Perm() != 0o600 {
		t.Fatalf("db perm = %o, want 0600", dbInfo.Mode().Perm())
	}

	migs, err := store.AppliedMigrations(ctx)
	if err != nil {
		t.Fatalf("AppliedMigrations failed: %v", err)
	}
	if len(migs) != 4 || migs[0].Version != 1 || migs[0].Name != "0001_initial_schema.sql" ||
		migs[1].Version != 2 || migs[1].Name != "0002_phase5_write_credentials.sql" ||
		migs[2].Version != 3 || migs[2].Name != "0003_phase6_jobs.sql" ||
		migs[3].Version != 4 || migs[3].Name != "0004_session_rotation.sql" {
		t.Fatalf("unexpected applied migrations: %+v", migs)
	}

	repo := NewRepository(store)
	now := time.Now().UTC().Truncate(time.Millisecond)

	user := User{
		ID:           "usr-1",
		Username:     "admin",
		DisplayName:  "Administrator",
		Role:         RoleAdmin,
		PasswordHash: "$argon2id$placeholder",
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := repo.CreateUser(ctx, user); err != nil {
		t.Fatalf("CreateUser failed: %v", err)
	}

	sess := Session{
		ID:            "sess-1",
		UserID:        user.ID,
		TokenHash:     "hash-tok-1",
		CSRFTokenHash: "hash-csrf-1",
		IPAddress:     "127.0.0.1",
		UserAgent:     "test-agent",
		ExpiresAt:     now.Add(1 * time.Hour),
		LastSeenAt:    now,
		CreatedAt:     now,
	}
	if err := repo.CreateSession(ctx, sess); err != nil {
		t.Fatalf("CreateSession failed: %v", err)
	}

	profile := ConnectionProfile{
		ID:              "conn-1",
		Name:            "local-sandbox",
		Dialect:         "mysql",
		Host:            "127.0.0.1",
		Port:            3306,
		DefaultDatabase: "dbmanager_sandbox",
		TLSMode:         "verify_full",
		Username:        "dbm_viewer",
		WriteUsername:   "dbm_operator",
		WriteKeyVersion: 1,
		KeyVersion:      1,
		ReadOnly:        false,
		IsProduction:    false,
		CreatedBy:       user.ID,
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if err := repo.CreateConnectionProfile(ctx, profile); err != nil {
		t.Fatalf("CreateConnectionProfile failed: %v", err)
	}

	job := Job{
		ID:           "job-1",
		OwnerUserID:  user.ID,
		ConnectionID: profile.ID,
		Kind:         "export_csv",
		Status:       JobQueued,
		CreatedAt:    now,
	}
	if err := repo.CreateJob(ctx, job); err != nil {
		t.Fatalf("CreateJob failed: %v", err)
	}

	if err := repo.RecordAuditEvent(ctx, AuditEvent{
		ID:                "aud-1",
		RequestID:         "req-1",
		ActorUserID:       user.ID,
		ConnectionID:      profile.ID,
		DatabaseName:      "dbmanager_sandbox",
		OperationCategory: "system.test",
		Status:            "ok",
		DurationMS:        12,
		CreatedAt:         now,
	}); err != nil {
		t.Fatalf("RecordAuditEvent failed: %v", err)
	}

	if err := repo.SetSetting(ctx, AppSetting{
		Key:       "ui.default_page_size",
		Value:     "100",
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("SetSetting failed: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// Reopen database to verify idempotent migrations and persisted records.
	reopened, err := Open(ctx, stateDir)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	reRepo := NewRepository(reopened)
	gotUser, err := reRepo.GetUserByID(ctx, user.ID)
	if err != nil || gotUser.Username != "admin" {
		t.Fatalf("GetUserByID after reopen: %+v, err=%v", gotUser, err)
	}
	gotSess, err := reRepo.GetSessionByTokenHash(ctx, sess.TokenHash)
	if err != nil || gotSess.UserID != user.ID {
		t.Fatalf("GetSessionByTokenHash after reopen: %+v, err=%v", gotSess, err)
	}
	gotConn, err := reRepo.GetConnectionProfile(ctx, profile.ID)
	if err != nil || gotConn.Name != "local-sandbox" || gotConn.ReadOnly || gotConn.WriteUsername != "dbm_operator" {
		t.Fatalf("GetConnectionProfile after reopen: %+v, err=%v", gotConn, err)
	}
	gotJob, err := reRepo.GetJob(ctx, job.ID)
	if err != nil || gotJob.Status != JobQueued {
		t.Fatalf("GetJob after reopen: %+v, err=%v", gotJob, err)
	}
	events, err := reRepo.ListAuditEvents(ctx, 10)
	if err != nil || len(events) != 1 || events[0].ID != "aud-1" {
		t.Fatalf("ListAuditEvents after reopen: %+v, err=%v", events, err)
	}
	gotSetting, err := reRepo.GetSetting(ctx, "ui.default_page_size")
	if err != nil || gotSetting.Value != "100" {
		t.Fatalf("GetSetting after reopen: %+v, err=%v", gotSetting, err)
	}
}
