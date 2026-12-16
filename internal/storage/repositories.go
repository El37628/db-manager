package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrNotFound is returned when a requested internal record does not exist.
var ErrNotFound = errors.New("record not found")

// Repository provides parameterized persistence operations against internal SQLite.
type Repository struct {
	db *sql.DB
}

// NewRepository returns a Repository backed by the opened Store.
func NewRepository(store *Store) *Repository {
	return &Repository{db: store.db}
}

func formatTS(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}

func parseTS(raw string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, raw)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// CreateUser inserts a new application user.
func (r *Repository) CreateUser(ctx context.Context, u User) error {
	const q = `
INSERT INTO users (id, username, display_name, role, password_hash, is_active, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := r.db.ExecContext(ctx, q,
		u.ID, u.Username, u.DisplayName, string(u.Role), u.PasswordHash,
		boolToInt(u.IsActive), formatTS(u.CreatedAt), formatTS(u.UpdatedAt),
	)
	if err != nil {
		return fmt.Errorf("create user: %w", err)
	}
	return nil
}

// GetUserByID fetches a user by ID.
func (r *Repository) GetUserByID(ctx context.Context, id string) (User, error) {
	const q = `
SELECT id, username, display_name, role, password_hash, is_active, created_at, updated_at
FROM users WHERE id = ?`
	var u User
	var role string
	var active int
	var createdRaw, updatedRaw string
	err := r.db.QueryRowContext(ctx, q, id).Scan(
		&u.ID, &u.Username, &u.DisplayName, &role, &u.PasswordHash, &active, &createdRaw, &updatedRaw,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get user by id: %w", err)
	}
	u.Role = UserRole(role)
	u.IsActive = active == 1
	if u.CreatedAt, err = parseTS(createdRaw); err != nil {
		return User{}, fmt.Errorf("parse user created_at: %w", err)
	}
	if u.UpdatedAt, err = parseTS(updatedRaw); err != nil {
		return User{}, fmt.Errorf("parse user updated_at: %w", err)
	}
	return u, nil
}

// CreateSession stores a hashed server-side session record.
func (r *Repository) CreateSession(ctx context.Context, s Session) error {
	const q = `
INSERT INTO sessions (id, user_id, token_hash, csrf_token_hash, ip_address, user_agent, expires_at, last_seen_at, created_at, revoked_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	var revoked any
	if s.RevokedAt != nil {
		revoked = formatTS(*s.RevokedAt)
	}
	_, err := r.db.ExecContext(ctx, q,
		s.ID, s.UserID, s.TokenHash, s.CSRFTokenHash, s.IPAddress, s.UserAgent,
		formatTS(s.ExpiresAt), formatTS(s.LastSeenAt), formatTS(s.CreatedAt), revoked,
	)
	if err != nil {
		return fmt.Errorf("create session: %w", err)
	}
	return nil
}

// GetSessionByTokenHash fetches a session by its hashed token.
func (r *Repository) GetSessionByTokenHash(ctx context.Context, tokenHash string) (Session, error) {
	const q = `
SELECT id, user_id, token_hash, csrf_token_hash, ip_address, user_agent, expires_at, last_seen_at, created_at, revoked_at
FROM sessions WHERE token_hash = ?`
	var s Session
	var expRaw, seenRaw, createdRaw string
	var revokedRaw sql.NullString
	err := r.db.QueryRowContext(ctx, q, tokenHash).Scan(
		&s.ID, &s.UserID, &s.TokenHash, &s.CSRFTokenHash, &s.IPAddress, &s.UserAgent,
		&expRaw, &seenRaw, &createdRaw, &revokedRaw,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	if err != nil {
		return Session{}, fmt.Errorf("get session by token hash: %w", err)
	}
	if s.ExpiresAt, err = parseTS(expRaw); err != nil {
		return Session{}, err
	}
	if s.LastSeenAt, err = parseTS(seenRaw); err != nil {
		return Session{}, err
	}
	if s.CreatedAt, err = parseTS(createdRaw); err != nil {
		return Session{}, err
	}
	if revokedRaw.Valid {
		t, err := parseTS(revokedRaw.String)
		if err != nil {
			return Session{}, err
		}
		s.RevokedAt = &t
	}
	return s, nil
}

// CreateConnectionProfile persists a connection profile record.
func (r *Repository) CreateConnectionProfile(ctx context.Context, p ConnectionProfile) error {
	const q = `
INSERT INTO connection_profiles (
	id, name, dialect, host, port, default_database, tls_mode, ssl_ca_path,
	username, encrypted_secret, secret_nonce, key_version, read_only, is_production,
	created_by, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	var createdBy any
	if p.CreatedBy != "" {
		createdBy = p.CreatedBy
	}
	_, err := r.db.ExecContext(ctx, q,
		p.ID, p.Name, p.Dialect, p.Host, p.Port, p.DefaultDatabase, p.TLSMode, p.SSLCA,
		p.Username, p.EncryptedSecret, p.SecretNonce, p.KeyVersion,
		boolToInt(p.ReadOnly), boolToInt(p.IsProduction),
		createdBy, formatTS(p.CreatedAt), formatTS(p.UpdatedAt),
	)
	if err != nil {
		return fmt.Errorf("create connection profile: %w", err)
	}
	return nil
}

// GetConnectionProfile fetches a connection profile by ID.
func (r *Repository) GetConnectionProfile(ctx context.Context, id string) (ConnectionProfile, error) {
	const q = `
SELECT id, name, dialect, host, port, default_database, tls_mode, ssl_ca_path,
	username, encrypted_secret, secret_nonce, key_version, read_only, is_production,
	created_by, created_at, updated_at
FROM connection_profiles WHERE id = ?`
	var p ConnectionProfile
	var readOnly, isProd int
	var createdBy sql.NullString
	var createdRaw, updatedRaw string
	err := r.db.QueryRowContext(ctx, q, id).Scan(
		&p.ID, &p.Name, &p.Dialect, &p.Host, &p.Port, &p.DefaultDatabase, &p.TLSMode, &p.SSLCA,
		&p.Username, &p.EncryptedSecret, &p.SecretNonce, &p.KeyVersion, &readOnly, &isProd,
		&createdBy, &createdRaw, &updatedRaw,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ConnectionProfile{}, ErrNotFound
	}
	if err != nil {
		return ConnectionProfile{}, fmt.Errorf("get connection profile: %w", err)
	}
	p.ReadOnly = readOnly == 1
	p.IsProduction = isProd == 1
	if createdBy.Valid {
		p.CreatedBy = createdBy.String
	}
	if p.CreatedAt, err = parseTS(createdRaw); err != nil {
		return ConnectionProfile{}, err
	}
	if p.UpdatedAt, err = parseTS(updatedRaw); err != nil {
		return ConnectionProfile{}, err
	}
	return p, nil
}

// CreateJob inserts a background job record.
func (r *Repository) CreateJob(ctx context.Context, j Job) error {
	const q = `
INSERT INTO jobs (
	id, owner_user_id, connection_id, kind, status, processed_rows, processed_bytes,
	spool_rel_path, error_code, error_message, created_at, started_at, finished_at, expires_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	var connID, startedAt, finishedAt, expiresAt any
	if j.ConnectionID != "" {
		connID = j.ConnectionID
	}
	if j.StartedAt != nil {
		startedAt = formatTS(*j.StartedAt)
	}
	if j.FinishedAt != nil {
		finishedAt = formatTS(*j.FinishedAt)
	}
	if j.ExpiresAt != nil {
		expiresAt = formatTS(*j.ExpiresAt)
	}
	_, err := r.db.ExecContext(ctx, q,
		j.ID, j.OwnerUserID, connID, j.Kind, string(j.Status),
		j.ProcessedRows, j.ProcessedBytes, j.SpoolRelPath, j.ErrorCode, j.ErrorMessage,
		formatTS(j.CreatedAt), startedAt, finishedAt, expiresAt,
	)
	if err != nil {
		return fmt.Errorf("create job: %w", err)
	}
	return nil
}

// GetJob fetches a job by ID.
func (r *Repository) GetJob(ctx context.Context, id string) (Job, error) {
	const q = `
SELECT id, owner_user_id, connection_id, kind, status, processed_rows, processed_bytes,
	spool_rel_path, error_code, error_message, created_at, started_at, finished_at, expires_at
FROM jobs WHERE id = ?`
	var j Job
	var connID, startedRaw, finishedRaw, expiresRaw sql.NullString
	var status, createdRaw string
	err := r.db.QueryRowContext(ctx, q, id).Scan(
		&j.ID, &j.OwnerUserID, &connID, &j.Kind, &status, &j.ProcessedRows, &j.ProcessedBytes,
		&j.SpoolRelPath, &j.ErrorCode, &j.ErrorMessage, &createdRaw, &startedRaw, &finishedRaw, &expiresRaw,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	if err != nil {
		return Job{}, fmt.Errorf("get job: %w", err)
	}
	j.Status = JobStatus(status)
	if connID.Valid {
		j.ConnectionID = connID.String
	}
	if j.CreatedAt, err = parseTS(createdRaw); err != nil {
		return Job{}, err
	}
	if startedRaw.Valid {
		t, err := parseTS(startedRaw.String)
		if err != nil {
			return Job{}, err
		}
		j.StartedAt = &t
	}
	if finishedRaw.Valid {
		t, err := parseTS(finishedRaw.String)
		if err != nil {
			return Job{}, err
		}
		j.FinishedAt = &t
	}
	if expiresRaw.Valid {
		t, err := parseTS(expiresRaw.String)
		if err != nil {
			return Job{}, err
		}
		j.ExpiresAt = &t
	}
	return j, nil
}

// RecordAuditEvent inserts a metadata-only audit event.
func (r *Repository) RecordAuditEvent(ctx context.Context, e AuditEvent) error {
	const q = `
INSERT INTO audit_events (
	id, request_id, actor_user_id, connection_id, database_name,
	operation_category, status, duration_ms, created_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := r.db.ExecContext(ctx, q,
		e.ID, e.RequestID, e.ActorUserID, e.ConnectionID, e.DatabaseName,
		e.OperationCategory, e.Status, e.DurationMS, formatTS(e.CreatedAt),
	)
	if err != nil {
		return fmt.Errorf("record audit event: %w", err)
	}
	return nil
}

// ListAuditEvents returns recent audit events up to limit.
func (r *Repository) ListAuditEvents(ctx context.Context, limit int) ([]AuditEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	const q = `
SELECT id, request_id, actor_user_id, connection_id, database_name,
	operation_category, status, duration_ms, created_at
FROM audit_events ORDER BY created_at DESC LIMIT ?`
	rows, err := r.db.QueryContext(ctx, q, limit)
	if err != nil {
		return nil, fmt.Errorf("list audit events: %w", err)
	}
	defer rows.Close()

	var events []AuditEvent
	for rows.Next() {
		var e AuditEvent
		var createdRaw string
		if err := rows.Scan(
			&e.ID, &e.RequestID, &e.ActorUserID, &e.ConnectionID, &e.DatabaseName,
			&e.OperationCategory, &e.Status, &e.DurationMS, &createdRaw,
		); err != nil {
			return nil, fmt.Errorf("scan audit event: %w", err)
		}
		if e.CreatedAt, err = parseTS(createdRaw); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate audit events: %w", err)
	}
	return events, nil
}

// SetSetting upserts a non-secret application setting.
func (r *Repository) SetSetting(ctx context.Context, setting AppSetting) error {
	const q = `
INSERT INTO app_settings (key, value, updated_at)
VALUES (?, ?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`
	_, err := r.db.ExecContext(ctx, q, setting.Key, setting.Value, formatTS(setting.UpdatedAt))
	if err != nil {
		return fmt.Errorf("set app setting: %w", err)
	}
	return nil
}

// GetSetting retrieves an application setting by key.
func (r *Repository) GetSetting(ctx context.Context, key string) (AppSetting, error) {
	const q = `SELECT key, value, updated_at FROM app_settings WHERE key = ?`
	var s AppSetting
	var updatedRaw string
	err := r.db.QueryRowContext(ctx, q, key).Scan(&s.Key, &s.Value, &updatedRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return AppSetting{}, ErrNotFound
	}
	if err != nil {
		return AppSetting{}, fmt.Errorf("get app setting: %w", err)
	}
	if s.UpdatedAt, err = parseTS(updatedRaw); err != nil {
		return AppSetting{}, err
	}
	return s, nil
}
