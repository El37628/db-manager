package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/auth"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/gin-gonic/gin"
)

func TestAuthMiddlewareDoesNotMutateCookiesOnStaleOrRejectedRequests(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	store, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	repo := storage.NewRepository(store)
	service, err := auth.NewService(auth.ServiceOptions{
		Repo: repo, BootstrapSecret: testBootstrapSecret, SessionTTL: time.Hour, SessionIdleTTL: time.Hour,
		Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	initial, err := service.Bootstrap(ctx, testBootstrapSecret, "admin", "Admin", "very-strong-pass-123", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(45 * time.Minute)
	policy := CookiePolicy{Secure: true, MaxAgeSecs: 3600}
	router := gin.New()
	router.Use(RequireAuth(service, policy))
	router.POST("/write", func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	makeRequest := func(csrf string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/write", nil)
		request.AddCookie(&http.Cookie{Name: policy.sessionCookieName(), Value: initial.SessionToken})
		request.AddCookie(&http.Cookie{Name: policy.csrfCookieName(), Value: initial.CSRFToken})
		request.Header.Set(HeaderCSRFToken, csrf)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}

	invalid := makeRequest("incorrect-csrf-token")
	if invalid.Code != http.StatusForbidden || len(invalid.Result().Cookies()) != 0 {
		t.Fatalf("invalid CSRF changed cookies or status: %d %v", invalid.Code, invalid.Header())
	}
	valid := makeRequest(initial.CSRFToken)
	cookies := valid.Result().Cookies()
	if valid.Code != http.StatusNoContent || len(cookies) != 2 {
		t.Fatalf("valid rotating request: %d, %d cookies", valid.Code, len(cookies))
	}
	for _, cookie := range cookies {
		if !cookie.Secure || cookie.MaxAge != 900 {
			t.Errorf("rotated cookie %q attributes do not match 15m remaining", cookie.Name)
		}
	}
	stale := makeRequest(initial.CSRFToken)
	if stale.Code != http.StatusUnauthorized || len(stale.Result().Cookies()) != 0 {
		t.Fatalf("stale request changed replacement cookies or status: %d %v", stale.Code, stale.Header())
	}
}
