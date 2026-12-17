package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/db-manager/db-manager/internal/observability"
	"github.com/gin-gonic/gin"
)

func TestClientIPRequiresTrustedProxy(t *testing.T) {
	router, err := NewRouter(RouterOptions{
		Logger:         observability.NewLogger("error", "json", io.Discard),
		TrustedProxies: []string{"192.0.2.10"},
	})
	if err != nil {
		t.Fatal(err)
	}
	router.GET("/test-client-ip", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
	for _, tc := range []struct{ peer, client string }{
		{"192.0.2.10", "198.51.100.5"},
		{"192.0.2.11", "192.0.2.11"},
	} {
		req := httptest.NewRequest(http.MethodGet, "/test-client-ip", nil)
		req.RemoteAddr = tc.peer + ":443"
		req.Header.Set("X-Forwarded-For", "203.0.113.9, 198.51.100.5")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != tc.client {
			t.Fatalf("client via %s = %d %q, want %s", tc.peer, rec.Code, rec.Body.String(), tc.client)
		}
	}
}

type stubReadyChecker struct {
	err error
}

func (s stubReadyChecker) Ping(context.Context) error {
	return s.err
}

func newTestRouter(t *testing.T, readyErr error) http.Handler {
	t.Helper()
	staticFS := fstest.MapFS{
		"index.html": {
			Data: []byte(`<!doctype html><html lang="en"><head><title>DB Manager</title></head><body><div id="root"></div></body></html>`),
		},
		"assets/app-123.js": {
			Data: []byte(`console.log("ok");`),
		},
	}
	logger := observability.NewLogger("error", "json", io.Discard)
	r, err := NewRouter(RouterOptions{
		Logger:       logger,
		ReadyChecker: stubReadyChecker{err: readyErr},
		StaticFS:     staticFS,
		Version:      "0.1.0-test",
		MaxBodyBytes: 64,
	})
	if err != nil {
		t.Fatalf("NewRouter failed: %v", err)
	}
	return r
}

func TestHealthAndReadyEndpoints(t *testing.T) {
	r := newTestRouter(t, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	req.Header.Set("X-Request-ID", "test-req-42")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/health status = %d, want 200", rec.Code)
	}
	if rec.Header().Get("X-Request-ID") != "test-req-42" {
		t.Fatalf("X-Request-ID = %q", rec.Header().Get("X-Request-ID"))
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
		t.Fatalf("unexpected CSP header: %q", csp)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing security headers: %v", rec.Header())
	}

	recReady := httptest.NewRecorder()
	r.ServeHTTP(recReady, httptest.NewRequest(http.MethodGet, "/api/v1/ready", nil))
	if recReady.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/ready status = %d, want 200", recReady.Code)
	}

	rDown := newTestRouter(t, errors.New("sqlite locked"))
	recDown := httptest.NewRecorder()
	rDown.ServeHTTP(recDown, httptest.NewRequest(http.MethodGet, "/api/v1/ready", nil))
	if recDown.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET /api/v1/ready down status = %d, want 503", recDown.Code)
	}
	var errPayload ErrorResponse
	if err := json.Unmarshal(recDown.Body.Bytes(), &errPayload); err != nil {
		t.Fatalf("invalid error JSON: %v", err)
	}
	if errPayload.Error.Code != ErrServiceUnavailable || errPayload.Error.RequestID == "" {
		t.Fatalf("unexpected error payload: %+v", errPayload)
	}
}

func TestAPINotFoundNeverFallsBackToSPA(t *testing.T) {
	r := newTestRouter(t, nil)

	for _, path := range []string{"/api", "/api/v1/missing", "/api/v1/connections"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("GET %s status = %d, want 404", path, rec.Code)
		}
		ctype := rec.Header().Get("Content-Type")
		if !strings.Contains(ctype, "application/json") {
			t.Fatalf("GET %s Content-Type = %q, want JSON", path, ctype)
		}
		if strings.Contains(rec.Body.String(), "<html") {
			t.Fatalf("GET %s returned HTML fallback on API path", path)
		}
	}
}

func TestMethodAllowlistAndBodyLimit(t *testing.T) {
	r := newTestRouter(t, nil)

	recTrace := httptest.NewRecorder()
	r.ServeHTTP(recTrace, httptest.NewRequest(http.MethodTrace, "/api/v1/health", nil))
	if recTrace.Code != http.StatusMethodNotAllowed {
		t.Fatalf("TRACE status = %d, want 405", recTrace.Code)
	}

	largeBody := strings.NewReader(strings.Repeat("x", 128))
	reqLarge := httptest.NewRequest(http.MethodPost, "/api/v1/unknown", largeBody)
	recLarge := httptest.NewRecorder()
	r.ServeHTTP(recLarge, reqLarge)
	if recLarge.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status = %d, want 413", recLarge.Code)
	}
}

func TestSPARoutingAndStaticAssets(t *testing.T) {
	r := newTestRouter(t, nil)

	for _, route := range []string{"/", "/connections", "/sql", "/settings"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, route, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("SPA route %s status = %d, want 200", route, rec.Code)
		}
		if !strings.Contains(rec.Body.String(), "<title>DB Manager</title>") {
			t.Fatalf("SPA route %s did not return index.html", route)
		}
	}

	recAsset := httptest.NewRecorder()
	r.ServeHTTP(recAsset, httptest.NewRequest(http.MethodGet, "/assets/app-123.js", nil))
	if recAsset.Code != http.StatusOK {
		t.Fatalf("asset status = %d, want 200", recAsset.Code)
	}
	if !strings.Contains(recAsset.Header().Get("Cache-Control"), "immutable") {
		t.Fatalf("expected immutable cache header on /assets/*, got %q", recAsset.Header().Get("Cache-Control"))
	}

	recMissingAsset := httptest.NewRecorder()
	r.ServeHTTP(recMissingAsset, httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil))
	if recMissingAsset.Code != http.StatusNotFound {
		t.Fatalf("missing asset status = %d, want 404", recMissingAsset.Code)
	}
}
