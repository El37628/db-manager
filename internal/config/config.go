package config

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/jobs"
)

const (
	DefaultListenAddr               = "127.0.0.1:8080"
	DefaultDataDir                  = "./data"
	DefaultLogLevel                 = "info"
	DefaultLogFormat                = "json"
	DefaultMaxBodyBytes             = int64(1 << 20) // 1 MiB
	MinMaxBodyBytes                 = int64(1024)
	MaxAllowedBodyBytes             = int64(10 << 20) // 10 MiB
	DefaultShutdownTimeout          = 15 * time.Second
	DefaultReadHeaderTimeout        = 10 * time.Second
	DefaultReadTimeout              = 30 * time.Second
	DefaultWriteTimeout             = 60 * time.Second
	DefaultIdleTimeout              = 120 * time.Second
	DefaultVersion                  = "1.0.0-rc.1"
	DefaultSessionTTL               = 12 * time.Hour
	DefaultSessionIdleTTL           = 2 * time.Hour
	DefaultPoolMaxOpen              = 4
	MaxAllowedPoolMaxOpen           = 16
	DefaultPoolMaxGlobal            = 32
	MaxAllowedPoolMaxGlobal         = 128
	DefaultPoolIdleTTL              = 5 * time.Minute
	DefaultSchemaCacheTTL           = 60 * time.Second
	DefaultRateLimitRPS             = 20.0
	DefaultRateLimitBurst           = 40
	DefaultLoginMaxFailures         = 5
	DefaultBrowseDefaultPageSize    = 100
	DefaultBrowseMaxPageSize        = 1000
	DefaultBrowseMaxPayloadBytes    = int64(4 << 20)
	DefaultBrowseCellPreviewBytes   = 4096
	DefaultBrowseMaxCellDetailBytes = 1 << 20
	DefaultBrowseMaxOffset          = int64(10000)
	DefaultBrowseTimeout            = 10 * time.Second
	DefaultBrowseCountTimeout       = 5 * time.Second
	DefaultQueryTimeout             = 30 * time.Second
	DefaultQueryMaxRows             = 10000
	DefaultQueryMaxBytes            = int64(32 << 20)
	DefaultQueryMaxColumns          = 256
	DefaultQueryCellPreviewBytes    = 4096
	DefaultQueryMaxSQLBytes         = 65536
	DefaultQueryMaxActiveGlobal     = 16
	DefaultQueryMaxActivePerProfile = 4
	DefaultQueryMaxActivePerUser    = 2
	DefaultQueryMaxQueued           = 32
	DefaultQueryAttachTTL           = 30 * time.Second
	DefaultQueryAllowServerKill     = true
	DefaultTxMaxActiveGlobal        = 8
	DefaultTxMaxActivePerUser       = 2
	DefaultTxIdleTimeout            = 2 * time.Minute
	DefaultTxMaxLifetime            = 5 * time.Minute
	DefaultConfirmTokenTTL          = 5 * time.Minute
	DefaultHTTPRequests             = 32
	DefaultHTTPStreams              = 24
	DefaultAuthHashConcurrency      = 2
)

// Config holds validated runtime configuration for the DB Manager server.
type Config struct {
	ListenAddr               string
	DataDir                  string
	LogLevel                 string
	LogFormat                string
	PublicURL                string
	MaxBodyBytes             int64
	ShutdownTimeout          time.Duration
	ReadHeaderTimeout        time.Duration
	ReadTimeout              time.Duration
	WriteTimeout             time.Duration
	IdleTimeout              time.Duration
	TrustedProxies           []string
	AllowedOrigin            string
	Version                  string
	BootstrapSecret          string
	MasterKey                []byte
	SecureCookies            bool
	Production               bool
	ProductionAllowWrites    bool
	SessionTTL               time.Duration
	SessionIdleTTL           time.Duration
	AllowedDBHosts           []string
	AllowedDBCIDRs           []string
	AllowLoopbackDB          bool
	AllowedDBPorts           []int
	ConnectionProfilesFile   string
	AuthMode                 string
	DatabaseServersFile      string
	PoolMaxOpenPerProfile    int
	PoolMaxGlobal            int
	PoolIdleTTL              time.Duration
	SchemaCacheTTL           time.Duration
	RateLimitRPS             float64
	RateLimitBurst           int
	LoginMaxFailures         int
	BrowseDefaultPageSize    int
	BrowseMaxPageSize        int
	BrowseMaxPayloadBytes    int64
	BrowseCellPreviewBytes   int
	BrowseMaxCellDetailBytes int
	BrowseMaxOffset          int64
	BrowseTimeout            time.Duration
	BrowseCountTimeout       time.Duration
	QueryTimeout             time.Duration
	QueryMaxRows             int
	QueryMaxBytes            int64
	QueryMaxColumns          int
	QueryCellPreviewBytes    int
	QueryMaxSQLBytes         int
	QueryMaxActiveGlobal     int
	QueryMaxActivePerProfile int
	QueryMaxActivePerUser    int
	QueryMaxQueued           int
	QueryAttachTTL           time.Duration
	QueryAllowServerKill     bool
	TxMaxActiveGlobal        int
	TxMaxActivePerUser       int
	TxIdleTimeout            time.Duration
	TxMaxLifetime            time.Duration
	ConfirmTokenTTL          time.Duration
	JobLimits                jobs.Limits
	HTTPRequests             int
	HTTPStreams              int
	AuthHashConcurrency      int
}

