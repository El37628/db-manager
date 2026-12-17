package mysql

import (
	"crypto/tls"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	mysqldriver "github.com/go-sql-driver/mysql"
)

func TestVerifiedTargetTLS(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer server.Close()
	caPath := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, host, ca string
		ok             bool
	}{
		{"verified", "127.0.0.1", caPath, true},
		{"wrong host", "other.invalid", caPath, false},
		{"unknown issuer", "127.0.0.1", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := mysqldriver.NewConfig()
			if err := configureTLS(cfg, tc.host, "verify_full", tc.ca); err != nil {
				t.Fatal(err)
			}
			if cfg.AllowFallbackToPlaintext || cfg.TLS.InsecureSkipVerify {
				t.Fatal("verified target TLS must authenticate the peer without plaintext fallback")
			}
			client, err := tls.Dial("tcp", server.Listener.Addr().String(), cfg.TLS)
			if client != nil {
				_ = client.Close()
			}
			if (err == nil) != tc.ok {
				t.Fatalf("handshake error = %v, want success %v", err, tc.ok)
			}
		})
	}
}
