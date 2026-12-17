package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/db-manager/db-manager/internal/config"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/observability"
	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/storage"
)

const provisionTestManifest = `[
  {"name":"App","host":"192.0.2.10","username":"app_reader","password_file":"app_password"},
  {"name":"Reports","dialect":"mariadb","host":"192.0.2.11","port":3307,"username":"reports_reader","password_file":"reports_password"}
]`

func TestProvisionedProfilesAcrossStartupAndSignIn(t *testing.T) {
	ctx := context.Background()
	cfg := provisionTestConfig(t)
	logger := observability.NewLogger("error", "json", io.Discard)
	application, err := New(ctx, cfg, logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = application.Shutdown(ctx) })

	list := func(app *App, token string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/connections", nil)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "dbm_session", Value: token})
		}
		res := httptest.NewRecorder()
		app.server.Handler.ServeHTTP(res, req)
		return res
	}

	if res := list(application, ""); res.Code != http.StatusUnauthorized {
		t.Fatalf("connections without authentication = %d, want 401", res.Code)
	}
	admin, err := application.authSvc.Bootstrap(ctx, cfg.BootstrapSecret, "local-admin", "Admin", "test-only-admin-password", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	res := list(application, admin.SessionToken)
	if res.Code != http.StatusOK || strings.Contains(res.Body.String(), "test-only-app-password") || strings.Contains(res.Body.String(), "test-only-reports-password") {
		t.Fatalf("unexpected status or disclosed password in list response (status %d)", res.Code)
	}
	var body struct {
		Connections []connections.ProfileView `json:"connections"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Connections) != 2 {
		t.Fatalf("startup produced %d profiles, want 2", len(body.Connections))
	}
	appProfile, reports := body.Connections[0], body.Connections[1]
	if appProfile.Name != "App" || appProfile.Dialect != "mysql" || appProfile.Port != 3306 || appProfile.TLSMode != "verify_full" || reports.Name != "Reports" || reports.Dialect != "mariadb" || reports.Port != 3307 {
		t.Fatal("unexpected provisioned connection settings")
	}
	for _, profile := range body.Connections {
		if !profile.ReadOnly || profile.CanWrite || !profile.HasSavedPassword {
			t.Fatal("provisioned profile must be read-only and use a saved password")
		}
	}
	viewer, err := application.authSvc.CreateUser(ctx, "local-viewer", "Viewer", storage.RoleViewer, "test-only-viewer-password")
	if err != nil {
		t.Fatal(err)
	}
	if profiles, err := application.connSvc.ListForActor(ctx, viewer); err != nil || len(profiles) != 0 {
		t.Fatalf("ungranted viewer got %d profiles, err %v", len(profiles), err)
	}

	if err := application.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	// A missing mounted password for a previously saved profile does not replace its encrypted credential.
	if err := os.Remove(filepath.Join(filepath.Dir(cfg.ConnectionProfilesFile), "app_password")); err != nil {
		t.Fatal(err)
	}
	restarted, err := New(ctx, cfg, logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Shutdown(ctx)
	profiles, err := restarted.connSvc.ListForActor(ctx, admin.User)
	if err != nil || len(profiles) != 2 || profiles[0].ID != appProfile.ID || profiles[1].ID != reports.ID {
		t.Fatalf("restart did not retain the two saved profile IDs, err %v", err)
	}
	for i, want := range []string{"test-only-app-password", "test-only-reports-password"} {
		target, err := restarted.connSvc.ResolveDialTarget(ctx, admin.User, profiles[i].ID)
		if err != nil || target.Password != want {
			t.Fatalf("profile %d did not recover its saved password, err %v", i+1, err)
		}
	}
}

func TestProvisionFailureLeavesNoPartialProfiles(t *testing.T) {
	ctx := context.Background()
	cfg := provisionTestConfig(t)
	cfg.AllowedDBPorts = []int{3306}
	logger := observability.NewLogger("error", "json", io.Discard)
	application, err := New(ctx, cfg, logger, nil)
	if application != nil {
		_ = application.Shutdown(ctx)
	}
	if !errors.Is(err, policy.ErrPortNotAllowed) {
		t.Fatalf("provisioning disallowed port returned %v", err)
	}
	cfg.ConnectionProfilesFile = ""
	application, err = New(ctx, cfg, logger, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer application.Shutdown(ctx)
	profiles, err := storage.NewRepository(application.store).ListConnectionProfiles(ctx)
	if err != nil || len(profiles) != 0 {
		t.Fatalf("failed provisioning left %d profiles, err %v", len(profiles), err)
	}
}

func provisionTestConfig(t *testing.T) config.Config {
	t.Helper()
	dir := t.TempDir()
	for file, data := range map[string]string{
		"profiles.json":    provisionTestManifest,
		"app_password":     "test-only-app-password\n",
		"reports_password": "test-only-reports-password\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	env := map[string]string{
		"APP_DATA_DIR":                 t.TempDir(),
		"APP_CONNECTION_PROFILES_FILE": filepath.Join(dir, "profiles.json"),
		"APP_ALLOWED_DB_HOSTS":         "192.0.2.10,192.0.2.11",
		"APP_BOOTSTRAP_SECRET":         "test-only-bootstrap-secret",
		"APP_SECURE_COOKIES":           "false",
	}
	cfg, err := config.LoadFromLookup(func(key string) (string, bool) {
		value, ok := env[key]
		return value, ok
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg.MasterKey = []byte("0123456789abcdef0123456789abcdef")
	return cfg
}
