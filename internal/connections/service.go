package connections

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/database"
	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/google/uuid"
)

var (
	ErrInvalidProfile        = errors.New("invalid connection profile")
	ErrAccessDenied          = errors.New("access to this connection profile is denied")
	ErrProfileNotFound       = errors.New("connection profile not found")
	ErrWriteAccessDenied     = errors.New("write access is not enabled for this user or connection profile")
	ErrWriteIdentityRequired = errors.New("a separate write database user must be configured before write operations are allowed")
)

// ProfileView is the non-secret connection profile DTO returned to clients.
type ProfileView struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	Dialect          string    `json:"dialect"`
	Host             string    `json:"host"`
	Port             int       `json:"port"`
	DefaultDatabase  string    `json:"default_database"`
	TLSMode          string    `json:"tls_mode"`
	SSLCAPath        string    `json:"ssl_ca_path"`
	Username         string    `json:"username"`
	HasSavedPassword bool      `json:"has_saved_password"`
	WriteUsername    string    `json:"write_username"`
	HasWritePassword bool      `json:"has_write_password"`
	ReadOnly         bool      `json:"read_only"`
	CanWrite         bool      `json:"can_write"`
	IsProduction     bool      `json:"is_production"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// CreateInput captures admin-supplied parameters for registering a connection profile.
type CreateInput struct {
	Name            string
	Dialect         string
	Host            string
	Port            int
	DefaultDatabase string
	TLSMode         string
	SSLCAPath       string
	Username        string
	Password        string
	WriteUsername   string
	WritePassword   string
	ReadOnly        bool
	IsProduction    bool
}

// UpdateInput captures mutable fields when updating an existing connection profile.
type UpdateInput struct {
	Name               *string
	Dialect            *string
	Host               *string
	Port               *int
	DefaultDatabase    *string
	TLSMode            *string
	SSLCAPath          *string
	Username           *string
	Password           *string
	ClearPassword      bool
	WriteUsername      *string
	WritePassword      *string
	ClearWritePassword bool
	ReadOnly           *bool
	IsProduction       *bool
}

// DialTarget contains resolved, policy-checked connection parameters and optional decrypted secret.
// Never serialize DialTarget to API responses or logs.
type DialTarget struct {
	Profile     storage.ConnectionProfile
	ResolvedIPs []net.IP
	Password    string
	SSLCAAbs    string
}

// Service manages encrypted connection profiles, grants, and outbound network validation.
type Service struct {
	repo               *storage.Repository
	netPolicy          *policy.NetworkPolicy
	masterKey          []byte
	certsDir           string
	requireVerifiedTLS bool
	disableWrites      bool
	now                func() time.Time
	databaseLogin      *databaseLoginState
}

// ServiceOptions configures the connection service.
type ServiceOptions struct {
	Repo               *storage.Repository
	NetPolicy          *policy.NetworkPolicy
	MasterKey          []byte
	DataDir            string
	RequireVerifiedTLS bool
	DisableWrites      bool
	Now                func() time.Time
}

// NewService constructs a connections Service.
func NewService(opts ServiceOptions) (*Service, error) {
	if opts.Repo == nil || opts.NetPolicy == nil {
		return nil, errors.New("repository and network policy are required")
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	var certsDir string
	if strings.TrimSpace(opts.DataDir) != "" {
		var err error
		certsDir, err = storage.ResolveUnderDir(opts.DataDir, "certs")
		if err != nil {
			return nil, fmt.Errorf("resolve certs directory: %w", err)
		}
		if err := os.MkdirAll(certsDir, 0o700); err != nil {
			return nil, fmt.Errorf("create certs directory: %w", err)
		}
	}
	return &Service{
		repo:               opts.Repo,
		netPolicy:          opts.NetPolicy,
		masterKey:          append([]byte(nil), opts.MasterKey...),
		certsDir:           certsDir,
		requireVerifiedTLS: opts.RequireVerifiedTLS,
		disableWrites:      opts.DisableWrites,
		now:                nowFn,
	}, nil
}

// Create validates, encrypts optional password, and persists a new connection profile.
func (s *Service) Create(ctx context.Context, actor storage.User, in CreateInput) (ProfileView, error) {
	if s.DatabaseLoginEnabled() || actor.Role != storage.RoleAdmin {
		return ProfileView{}, ErrAccessDenied
	}
	profile, err := s.prepareProfile(ctx, actor.ID, in)
	if err != nil {
		return ProfileView{}, err
	}
	if err := s.repo.CreateConnectionProfile(ctx, profile); err != nil {
		return ProfileView{}, err
	}
	return toProfileView(profile, s.canActorWriteProfile(ctx, actor, profile)), nil
}

func (s *Service) prepareProfile(ctx context.Context, createdBy string, in CreateInput) (storage.ConnectionProfile, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || len(name) > 80 {
		return storage.ConnectionProfile{}, fmt.Errorf("%w: name must be 1 to 80 characters", ErrInvalidProfile)
	}
	dialect, err := validateDialect(in.Dialect)
	if err != nil {
		return storage.ConnectionProfile{}, err
	}
	tlsMode, err := s.validateTLSMode(in.TLSMode)
	if err != nil {
		return storage.ConnectionProfile{}, err
	}
	host := strings.TrimSpace(in.Host)
	if _, err := s.netPolicy.ValidateAndResolve(ctx, host, in.Port); err != nil {
		return storage.ConnectionProfile{}, err
	}
	cleanCA, _, err := s.resolveCAPath(in.SSLCAPath)
	if err != nil {
		return storage.ConnectionProfile{}, err
	}
	username := strings.TrimSpace(in.Username)
	if username == "" || len(username) > 80 {
		return storage.ConnectionProfile{}, fmt.Errorf("%w: database username is required", ErrInvalidProfile)
	}
	writeUsername := strings.TrimSpace(in.WriteUsername)
	if len(writeUsername) > 80 {
		return storage.ConnectionProfile{}, fmt.Errorf("%w: write username exceeds 80 characters", ErrInvalidProfile)
	}
	defaultDB := strings.TrimSpace(in.DefaultDatabase)
	if len(defaultDB) > 64 {
		return storage.ConnectionProfile{}, fmt.Errorf("%w: default database exceeds 64 characters", ErrInvalidProfile)
	}

	id := uuid.NewString()
	now := s.now().UTC()
	var encSecret, nonce []byte
	if in.Password != "" {
		encSecret, nonce, err = EncryptSecret(s.masterKey, profileAAD(id, dialect, host), in.Password)
		if err != nil {
			return storage.ConnectionProfile{}, err
		}
	}
	var writeEncSecret, writeNonce []byte
	if in.WritePassword != "" {
		writeEncSecret, writeNonce, err = EncryptSecret(s.masterKey, profileWriteAAD(id, dialect, host), in.WritePassword)
		if err != nil {
			return storage.ConnectionProfile{}, err
		}
	}

	return storage.ConnectionProfile{
		ID:                   id,
		Name:                 name,
		Dialect:              dialect,
		Host:                 host,
		Port:                 in.Port,
		DefaultDatabase:      defaultDB,
		TLSMode:              tlsMode,
		SSLCA:                cleanCA,
		Username:             username,
		EncryptedSecret:      encSecret,
		SecretNonce:          nonce,
		KeyVersion:           1,
		WriteUsername:        writeUsername,
		WriteEncryptedSecret: writeEncSecret,
		WriteSecretNonce:     writeNonce,
		WriteKeyVersion:      1,
		ReadOnly:             in.ReadOnly,
		IsProduction:         in.IsProduction,
		CreatedBy:            createdBy,
		CreatedAt:            now,
		UpdatedAt:            now,
	}, nil
}

// Update modifies a connection profile (admin-only).
func (s *Service) Update(ctx context.Context, actor storage.User, id string, in UpdateInput) (ProfileView, error) {
	if s.DatabaseLoginEnabled() || actor.Role != storage.RoleAdmin {
		return ProfileView{}, ErrAccessDenied
	}
	existing, err := s.repo.GetConnectionProfile(ctx, id)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return ProfileView{}, ErrProfileNotFound
		}
		return ProfileView{}, err
	}

	oldAAD := profileAAD(existing.ID, existing.Dialect, existing.Host)
	oldWriteAAD := profileWriteAAD(existing.ID, existing.Dialect, existing.Host)
	reencryptExisting := false

	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len(n) > 80 {
			return ProfileView{}, fmt.Errorf("%w: name must be 1 to 80 characters", ErrInvalidProfile)
		}
		existing.Name = n
	}
	if in.Dialect != nil {
		d, err := validateDialect(*in.Dialect)
		if err != nil {
			return ProfileView{}, err
		}
		if d != existing.Dialect {
			reencryptExisting = true
		}
		existing.Dialect = d
	}
	if in.Host != nil {
		h := strings.TrimSpace(*in.Host)
		if h != existing.Host {
			reencryptExisting = true
		}
		existing.Host = h
	}
	if in.Port != nil {
		existing.Port = *in.Port
	}
	if _, err := s.netPolicy.ValidateAndResolve(ctx, existing.Host, existing.Port); err != nil {
		return ProfileView{}, err
	}
	if in.DefaultDatabase != nil {
		dbName := strings.TrimSpace(*in.DefaultDatabase)
		if len(dbName) > 64 {
			return ProfileView{}, fmt.Errorf("%w: default database exceeds 64 characters", ErrInvalidProfile)
		}
		existing.DefaultDatabase = dbName
	}
	if in.TLSMode != nil {
		m, err := s.validateTLSMode(*in.TLSMode)
		if err != nil {
			return ProfileView{}, err
		}
		existing.TLSMode = m
	}
	if in.SSLCAPath != nil {
		cleanCA, _, err := s.resolveCAPath(*in.SSLCAPath)
		if err != nil {
			return ProfileView{}, err
		}
		existing.SSLCA = cleanCA
	}
	if in.Username != nil {
		u := strings.TrimSpace(*in.Username)
		if u == "" || len(u) > 80 {
			return ProfileView{}, fmt.Errorf("%w: database username is required", ErrInvalidProfile)
		}
		existing.Username = u
	}
	if in.WriteUsername != nil {
		wu := strings.TrimSpace(*in.WriteUsername)
		if len(wu) > 80 {
			return ProfileView{}, fmt.Errorf("%w: write username exceeds 80 characters", ErrInvalidProfile)
		}
		existing.WriteUsername = wu
	}
	if in.ReadOnly != nil {
		existing.ReadOnly = *in.ReadOnly
	}
	if in.IsProduction != nil {
		existing.IsProduction = *in.IsProduction
	}

	newAAD := profileAAD(existing.ID, existing.Dialect, existing.Host)
	if in.ClearPassword {
		existing.EncryptedSecret = nil
		existing.SecretNonce = nil
	} else if in.Password != nil && *in.Password != "" {
		enc, nonce, err := EncryptSecret(s.masterKey, newAAD, *in.Password)
		if err != nil {
			return ProfileView{}, err
		}
		existing.EncryptedSecret = enc
		existing.SecretNonce = nonce
	} else if reencryptExisting && len(existing.EncryptedSecret) > 0 {
		plain, err := DecryptSecret(s.masterKey, oldAAD, existing.EncryptedSecret, existing.SecretNonce)
		if err != nil {
			return ProfileView{}, err
		}
		enc, nonce, err := EncryptSecret(s.masterKey, newAAD, plain)
		if err != nil {
			return ProfileView{}, err
		}
		existing.EncryptedSecret = enc
		existing.SecretNonce = nonce
	}

	newWriteAAD := profileWriteAAD(existing.ID, existing.Dialect, existing.Host)
	if in.ClearWritePassword {
		existing.WriteEncryptedSecret = nil
		existing.WriteSecretNonce = nil
	} else if in.WritePassword != nil && *in.WritePassword != "" {
		enc, nonce, err := EncryptSecret(s.masterKey, newWriteAAD, *in.WritePassword)
		if err != nil {
			return ProfileView{}, err
		}
		existing.WriteEncryptedSecret = enc
		existing.WriteSecretNonce = nonce
	} else if reencryptExisting && len(existing.WriteEncryptedSecret) > 0 {
		plain, err := DecryptSecret(s.masterKey, oldWriteAAD, existing.WriteEncryptedSecret, existing.WriteSecretNonce)
		if err != nil {
			return ProfileView{}, err
		}
		enc, nonce, err := EncryptSecret(s.masterKey, newWriteAAD, plain)
		if err != nil {
			return ProfileView{}, err
		}
		existing.WriteEncryptedSecret = enc
		existing.WriteSecretNonce = nonce
	}

	existing.UpdatedAt = s.now().UTC()
	if err := s.repo.UpdateConnectionProfile(ctx, existing); err != nil {
		return ProfileView{}, err
	}
	return toProfileView(existing, s.canActorWriteProfile(ctx, actor, existing)), nil
}

// Delete removes a connection profile (admin-only).
func (s *Service) Delete(ctx context.Context, actor storage.User, id string) error {
	if s.DatabaseLoginEnabled() || actor.Role != storage.RoleAdmin {
		return ErrAccessDenied
	}
	err := s.repo.DeleteConnectionProfile(ctx, id)
	if errors.Is(err, storage.ErrNotFound) {
		return ErrProfileNotFound
	}
	return err
}

// ListForActor returns connection profiles visible to actor without secrets.
func (s *Service) ListForActor(ctx context.Context, actor storage.User) ([]ProfileView, error) {
	if s.DatabaseLoginEnabled() {
		profile, err := s.GetForActor(ctx, actor, actor.ID)
		if err != nil {
			return nil, err
		}
		return []ProfileView{profile}, nil
	}
	var profiles []storage.ConnectionProfile
	var err error
	if actor.Role == storage.RoleAdmin {
		profiles, err = s.repo.ListConnectionProfiles(ctx)
	} else {
		profiles, err = s.repo.ListConnectionProfilesForUser(ctx, actor.ID)
	}
	if err != nil {
		return nil, err
	}
	out := make([]ProfileView, 0, len(profiles))
	for _, p := range profiles {
		canWrite := s.canActorWriteProfile(ctx, actor, p)
		out = append(out, toProfileView(p, canWrite))
	}
	return out, nil
}

// GetForActor retrieves a single authorized connection profile DTO without secrets.
func (s *Service) GetForActor(ctx context.Context, actor storage.User, id string) (ProfileView, error) {
	p, err := s.authorizeProfile(ctx, actor, id)
	if err != nil {
		return ProfileView{}, err
	}
	canWrite := s.canActorWriteProfile(ctx, actor, p)
	return toProfileView(p, canWrite), nil
}

// ResolveDialTarget verifies actor authorization, re-validates outbound network policy, and decrypts any saved secret.
func (s *Service) ResolveDialTarget(ctx context.Context, actor storage.User, id string) (DialTarget, error) {
	if s.DatabaseLoginEnabled() {
		return s.databaseSessionDialTarget(ctx, actor, id, false)
	}
	p, err := s.authorizeProfile(ctx, actor, id)
	if err != nil {
		return DialTarget{}, err
	}
	if _, err := s.validateTLSMode(p.TLSMode); err != nil {
		return DialTarget{}, err
	}
	ips, err := s.netPolicy.ValidateAndResolve(ctx, p.Host, p.Port)
	if err != nil {
		return DialTarget{}, err
	}
	_, absCA, err := s.resolveCAPath(p.SSLCA)
	if err != nil {
		return DialTarget{}, err
	}
	var password string
	if len(p.EncryptedSecret) > 0 {
		password, err = DecryptSecret(s.masterKey, profileAAD(p.ID, p.Dialect, p.Host), p.EncryptedSecret, p.SecretNonce)
		if err != nil {
			return DialTarget{}, err
		}
	}
	return DialTarget{
		Profile:     p,
		ResolvedIPs: ips,
		Password:    password,
		SSLCAAbs:    absCA,
	}, nil
}

// ResolveWriteDialTarget enforces write RBAC, non-read-only profile state, separate write identity, and network/TLS policy.
func (s *Service) ResolveWriteDialTarget(ctx context.Context, actor storage.User, id string) (DialTarget, error) {
	if s.DatabaseLoginEnabled() {
		return s.databaseSessionDialTarget(ctx, actor, id, true)
	}
	p, grant, err := s.authorizeWriteProfile(ctx, actor, id)
	if err != nil {
		return DialTarget{}, err
	}
	_ = grant
	if p.ReadOnly {
		return DialTarget{}, ErrWriteAccessDenied
	}
	if strings.TrimSpace(p.WriteUsername) == "" {
		return DialTarget{}, ErrWriteIdentityRequired
	}
	if _, err := s.validateTLSMode(p.TLSMode); err != nil {
		return DialTarget{}, err
	}
	ips, err := s.netPolicy.ValidateAndResolve(ctx, p.Host, p.Port)
	if err != nil {
		return DialTarget{}, err
	}
	_, absCA, err := s.resolveCAPath(p.SSLCA)
	if err != nil {
		return DialTarget{}, err
	}
	var password string
	if len(p.WriteEncryptedSecret) > 0 {
		password, err = DecryptSecret(s.masterKey, profileWriteAAD(p.ID, p.Dialect, p.Host), p.WriteEncryptedSecret, p.WriteSecretNonce)
		if err != nil {
			return DialTarget{}, err
		}
	} else if p.WriteUsername == p.Username && len(p.EncryptedSecret) > 0 {
		password, err = DecryptSecret(s.masterKey, profileAAD(p.ID, p.Dialect, p.Host), p.EncryptedSecret, p.SecretNonce)
		if err != nil {
			return DialTarget{}, err
		}
	}
	writeProfile := p
	writeProfile.Username = p.WriteUsername
	return DialTarget{
		Profile:     writeProfile,
		ResolvedIPs: ips,
		Password:    password,
		SSLCAAbs:    absCA,
	}, nil
}

func (s *Service) canActorWriteProfile(ctx context.Context, actor storage.User, p storage.ConnectionProfile) bool {
	if s.disableWrites || p.ReadOnly || strings.TrimSpace(p.WriteUsername) == "" ||
		(s.requireVerifiedTLS && p.TLSMode != "verify_full") {
		return false
	}
	if s.DatabaseLoginEnabled() {
		return actor.Role == storage.RoleOperator && actor.ID == p.ID
	}
	if actor.Role == storage.RoleAdmin {
		return true
	}
	if actor.Role != storage.RoleOperator {
		return false
	}
	grant, err := s.repo.GetConnectionGrant(ctx, actor.ID, p.ID)
	if err != nil {
		return false
	}
	return grant.AccessLevel == "operator" && grant.AllowWrite
}

func (s *Service) authorizeWriteProfile(ctx context.Context, actor storage.User, connectionID string) (storage.ConnectionProfile, storage.ConnectionGrant, error) {
	if s.disableWrites {
		return storage.ConnectionProfile{}, storage.ConnectionGrant{}, ErrWriteAccessDenied
	}
	if s.DatabaseLoginEnabled() {
		profile, err := s.databaseSessionProfile(actor, connectionID)
		return profile, storage.ConnectionGrant{}, err
	}
	p, err := s.repo.GetConnectionProfile(ctx, connectionID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return storage.ConnectionProfile{}, storage.ConnectionGrant{}, ErrProfileNotFound
		}
		return storage.ConnectionProfile{}, storage.ConnectionGrant{}, err
	}
	if actor.Role == storage.RoleAdmin {
		return p, storage.ConnectionGrant{AccessLevel: "operator", AllowWrite: true}, nil
	}
	if actor.Role == storage.RoleViewer {
		return storage.ConnectionProfile{}, storage.ConnectionGrant{}, ErrWriteAccessDenied
	}
	grant, err := s.repo.GetConnectionGrant(ctx, actor.ID, connectionID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return storage.ConnectionProfile{}, storage.ConnectionGrant{}, ErrAccessDenied
		}
		return storage.ConnectionProfile{}, storage.ConnectionGrant{}, err
	}
	if actor.Role != storage.RoleOperator || grant.AccessLevel != "operator" || !grant.AllowWrite {
		return storage.ConnectionProfile{}, storage.ConnectionGrant{}, ErrWriteAccessDenied
	}
	return p, grant, nil
}

// GrantAccess assigns a connection profile grant to a user (admin-only).
func (s *Service) GrantAccess(ctx context.Context, actor storage.User, connectionID, targetUserID, accessLevel string, allowWrite bool) (storage.ConnectionGrant, error) {
	if s.DatabaseLoginEnabled() || actor.Role != storage.RoleAdmin {
		return storage.ConnectionGrant{}, ErrAccessDenied
	}
	if accessLevel != "viewer" && accessLevel != "operator" {
		return storage.ConnectionGrant{}, fmt.Errorf("%w: access_level must be viewer or operator", ErrInvalidProfile)
	}
	if accessLevel == "viewer" {
		allowWrite = false
	}
	if _, err := s.repo.GetConnectionProfile(ctx, connectionID); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return storage.ConnectionGrant{}, ErrProfileNotFound
		}
		return storage.ConnectionGrant{}, err
	}
	if _, err := s.repo.GetUserByID(ctx, targetUserID); err != nil {
		return storage.ConnectionGrant{}, err
	}
	grant := storage.ConnectionGrant{
		ID:           uuid.NewString(),
		UserID:       targetUserID,
		ConnectionID: connectionID,
		AccessLevel:  accessLevel,
		AllowWrite:   allowWrite,
		CreatedAt:    s.now().UTC(),
	}
	if err := s.repo.UpsertConnectionGrant(ctx, grant); err != nil {
		return storage.ConnectionGrant{}, err
	}
	return grant, nil
}

// ListGrants lists grants on connectionID (admin-only).
func (s *Service) ListGrants(ctx context.Context, actor storage.User, connectionID string) ([]storage.ConnectionGrant, error) {
	if s.DatabaseLoginEnabled() || actor.Role != storage.RoleAdmin {
		return nil, ErrAccessDenied
	}
	return s.repo.ListGrantsForConnection(ctx, connectionID)
}

// RevokeGrant removes a user's connection grant (admin-only).
func (s *Service) RevokeGrant(ctx context.Context, actor storage.User, connectionID, targetUserID string) error {
	if s.DatabaseLoginEnabled() || actor.Role != storage.RoleAdmin {
		return ErrAccessDenied
	}
	return s.repo.DeleteConnectionGrant(ctx, targetUserID, connectionID)
}

func (s *Service) authorizeProfile(ctx context.Context, actor storage.User, connectionID string) (storage.ConnectionProfile, error) {
	if s.DatabaseLoginEnabled() {
		return s.databaseSessionProfile(actor, connectionID)
	}
	p, err := s.repo.GetConnectionProfile(ctx, connectionID)
	if err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return storage.ConnectionProfile{}, ErrProfileNotFound
		}
		return storage.ConnectionProfile{}, err
	}
	if actor.Role == storage.RoleAdmin {
		return p, nil
	}
	if _, err := s.repo.GetConnectionGrant(ctx, actor.ID, connectionID); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			return storage.ConnectionProfile{}, ErrAccessDenied
		}
		return storage.ConnectionProfile{}, err
	}
	return p, nil
}

func (s *Service) resolveCAPath(rel string) (string, string, error) {
	cleanRel := strings.TrimSpace(rel)
	if cleanRel == "" {
		return "", "", nil
	}
	if s.certsDir == "" {
		return "", "", fmt.Errorf("%w: ssl_ca_path is unavailable without state directory", ErrInvalidProfile)
	}
	abs, err := storage.ResolveUnderDir(s.certsDir, cleanRel)
	if err != nil {
		return "", "", fmt.Errorf("%w: ssl_ca_path must be a relative path inside certs directory", ErrInvalidProfile)
	}
	return cleanRel, abs, nil
}

func validateDialect(raw string) (string, error) {
	d := strings.ToLower(strings.TrimSpace(raw))
	switch database.Dialect(d) {
	case database.DialectMySQL, database.DialectMariaDB:
		return d, nil
	default:
		return "", fmt.Errorf("%w: dialect must be mysql or mariadb", ErrInvalidProfile)
	}
}

func (s *Service) validateTLSMode(raw string) (string, error) {
	mode, err := validateTLSMode(raw)
	if err != nil {
		return "", err
	}
	if s.requireVerifiedTLS && mode != "verify_full" {
		return "", fmt.Errorf("%w: production targets require verify_full TLS", ErrInvalidProfile)
	}
	return mode, nil
}

func validateTLSMode(raw string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(raw))
	if m == "" {
		return "verify_full", nil
	}
	switch m {
	case "verify_full", "verify_ca", "preferred":
		return m, nil
	default:
		return "", fmt.Errorf("%w: tls_mode must be verify_full, verify_ca, or preferred", ErrInvalidProfile)
	}
}

func toProfileView(p storage.ConnectionProfile, canWrite bool) ProfileView {
	return ProfileView{
		ID:               p.ID,
		Name:             p.Name,
		Dialect:          p.Dialect,
		Host:             p.Host,
		Port:             p.Port,
		DefaultDatabase:  p.DefaultDatabase,
		TLSMode:          p.TLSMode,
		SSLCAPath:        p.SSLCA,
		Username:         p.Username,
		HasSavedPassword: len(p.EncryptedSecret) > 0,
		WriteUsername:    p.WriteUsername,
		HasWritePassword: len(p.WriteEncryptedSecret) > 0,
		ReadOnly:         p.ReadOnly,
		CanWrite:         canWrite,
		IsProduction:     p.IsProduction,
		CreatedAt:        p.CreatedAt,
		UpdatedAt:        p.UpdatedAt,
	}
}
