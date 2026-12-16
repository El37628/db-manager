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

// CountUsers returns the total number of application user records.
func (r *Repository) CountUsers(ctx context.Context) (int64, error) {
	var count int64
	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return count, nil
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

func scanUser(scanner interface{ Scan(...any) error }) (User, error) {
	var u User
	var role string
	var active int
	var createdRaw, updatedRaw string
	if err := scanner.Scan(
		&u.ID, &u.Username, &u.DisplayName, &role, &u.PasswordHash, &active, &createdRaw, &updatedRaw,
	); err != nil {
		return User{}, err
	}
	u.Role = UserRole(role)
	u.IsActive = active == 1
	var err error
	if u.CreatedAt, err = parseTS(createdRaw); err != nil {
		return User{}, fmt.Errorf("parse user created_at: %w", err)
	}
	if u.UpdatedAt, err = parseTS(updatedRaw); err != nil {
		return User{}, fmt.Errorf("parse user updated_at: %w", err)
	}
	return u, nil
}

// GetUserByID fetches a user by ID.
func (r *Repository) GetUserByID(ctx context.Context, id string) (User, error) {
	const q = `
SELECT id, username, display_name, role, password_hash, is_active, created_at, updated_at
FROM users WHERE id = ?`
	u, err := scanUser(r.db.QueryRowContext(ctx, q, id))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get user by id: %w", err)
	}
	return u, nil
}

// GetUserByUsername fetches a user by exact username.
func (r *Repository) GetUserByUsername(ctx context.Context, username string) (User, error) {
	const q = `
SELECT id, username, display_name, role, password_hash, is_active, created_at, updated_at
FROM users WHERE username = ?`
	u, err := scanUser(r.db.QueryRowContext(ctx, q, username))
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get user by username: %w", err)
	}
	return u, nil
}

// ListUsers returns up to limit users ordered by creation time.
func (r *Repository) ListUsers(ctx context.Context, limit int) ([]User, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	const q = `
SELECT id, username, display_name, role, password_hash, is_active, created_at, updated_at
FROM users ORDER BY created_at ASC LIMIT ?`
	rows, err := r.db.QueryContext(ctx, q, limit)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scan user: %w", err)
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate users: %w", err)
	}
	return users, nil
}

