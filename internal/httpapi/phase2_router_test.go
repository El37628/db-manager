package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/db-manager/db-manager/internal/audit"
	"github.com/db-manager/db-manager/internal/auth"
	"github.com/db-manager/db-manager/internal/connections"
	"github.com/db-manager/db-manager/internal/observability"
	"github.com/db-manager/db-manager/internal/policy"
	"github.com/db-manager/db-manager/internal/schema"
	"github.com/db-manager/db-manager/internal/storage"
)

const (
	testBootstrapSecret = "phase2-router-bootstrap-secret"
	testMasterKeyStr    = "0123456789abcdef0123456789abcdef"
)

func setupPhase2Router(t *testing.T, secureCookies bool) (http.Handler, *storage.Repository, *bytes.Buffer) {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()

	store, err := storage.Open(ctx, dataDir)
	if err != nil {
		t.Fatalf("storage.Open failed: %v", err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})
	repo := storage.NewRepository(store)

	var logBuf bytes.Buffer
	logger := observability.NewLogger("debug", "json", &logBuf)

	authSvc, err := auth.NewService(auth.ServiceOptions{
		Repo:             repo,
		BootstrapSecret:  testBootstrapSecret,
		SessionTTL:       12 * time.Hour,
		SessionIdleTTL:   2 * time.Hour,
		LoginMaxFailures: 5,
	})
	if err != nil {
		t.Fatalf("auth.NewService failed: %v", err)
	}

	netPol, err := policy.NewNetworkPolicy(policy.NetworkPolicyOptions{
		AllowedCIDRs: []string{"192.0.2.0/24"},
		AllowedPorts: []int{3306},
	})
	if err != nil {
		t.Fatalf("policy.NewNetworkPolicy failed: %v", err)
	}

	connSvc, err := connections.NewService(connections.ServiceOptions{
		Repo:      repo,
		NetPolicy: netPol,
		MasterKey: []byte(testMasterKeyStr),
		DataDir:   dataDir,
	})
	if err != nil {
		t.Fatalf("connections.NewService failed: %v", err)
	}

	poolReg := connections.NewPoolRegistry(connections.PoolRegistryOptions{
		Service:       connSvc,
		NetPolicy:     netPol,
		MaxPerProfile: 2,
		MaxGlobal:     4,
		IdleTTL:       time.Minute,
	})
	t.Cleanup(poolReg.CloseAll)

	schemaSvc := schema.NewService(poolReg, time.Minute, nil)
	auditRec := audit.NewRecorder(repo, logger)

	staticFS := fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><html><body><div id="root"></div></body></html>`)},
	}

	r, err := NewRouter(RouterOptions{
		Logger:             logger,
		ReadyChecker:       store,
		StaticFS:           staticFS,
		Version:            "0.2.0-test",
		MaxBodyBytes:       1 << 20,
		AuthService:        authSvc,
		ConnectionsService: connSvc,
		PoolRegistry:       poolReg,
		SchemaService:      schemaSvc,
		AuditRecorder:      auditRec,
		CookiePolicy: CookiePolicy{
			Secure:     secureCookies,
			MaxAgeSecs: 3600,
		},
		RateLimiter: auth.NewIPRateLimiter(100, 100, nil),
	})
	if err != nil {
		t.Fatalf("NewRouter failed: %v", err)
	}
	return r, repo, &logBuf
}

func doJSONReq(t *testing.T, handler http.Handler, method, path string, body any, cookies []*http.Cookie, csrfHeader string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatalf("encode JSON body: %v", err)
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	req.RemoteAddr = "127.0.0.1:41234"
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if csrfHeader != "" {
		req.Header.Set(HeaderCSRFToken, csrfHeader)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func findCookie(cookies []*http.Cookie, name string) *http.Cookie {
	for _, c := range cookies {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func TestPhase2RouterAuthCSRFRBACAndSecretRedaction(t *testing.T) {
	r, _, logBuf := setupPhase2Router(t, false)

	// 1. Unauthenticated requests to protected routes return 401.
	unauth := doJSONReq(t, r, http.MethodGet, "/api/v1/connections", nil, nil, "")
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET /connections status = %d, want 401", unauth.Code)
	}

	// 2. Fetch pre-auth CSRF cookie & token.
	csrfRec := doJSONReq(t, r, http.MethodGet, "/api/v1/auth/csrf", nil, nil, "")
	if csrfRec.Code != http.StatusOK {
		t.Fatalf("GET /auth/csrf status = %d, want 200", csrfRec.Code)
	}
	csrfCookie := findCookie(csrfRec.Result().Cookies(), "dbm_csrf")
	if csrfCookie == nil || csrfCookie.Value == "" {
		t.Fatalf("expected dbm_csrf cookie, got %+v", csrfRec.Result().Cookies())
	}

	// 3. POST /setup without X-CSRF-Token returns 403.
	badSetup := doJSONReq(t, r, http.MethodPost, "/api/v1/setup", map[string]any{
		"bootstrap_secret": testBootstrapSecret,
		"username":         "admin",
		"display_name":     "Admin",
		"password":         "very-strong-admin-pw",
	}, []*http.Cookie{csrfCookie}, "")
	if badSetup.Code != http.StatusForbidden {
		t.Fatalf("POST /setup without CSRF header status = %d, want 403", badSetup.Code)
	}

	// 4. Valid POST /setup succeeds and sets session cookies.
	setupRec := doJSONReq(t, r, http.MethodPost, "/api/v1/setup", map[string]any{
		"bootstrap_secret": testBootstrapSecret,
		"username":         "admin",
		"display_name":     "Admin",
		"password":         "very-strong-admin-pw",
	}, []*http.Cookie{csrfCookie}, csrfCookie.Value)
	if setupRec.Code != http.StatusCreated {
		t.Fatalf("POST /setup status = %d body=%s", setupRec.Code, setupRec.Body.String())
	}
	adminSess := findCookie(setupRec.Result().Cookies(), "dbm_session")
	adminCSRF := findCookie(setupRec.Result().Cookies(), "dbm_csrf")
	if adminSess == nil || adminCSRF == nil {
		t.Fatal("missing session or CSRF cookie after setup")
	}
	adminCookies := []*http.Cookie{adminSess, adminCSRF}

	// 5. Authenticated state-changing requests without CSRF header fail 403.
	noCSRFConn := doJSONReq(t, r, http.MethodPost, "/api/v1/connections", map[string]any{
		"name":     "ro-mysql",
		"dialect":  "mysql",
		"host":     "192.0.2.10",
		"port":     3306,
		"tls_mode": "verify_full",
		"username": "dbm_viewer",
		"password": "super-secret-db-pass-987",
		"read_only": true,
	}, adminCookies, "mismatched-token-000000000000")
	if noCSRFConn.Code != http.StatusForbidden {
		t.Fatalf("POST /connections mismatched CSRF status = %d, want 403", noCSRFConn.Code)
	}

	// 6. Admin creates encrypted profile; response must never contain DB password.
	createConn := doJSONReq(t, r, http.MethodPost, "/api/v1/connections", map[string]any{
		"name":             "ro-mysql",
		"dialect":          "mysql",
		"host":             "192.0.2.10",
		"port":             3306,
		"default_database": "dbmanager_sandbox",
		"tls_mode":         "verify_full",
		"username":         "dbm_viewer",
		"password":         "super-secret-db-pass-987",
		"read_only":        true,
	}, adminCookies, adminCSRF.Value)
	if createConn.Code != http.StatusCreated {
		t.Fatalf("POST /connections status = %d body=%s", createConn.Code, createConn.Body.String())
	}
	if strings.Contains(createConn.Body.String(), "super-secret-db-pass-987") {
		t.Fatal("POST /connections leaked saved DB password in JSON response")
	}
	var connResp struct {
		Connection connections.ProfileView `json:"connection"`
	}
	if err := json.Unmarshal(createConn.Body.Bytes(), &connResp); err != nil {
		t.Fatalf("decode created connection: %v", err)
	}
	connID := connResp.Connection.ID

	// 7. Admin creates viewer user.
	createViewer := doJSONReq(t, r, http.MethodPost, "/api/v1/users", map[string]any{
		"username":     "viewer1",
		"display_name": "Viewer User",
		"role":         "viewer",
		"password":     "viewer-strong-pass-123",
	}, adminCookies, adminCSRF.Value)
	if createViewer.Code != http.StatusCreated {
		t.Fatalf("POST /users status = %d body=%s", createViewer.Code, createViewer.Body.String())
	}
	var viewerResp struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := json.Unmarshal(createViewer.Body.Bytes(), &viewerResp); err != nil {
		t.Fatalf("decode viewer user: %v", err)
	}
	viewerID := viewerResp.User.ID

	// 8. Viewer logs in -> CSRF check on login + empty connection list before grant + 403 on admin endpoints.
	vCSRFRec := doJSONReq(t, r, http.MethodGet, "/api/v1/auth/csrf", nil, nil, "")
	vCSRFCookie := findCookie(vCSRFRec.Result().Cookies(), "dbm_csrf")
	badLogin := doJSONReq(t, r, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "viewer1",
		"password": "viewer-strong-pass-123",
	}, []*http.Cookie{vCSRFCookie}, "")
	if badLogin.Code != http.StatusForbidden {
		t.Fatalf("POST /auth/login without CSRF header status = %d, want 403", badLogin.Code)
	}

	loginRec := doJSONReq(t, r, http.MethodPost, "/api/v1/auth/login", map[string]any{
		"username": "viewer1",
		"password": "viewer-strong-pass-123",
	}, []*http.Cookie{vCSRFCookie}, vCSRFCookie.Value)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("viewer login status = %d body=%s", loginRec.Code, loginRec.Body.String())
	}
	vSess := findCookie(loginRec.Result().Cookies(), "dbm_session")
	vCSRF := findCookie(loginRec.Result().Cookies(), "dbm_csrf")
	viewerCookies := []*http.Cookie{vSess, vCSRF}

	listBefore := doJSONReq(t, r, http.MethodGet, "/api/v1/connections", nil, viewerCookies, "")
	if listBefore.Code != http.StatusOK || !strings.Contains(listBefore.Body.String(), `"connections":[]`) {
		t.Fatalf("expected empty connection list for ungranted viewer, got status=%d body=%s", listBefore.Code, listBefore.Body.String())
	}
	getDenied := doJSONReq(t, r, http.MethodGet, "/api/v1/connections/"+connID, nil, viewerCookies, "")
	if getDenied.Code != http.StatusForbidden {
		t.Fatalf("ungranted viewer GET /connections/:id status = %d, want 403", getDenied.Code)
	}
	usersDenied := doJSONReq(t, r, http.MethodGet, "/api/v1/users", nil, viewerCookies, "")
	if usersDenied.Code != http.StatusForbidden {
		t.Fatalf("viewer GET /users status = %d, want 403", usersDenied.Code)
	}

	// 9. Admin grants viewer access; viewer sees profile but still cannot PATCH/DELETE.
	grantRec := doJSONReq(t, r, http.MethodPost, "/api/v1/connections/"+connID+"/grants", map[string]any{
		"user_id":      viewerID,
		"access_level": "viewer",
		"allow_write":  false,
	}, adminCookies, adminCSRF.Value)
	if grantRec.Code != http.StatusOK {
		t.Fatalf("POST /grants status = %d body=%s", grantRec.Code, grantRec.Body.String())
	}

	listAfter := doJSONReq(t, r, http.MethodGet, "/api/v1/connections", nil, viewerCookies, "")
	if listAfter.Code != http.StatusOK || !strings.Contains(listAfter.Body.String(), `"ro-mysql"`) {
		t.Fatalf("granted viewer GET /connections got status=%d body=%s", listAfter.Code, listAfter.Body.String())
	}
	if strings.Contains(listAfter.Body.String(), "super-secret-db-pass-987") {
		t.Fatal("GET /connections leaked DB password")
	}
	patchDenied := doJSONReq(t, r, http.MethodPatch, "/api/v1/connections/"+connID, map[string]any{"name": "pwned"}, viewerCookies, vCSRF.Value)
	if patchDenied.Code != http.StatusForbidden {
		t.Fatalf("viewer PATCH /connections/:id status = %d, want 403", patchDenied.Code)
	}
	delDenied := doJSONReq(t, r, http.MethodDelete, "/api/v1/connections/"+connID, nil, viewerCookies, vCSRF.Value)
	if delDenied.Code != http.StatusForbidden {
		t.Fatalf("viewer DELETE /connections/:id status = %d, want 403", delDenied.Code)
	}

	// 10. Logout CSRF check and session revocation.
	badLogout := doJSONReq(t, r, http.MethodPost, "/api/v1/auth/logout", nil, viewerCookies, "")
	if badLogout.Code != http.StatusForbidden {
		t.Fatalf("POST /auth/logout without CSRF status = %d, want 403", badLogout.Code)
	}
	okLogout := doJSONReq(t, r, http.MethodPost, "/api/v1/auth/logout", nil, viewerCookies, vCSRF.Value)
	if okLogout.Code != http.StatusOK {
		t.Fatalf("POST /auth/logout status = %d, want 200", okLogout.Code)
	}
	afterLogout := doJSONReq(t, r, http.MethodGet, "/api/v1/auth/me", nil, viewerCookies, "")
	if afterLogout.Code != http.StatusUnauthorized {
		t.Fatalf("GET /auth/me after logout status = %d, want 401", afterLogout.Code)
	}

	// 11. Audit log captured metadata events without any secret leakage in responses or logs.
	auditRec := doJSONReq(t, r, http.MethodGet, "/api/v1/audit?limit=20", nil, adminCookies, "")
	if auditRec.Code != http.StatusOK {
		t.Fatalf("GET /audit status = %d body=%s", auditRec.Code, auditRec.Body.String())
	}
	auditBody := auditRec.Body.String()
	for _, cat := range []string{"auth.setup", "connections.create", "connections.grant"} {
		if !strings.Contains(auditBody, cat) {
			t.Fatalf("expected audit category %q in %s", cat, auditBody)
		}
	}

	// Admin PATCH/DELETE CSRF negative check then cleanup.
	badDel := doJSONReq(t, r, http.MethodDelete, "/api/v1/connections/"+connID, nil, adminCookies, "")
	if badDel.Code != http.StatusForbidden {
		t.Fatalf("admin DELETE /connections/:id without CSRF status = %d, want 403", badDel.Code)
	}

	logs := logBuf.String()
	for _, secret := range []string{"super-secret-db-pass-987", testBootstrapSecret, testMasterKeyStr, "very-strong-admin-pw", "viewer-strong-pass-123"} {
		if strings.Contains(logs, secret) {
			t.Fatalf("structured log leaked sensitive material %q", secret)
		}
	}
}

func TestPhase2RouterHostSecureCookies(t *testing.T) {
	r, _, _ := setupPhase2Router(t, true)

	csrfRec := doJSONReq(t, r, http.MethodGet, "/api/v1/auth/csrf", nil, nil, "")
	csrfCookie := findCookie(csrfRec.Result().Cookies(), "__Host-dbm_csrf")
	if csrfCookie == nil || !csrfCookie.Secure || csrfCookie.Path != "/" {
		t.Fatalf("expected __Host-dbm_csrf Secure cookie at Path=/, got %+v", csrfCookie)
	}

	setupRec := doJSONReq(t, r, http.MethodPost, "/api/v1/setup", map[string]any{
		"bootstrap_secret": testBootstrapSecret,
		"username":         "admin",
		"display_name":     "Admin",
		"password":         "very-strong-admin-pw",
	}, []*http.Cookie{csrfCookie}, csrfCookie.Value)
	if setupRec.Code != http.StatusCreated {
		t.Fatalf("POST /setup status = %d body=%s", setupRec.Code, setupRec.Body.String())
	}
	sessCookie := findCookie(setupRec.Result().Cookies(), "__Host-dbm_session")
	if sessCookie == nil || !sessCookie.HttpOnly || !sessCookie.Secure || sessCookie.Path != "/" || sessCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected __Host-dbm_session attributes: %+v", sessCookie)
	}
}