// LoadFromEnv reads configuration from environment variables with safe defaults.
func LoadFromEnv() (Config, error) {
	return LoadFromEnvWithVersion("")
}

// LoadFromEnvWithVersion uses the packaged version unless APP_VERSION is supplied.
func LoadFromEnvWithVersion(version string) (Config, error) {
	return LoadFromLookup(func(key string) (string, bool) {
		value, present := os.LookupEnv(key)
		if key == "APP_VERSION" && strings.TrimSpace(value) == "" && version != "" {
			return version, true
		}
		return value, present
	})
}

// LoadFromLookup reads and validates configuration from an explicit key-lookup function.
func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		ListenAddr:               DefaultListenAddr,
		DataDir:                  DefaultDataDir,
		LogLevel:                 DefaultLogLevel,
		LogFormat:                DefaultLogFormat,
		MaxBodyBytes:             DefaultMaxBodyBytes,
		ShutdownTimeout:          DefaultShutdownTimeout,
		ReadHeaderTimeout:        DefaultReadHeaderTimeout,
		ReadTimeout:              DefaultReadTimeout,
		WriteTimeout:             DefaultWriteTimeout,
		IdleTimeout:              DefaultIdleTimeout,
		Version:                  DefaultVersion,
		JobLimits:                jobs.DefaultLimits(),
		HTTPRequests:             DefaultHTTPRequests,
		HTTPStreams:              DefaultHTTPStreams,
		AuthHashConcurrency:      DefaultAuthHashConcurrency,
		SecureCookies:            true,
		SessionTTL:               DefaultSessionTTL,
		SessionIdleTTL:           DefaultSessionIdleTTL,
		AllowedDBPorts:           []int{3306, 3307},
		PoolMaxOpenPerProfile:    DefaultPoolMaxOpen,
		PoolMaxGlobal:            DefaultPoolMaxGlobal,
		PoolIdleTTL:              DefaultPoolIdleTTL,
		SchemaCacheTTL:           DefaultSchemaCacheTTL,
		RateLimitRPS:             DefaultRateLimitRPS,
		RateLimitBurst:           DefaultRateLimitBurst,
		LoginMaxFailures:         DefaultLoginMaxFailures,
		BrowseDefaultPageSize:    DefaultBrowseDefaultPageSize,
		BrowseMaxPageSize:        DefaultBrowseMaxPageSize,
		BrowseMaxPayloadBytes:    DefaultBrowseMaxPayloadBytes,
		BrowseCellPreviewBytes:   DefaultBrowseCellPreviewBytes,
		BrowseMaxCellDetailBytes: DefaultBrowseMaxCellDetailBytes,
		BrowseMaxOffset:          DefaultBrowseMaxOffset,
		BrowseTimeout:            DefaultBrowseTimeout,
		BrowseCountTimeout:       DefaultBrowseCountTimeout,
		QueryTimeout:             DefaultQueryTimeout,
		QueryMaxRows:             DefaultQueryMaxRows,
		QueryMaxBytes:            DefaultQueryMaxBytes,
		QueryMaxColumns:          DefaultQueryMaxColumns,
		QueryCellPreviewBytes:    DefaultQueryCellPreviewBytes,
		QueryMaxSQLBytes:         DefaultQueryMaxSQLBytes,
		QueryMaxActiveGlobal:     DefaultQueryMaxActiveGlobal,
		QueryMaxActivePerProfile: DefaultQueryMaxActivePerProfile,
		QueryMaxActivePerUser:    DefaultQueryMaxActivePerUser,
		QueryMaxQueued:           DefaultQueryMaxQueued,
		QueryAttachTTL:           DefaultQueryAttachTTL,
		QueryAllowServerKill:     DefaultQueryAllowServerKill,
		TxMaxActiveGlobal:        DefaultTxMaxActiveGlobal,
		TxMaxActivePerUser:       DefaultTxMaxActivePerUser,
		TxIdleTimeout:            DefaultTxIdleTimeout,
		TxMaxLifetime:            DefaultTxMaxLifetime,
		ConfirmTokenTTL:          DefaultConfirmTokenTTL,
	}

	if v, ok := lookup("APP_LISTEN_ADDR"); ok && strings.TrimSpace(v) != "" {
		cfg.ListenAddr = strings.TrimSpace(v)
	}
	if err := validateListenAddr(cfg.ListenAddr); err != nil {
		return Config{}, err
	}

	if v, ok := lookup("APP_DATA_DIR"); ok {
		cfg.DataDir = strings.TrimSpace(v)
	}
	if cfg.DataDir == "" {
		return Config{}, errors.New("APP_DATA_DIR must not be empty")
	}

	if v, ok := lookup("APP_LOG_LEVEL"); ok && strings.TrimSpace(v) != "" {
		cfg.LogLevel = strings.ToLower(strings.TrimSpace(v))
	}
	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("invalid APP_LOG_LEVEL %q (expected debug, info, warn, or error)", cfg.LogLevel)
	}

	if v, ok := lookup("APP_LOG_FORMAT"); ok && strings.TrimSpace(v) != "" {
		cfg.LogFormat = strings.ToLower(strings.TrimSpace(v))
	}
	switch cfg.LogFormat {
	case "json", "text":
	default:
		return Config{}, fmt.Errorf("invalid APP_LOG_FORMAT %q (expected json or text)", cfg.LogFormat)
	}

	if v, ok := lookup("APP_PUBLIC_URL"); ok && strings.TrimSpace(v) != "" {
		parsed, err := validateHTTPOriginOrURL(strings.TrimSpace(v), false)
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_PUBLIC_URL: %w", err)
		}
		cfg.PublicURL = parsed
		if strings.HasPrefix(cfg.PublicURL, "http://") {
			cfg.SecureCookies = false
		}
	}

	if v, ok := lookup("APP_MAX_BODY_BYTES"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_MAX_BODY_BYTES: %w", err)
		}
		cfg.MaxBodyBytes = n
	}
	if cfg.MaxBodyBytes < MinMaxBodyBytes || cfg.MaxBodyBytes > MaxAllowedBodyBytes {
		return Config{}, fmt.Errorf("APP_MAX_BODY_BYTES must be between %d and %d", MinMaxBodyBytes, MaxAllowedBodyBytes)
	}

	if v, ok := lookup("APP_SHUTDOWN_TIMEOUT"); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_SHUTDOWN_TIMEOUT: %w", err)
		}
		cfg.ShutdownTimeout = d
	}
	if cfg.ShutdownTimeout <= 0 || cfg.ShutdownTimeout > 5*time.Minute {
		return Config{}, errors.New("APP_SHUTDOWN_TIMEOUT must be > 0 and <= 5m")
	}

	if v, ok := lookup("APP_TRUSTED_PROXIES"); ok && strings.TrimSpace(v) != "" {
		proxies, err := parseTrustedProxies(v)
		if err != nil {
			return Config{}, err
		}
		cfg.TrustedProxies = proxies
	}

	if v, ok := lookup("APP_ALLOWED_ORIGIN"); ok && strings.TrimSpace(v) != "" {
		trimmed := strings.TrimSpace(v)
		if trimmed == "*" {
			return Config{}, errors.New("APP_ALLOWED_ORIGIN must not be wildcard '*'")
		}
		origin, err := validateHTTPOriginOrURL(trimmed, true)
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_ALLOWED_ORIGIN: %w", err)
		}
		cfg.AllowedOrigin = origin
	}

	if v, ok := lookup("APP_VERSION"); ok && strings.TrimSpace(v) != "" {
		cfg.Version = strings.TrimSpace(v)
	}
	if v, ok := lookup("APP_CONNECTION_PROFILES_FILE"); ok {
		cfg.ConnectionProfilesFile = strings.TrimSpace(v)
	}
	cfg.AuthMode = "managed"
	if v, _ := lookup("APP_AUTH_MODE"); strings.TrimSpace(v) != "" {
		cfg.AuthMode = strings.TrimSpace(v)
	}
	if cfg.AuthMode != "managed" && cfg.AuthMode != "database" {
		return Config{}, errors.New("APP_AUTH_MODE must be managed or database")
	}
	if cfg.AuthMode == "database" {
		v, _ := lookup("APP_DATABASE_SERVERS_FILE")
		cfg.DatabaseServersFile = strings.TrimSpace(v)
		if cfg.DatabaseServersFile == "" {
			return Config{}, errors.New("APP_AUTH_MODE=database requires APP_DATABASE_SERVERS_FILE")
		}
	}

	if secret, err := loadSecretValue(lookup, "APP_BOOTSTRAP_SECRET_FILE", "APP_BOOTSTRAP_SECRET"); err != nil {
		return Config{}, err
	} else {
		cfg.BootstrapSecret = secret
	}

	if rawMasterKey, err := loadSecretValue(lookup, "APP_MASTER_KEY_FILE", "APP_MASTER_KEY"); err != nil {
		return Config{}, err
	} else if rawMasterKey != "" {
		key, err := decodeMasterKey(rawMasterKey)
		if err != nil {
			return Config{}, fmt.Errorf("invalid master key: %w", err)
		}
		cfg.MasterKey = key
	}

	if v, ok := lookup("APP_SECURE_COOKIES"); ok && strings.TrimSpace(v) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_SECURE_COOKIES: %w", err)
		}
		cfg.SecureCookies = b
	}

	if v, ok := lookup("APP_SESSION_TTL"); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_SESSION_TTL: %w", err)
		}
		cfg.SessionTTL = d
	}
	if cfg.SessionTTL < 5*time.Minute || cfg.SessionTTL > 168*time.Hour {
		return Config{}, errors.New("APP_SESSION_TTL must be between 5m and 168h")
	}

	if v, ok := lookup("APP_SESSION_IDLE_TTL"); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_SESSION_IDLE_TTL: %w", err)
		}
		cfg.SessionIdleTTL = d
	}
	if cfg.SessionIdleTTL < time.Minute || cfg.SessionIdleTTL > cfg.SessionTTL {
		return Config{}, errors.New("APP_SESSION_IDLE_TTL must be >= 1m and <= APP_SESSION_TTL")
	}

	if v, ok := lookup("APP_ALLOWED_DB_HOSTS"); ok && strings.TrimSpace(v) != "" {
		cfg.AllowedDBHosts = parseCommaList(v, true)
	}

	if v, ok := lookup("APP_ALLOWED_DB_CIDRS"); ok && strings.TrimSpace(v) != "" {
		cidrs, err := parseTrustedProxies(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_ALLOWED_DB_CIDRS: %w", err)
		}
		cfg.AllowedDBCIDRs = cidrs
	}

	if v, ok := lookup("APP_ALLOW_LOOPBACK_DB"); ok && strings.TrimSpace(v) != "" {
		b, err := strconv.ParseBool(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_ALLOW_LOOPBACK_DB: %w", err)
		}
		cfg.AllowLoopbackDB = b
	}

	if v, ok := lookup("APP_ALLOWED_DB_PORTS"); ok && strings.TrimSpace(v) != "" {
		ports, err := parsePorts(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_ALLOWED_DB_PORTS: %w", err)
		}
		cfg.AllowedDBPorts = ports
	}

	if v, ok := lookup("APP_POOL_MAX_OPEN_PER_PROFILE"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_POOL_MAX_OPEN_PER_PROFILE: %w", err)
		}
		cfg.PoolMaxOpenPerProfile = n
	}
	if cfg.PoolMaxOpenPerProfile < 1 || cfg.PoolMaxOpenPerProfile > MaxAllowedPoolMaxOpen {
		return Config{}, fmt.Errorf("APP_POOL_MAX_OPEN_PER_PROFILE must be between 1 and %d", MaxAllowedPoolMaxOpen)
	}

	if v, ok := lookup("APP_POOL_MAX_GLOBAL"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_POOL_MAX_GLOBAL: %w", err)
		}
		cfg.PoolMaxGlobal = n
	}
	if cfg.PoolMaxGlobal < 1 || cfg.PoolMaxGlobal > MaxAllowedPoolMaxGlobal {
		return Config{}, fmt.Errorf("APP_POOL_MAX_GLOBAL must be between 1 and %d", MaxAllowedPoolMaxGlobal)
	}

	if v, ok := lookup("APP_POOL_IDLE_TTL"); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_POOL_IDLE_TTL: %w", err)
		}
		cfg.PoolIdleTTL = d
	}
	if cfg.PoolIdleTTL < 5*time.Second || cfg.PoolIdleTTL > time.Hour {
		return Config{}, errors.New("APP_POOL_IDLE_TTL must be between 5s and 1h")
	}

	if v, ok := lookup("APP_SCHEMA_CACHE_TTL"); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_SCHEMA_CACHE_TTL: %w", err)
		}
		cfg.SchemaCacheTTL = d
	}
	if cfg.SchemaCacheTTL < 0 || cfg.SchemaCacheTTL > time.Hour {
		return Config{}, errors.New("APP_SCHEMA_CACHE_TTL must be between 0 and 1h")
	}

	if v, ok := lookup("APP_RATE_LIMIT_RPS"); ok && strings.TrimSpace(v) != "" {
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_RATE_LIMIT_RPS: %w", err)
		}
		cfg.RateLimitRPS = f
	}
	if cfg.RateLimitRPS < 1 || cfg.RateLimitRPS > 1000 {
		return Config{}, errors.New("APP_RATE_LIMIT_RPS must be between 1 and 1000")
	}

	if v, ok := lookup("APP_RATE_LIMIT_BURST"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_RATE_LIMIT_BURST: %w", err)
		}
		cfg.RateLimitBurst = n
	}
	if cfg.RateLimitBurst < 1 || cfg.RateLimitBurst > 2000 {
		return Config{}, errors.New("APP_RATE_LIMIT_BURST must be between 1 and 2000")
	}

	if v, ok := lookup("APP_LOGIN_MAX_FAILURES"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_LOGIN_MAX_FAILURES: %w", err)
		}
		cfg.LoginMaxFailures = n
	}
	if cfg.LoginMaxFailures < 1 || cfg.LoginMaxFailures > 100 {
		return Config{}, errors.New("APP_LOGIN_MAX_FAILURES must be between 1 and 100")
	}

	if v, ok := lookup("APP_BROWSE_DEFAULT_PAGE_SIZE"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_BROWSE_DEFAULT_PAGE_SIZE: %w", err)
		}
		cfg.BrowseDefaultPageSize = n
	}
	if cfg.BrowseDefaultPageSize < 1 || cfg.BrowseDefaultPageSize > 1000 {
		return Config{}, errors.New("APP_BROWSE_DEFAULT_PAGE_SIZE must be between 1 and 1000")
	}

	if v, ok := lookup("APP_BROWSE_MAX_PAGE_SIZE"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_BROWSE_MAX_PAGE_SIZE: %w", err)
		}
		cfg.BrowseMaxPageSize = n
	}
	if cfg.BrowseMaxPageSize < 10 || cfg.BrowseMaxPageSize > 1000 {
		return Config{}, errors.New("APP_BROWSE_MAX_PAGE_SIZE must be between 10 and 1000")
	}
	if cfg.BrowseDefaultPageSize > cfg.BrowseMaxPageSize {
		return Config{}, errors.New("APP_BROWSE_DEFAULT_PAGE_SIZE must be <= APP_BROWSE_MAX_PAGE_SIZE")
	}

	if v, ok := lookup("APP_BROWSE_MAX_PAYLOAD_BYTES"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_BROWSE_MAX_PAYLOAD_BYTES: %w", err)
		}
		cfg.BrowseMaxPayloadBytes = n
	}
	if cfg.BrowseMaxPayloadBytes < 65536 || cfg.BrowseMaxPayloadBytes > (16<<20) {
		return Config{}, errors.New("APP_BROWSE_MAX_PAYLOAD_BYTES must be between 65536 and 16777216")
	}

	if v, ok := lookup("APP_BROWSE_CELL_PREVIEW_BYTES"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_BROWSE_CELL_PREVIEW_BYTES: %w", err)
		}
		cfg.BrowseCellPreviewBytes = n
	}
	if cfg.BrowseCellPreviewBytes < 256 || cfg.BrowseCellPreviewBytes > 65536 {
		return Config{}, errors.New("APP_BROWSE_CELL_PREVIEW_BYTES must be between 256 and 65536")
	}

	if v, ok := lookup("APP_BROWSE_MAX_CELL_DETAIL_BYTES"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_BROWSE_MAX_CELL_DETAIL_BYTES: %w", err)
		}
		cfg.BrowseMaxCellDetailBytes = n
	}
	if cfg.BrowseMaxCellDetailBytes < 4096 || cfg.BrowseMaxCellDetailBytes > (4<<20) {
		return Config{}, errors.New("APP_BROWSE_MAX_CELL_DETAIL_BYTES must be between 4096 and 4194304")
	}

	if v, ok := lookup("APP_BROWSE_MAX_OFFSET"); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_BROWSE_MAX_OFFSET: %w", err)
		}
		cfg.BrowseMaxOffset = n
	}
	if cfg.BrowseMaxOffset < 100 || cfg.BrowseMaxOffset > 100000 {
		return Config{}, errors.New("APP_BROWSE_MAX_OFFSET must be between 100 and 100000")
	}

	if v, ok := lookup("APP_BROWSE_TIMEOUT"); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_BROWSE_TIMEOUT: %w", err)
		}
		cfg.BrowseTimeout = d
	}
	if cfg.BrowseTimeout < time.Second || cfg.BrowseTimeout > 60*time.Second {
		return Config{}, errors.New("APP_BROWSE_TIMEOUT must be between 1s and 60s")
	}

	if v, ok := lookup("APP_BROWSE_COUNT_TIMEOUT"); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return Config{}, fmt.Errorf("invalid APP_BROWSE_COUNT_TIMEOUT: %w", err)
		}
		cfg.BrowseCountTimeout = d
	}
	if cfg.BrowseCountTimeout < time.Second || cfg.BrowseCountTimeout > 30*time.Second {
		return Config{}, errors.New("APP_BROWSE_COUNT_TIMEOUT must be between 1s and 30s")
	}

	var err error
	if cfg.QueryTimeout, err = parseDurationRange(lookup, "APP_QUERY_TIMEOUT", cfg.QueryTimeout, time.Second, 120*time.Second); err != nil {
		return Config{}, err
	}
	if cfg.QueryMaxRows, err = parseIntRange(lookup, "APP_QUERY_MAX_ROWS", cfg.QueryMaxRows, 1, 50000); err != nil {
		return Config{}, err
	}
	if cfg.QueryMaxBytes, err = parseInt64Range(lookup, "APP_QUERY_MAX_BYTES", cfg.QueryMaxBytes, 65536, 67108864); err != nil {
		return Config{}, err
	}
	if cfg.QueryMaxColumns, err = parseIntRange(lookup, "APP_QUERY_MAX_COLUMNS", cfg.QueryMaxColumns, 1, 1024); err != nil {
		return Config{}, err
	}
	if cfg.QueryCellPreviewBytes, err = parseIntRange(lookup, "APP_QUERY_CELL_PREVIEW_BYTES", cfg.QueryCellPreviewBytes, 256, 65536); err != nil {
		return Config{}, err
	}
	if cfg.QueryMaxSQLBytes, err = parseIntRange(lookup, "APP_QUERY_MAX_SQL_BYTES", cfg.QueryMaxSQLBytes, 1024, 262144); err != nil {
		return Config{}, err
	}
	if cfg.QueryMaxActiveGlobal, err = parseIntRange(lookup, "APP_QUERY_MAX_ACTIVE_GLOBAL", cfg.QueryMaxActiveGlobal, 1, 64); err != nil {
		return Config{}, err
	}
	if cfg.QueryMaxActivePerProfile, err = parseIntRange(lookup, "APP_QUERY_MAX_ACTIVE_PER_PROFILE", cfg.QueryMaxActivePerProfile, 1, 16); err != nil {
		return Config{}, err
	}
	if cfg.QueryMaxActivePerUser, err = parseIntRange(lookup, "APP_QUERY_MAX_ACTIVE_PER_USER", cfg.QueryMaxActivePerUser, 1, 8); err != nil {
		return Config{}, err
	}
	if cfg.QueryMaxQueued, err = parseIntRange(lookup, "APP_QUERY_MAX_QUEUED", cfg.QueryMaxQueued, 0, 128); err != nil {
		return Config{}, err
	}
	if cfg.QueryAttachTTL, err = parseDurationRange(lookup, "APP_QUERY_ATTACH_TTL", cfg.QueryAttachTTL, 5*time.Second, 120*time.Second); err != nil {
		return Config{}, err
	}
	if v, ok := lookup("APP_QUERY_ALLOW_SERVER_KILL"); ok && strings.TrimSpace(v) != "" {
		b, parseErr := strconv.ParseBool(strings.TrimSpace(v))
		if parseErr != nil {
			return Config{}, fmt.Errorf("invalid APP_QUERY_ALLOW_SERVER_KILL: %w", parseErr)
		}
		cfg.QueryAllowServerKill = b
	}
	if cfg.TxMaxActiveGlobal, err = parseIntRange(lookup, "APP_TX_MAX_ACTIVE_GLOBAL", cfg.TxMaxActiveGlobal, 1, 64); err != nil {
		return Config{}, err
	}
	if cfg.TxMaxActivePerUser, err = parseIntRange(lookup, "APP_TX_MAX_ACTIVE_PER_USER", cfg.TxMaxActivePerUser, 1, 16); err != nil {
		return Config{}, err
	}
	if cfg.TxIdleTimeout, err = parseDurationRange(lookup, "APP_TX_IDLE_TIMEOUT", cfg.TxIdleTimeout, 5*time.Second, 30*time.Minute); err != nil {
		return Config{}, err
	}
	if cfg.TxMaxLifetime, err = parseDurationRange(lookup, "APP_TX_MAX_LIFETIME", cfg.TxMaxLifetime, 10*time.Second, 60*time.Minute); err != nil {
		return Config{}, err
	}
	if cfg.ConfirmTokenTTL, err = parseDurationRange(lookup, "APP_MUTATE_CONFIRM_TTL", cfg.ConfirmTokenTTL, 10*time.Second, 30*time.Minute); err != nil {
		return Config{}, err
	}

	if cfg.HTTPRequests, err = parseIntRange(lookup, "APP_HTTP_REQUEST_CONCURRENCY", cfg.HTTPRequests, 1, 256); err != nil {
		return Config{}, err
	}
	if cfg.HTTPStreams, err = parseIntRange(lookup, "APP_HTTP_STREAM_CONCURRENCY", cfg.HTTPStreams, 1, 128); err != nil {
		return Config{}, err
	}
	if cfg.AuthHashConcurrency, err = parseIntRange(lookup, "APP_AUTH_HASH_CONCURRENCY", cfg.AuthHashConcurrency, 1, 8); err != nil {
		return Config{}, err
	}

	if err := loadJobLimits(lookup, &cfg.JobLimits); err != nil {
		return Config{}, err
	}

	if err := loadProduction(lookup, &cfg); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func loadJobLimits(lookup func(string) (string, bool), limits *jobs.Limits) error {
	for _, field := range []struct {
		key      string
		value    *int
		min, max int
	}{
		{"APP_JOB_WORKERS", &limits.Workers, 1, 8},
		{"APP_JOB_QUEUE", &limits.Queue, 1, 128},
		{"APP_JOB_PER_OWNER", &limits.PerOwner, 1, 16},
	} {
		n, err := parseIntRange(lookup, field.key, *field.value, field.min, field.max)
		if err != nil {
			return err
		}
		*field.value = n
	}
	for _, field := range []struct {
		key      string
		value    *int64
		min, max int64
	}{
		{"APP_JOB_UPLOAD_BYTES", &limits.UploadBytes, 1024, 64 << 20},
		{"APP_JOB_SPOOL_BYTES", &limits.SpoolBytes, 4096, 4 << 30},
		{"APP_JOB_MAX_ROWS", &limits.MaxRows, 1, 10_000_000},
		{"APP_JOB_TRANSACTION_ROWS", &limits.TransactionRows, 1, 100_000},
	} {
		n, err := parseInt64Range(lookup, field.key, *field.value, field.min, field.max)
		if err != nil {
			return err
		}
		*field.value = n
	}
	if limits.UploadBytes > limits.SpoolBytes {
		return errors.New("APP_JOB_UPLOAD_BYTES must be <= APP_JOB_SPOOL_BYTES")
	}
	var err error
	if limits.Timeout, err = parseDurationRange(lookup, "APP_JOB_TIMEOUT", limits.Timeout, time.Second, 30*time.Minute); err != nil {
		return err
	}
	if limits.ArtifactTTL, err = parseDurationRange(lookup, "APP_JOB_ARTIFACT_TTL", limits.ArtifactTTL, time.Second, 24*time.Hour); err != nil {
		return err
	}
	return nil
}