// SetUserActive enables or disables a user account.
func (r *Repository) SetUserActive(ctx context.Context, id string, isActive bool, updatedAt time.Time) error {
	const q = `UPDATE users SET is_active = ?, updated_at = ? WHERE id = ?`
	res, err := r.db.ExecContext(ctx, q, boolToInt(isActive), formatTS(updatedAt), id)
	if err != nil {
		return fmt.Errorf("set user active: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateUser updates display_name, role, and active status on an existing user.
func (r *Repository) UpdateUser(ctx context.Context, id, displayName string, role UserRole, isActive bool, updatedAt time.Time) error {
	const q = `UPDATE users SET display_name = ?, role = ?, is_active = ?, updated_at = ? WHERE id = ?`
	res, err := r.db.ExecContext(ctx, q, displayName, string(role), boolToInt(isActive), formatTS(updatedAt), id)
	if err != nil {
		return fmt.Errorf("update user: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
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

// RevokeSession marks a single session as revoked.
func (r *Repository) RevokeSession(ctx context.Context, id string, revokedAt time.Time) error {
	const q = `UPDATE sessions SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`
	if _, err := r.db.ExecContext(ctx, q, formatTS(revokedAt), id); err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return nil
}

// RevokeAllUserSessions invalidates all active sessions belonging to userID.
func (r *Repository) RevokeAllUserSessions(ctx context.Context, userID string, revokedAt time.Time) error {
	const q = `UPDATE sessions SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`
	if _, err := r.db.ExecContext(ctx, q, formatTS(revokedAt), userID); err != nil {
		return fmt.Errorf("revoke user sessions: %w", err)
	}
	return nil
}

// TouchSession updates last_seen_at on an active session.
func (r *Repository) TouchSession(ctx context.Context, id string, lastSeenAt time.Time) error {
	const q = `UPDATE sessions SET last_seen_at = ? WHERE id = ? AND revoked_at IS NULL`
	if _, err := r.db.ExecContext(ctx, q, formatTS(lastSeenAt), id); err != nil {
		return fmt.Errorf("touch session: %w", err)
	}
	return nil
}

// RotateSession swaps token hashes and refreshes expiry for an active session.
func (r *Repository) RotateSession(ctx context.Context, id, newTokenHash, newCSRFHash string, lastSeenAt, expiresAt time.Time) error {
	const q = `
UPDATE sessions
SET token_hash = ?, csrf_token_hash = ?, last_seen_at = ?, expires_at = ?
WHERE id = ? AND revoked_at IS NULL`
	res, err := r.db.ExecContext(ctx, q, newTokenHash, newCSRFHash, formatTS(lastSeenAt), formatTS(expiresAt), id)
	if err != nil {
		return fmt.Errorf("rotate session: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateConnectionProfile persists a connection profile record.
func (r *Repository) CreateConnectionProfile(ctx context.Context, p ConnectionProfile) error {
	const q = `
INSERT INTO connection_profiles (
	id, name, dialect, host, port, default_database, tls_mode, ssl_ca_path,
	username, encrypted_secret, secret_nonce, key_version,
	write_username, write_encrypted_secret, write_secret_nonce, write_key_version,
	read_only, is_production, created_by, created_at, updated_at
) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	var createdBy any
	if p.CreatedBy != "" {
		createdBy = p.CreatedBy
	}
	wKeyVer := p.WriteKeyVersion
	if wKeyVer == 0 {
		wKeyVer = 1
	}
	_, err := r.db.ExecContext(ctx, q,
		p.ID, p.Name, p.Dialect, p.Host, p.Port, p.DefaultDatabase, p.TLSMode, p.SSLCA,
		p.Username, p.EncryptedSecret, p.SecretNonce, p.KeyVersion,
		p.WriteUsername, p.WriteEncryptedSecret, p.WriteSecretNonce, wKeyVer,
		boolToInt(p.ReadOnly), boolToInt(p.IsProduction),
		createdBy, formatTS(p.CreatedAt), formatTS(p.UpdatedAt),
	)
	if err != nil {
		return fmt.Errorf("create connection profile: %w", err)
	}
	return nil
}

func scanConnectionProfile(scanner interface{ Scan(...any) error }) (ConnectionProfile, error) {
	var p ConnectionProfile
	var readOnly, isProd int
	var createdBy sql.NullString
	var createdRaw, updatedRaw string
	if err := scanner.Scan(
		&p.ID, &p.Name, &p.Dialect, &p.Host, &p.Port, &p.DefaultDatabase, &p.TLSMode, &p.SSLCA,
		&p.Username, &p.EncryptedSecret, &p.SecretNonce, &p.KeyVersion,
		&p.WriteUsername, &p.WriteEncryptedSecret, &p.WriteSecretNonce, &p.WriteKeyVersion,
		&readOnly, &isProd,
		&createdBy, &createdRaw, &updatedRaw,
	); err != nil {
		return ConnectionProfile{}, err
	}
	p.ReadOnly = readOnly == 1
	p.IsProduction = isProd == 1
	if createdBy.Valid {
		p.CreatedBy = createdBy.String
	}
	var err error
	if p.CreatedAt, err = parseTS(createdRaw); err != nil {
		return ConnectionProfile{}, err
	}
	if p.UpdatedAt, err = parseTS(updatedRaw); err != nil {
		return ConnectionProfile{}, err
	}
	return p, nil
}

// GetConnectionProfile fetches a connection profile by ID.
func (r *Repository) GetConnectionProfile(ctx context.Context, id string) (ConnectionProfile, error) {
	const q = `
SELECT id, name, dialect, host, port, default_database, tls_mode, ssl_ca_path,
	username, encrypted_secret, secret_nonce, key_version,
	write_username, write_encrypted_secret, write_secret_nonce, write_key_version,
	read_only, is_production,
	created_by, created_at, updated_at
FROM connection_profiles WHERE id = ?`
	p, err := scanConnectionProfile(r.db.QueryRowContext(ctx, q, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ConnectionProfile{}, ErrNotFound
	}
	if err != nil {
		return ConnectionProfile{}, fmt.Errorf("get connection profile: %w", err)
	}
	return p, nil
}

// ListConnectionProfiles returns all connection profiles ordered by name.
func (r *Repository) ListConnectionProfiles(ctx context.Context) ([]ConnectionProfile, error) {
	const q = `
SELECT id, name, dialect, host, port, default_database, tls_mode, ssl_ca_path,
	username, encrypted_secret, secret_nonce, key_version,
	write_username, write_encrypted_secret, write_secret_nonce, write_key_version,
	read_only, is_production,
	created_by, created_at, updated_at
FROM connection_profiles ORDER BY name ASC`
	rows, err := r.db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("list connection profiles: %w", err)
	}
	defer rows.Close()

	var profiles []ConnectionProfile
	for rows.Next() {
		p, err := scanConnectionProfile(rows)
		if err != nil {
			return nil, fmt.Errorf("scan connection profile: %w", err)
		}
		profiles = append(profiles, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate connection profiles: %w", err)
	}
	return profiles, nil
}

// ListConnectionProfilesForUser returns connection profiles explicitly granted to userID.
func (r *Repository) ListConnectionProfilesForUser(ctx context.Context, userID string) ([]ConnectionProfile, error) {
	const q = `
SELECT cp.id, cp.name, cp.dialect, cp.host, cp.port, cp.default_database, cp.tls_mode, cp.ssl_ca_path,
	cp.username, cp.encrypted_secret, cp.secret_nonce, cp.key_version,
	cp.write_username, cp.write_encrypted_secret, cp.write_secret_nonce, cp.write_key_version,
	cp.read_only, cp.is_production,
	cp.created_by, cp.created_at, cp.updated_at
FROM connection_profiles cp
INNER JOIN connection_grants cg ON cg.connection_id = cp.id
WHERE cg.user_id = ?
ORDER BY cp.name ASC`
	rows, err := r.db.QueryContext(ctx, q, userID)
	if err != nil {
		return nil, fmt.Errorf("list connection profiles for user: %w", err)
	}
	defer rows.Close()

	var profiles []ConnectionProfile
	for rows.Next() {
		p, err := scanConnectionProfile(rows)
		if err != nil {
			return nil, fmt.Errorf("scan granted connection profile: %w", err)
		}
		profiles = append(profiles, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate granted connection profiles: %w", err)
	}
	return profiles, nil
}

// UpdateConnectionProfile updates mutable metadata and encrypted secret fields for a connection profile.
func (r *Repository) UpdateConnectionProfile(ctx context.Context, p ConnectionProfile) error {
	const q = `
UPDATE connection_profiles
SET name = ?, dialect = ?, host = ?, port = ?, default_database = ?, tls_mode = ?, ssl_ca_path = ?,
	username = ?, encrypted_secret = ?, secret_nonce = ?, key_version = ?,
	write_username = ?, write_encrypted_secret = ?, write_secret_nonce = ?, write_key_version = ?,
	read_only = ?, is_production = ?,
	updated_at = ?
WHERE id = ?`
	wKeyVer := p.WriteKeyVersion
	if wKeyVer == 0 {
		wKeyVer = 1
	}
	res, err := r.db.ExecContext(ctx, q,
		p.Name, p.Dialect, p.Host, p.Port, p.DefaultDatabase, p.TLSMode, p.SSLCA,
		p.Username, p.EncryptedSecret, p.SecretNonce, p.KeyVersion,
		p.WriteUsername, p.WriteEncryptedSecret, p.WriteSecretNonce, wKeyVer,
		boolToInt(p.ReadOnly), boolToInt(p.IsProduction), formatTS(p.UpdatedAt), p.ID,
	)
	if err != nil {
		return fmt.Errorf("update connection profile: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteConnectionProfile removes a connection profile by ID.
func (r *Repository) DeleteConnectionProfile(ctx context.Context, id string) error {
	const q = `DELETE FROM connection_profiles WHERE id = ?`
	res, err := r.db.ExecContext(ctx, q, id)
	if err != nil {
		return fmt.Errorf("delete connection profile: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpsertConnectionGrant creates or updates a user-to-connection access grant.
func (r *Repository) UpsertConnectionGrant(ctx context.Context, g ConnectionGrant) error {
	const q = `
INSERT INTO connection_grants (id, user_id, connection_id, access_level, allow_write, created_at)
VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(user_id, connection_id) DO UPDATE SET
	access_level = excluded.access_level,
	allow_write = excluded.allow_write`
	_, err := r.db.ExecContext(ctx, q,
		g.ID, g.UserID, g.ConnectionID, g.AccessLevel, boolToInt(g.AllowWrite), formatTS(g.CreatedAt),
	)
	if err != nil {
		return fmt.Errorf("upsert connection grant: %w", err)
	}
	return nil
}

// GetConnectionGrant fetches a specific user-to-connection grant.
func (r *Repository) GetConnectionGrant(ctx context.Context, userID, connectionID string) (ConnectionGrant, error) {
	const q = `
SELECT id, user_id, connection_id, access_level, allow_write, created_at
FROM connection_grants WHERE user_id = ? AND connection_id = ?`
	var g ConnectionGrant
	var allowWrite int
	var createdRaw string
	err := r.db.QueryRowContext(ctx, q, userID, connectionID).Scan(
		&g.ID, &g.UserID, &g.ConnectionID, &g.AccessLevel, &allowWrite, &createdRaw,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return ConnectionGrant{}, ErrNotFound
	}
	if err != nil {
		return ConnectionGrant{}, fmt.Errorf("get connection grant: %w", err)
	}
	g.AllowWrite = allowWrite == 1
	if g.CreatedAt, err = parseTS(createdRaw); err != nil {
		return ConnectionGrant{}, err
	}
	return g, nil
}

// ListGrantsForConnection lists all grants assigned to a connection profile.
func (r *Repository) ListGrantsForConnection(ctx context.Context, connectionID string) ([]ConnectionGrant, error) {
	const q = `
SELECT id, user_id, connection_id, access_level, allow_write, created_at
FROM connection_grants WHERE connection_id = ? ORDER BY created_at ASC`
	rows, err := r.db.QueryContext(ctx, q, connectionID)
	if err != nil {
		return nil, fmt.Errorf("list connection grants: %w", err)
	}
	defer rows.Close()

	var grants []ConnectionGrant
	for rows.Next() {
		var g ConnectionGrant
		var allowWrite int
		var createdRaw string
		if err := rows.Scan(&g.ID, &g.UserID, &g.ConnectionID, &g.AccessLevel, &allowWrite, &createdRaw); err != nil {
			return nil, fmt.Errorf("scan connection grant: %w", err)
		}
		g.AllowWrite = allowWrite == 1
		if g.CreatedAt, err = parseTS(createdRaw); err != nil {
			return nil, err
		}
		grants = append(grants, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate connection grants: %w", err)
	}
	return grants, nil
}

// DeleteConnectionGrant revokes a user's access grant on a connection profile.
func (r *Repository) DeleteConnectionGrant(ctx context.Context, userID, connectionID string) error {
	const q = `DELETE FROM connection_grants WHERE user_id = ? AND connection_id = ?`
	res, err := r.db.ExecContext(ctx, q, userID, connectionID)
	if err != nil {
		return fmt.Errorf("delete connection grant: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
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
