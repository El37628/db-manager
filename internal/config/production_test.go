package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProductionConfigurationRejectsUnsafeDefaults(t *testing.T) {
	key := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(key, []byte("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"), 0o600); err != nil {
		t.Fatal(err)
	}
	valid := map[string]string{
		"APP_PRODUCTION": "true", "APP_PUBLIC_URL": "https://db.example.com",
		"APP_ALLOWED_DB_HOSTS": "mysql.example.test", "APP_MASTER_KEY_FILE": key,
	}
	for _, test := range []struct{ key, value string }{
		{"APP_PUBLIC_URL", "http://db.example.com"},
		{"APP_SECURE_COOKIES", "false"},
		{"APP_ALLOW_LOOPBACK_DB", "true"},
		{"APP_ALLOWED_DB_HOSTS", ""},
		{"APP_MASTER_KEY_FILE", ""},
		{"APP_TRUSTED_PROXIES", "::/0"},
		{"APP_ALLOWED_DB_CIDRS", "127.0.0.0/8"},
		{"APP_BOOTSTRAP_SECRET", "inline-only-value"},
	} {
		t.Run(test.key, func(t *testing.T) {
			lookup := func(key string) (string, bool) {
				if key == test.key {
					return test.value, true
				}
				value, ok := valid[key]
				return value, ok
			}
			if _, err := LoadFromLookup(lookup); err == nil {
				t.Fatalf("production accepted %s=%s", test.key, test.value)
			}
		})
	}
	cfg, err := LoadFromLookup(func(key string) (string, bool) {
		v, ok := valid[key]
		return v, ok
	})
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Production || cfg.ProductionAllowWrites || cfg.QueryAllowServerKill {
		t.Fatal("production defaults must require separate write enablement and use local cancellation")
	}
}