func parseDurationRange(lookup func(string) (string, bool), key string, def, minVal, maxVal time.Duration) (time.Duration, error) {
	val := def
	if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
		d, err := time.ParseDuration(strings.TrimSpace(v))
		if err != nil {
			return 0, fmt.Errorf("invalid %s: %w", key, err)
		}
		val = d
	}
	if val < minVal || val > maxVal {
		return 0, fmt.Errorf("%s must be between %s and %s", key, minVal, maxVal)
	}
	return val, nil
}

func parseIntRange(lookup func(string) (string, bool), key string, def, minVal, maxVal int) (int, error) {
	val := def
	if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return 0, fmt.Errorf("invalid %s: %w", key, err)
		}
		val = n
	}
	if val < minVal || val > maxVal {
		return 0, fmt.Errorf("%s must be between %d and %d", key, minVal, maxVal)
	}
	return val, nil
}

func parseInt64Range(lookup func(string) (string, bool), key string, def, minVal, maxVal int64) (int64, error) {
	val := def
	if v, ok := lookup(key); ok && strings.TrimSpace(v) != "" {
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid %s: %w", key, err)
		}
		val = n
	}
	if val < minVal || val > maxVal {
		return 0, fmt.Errorf("%s must be between %d and %d", key, minVal, maxVal)
	}
	return val, nil
}

