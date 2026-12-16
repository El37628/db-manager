package storage

import (
	"context"
	"database/sql"
	"fmt"
	"os"

	_ "modernc.org/sqlite"
)

// Store wraps the internal SQLite connection pool and private state directory.
type Store struct {
	db      *sql.DB
	dataDir string
	dbPath  string
}

// Open initializes the private state directory, opens SQLite with safe pragmas, and runs pending migrations.
func Open(ctx context.Context, dataDir string) (*Store, error) {
	privDir, err := EnsurePrivateDir(dataDir)
	if err != nil {
		return nil, err
	}
	dbPath, err := ResolveUnderDir(privDir, "app.db")
	if err != nil {
		return nil, err
	}

	// Ensure database file is created with restrictive 0600 permissions.
	f, err := os.OpenFile(dbPath, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("prepare database file %q: %w", dbPath, err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("close database file handle: %w", err)
	}
	if err := os.Chmod(dbPath, 0o600); err != nil {
		return nil, fmt.Errorf("secure database file permissions %q: %w", dbPath, err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("open sqlite database: %w", err)
	}
	// Single writer connection prevents SQLITE_BUSY write contention in embedded mode.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	pragmas := []string{
		`PRAGMA foreign_keys = ON;`,
		`PRAGMA journal_mode = WAL;`,
		`PRAGMA busy_timeout = 5000;`,
		`PRAGMA synchronous = NORMAL;`,
	}
	for _, p := range pragmas {
		if _, err := db.ExecContext(ctx, p); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("apply sqlite pragma %q: %w", p, err)
		}
	}

	if err := applyMigrations(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}

	return &Store{
		db:      db,
		dataDir: privDir,
		dbPath:  dbPath,
	}, nil
}

// Ping verifies internal SQLite storage responsiveness.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.db == nil {
		return fmt.Errorf("store is not open")
	}
	var one int
	if err := s.db.QueryRowContext(ctx, `SELECT 1`).Scan(&one); err != nil {
		return fmt.Errorf("sqlite readiness probe: %w", err)
	}
	return nil
}

// Close cleanly closes the SQLite connection pool.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	return s.db.Close()
}

// DataDir returns the canonical private state directory path.
func (s *Store) DataDir() string {
	return s.dataDir
}

// DBPath returns the canonical path to the internal SQLite file.
func (s *Store) DBPath() string {
	return s.dbPath
}

// AppliedMigrations lists all applied migrations in ascending version order.
func (s *Store) AppliedMigrations(ctx context.Context) ([]MigrationRecord, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version, name, applied_at FROM schema_migrations ORDER BY version ASC`)
	if err != nil {
		return nil, fmt.Errorf("query applied migrations: %w", err)
	}
	defer rows.Close()

	var records []MigrationRecord
	for rows.Next() {
		var r MigrationRecord
		if err := rows.Scan(&r.Version, &r.Name, &r.AppliedAt); err != nil {
			return nil, fmt.Errorf("scan migration record: %w", err)
		}
		records = append(records, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate migration records: %w", err)
	}
	return records, nil
}
