package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/db-manager/db-manager/internal/config"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/httpapi"
	"github.com/db-manager/db-manager/internal/observability"
)

func TestDatabaseLoginModeAdvertisesTargetsAndRejectsManagedSessions(t *testing.T) {
	ctx := context.Background()
	stateDir := t.TempDir()
	path := filepath.Join(t.TempDir(), "servers.json")
	manifest := `[{"name":"First server","host":"192.0.2.10"},{"name":"Second server","dialect":"mariadb","host":"192.0.2.11"}]`
	if err := os.WriteFile(path, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"APP_DATA_DIR": stateDir, "APP_SECURE_COOKIES": "false", "APP_BOOTSTRAP_SECRET": "test-only-bootstrap-secret",
	}
	load := func() config.Config {
		t.Helper()
		cfg, err := config.LoadFromLookup(func(key string) (string, bool) {
			value, found := env[key]
			return value, found
		})
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	logger := observability.NewLogger("error", "json", io.Discard)
	managed, err := New(ctx, load(), logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = managed.Shutdown(ctx) })
	admin, err := managed.authSvc.Bootstrap(ctx, env["APP_BOOTSTRAP_SECRET"], "fixture-admin", "Fixture admin", "test-only-admin-password", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	if err := managed.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	delete(env, "APP_BOOTSTRAP_SECRET")
	env["APP_AUTH_MODE"] = "database"
	env["APP_DATABASE_SERVERS_FILE"] = path
	databaseMode, err := New(ctx, load(), logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = databaseMode.Shutdown(ctx) })
	const csrf = "fixture-only-csrf-token"
	request := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set(httpapi.HeaderCSRFToken, csrf)
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "dbm_csrf", Value: csrf})
		req.AddCookie(&http.Cookie{Name: "dbm_session", Value: admin.SessionToken})
		res := httptest.NewRecorder()
		databaseMode.server.Handler.ServeHTTP(res, req)
		return res
	}
	res := request(http.MethodGet, "/api/v1/auth/status", "")
	var status struct {
		Bootstrapped bool                              `json:"bootstrapped"`
		Servers      []connections.DatabaseLoginServer `json:"database_servers"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if res.Code != http.StatusOK || !status.Bootstrapped || len(status.Servers) != 2 ||
		status.Servers[0].Name != "First server" || status.Servers[0].ID == "" || status.Servers[0].ID == status.Servers[1].ID || strings.Contains(res.Body.String(), "192.0.2.") {
		t.Fatalf("unexpected public database sign-in status (%d)", res.Code)
	}
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{http.MethodGet, "/api/v1/auth/me", "", http.StatusUnauthorized},
		{http.MethodPost, "/api/v1/setup", `{}`, http.StatusNotFound},
		{http.MethodPost, "/api/v1/auth/login", `{"username":"fixture-admin","password":"test-only-admin-password"}`, http.StatusUnauthorized},
		{http.MethodPost, "/api/v1/auth/login", `{"username":"fixture-admin","password":"test-only-admin-password","server_id":"192.0.2.10"}`, http.StatusUnauthorized},
	} {
		if res := request(tc.method, tc.path, tc.body); res.Code != tc.code {
			t.Errorf("%s %s = %d, want %d", tc.method, tc.path, res.Code, tc.code)
		}
	}
}