func loadSecretValue(lookup func(string) (string, bool), fileKey, envKey string) (string, error) {
	if filePath, ok := lookup(fileKey); ok && strings.TrimSpace(filePath) != "" {
		raw, err := os.ReadFile(strings.TrimSpace(filePath))
		if err != nil {
			return "", fmt.Errorf("read %s: %w", fileKey, err)
		}
		val := strings.TrimSpace(string(raw))
		if val == "" {
			return "", fmt.Errorf("%s file is empty", fileKey)
		}
		return val, nil
	}
	if v, ok := lookup(envKey); ok {
		return strings.TrimSpace(v), nil
	}
	return "", nil
}

func decodeMasterKey(raw string) ([]byte, error) {
	if len(raw) == 64 {
		if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) == 32 {
			return decoded, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding} {
		if decoded, err := enc.DecodeString(raw); err == nil && len(decoded) == 32 {
			return decoded, nil
		}
	}
	return nil, errors.New("expected 32-byte key encoded as 64 hex chars or base64")
}

func parseCommaList(raw string, lowercase bool) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		if lowercase {
			trimmed = strings.ToLower(trimmed)
		}
		out = append(out, trimmed)
	}
	return out
}

func parsePorts(raw string) ([]int, error) {
	parts := strings.Split(raw, ",")
	ports := make([]int, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		n, err := strconv.Atoi(trimmed)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("invalid port %q", trimmed)
		}
		ports = append(ports, n)
	}
	if len(ports) == 0 {
		return nil, errors.New("at least one DB port must be configured")
	}
	return ports, nil
}

