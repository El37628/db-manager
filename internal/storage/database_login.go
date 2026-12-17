package storage

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// DatabaseSessionPrefix identifies private records that belong to a single database login.
const DatabaseSessionPrefix = "database-session:"

const databaseSessionPattern = DatabaseSessionPrefix + "*"

// CreateDatabaseLoginSession stores the internal actor, session, and profile placeholder
// together. Target credentials stay outside the repository.
func (r *Repository) CreateDatabaseLoginSession(ctx context.Context, user User, session Session, profile ConnectionProfile) error {
	if !strings.HasPrefix(user.ID, DatabaseSessionPrefix) || user.ID == DatabaseSessionPrefix ||
		user.Username != user.ID || user.Role != RoleOperator || user.PasswordHash != "" ||
		session.UserID != user.ID || profile.ID != user.ID || profile.Name != user.ID ||
		profile.WriteUsername != "" || len(profile.EncryptedSecret) != 0 || len(profile.SecretNonce) != 0 ||
		len(profile.WriteEncryptedSecret) != 0 || len(profile.WriteSecretNonce) != 0 {
		return errors.New("invalid database login records")
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin database login session: %w", err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, insertUserSQL, userArgs(user)...); err != nil {
		return fmt.Errorf("create database login user: %w", err)
	}
	if err := insertSession(ctx, tx, session); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, insertConnectionProfileSQL, connectionProfileArgs(profile)...); err != nil {
		return fmt.Errorf("create database login placeholder: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit database login session: %w", err)
	}
	return nil
}

// PruneDatabaseLoginState removes private records whose sessions were already past
// their absolute expiry or revoked before the cutoff, once their jobs are gone.
func (r *Repository) PruneDatabaseLoginState(ctx context.Context, before time.Time) error {
	const eligible = `
		SELECT u.id FROM users u
		WHERE u.id GLOB ? AND julianday(u.created_at) < julianday(?)
		AND NOT EXISTS (
			SELECT 1 FROM sessions s WHERE s.user_id = u.id
			AND julianday(s.expires_at) >= julianday(?)
			AND (s.revoked_at IS NULL OR julianday(s.revoked_at) >= julianday(?))
		)
		AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.owner_user_id = u.id)
		AND NOT EXISTS (SELECT 1 FROM jobs j WHERE j.connection_id = u.id)`
	const deleteProfiles = `DELETE FROM connection_profiles WHERE id IN (` + eligible + `)`
	const deleteUsers = `DELETE FROM users WHERE id IN (` + eligible + `)`

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin pruning database login state: %w", err)
	}
	defer tx.Rollback()
	cutoff := formatTS(before)
	for _, query := range []string{deleteProfiles, deleteUsers} {
		if _, err := tx.ExecContext(ctx, query, databaseSessionPattern, cutoff, cutoff, cutoff); err != nil {
			return fmt.Errorf("prune database login state: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit pruning database login state: %w", err)
	}
	return nil
}
