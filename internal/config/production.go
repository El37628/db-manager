package config

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

func loadProduction(lookup func(string) (string, bool), cfg *Config) error {
	var err error
	cfg.Production, err = readBool(lookup, "APP_PRODUCTION")
	if err != nil {
		return err
	}
	cfg.ProductionAllowWrites, err = readBool(lookup, "APP_PRODUCTION_ALLOW_WRITES")
	if err != nil {
		return err
	}
	if !cfg.Production {
		return nil
	}

	origin, err := validateHTTPOriginOrURL(cfg.PublicURL, true)
	if err != nil || !strings.HasPrefix(origin, "https://") || !cfg.SecureCookies {
		return errors.New("APP_PRODUCTION requires an HTTPS APP_PUBLIC_URL origin and secure cookies")
	}
	if cfg.AllowedOrigin != "" && cfg.AllowedOrigin != origin {
		return errors.New("APP_PRODUCTION only allows the configured public origin")
	}
	if cfg.AllowLoopbackDB || len(cfg.AllowedDBHosts)+len(cfg.AllowedDBCIDRs) == 0 {
		return errors.New("APP_PRODUCTION requires an explicit DB allowlist with loopback disabled")
	}
	for _, raw := range cfg.AllowedDBCIDRs {
		_, network, err := net.ParseCIDR(raw)
		if err == nil {
			ones, _ := network.Mask.Size()
			if ones == 0 || network.Contains(net.IPv4(127, 0, 0, 1)) || network.Contains(net.IPv6loopback) {
				return errors.New("APP_ALLOWED_DB_CIDRS must exclude wildcard and loopback targets in production")
			}
		} else if ip := net.ParseIP(raw); ip != nil && ip.IsLoopback() {
			return errors.New("APP_ALLOWED_DB_CIDRS must exclude loopback targets in production")
		}
	}
	for _, raw := range cfg.TrustedProxies {
		if _, network, err := net.ParseCIDR(raw); err == nil {
			if ones, _ := network.Mask.Size(); ones == 0 {
				return errors.New("APP_TRUSTED_PROXIES must exclude wildcard ranges in production")
			}
		}
	}
	if p, _ := lookup("APP_MASTER_KEY_FILE"); strings.TrimSpace(p) == "" || len(cfg.MasterKey) != 32 {
		return errors.New("APP_PRODUCTION requires a mounted APP_MASTER_KEY_FILE")
	}
	if p, _ := lookup("APP_BOOTSTRAP_SECRET_FILE"); cfg.BootstrapSecret != "" &&
		(strings.TrimSpace(p) == "" || len(cfg.BootstrapSecret) < 32) {
		return errors.New("APP_PRODUCTION bootstrap requires a mounted secret of at least 32 bytes")
	}
	cfg.QueryAllowServerKill = false
	return nil
}

func readBool(lookup func(string) (string, bool), key string) (bool, error) {
	value, _ := lookup(key)
	value = strings.TrimSpace(value)
	if value == "" {
		return false, nil
	}
	b, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("invalid %s: expected true or false", key)
	}
	return b, nil
}
