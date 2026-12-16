package config

import (
	"testing"
	"time"
)

func mapLookup(values map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := values[k]
		return v, ok
	}
}

func TestLoadFromLookupDefaults(t *testing.T) {
	cfg, err := LoadFromLookup(mapLookup(map[string]string{}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.ListenAddr != DefaultListenAddr {
		t.Fatalf("ListenAddr = %q, want %q", cfg.ListenAddr, DefaultListenAddr)
	}
	if cfg.DataDir != DefaultDataDir {
		t.Fatalf("DataDir = %q, want %q", cfg.DataDir, DefaultDataDir)
	}
	if cfg.LogLevel != DefaultLogLevel || cfg.LogFormat != DefaultLogFormat {
		t.Fatalf("unexpected logging defaults: %s/%s", cfg.LogLevel, cfg.LogFormat)
	}
	if cfg.MaxBodyBytes != DefaultMaxBodyBytes {
		t.Fatalf("MaxBodyBytes = %d, want %d", cfg.MaxBodyBytes, DefaultMaxBodyBytes)
	}
	if cfg.ShutdownTimeout != DefaultShutdownTimeout {
		t.Fatalf("ShutdownTimeout = %v, want %v", cfg.ShutdownTimeout, DefaultShutdownTimeout)
	}
	if len(cfg.TrustedProxies) != 0 || cfg.AllowedOrigin != "" {
		t.Fatalf("expected empty TrustedProxies and AllowedOrigin by default")
	}
}

func TestLoadFromLookupValidOverrides(t *testing.T) {
	cfg, err := LoadFromLookup(mapLookup(map[string]string{
		"APP_LISTEN_ADDR":      "127.0.0.1:9090",
		"APP_DATA_DIR":         "/tmp/dbm-data",
		"APP_LOG_LEVEL":        "WARN",
		"APP_LOG_FORMAT":       "TEXT",
		"APP_PUBLIC_URL":       "https://db.example.com/",
		"APP_MAX_BODY_BYTES":   "2097152",
		"APP_SHUTDOWN_TIMEOUT": "20s",
		"APP_TRUSTED_PROXIES":  "127.0.0.1, 10.0.0.0/8",
		"APP_ALLOWED_ORIGIN":   "https://db.example.com",
		"APP_VERSION":          "0.1.0-test",
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.ListenAddr != "127.0.0.1:9090" {
		t.Fatalf("ListenAddr = %q", cfg.ListenAddr)
	}
	if cfg.LogLevel != "warn" || cfg.LogFormat != "text" {
		t.Fatalf("unexpected log config: %s/%s", cfg.LogLevel, cfg.LogFormat)
	}
	if cfg.PublicURL != "https://db.example.com" {
		t.Fatalf("PublicURL = %q", cfg.PublicURL)
	}
	if cfg.MaxBodyBytes != 2097152 || cfg.ShutdownTimeout != 20*time.Second {
		t.Fatalf("unexpected limits: %d / %v", cfg.MaxBodyBytes, cfg.ShutdownTimeout)
	}
	if len(cfg.TrustedProxies) != 2 {
		t.Fatalf("TrustedProxies = %v", cfg.TrustedProxies)
	}
	if cfg.AllowedOrigin != "https://db.example.com" || cfg.Version != "0.1.0-test" {
		t.Fatalf("unexpected origin/version: %q / %q", cfg.AllowedOrigin, cfg.Version)
	}
}

func TestLoadFromLookupRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
	}{
		{"empty_data_dir", map[string]string{"APP_DATA_DIR": "   "}},
		{"bad_listen_addr", map[string]string{"APP_LISTEN_ADDR": "not-a-host-port"}},
		{"bad_port", map[string]string{"APP_LISTEN_ADDR": "127.0.0.1:99999"}},
		{"bad_log_level", map[string]string{"APP_LOG_LEVEL": "verbose"}},
		{"bad_log_format", map[string]string{"APP_LOG_FORMAT": "xml"}},
		{"bad_public_url_scheme", map[string]string{"APP_PUBLIC_URL": "ftp://example.com"}},
		{"public_url_userinfo", map[string]string{"APP_PUBLIC_URL": "https://user:pass@example.com"}},
		{"body_too_small", map[string]string{"APP_MAX_BODY_BYTES": "10"}},
		{"body_too_large", map[string]string{"APP_MAX_BODY_BYTES": "999999999"}},
		{"shutdown_zero", map[string]string{"APP_SHUTDOWN_TIMEOUT": "0s"}},
		{"bad_proxy", map[string]string{"APP_TRUSTED_PROXIES": "not-an-ip"}},
		{"wildcard_cors", map[string]string{"APP_ALLOWED_ORIGIN": "*"}},
		{"cors_with_path", map[string]string{"APP_ALLOWED_ORIGIN": "https://db.example.com/app"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := LoadFromLookup(mapLookup(tc.env)); err == nil {
				t.Fatalf("expected error for %s, got nil", tc.name)
			}
		})
	}
}
