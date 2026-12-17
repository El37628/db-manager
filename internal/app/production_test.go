package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/db-manager/db-manager/internal/config"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/httpapi"
	"github.com/db-manager/db-manager/internal/observability"
)

func TestProductionDefaultsBlockWriteEndpoints(t *testing.T) {
	ctx := context.Background()
	const bootstrap = "disposable-production-bootstrap-fixture"
	env := map[string]string{
		"APP_DATA_DIR":         t.TempDir(),
		"APP_PUBLIC_URL":       "https://workspace.example.test",
		"APP_ALLOWED_DB_HOSTS": "192.0.2.40",
	}
	cfg, err := config.LoadFromLookup(func(key string) (string, bool) {
		value, ok := env[key]
		return value, ok
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Production = true
	cfg.MasterKey = []byte("0123456789abcdef0123456789abcdef")
	logger := observability.NewLogger("error", "json", io.Discard)
	if a, err := New(ctx, cfg, logger, nil); err == nil {
		_ = a.Shutdown(ctx)
		t.Fatal("fresh production state accepted an absent bootstrap secret")
	}
	cfg.BootstrapSecret = bootstrap
	a, err := New(ctx, cfg, logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Shutdown(ctx)

	admin, err := a.authSvc.Bootstrap(ctx, bootstrap, "local-admin", "Local Admin", "disposable-admin-pass-123", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	input := connections.CreateInput{
		Name: "fixture", Dialect: "mysql", Host: "192.0.2.40", Port: 3306,
		DefaultDatabase: "sandbox", TLSMode: "preferred", Username: "reader", WriteUsername: "operator",
	}
	if _, err := a.connSvc.Create(ctx, admin.User, input); !errors.Is(err, connections.ErrInvalidProfile) {
		t.Fatalf("permissive target TLS = %v, want invalid profile", err)
	}
	input.TLSMode = "verify_full"
	profile, err := a.connSvc.Create(ctx, admin.User, input)
	if err != nil {
		t.Fatal(err)
	}
	if profile.CanWrite {
		t.Fatal("production profile advertised write authority")
	}

	url := "/api/v1/connections/" + profile.ID + "/transactions"
	request := httptest.NewRequest(http.MethodPost, url, strings.NewReader(`{"schema":"sandbox"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set(httpapi.HeaderCSRFToken, admin.CSRFToken)
	request.AddCookie(&http.Cookie{Name: "__Host-dbm_session", Value: admin.SessionToken})
	request.AddCookie(&http.Cookie{Name: "__Host-dbm_csrf", Value: admin.CSRFToken})
	result := httptest.NewRecorder()
	a.server.Handler.ServeHTTP(result, request)
	if result.Code != http.StatusForbidden {
		t.Fatalf("production write endpoint = %d %s, want 403", result.Code, result.Body.String())
	}
}
