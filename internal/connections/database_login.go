package connections

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/db-manager/db-manager/internal/database/mysql"
	"github.com/db-manager/db-manager/internal/storage"
	mysqldriver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
)

const (
	maxDatabaseSessions  = 128
	maxDatabaseLogins    = 8
	databaseLoginTimeout = 5 * time.Second
)

var (
	ErrDatabaseLoginCredentials = errors.New("database sign-in was denied")
	ErrDatabaseLoginCapacity    = errors.New("database sign-in capacity reached")
	ErrDatabaseLoginUnavailable = errors.New("database sign-in is temporarily unavailable")
	errDatabaseLoginManifest    = errors.New("database login server manifest must contain valid, distinctly named server objects")
)

type DatabaseLoginServer struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type databaseLoginState struct {
	servers       []DatabaseLoginServer
	configured    map[string]storage.ConnectionProfile
	verifications chan struct{}

	mu       sync.Mutex
	sessions map[string]*databaseSession
	closed   bool
	stop     chan struct{}
	done     chan struct{}
	onEnd    func(string)
}

type databaseSession struct {
	profile   storage.ConnectionProfile
	password  []byte
	expiresAt time.Time
	ctx       context.Context
	cancel    context.CancelFunc
}

// EnableDatabaseLogin loads the deployment's permitted servers before serving requests.
func (s *Service) EnableDatabaseLogin(path string, onEnd func(profileID string)) error {
	if path == "" {
		return errors.New("APP_DATABASE_SERVERS_FILE is required for database sign-in")
	}
	if s.DatabaseLoginEnabled() {
		return errors.New("database sign-in is already configured")
	}
	raw, err := readProvisionFile(path, maxProvisionManifestBytes, errDatabaseLoginManifest, errProvisionManifestTooLarge)
	if err != nil {
		return err
	}
	if !utf8.Valid(raw) {
		return errDatabaseLoginManifest
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if !consumeProvisionDelimiter(decoder, '[') {
		return errDatabaseLoginManifest
	}
	state := &databaseLoginState{
		configured:    make(map[string]storage.ConnectionProfile),
		verifications: make(chan struct{}, maxDatabaseLogins),
		sessions:      make(map[string]*databaseSession),
		stop:          make(chan struct{}),
		done:          make(chan struct{}),
		onEnd:         onEnd,
	}
	for decoder.More() {
		if len(state.servers) == maxProvisionedProfiles {
			return errDatabaseLoginManifest
		}
		p, err := decodeDatabaseLoginServer(decoder)
		if err != nil {
			return err
		}
		p.Dialect, err = validateDialect(p.Dialect)
		if err != nil {
			return errDatabaseLoginManifest
		}
		p.TLSMode, err = s.validateTLSMode(p.TLSMode)
		if err != nil {
			return errDatabaseLoginManifest
		}
		p.SSLCA, _, err = s.resolveCAPath(p.SSLCA)
		if err != nil {
			return errDatabaseLoginManifest
		}
		id := uuid.NewSHA1(uuid.NameSpaceURL, []byte("db-manager:database-login:"+p.Name)).String()
		if _, exists := state.configured[id]; exists {
			return errDatabaseLoginManifest
		}
		state.configured[id] = p
		state.servers = append(state.servers, DatabaseLoginServer{ID: id, Name: p.Name})
	}
	if len(state.servers) == 0 || !consumeProvisionDelimiter(decoder, ']') {
		return errDatabaseLoginManifest
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errDatabaseLoginManifest
	}

	s.databaseLogin = state
	go s.sweepDatabaseSessions(state)
	return nil
}

func decodeDatabaseLoginServer(decoder *json.Decoder) (storage.ConnectionProfile, error) {
	if !consumeProvisionDelimiter(decoder, '{') {
		return storage.ConnectionProfile{}, errDatabaseLoginManifest
	}
	profile := storage.ConnectionProfile{Dialect: "mysql", Port: 3306, TLSMode: "verify_full"}
	seen := make(map[string]bool)
	for decoder.More() {
		token, err := decoder.Token()
		field, ok := token.(string)
		if err != nil || !ok || seen[field] {
			return storage.ConnectionProfile{}, errDatabaseLoginManifest
		}
		seen[field] = true

		switch field {
		case "port":
			var port *int
			if err := decoder.Decode(&port); err != nil || port == nil {
				return storage.ConnectionProfile{}, errDatabaseLoginManifest
			}
			profile.Port = *port
		case "read_only":
			var readOnly *bool
			if err := decoder.Decode(&readOnly); err != nil || readOnly == nil {
				return storage.ConnectionProfile{}, errDatabaseLoginManifest
			}
			profile.ReadOnly = *readOnly
		default:
			var dest *string
			switch field {
			case "name":
				dest = &profile.Name
			case "host":
				dest = &profile.Host
			case "dialect":
				dest = &profile.Dialect
			case "tls_mode":
				dest = &profile.TLSMode
			case "ssl_ca_path":
				dest = &profile.SSLCA
			default:
				return storage.ConnectionProfile{}, errDatabaseLoginManifest
			}
			var value *string
			if err := decoder.Decode(&value); err != nil || value == nil {
				return storage.ConnectionProfile{}, errDatabaseLoginManifest
			}
			*dest = strings.TrimSpace(*value)
		}
	}
	if !consumeProvisionDelimiter(decoder, '}') ||
		profile.Name == "" || len(profile.Name) > 80 || strings.IndexFunc(profile.Name, unicode.IsControl) >= 0 ||
		profile.Host == "" || len(profile.Host) > 253 || strings.ContainsAny(profile.Host, "/\\@?# []") ||
		strings.IndexFunc(profile.Host, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) >= 0 ||
		(net.ParseIP(profile.Host) == nil && strings.Contains(profile.Host, ":")) ||
		profile.Port < 1 || profile.Port > 65535 {
		return storage.ConnectionProfile{}, errDatabaseLoginManifest
	}
	return profile, nil
}

func (s *Service) DatabaseLoginEnabled() bool { return s.databaseLogin != nil }

// DatabaseLoginServers exposes opaque selectors and names before authentication.
func (s *Service) DatabaseLoginServers() []DatabaseLoginServer {
	if !s.DatabaseLoginEnabled() {
		return nil
	}
	return append([]DatabaseLoginServer(nil), s.databaseLogin.servers...)
}

// VerifyDatabaseLogin verifies the submitted account against exactly one configured server.
// The returned profile contains no authentication secrets.
func (s *Service) VerifyDatabaseLogin(ctx context.Context, serverID, username, password string) (storage.ConnectionProfile, error) {
	if !s.DatabaseLoginEnabled() {
		return storage.ConnectionProfile{}, ErrDatabaseLoginUnavailable
	}
	state := s.databaseLogin
	profile, exists := state.configured[serverID]
	if !exists || strings.TrimSpace(username) == "" || utf8.RuneCountInString(username) > 80 || !utf8.ValidString(username) ||
		strings.IndexFunc(username, unicode.IsControl) >= 0 || len(password) == 0 || len(password) > maxProvisionPasswordBytes ||
		strings.IndexByte(password, 0) >= 0 {
		return storage.ConnectionProfile{}, ErrDatabaseLoginCredentials
	}
	select {
	case state.verifications <- struct{}{}:
		defer func() { <-state.verifications }()
	default:
		return storage.ConnectionProfile{}, ErrDatabaseLoginCapacity
	}
	select {
	case <-state.stop:
		return storage.ConnectionProfile{}, ErrDatabaseLoginUnavailable
	default:
	}

	loginCtx, cancel := context.WithTimeout(ctx, databaseLoginTimeout)
	defer cancel()
	_, absCA, err := s.resolveCAPath(profile.SSLCA)
	if err != nil {
		return storage.ConnectionProfile{}, ErrDatabaseLoginUnavailable
	}
	db, err := mysql.OpenDB(mysql.OpenConfig{
		Host: profile.Host, Port: profile.Port, Username: username, Password: password,
		TLSMode: profile.TLSMode, SSLCAAbs: absCA, NetPolicy: s.netPolicy,
		DialTimeout: databaseLoginTimeout, ReadTimeout: databaseLoginTimeout, WriteTimeout: databaseLoginTimeout,
	})
	if err != nil {
		return storage.ConnectionProfile{}, ErrDatabaseLoginUnavailable
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(0)
	if err := db.PingContext(loginCtx); err != nil {
		var mysqlErr *mysqldriver.MySQLError
		if errors.As(err, &mysqlErr) {
			switch mysqlErr.Number {
			case 1045, 1130, 1698, 1820, 1862, 3118:
				return storage.ConnectionProfile{}, ErrDatabaseLoginCredentials
			}
		}
		return storage.ConnectionProfile{}, ErrDatabaseLoginUnavailable
	}
	profile.Username = username
	profile.WriteUsername = username
	profile.ReadOnly = profile.ReadOnly || s.disableWrites
	profile.IsProduction = s.requireVerifiedTLS
	profile.CreatedAt = s.now().UTC()
	profile.UpdatedAt = profile.CreatedAt
	return profile, nil
}

// RegisterDatabaseSession holds credentials only in memory for the authenticated session.
func (s *Service) RegisterDatabaseSession(profile storage.ConnectionProfile, password string, expiresAt time.Time) error {
	if !s.DatabaseLoginEnabled() {
		return ErrDatabaseLoginUnavailable
	}
	state := s.databaseLogin
	state.mu.Lock()
	defer state.mu.Unlock()
	id, validPrefix := strings.CutPrefix(profile.ID, storage.DatabaseSessionPrefix)
	_, idErr := uuid.Parse(id)
	if state.closed || !validPrefix || idErr != nil || !expiresAt.After(s.now()) ||
		profile.Username == "" || profile.WriteUsername != profile.Username || len(password) == 0 || len(password) > maxProvisionPasswordBytes {
		return ErrDatabaseLoginUnavailable
	}
	if _, exists := state.sessions[profile.ID]; exists {
		return ErrDatabaseLoginUnavailable
	}
	if len(state.sessions) >= maxDatabaseSessions {
		return ErrDatabaseLoginCapacity
	}
	profile.EncryptedSecret, profile.SecretNonce = nil, nil
	profile.WriteEncryptedSecret, profile.WriteSecretNonce = nil, nil
	ctx, cancel := context.WithCancel(context.Background())
	state.sessions[profile.ID] = &databaseSession{
		profile: profile, password: []byte(password), expiresAt: expiresAt, ctx: ctx, cancel: cancel,
	}
	return nil
}

func (s *Service) TouchDatabaseSession(actorID string, expiresAt time.Time) bool {
	if !s.DatabaseLoginEnabled() {
		return false
	}
	state := s.databaseLogin
	state.mu.Lock()
	defer state.mu.Unlock()
	now := s.now()
	session := state.sessions[actorID]
	if session == nil || !now.Before(session.expiresAt) || !now.Before(expiresAt) {
		return false
	}
	if expiresAt.After(session.expiresAt) {
		session.expiresAt = expiresAt
	}
	return true
}

// DatabaseSessionContext signals when a session is logged out, expires, or the service stops.
// Lookup never calls the teardown hook and is safe under the pool registry lock.
func (s *Service) DatabaseSessionContext(actorID string) (context.Context, bool) {
	if !s.DatabaseLoginEnabled() {
		return nil, false
	}
	state := s.databaseLogin
	state.mu.Lock()
	defer state.mu.Unlock()
	session := state.sessions[actorID]
	if session == nil || !s.now().Before(session.expiresAt) {
		return nil, false
	}
	return session.ctx, true
}

func (s *Service) RevokeDatabaseSession(actorID string) {
	if !s.DatabaseLoginEnabled() {
		return
	}
	state := s.databaseLogin
	state.mu.Lock()
	removed := state.remove(actorID)
	state.mu.Unlock()
	if removed && state.onEnd != nil {
		state.onEnd(actorID)
	}
}

func (s *Service) CloseDatabaseSessions() {
	if !s.DatabaseLoginEnabled() {
		return
	}
	state := s.databaseLogin
	state.mu.Lock()
	if state.closed {
		state.mu.Unlock()
		<-state.done
		return
	}
	state.closed = true
	close(state.stop)
	removed := make([]string, 0, len(state.sessions))
	for id := range state.sessions {
		state.remove(id)
		removed = append(removed, id)
	}
	state.mu.Unlock()
	<-state.done
	state.end(removed)
}

func (s *Service) sweepDatabaseSessions(state *databaseLoginState) {
	defer close(state.done)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-state.stop:
			return
		case <-ticker.C:
			state.mu.Lock()
			now := s.now()
			var expired []string
			for id, session := range state.sessions {
				if !now.Before(session.expiresAt) {
					state.remove(id)
					expired = append(expired, id)
				}
			}
			state.mu.Unlock()
			state.end(expired)
		}
	}
}

