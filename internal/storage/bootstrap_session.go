package storage

import (
	"context"
	"time"
)

// CreateInitialUser atomically creates the first user and their session.
func (r *Repository) CreateInitialUser(ctx context.Context, user User, session Session) (bool, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	const insertUser = `INSERT INTO users (id, username, display_name, role, password_hash, is_active, created_at, updated_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM users)`
	result, err := tx.ExecContext(ctx, insertUser, user.ID, user.Username, user.DisplayName, user.Role,
		user.PasswordHash, boolToInt(user.IsActive), formatTS(user.CreatedAt), formatTS(user.UpdatedAt))
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	if err != nil || count == 0 {
		return false, err
	}
	if err := insertSession(ctx, tx, session); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// TouchSession updates activity only while the presented token still names the session.
func (r *Repository) TouchSession(ctx context.Context, id, tokenHash string, lastSeenAt time.Time) error {
	const query = `UPDATE sessions SET last_seen_at = CASE
		WHEN julianday(last_seen_at) < julianday(?) THEN ? ELSE last_seen_at END
		WHERE id = ? AND token_hash = ? AND revoked_at IS NULL`
	lastSeen := formatTS(lastSeenAt)
	result, err := r.db.ExecContext(ctx, query, lastSeen, lastSeen, id, tokenHash)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}

// RotateSession replaces the presented hashes while preserving the original expiration.
func (r *Repository) RotateSession(ctx context.Context, id, oldTokenHash, newTokenHash, newCSRFHash string, lastSeenAt time.Time) error {
	const query = `UPDATE sessions SET token_hash = ?, csrf_token_hash = ?, rotated_at = ?,
		last_seen_at = CASE WHEN julianday(last_seen_at) < julianday(?) THEN ? ELSE last_seen_at END
		WHERE id = ? AND token_hash = ? AND revoked_at IS NULL`
	rotatedAt := formatTS(lastSeenAt)
	result, err := r.db.ExecContext(ctx, query, newTokenHash, newCSRFHash, rotatedAt, rotatedAt, rotatedAt, id, oldTokenHash)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count == 0 {
		return ErrNotFound
	}
	return err
}
