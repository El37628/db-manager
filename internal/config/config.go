package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultListenAddr        = "127.0.0.1:8080"
	DefaultDataDir           = "./data"
	DefaultLogLevel          = "info"
	DefaultLogFormat         = "json"
	DefaultMaxBodyBytes      = int64(1 << 20) // 1 MiB
	MinMaxBodyBytes          = int64(1024)
	MaxAllowedBodyBytes      = int64(10 << 20) // 10 MiB
	DefaultShutdownTimeout   = 15 * time.Second
	DefaultReadHeaderTimeout = 10 * time.Second
	DefaultReadTimeout       = 30 * time.Second
	DefaultWriteTimeout      = 60 * time.Second
	DefaultIdleTimeout       = 120 * time.Second
	DefaultVersion           = "0.1.0"
)

// Config holds validated runtime configuration for the DB Manager server.
type Config struct {
	ListenAddr        string
	DataDir           string
	LogLevel          string
	LogFormat         string
	PublicURL         string
	MaxBodyBytes      int64
	ShutdownTimeout   time.Duration
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	TrustedProxies    []string
	AllowedOrigin     string
	Version           string
}

// LoadFromEnv reads configuration from environment variables with safe defaults.
func LoadFromEnv() (Config, error) {
	return LoadFromLookup(os.LookupEnv)
}

// LoadFromLookup reads and validates configuration from an explicit key-lookup function.
func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	cfg := Config{
		ListenAddr:        DefaultListenAddr,
		DataDir:           DefaultDataDir,
		LogLevel:          DefaultLogLevel,
		LogFormat:         DefaultLogFormat,
		MaxBodyBytes:      DefaultMaxBodyBytes,
		ShutdownTimeout:   DefaultShutdownTimeout,
		ReadHeaderTimeout: DefaultReadHeaderTimeout,
		ReadTimeout:       DefaultReadTimeout,
		WriteTimeout:      DefaultWriteTimeout,
		IdleTimeout:       DefaultIdleTimeout,
		Version:           DefaultVersion,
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

	return cfg, nil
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
		return nil, fmt.Errorf("invalid trusted proxy IP/CIDR %q", trimmed)
	}
	return proxies, nil
}
