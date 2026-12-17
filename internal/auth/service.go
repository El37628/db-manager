package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/google/uuid"
)

var (
	ErrAlreadyBootstrapped    = errors.New("instance is already bootstrapped")
	ErrInvalidBootstrapSecret = errors.New("invalid bootstrap secret")
	ErrBootstrapDisabled      = errors.New("bootstrap secret is not configured")
	ErrInvalidCredentials     = errors.New("invalid username or password")
	ErrRateLimited            = errors.New("too many failed login attempts")
	ErrUnauthenticated        = errors.New("authentication required")
	ErrInvalidCSRF            = errors.New("invalid or missing CSRF token")
	ErrInvalidInput           = errors.New("invalid account input")
)

var validUsernamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{3,64}$`)

const sessionRotationAge = 30 * time.Minute

// ServiceOptions configures the authentication service.
type ServiceOptions struct {
	Repo             *storage.Repository
	BootstrapSecret  string
	SessionTTL       time.Duration
	SessionIdleTTL   time.Duration
	LoginMaxFailures int
	Now              func() time.Time
	DatabaseLogin    *connections.Service
}

// Service manages bootstrap, login, session issuance/rotation, CSRF validation, and user accounts.
type Service struct {
	repo            *storage.Repository
	bootstrapSecret string
	sessionTTL      time.Duration
	sessionIdleTTL  time.Duration
	limiter         *LoginLimiter
	now             func() time.Time
	databaseLogin   *connections.Service
}

// AuthResult contains the authenticated user and freshly issued cookie tokens.
type AuthResult struct {
	User         storage.User
	Session      storage.Session
	SessionToken string
	CSRFToken    string
}

// AuthContext holds the validated actor and optional rotated tokens for an incoming request.
type AuthContext struct {
	User                storage.User
	Session             storage.Session
	Rotated             bool
	RotatedSessionToken string
	RotatedCSRFToken    string
}

// NewService creates an authentication service.
func NewService(opts ServiceOptions) (*Service, error) {
	if opts.Repo == nil {
		return nil, errors.New("repository is required")
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	sessionTTL := opts.SessionTTL
	if sessionTTL <= 0 {
		sessionTTL = 12 * time.Hour
	}
	idleTTL := opts.SessionIdleTTL
	if idleTTL <= 0 {
		idleTTL = 2 * time.Hour
	}
	return &Service{
		repo:            opts.Repo,
		bootstrapSecret: strings.TrimSpace(opts.BootstrapSecret),
		sessionTTL:      sessionTTL,
		sessionIdleTTL:  idleTTL,
		limiter:         NewLoginLimiter(opts.LoginMaxFailures, nowFn),
		now:             nowFn,
		databaseLogin:   opts.DatabaseLogin,
	}, nil
}

// IsBootstrapped reports whether at least one user exists in internal storage.
func (s *Service) IsBootstrapped(ctx context.Context) (bool, error) {
	if s.databaseLogin != nil {
		return true, nil
	}
	count, err := s.repo.CountUsers(ctx)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// Bootstrap creates the initial administrator account if no users exist and the one-time secret matches.
func (s *Service) Bootstrap(ctx context.Context, secret, username, displayName, password, ip, ua string) (AuthResult, error) {
	if s.databaseLogin != nil || s.bootstrapSecret == "" {
		return AuthResult{}, ErrBootstrapDisabled
	}
	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(secret)), []byte(s.bootstrapSecret)) != 1 {
		return AuthResult{}, ErrInvalidBootstrapSecret
	}

	bootstrapped, err := s.IsBootstrapped(ctx)
	if err != nil {
		return AuthResult{}, err
	}
	if bootstrapped {
		return AuthResult{}, ErrAlreadyBootstrapped
	}

	cleanUser, cleanDisplay, err := validateAccountFields(username, displayName)
	if err != nil {
		return AuthResult{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return AuthResult{}, err
	}

	now := s.now().UTC()
	user := storage.User{
		ID:           uuid.NewString(),
		Username:     cleanUser,
		DisplayName:  cleanDisplay,
		Role:         storage.RoleAdmin,
		PasswordHash: hash,
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	initial, err := s.newSession(user, ip, ua)
	if err != nil {
		return AuthResult{}, err
	}
	created, err := s.repo.CreateInitialUser(ctx, user, initial.Session)
	if err != nil {
		return AuthResult{}, err
	}
	if !created {
		return AuthResult{}, ErrAlreadyBootstrapped
	}
	return initial, nil
}

// Login authenticates username/password with throttling and issues a new server-side session.
func (s *Service) Login(ctx context.Context, username, password, ip, ua string) (AuthResult, error) {
	if s.databaseLogin != nil {
		return AuthResult{}, ErrInvalidCredentials
	}
	cleanUser := strings.ToLower(strings.TrimSpace(username))
	if !s.limiter.Allow(ip, cleanUser) {
		return AuthResult{}, ErrRateLimited
	}

	user, err := s.repo.GetUserByUsername(ctx, cleanUser)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			DummyVerify(password)
			s.limiter.RecordFailure(ip, cleanUser)
			return AuthResult{}, ErrInvalidCredentials
		}
		return AuthResult{}, err
	}
	if !user.IsActive || strings.HasPrefix(user.ID, storage.DatabaseSessionPrefix) {
		DummyVerify(password)
		s.limiter.RecordFailure(ip, cleanUser)
		return AuthResult{}, ErrInvalidCredentials
	}

	ok, err := VerifyPassword(password, user.PasswordHash)
	if err != nil || !ok {
		s.limiter.RecordFailure(ip, cleanUser)
		return AuthResult{}, ErrInvalidCredentials
	}

	s.limiter.Reset(ip, cleanUser)
	return s.issueSession(ctx, user, ip, ua)
}

// Authenticate validates a raw session token and rotates tokens periodically.
func (s *Service) Authenticate(ctx context.Context, rawSessionToken string) (AuthContext, error) {
	return s.authenticate(ctx, rawSessionToken, nil)
}

// AuthenticateWithCSRF validates the submitted tokens before touching or rotating the session.
func (s *Service) AuthenticateWithCSRF(ctx context.Context, rawSessionToken, headerToken, cookieToken string) (AuthContext, error) {
	return s.authenticate(ctx, rawSessionToken, func(session storage.Session) bool {
		return ValidateCSRF(session, headerToken, cookieToken)
	})
}

func (s *Service) authenticate(ctx context.Context, rawSessionToken string, csrfCheck func(storage.Session) bool) (AuthContext, error) {
	if strings.TrimSpace(rawSessionToken) == "" {
		return AuthContext{}, ErrUnauthenticated
	}

	sess, err := s.repo.GetSessionByTokenHash(ctx, HashToken(rawSessionToken))
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return AuthContext{}, ErrUnauthenticated
		}
		return AuthContext{}, err
	}

	now := s.now().UTC()
	sess.ExpiresAt = s.absoluteExpiry(sess)
	if sess.RevokedAt != nil || !now.Before(sess.ExpiresAt) || now.Sub(sess.LastSeenAt) > s.sessionIdleTTL {
		return AuthContext{}, ErrUnauthenticated
	}

	user, err := s.repo.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return AuthContext{}, ErrUnauthenticated
	}
	if !user.IsActive {
		_ = s.repo.RevokeAllUserSessions(ctx, user.ID, now)
		return AuthContext{}, ErrUnauthenticated
	}

	if csrfCheck != nil && !csrfCheck(sess) {
		return AuthContext{}, ErrInvalidCSRF
	}
	if !s.validSessionUser(user) {
		return AuthContext{}, ErrUnauthenticated
	}
	if now.Sub(sess.RotatedAt) >= sessionRotationAge {
		newSessTok, err := GenerateRandomToken()
		if err != nil {
			return AuthContext{}, err
		}
		newCSRFTok, err := GenerateRandomToken()
		if err != nil {
			return AuthContext{}, err
		}
		newSessHash := HashToken(newSessTok)
		newCSRFHash := HashToken(newCSRFTok)
		if err := s.repo.RotateSession(ctx, sess.ID, sess.TokenHash, newSessHash, newCSRFHash, now); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return AuthContext{}, ErrUnauthenticated
			}
			return AuthContext{}, err
		}
		sess.TokenHash = newSessHash
		sess.CSRFTokenHash = newCSRFHash
		sess.LastSeenAt = now
		sess.RotatedAt = now
		if !s.touchDatabaseSession(user, sess) {
			return AuthContext{}, ErrUnauthenticated
		}
		return AuthContext{
			User:                user,
			Session:             sess,
			Rotated:             true,
			RotatedSessionToken: newSessTok,
			RotatedCSRFToken:    newCSRFTok,
		}, nil
	}

	if now.Sub(sess.LastSeenAt) > time.Minute {
		if err := s.repo.TouchSession(ctx, sess.ID, sess.TokenHash, now); err != nil {
			if errors.Is(err, storage.ErrNotFound) {
				return AuthContext{}, ErrUnauthenticated
			}
			return AuthContext{}, err
		}
		sess.LastSeenAt = now
	}
	if !s.touchDatabaseSession(user, sess) {
		return AuthContext{}, ErrUnauthenticated
	}
	return AuthContext{User: user, Session: sess}, nil
}

// StreamActor rechecks session and account state without rotating or extending the session
// after a streaming response has already sent its headers.
func (s *Service) StreamActor(ctx context.Context, initial storage.Session) (storage.User, error) {
	session, err := s.repo.GetSessionByTokenHash(ctx, initial.TokenHash)
	now := s.now().UTC()
	if err != nil || session.ID != initial.ID || session.RevokedAt != nil ||
		!now.Before(s.absoluteExpiry(session)) || now.Sub(session.LastSeenAt) > s.sessionIdleTTL {
		return storage.User{}, ErrUnauthenticated
	}
	user, err := s.repo.GetUserByID(ctx, session.UserID)
	if err != nil || !user.IsActive || !s.validSessionUser(user) {
		return storage.User{}, ErrUnauthenticated
	}
	return user, nil
}

// Older releases extended the stored deadline during rotation. Honor the original
// lifetime ceiling for sessions already present when this release starts.
func (s *Service) absoluteExpiry(session storage.Session) time.Time {
	originalDeadline := session.CreatedAt.Add(s.sessionTTL)
	if originalDeadline.Before(session.ExpiresAt) {
		return originalDeadline
	}
	return session.ExpiresAt
}

// ValidateCSRF checks both double-submit cookie equality and server-stored CSRF hash equality.
func ValidateCSRF(sess storage.Session, headerToken, cookieToken string) bool {
	if len(headerToken) < 16 || len(cookieToken) < 16 {
		return false
	}
	if subtle.ConstantTimeCompare([]byte(headerToken), []byte(cookieToken)) != 1 {
		return false
	}
	headerHash := HashToken(headerToken)
	return subtle.ConstantTimeCompare([]byte(headerHash), []byte(sess.CSRFTokenHash)) == 1
}

// ValidatePreAuthCSRF checks double-submit CSRF token equality for unauthenticated setup/login requests.
func ValidatePreAuthCSRF(headerToken, cookieToken string) bool {
	if len(headerToken) < 16 || len(cookieToken) < 16 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(headerToken), []byte(cookieToken)) == 1
}

// LogoutAll revokes every active session belonging to userID.
func (s *Service) LogoutAll(ctx context.Context, userID string) error {
	if s.databaseLogin != nil {
		defer s.databaseLogin.RevokeDatabaseSession(userID)
	}
	return s.repo.RevokeAllUserSessions(ctx, userID, s.now().UTC())
}

// CreateUser registers a new application user account (admin action).
func (s *Service) CreateUser(ctx context.Context, username, displayName string, role storage.UserRole, password string) (storage.User, error) {
	switch role {
	case storage.RoleAdmin, storage.RoleOperator, storage.RoleViewer:
	default:
		return storage.User{}, fmt.Errorf("%w: unsupported role", ErrInvalidInput)
	}
	cleanUser, cleanDisplay, err := validateAccountFields(username, displayName)
	if err != nil {
		return storage.User{}, err
	}
	hash, err := HashPassword(password)
	if err != nil {
		return storage.User{}, err
	}
	now := s.now().UTC()
	user := storage.User{
		ID:           uuid.NewString(),
		Username:     cleanUser,
		DisplayName:  cleanDisplay,
		Role:         role,
		PasswordHash: hash,
		IsActive:     true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.repo.CreateUser(ctx, user); err != nil {
		return storage.User{}, err
	}
	return user, nil
}

// UpdateUser updates display name, role, and active state, revoking all sessions if deactivated.
func (s *Service) UpdateUser(ctx context.Context, userID, displayName string, role storage.UserRole, isActive bool) (storage.User, error) {
	switch role {
	case storage.RoleAdmin, storage.RoleOperator, storage.RoleViewer:
	default:
		return storage.User{}, fmt.Errorf("%w: unsupported role", ErrInvalidInput)
	}
	cleanDisplay := strings.TrimSpace(displayName)
	if cleanDisplay == "" || len(cleanDisplay) > 100 {
		return storage.User{}, fmt.Errorf("%w: display name must be 1 to 100 characters", ErrInvalidInput)
	}
	now := s.now().UTC()
	if err := s.repo.UpdateUser(ctx, userID, cleanDisplay, role, isActive, now); err != nil {
		return storage.User{}, err
	}
	if !isActive {
		if err := s.repo.RevokeAllUserSessions(ctx, userID, now); err != nil {
			return storage.User{}, err
		}
	}
	return s.repo.GetUserByID(ctx, userID)
}

// ListUsers lists application users without exposing password hashes.
func (s *Service) ListUsers(ctx context.Context) ([]storage.User, error) {
	return s.repo.ListUsers(ctx, 200)
}

func (s *Service) issueSession(ctx context.Context, user storage.User, ip, ua string) (AuthResult, error) {
	result, err := s.newSession(user, ip, ua)
	if err != nil {
		return AuthResult{}, err
	}
	if err := s.repo.CreateSession(ctx, result.Session); err != nil {
		return AuthResult{}, err
	}
	return result, nil
}

func (s *Service) newSession(user storage.User, ip, ua string) (AuthResult, error) {
	sessTok, err := GenerateRandomToken()
	if err != nil {
		return AuthResult{}, err
	}
	csrfTok, err := GenerateRandomToken()
	if err != nil {
		return AuthResult{}, err
	}
	now := s.now().UTC()
	if len(ua) > 256 {
		ua = ua[:256]
	}
	sess := storage.Session{
		ID:            uuid.NewString(),
		UserID:        user.ID,
		TokenHash:     HashToken(sessTok),
		CSRFTokenHash: HashToken(csrfTok),
		IPAddress:     strings.TrimSpace(ip),
		UserAgent:     ua,
		ExpiresAt:     now.Add(s.sessionTTL),
		LastSeenAt:    now,
		RotatedAt:     now,
		CreatedAt:     now,
	}
	return AuthResult{
		User:         user,
		Session:      sess,
		SessionToken: sessTok,
		CSRFToken:    csrfTok,
	}, nil
}

func validateAccountFields(username, displayName string) (string, string, error) {
	cleanUser := strings.ToLower(strings.TrimSpace(username))
	if !validUsernamePattern.MatchString(cleanUser) {
		return "", "", fmt.Errorf("%w: username must be 3 to 64 alphanumeric, dot, dash, or underscore characters", ErrInvalidInput)
	}
	cleanDisplay := strings.TrimSpace(displayName)
	if cleanDisplay == "" {
		cleanDisplay = cleanUser
	}
	if len(cleanDisplay) > 100 {
		return "", "", fmt.Errorf("%w: display name must be at most 100 characters", ErrInvalidInput)
	}
	return cleanUser, cleanDisplay, nil
}

// GenerateRandomToken generates 32 OS-random bytes encoded as URL-safe hex.
func GenerateRandomToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate random token: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

// HashToken hashes a token using SHA-256 hex for safe database storage.
func HashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