// remove requires the state lock. Connection and metadata teardown runs after the lock is released.
func (state *databaseLoginState) remove(actorID string) bool {
	session := state.sessions[actorID]
	if session == nil {
		return false
	}
	delete(state.sessions, actorID)
	clear(session.password)
	session.cancel()
	return true
}

func (state *databaseLoginState) end(ids []string) {
	if state.onEnd != nil {
		for _, id := range ids {
			state.onEnd(id)
		}
	}
}

func (s *Service) databaseSessionProfile(actor storage.User, id string) (storage.ConnectionProfile, error) {
	if actor.Role != storage.RoleOperator || actor.ID != id {
		return storage.ConnectionProfile{}, ErrAccessDenied
	}
	state := s.databaseLogin
	state.mu.Lock()
	defer state.mu.Unlock()
	session := state.sessions[id]
	if session == nil || !s.now().Before(session.expiresAt) {
		return storage.ConnectionProfile{}, ErrAccessDenied
	}
	return session.profile, nil
}

func (s *Service) databaseSessionDialTarget(ctx context.Context, actor storage.User, id string, write bool) (DialTarget, error) {
	profile, err := s.databaseSessionProfile(actor, id)
	if err != nil {
		return DialTarget{}, err
	}
	if write && (s.disableWrites || profile.ReadOnly) {
		return DialTarget{}, ErrWriteAccessDenied
	}
	if _, err := s.validateTLSMode(profile.TLSMode); err != nil {
		return DialTarget{}, err
	}
	ips, err := s.netPolicy.ValidateAndResolve(ctx, profile.Host, profile.Port)
	if err != nil {
		return DialTarget{}, err
	}
	_, absCA, err := s.resolveCAPath(profile.SSLCA)
	if err != nil {
		return DialTarget{}, err
	}

	state := s.databaseLogin
	state.mu.Lock()
	defer state.mu.Unlock()
	session := state.sessions[id]
	if session == nil || !s.now().Before(session.expiresAt) {
		return DialTarget{}, ErrAccessDenied
	}
	return DialTarget{
		Profile: profile, ResolvedIPs: ips, Password: string(session.password), SSLCAAbs: absCA,
	}, nil
}