func validateListenAddr(addr string) error {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid APP_LISTEN_ADDR %q: %w", addr, err)
	}
	if host == "" {
		return fmt.Errorf("invalid APP_LISTEN_ADDR %q: host is required", addr)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 0 || port > 65535 {
		return fmt.Errorf("invalid APP_LISTEN_ADDR %q: port must be between 0 and 65535", addr)
	}
	return nil
}

func validateHTTPOriginOrURL(raw string, strictOrigin bool) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("scheme must be http or https")
	}
	if u.Host == "" {
		return "", errors.New("host is required")
	}
	if u.User != nil {
		return "", errors.New("userinfo is not allowed in URL")
	}
	if strictOrigin {
		if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			return "", errors.New("origin must not include path, query, or fragment")
		}
		return u.Scheme + "://" + u.Host, nil
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func parseTrustedProxies(raw string) ([]string, error) {
	parts := strings.Split(raw, ",")
	proxies := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		if ip := net.ParseIP(trimmed); ip != nil {
			proxies = append(proxies, ip.String())
			continue
		}
		if _, _, err := net.ParseCIDR(trimmed); err == nil {
			proxies = append(proxies, trimmed)
			continue
		}
		return nil, fmt.Errorf("invalid IP/CIDR %q", trimmed)
	}
	return proxies, nil
}
