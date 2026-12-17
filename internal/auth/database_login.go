package auth

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/google/uuid"
)

// LoginDatabase verifies a database account and issues a session for that target only.
func (s *Service) LoginDatabase(ctx context.Context, serverID, username, password, ip, ua string) (AuthResult, error) {
	if s.databaseLogin == nil || len(serverID) > 80 || len(username) > 320 {
		return AuthResult{}, ErrInvalidCredentials
	}
	key := serverID + "|" + username
	if !s.limiter.Allow(ip, key) {
		return AuthResult{}, ErrRateLimited
	}
	profile, err := s.databaseLogin.VerifyDatabaseLogin(ctx, serverID, username, password)
	if err != nil {
		if errors.Is(err, connections.ErrDatabaseLoginCredentials) {
			s.limiter.RecordFailure(ip, key)
			return AuthResult{}, ErrInvalidCredentials
		}
		return AuthResult{}, err
	}

	now := s.now().UTC()
	id := storage.DatabaseSessionPrefix + uuid.NewString()
	user := storage.User{
		ID: id, Username: id, DisplayName: profile.Username,
		Role: storage.RoleOperator, IsActive: true, CreatedAt: now, UpdatedAt: now,
	}
	result, err := s.newSession(user, ip, ua)
	if err != nil {
		return AuthResult{}, err
	}
	profile.ID, profile.CreatedAt, profile.UpdatedAt = id, now, now
	if err := s.databaseLogin.RegisterDatabaseSession(profile, password, s.databaseSessionDeadline(result.Session)); err != nil {
		return AuthResult{}, err
	}
	placeholder := storage.ConnectionProfile{
		ID: id, Name: id, Host: profile.Host, Port: profile.Port, Dialect: profile.Dialect,
		TLSMode: profile.TLSMode, ReadOnly: true, KeyVersion: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repo.CreateDatabaseLoginSession(ctx, user, result.Session, placeholder); err != nil {
		s.databaseLogin.RevokeDatabaseSession(id)
		return AuthResult{}, err
	}
	s.limiter.Reset(ip, key)
	return result, nil
}

func (s *Service) validSessionUser(user storage.User) bool {
	isDatabaseUser := strings.HasPrefix(user.ID, storage.DatabaseSessionPrefix)
	if s.databaseLogin == nil {
		return !isDatabaseUser
	}
	_, active := s.databaseLogin.DatabaseSessionContext(user.ID)
	return isDatabaseUser && user.Role == storage.RoleOperator && active
}

func (s *Service) touchDatabaseSession(user storage.User, session storage.Session) bool {
	return s.databaseLogin == nil || s.databaseLogin.TouchDatabaseSession(user.ID, s.databaseSessionDeadline(session))
}

func (s *Service) databaseSessionDeadline(session storage.Session) time.Time {
	idleDeadline := session.LastSeenAt.Add(s.sessionIdleTTL)
	if absoluteDeadline := s.absoluteExpiry(session); absoluteDeadline.Before(idleDeadline) {
		return absoluteDeadline
	}
	return idleDeadline
}

// DatabaseSessionContext is canceled when a database login is revoked or expires.
func (s *Service) DatabaseSessionContext(userID string) (context.Context, bool) {
	if s.databaseLogin == nil {
		return nil, false
	}
	return s.databaseLogin.DatabaseSessionContext(userID)
}
