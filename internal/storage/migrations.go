package storage

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/db-manager/db-manager/migrations"
)

type migrationFile struct {
	version int
	name    string
	sql     string
}

// MigrationRecord represents an applied SQL migration stored in schema_migrations.
type MigrationRecord struct {
	Version   int
	Name      string
	AppliedAt string
}

func applyMigrations(ctx context.Context, db *sql.DB) error {
	const createTableSQL = `
CREATE TABLE IF NOT EXISTS schema_migrations (
	version INTEGER PRIMARY KEY,
	name TEXT NOT NULL,
	applied_at TEXT NOT NULL
);`
	if _, err := db.ExecContext(ctx, createTableSQL); err != nil {
		return fmt.Errorf("create schema_migrations table: %w", err)
	}

	entries, err := loadMigrationFiles()
	if err != nil {
		return err
	}

	applied, err := listAppliedMigrations(ctx, db)
	if err != nil {
		return err
	}

	if len(applied) > len(entries) {
		return fmt.Errorf("SQLite migration history is newer than this binary")
	}
	for i, entry := range applied {
		if entry.Version != entries[i].version || entry.Name != entries[i].name {
			return fmt.Errorf("SQLite migration history does not match this binary at version %04d", entry.Version)
		}
	}
	for _, mf := range entries[len(applied):] {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("begin migration %04d (%s): %w", mf.version, mf.name, err)
		}
		if _, err := tx.ExecContext(ctx, mf.sql); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("execute migration %04d (%s): %w", mf.version, mf.name, err)
		}
		const recordSQL = `INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)`
		if _, err := tx.ExecContext(ctx, recordSQL, mf.version, mf.name, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %04d (%s): %w", mf.version, mf.name, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %04d (%s): %w", mf.version, mf.name, err)
		}
	}
	return nil
}

func loadMigrationFiles() ([]migrationFile, error) {
	dirEntries, err := fs.ReadDir(migrations.Files, ".")
	if err != nil {
		return nil, fmt.Errorf("read embedded migrations: %w", err)
	}
	var out []migrationFile
	for _, entry := range dirEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		parts := strings.SplitN(entry.Name(), "_", 2)
		if len(parts) < 2 {
			return nil, fmt.Errorf("invalid migration filename %q: expected NNNN_name.sql", entry.Name())
		}
		version, err := strconv.Atoi(parts[0])
		if err != nil || version <= 0 {
			return nil, fmt.Errorf("invalid migration version prefix in %q", entry.Name())
		}
		raw, err := fs.ReadFile(migrations.Files, entry.Name())
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", entry.Name(), err)
		}
		out = append(out, migrationFile{
			version: version,
			name:    entry.Name(),
			sql:     string(raw),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].version < out[j].version
	})
	for i, entry := range out {
		if entry.version != i+1 {
			return nil, fmt.Errorf("unexpected embedded migration version %04d", entry.version)
		}
	}
	return out, nil
}

func listAppliedMigrations(ctx context.Context, db *sql.DB) ([]MigrationRecord, error) {
	rows, err := db.QueryContext(ctx, `SELECT version, name, applied_at FROM schema_migrations ORDER BY version`)
	if err != nil {
		return nil, fmt.Errorf("query applied migrations: %w", err)
	}
	defer rows.Close()

	var applied []MigrationRecord
	for rows.Next() {
		var entry MigrationRecord
		if err := rows.Scan(&entry.Version, &entry.Name, &entry.AppliedAt); err != nil {
			return nil, fmt.Errorf("scan migration history: %w", err)
		}
		applied = append(applied, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate applied migrations: %w", err)
	}
	return applied, nil
}
