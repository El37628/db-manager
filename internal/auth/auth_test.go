package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/db-manager/db-manager/internal/storage"
)

func openTestAuthService(t *testing.T, nowFn func() time.Time, secret string, sessionTTL, idleTTL time.Duration, maxFailures int) (*Service, *storage.Store) {
	t.Helper()
	ctx := context.Background()
	store, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("storage.Open failed: %v", err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})
	svc, err := NewService(ServiceOptions{
		Repo:             storage.NewRepository(store),
		BootstrapSecret:  secret,
		SessionTTL:       sessionTTL,
		SessionIdleTTL:   idleTTL,
		LoginMaxFailures: maxFailures,
		Now:              nowFn,
	})
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}
	return svc, store
}

func TestPasswordPolicyAndArgon2id(t *testing.T) {
	if err := ValidatePasswordPolicy("short"); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("short password got err=%v, want ErrWeakPassword", err)
	}
	if err := ValidatePasswordPolicy(strings.Repeat("a", 129)); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("129-byte password got err=%v, want ErrWeakPassword", err)
	}
	if err := ValidatePasswordPolicy(strings.Repeat("é", 11)); !errors.Is(err, ErrWeakPassword) {
		t.Fatalf("11-rune multibyte password got err=%v, want ErrWeakPassword", err)
	}
	if err := ValidatePasswordPolicy(strings.Repeat("é", 12)); err != nil {
		t.Fatalf("12-rune valid password got err=%v", err)
	}

	hash, err := HashPassword("correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=") {
		t.Fatalf("unexpected hash format: %q", hash)
	}
	ok, err := VerifyPassword("correct-horse-battery-staple", hash)
	if err != nil || !ok {
		t.Fatalf("VerifyPassword valid password got ok=%v err=%v, want true/nil", ok, err)
	}
	ok, err = VerifyPassword("wrong-horse-battery-staple", hash)
	if err != nil || ok {
		t.Fatalf("VerifyPassword wrong password got ok=%v err=%v, want false/nil", ok, err)
	}
	if _, err := VerifyPassword("anything-long-enough", "bad-hash"); !errors.Is(err, ErrInvalidHashFormat) {
		t.Fatalf("malformed hash got err=%v, want ErrInvalidHashFormat", err)
	}
	DummyVerify("correct-horse-battery-staple")
}

func TestBootstrapAndLoginLifecycle(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	disabledSvc, _ := openTestAuthService(t, clock, "", 12*time.Hour, 2*time.Hour, 3)
	if _, err := disabledSvc.Bootstrap(ctx, "any", "admin", "Admin", "very-strong-pass-123", "127.0.0.1", "test"); !errors.Is(err, ErrBootstrapDisabled) {
		t.Fatalf("empty secret service got err=%v, want ErrBootstrapDisabled", err)
	}

	svc, _ := openTestAuthService(t, clock, "bootstrap-secret-123", 12*time.Hour, 2*time.Hour, 3)
	booted, err := svc.IsBootstrapped(ctx)
	if err != nil || booted {
		t.Fatalf("initial IsBootstrapped got booted=%v err=%v", booted, err)
	}

	if _, err := svc.Bootstrap(ctx, "wrong-secret", "admin", "Admin", "very-strong-pass-123", "127.0.0.1", "test"); !errors.Is(err, ErrInvalidBootstrapSecret) {
		t.Fatalf("wrong bootstrap secret got err=%v, want ErrInvalidBootstrapSecret", err)
	}

	res, err := svc.Bootstrap(ctx, "bootstrap-secret-123", "admin", "System Admin", "very-strong-pass-123", "127.0.0.1", "test-agent")
	if err != nil {
		t.Fatalf("Bootstrap failed: %v", err)
	}
	if res.User.Role != storage.RoleAdmin || res.SessionToken == "" || res.CSRFToken == "" {
		t.Fatalf("unexpected Bootstrap result: %+v", res)
	}

	booted, err = svc.IsBootstrapped(ctx)
	if err != nil || !booted {
		t.Fatalf("post-bootstrap IsBootstrapped got booted=%v err=%v", booted, err)
	}
	if _, err := svc.Bootstrap(ctx, "bootstrap-secret-123", "admin2", "Admin2", "very-strong-pass-123", "127.0.0.1", "test"); !errors.Is(err, ErrAlreadyBootstrapped) {
		t.Fatalf("second Bootstrap got err=%v, want ErrAlreadyBootstrapped", err)
	}

	// Failed logins trigger rate limit after 3 failures.
	for i := 0; i < 3; i++ {
		if _, err := svc.Login(ctx, "admin", "wrong-password-123", "127.0.0.1", "test"); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("attempt %d got err=%v, want ErrInvalidCredentials", i+1, err)
		}
	}
	if _, err := svc.Login(ctx, "admin", "very-strong-pass-123", "127.0.0.1", "test"); !errors.Is(err, ErrRateLimited) {
		t.Fatalf("4th login attempt got err=%v, want ErrRateLimited", err)
	}

	// Different client IP succeeds and resets username bucket.
	loginRes, err := svc.Login(ctx, "admin", "very-strong-pass-123", "127.0.0.2", "test")
	if err != nil {
		t.Fatalf("valid Login from second IP failed: %v", err)
	}
	if loginRes.SessionToken == "" || loginRes.User.ID != res.User.ID {
		t.Fatalf("unexpected Login result: %+v", loginRes)
	}

	// Deactivating a user revokes active sessions and blocks subsequent logins.
	viewer, err := svc.CreateUser(ctx, "viewer1", "Viewer One", storage.RoleViewer, "viewer-strong-pass-123")
	if err != nil {
		t.Fatalf("CreateUser failed: %v", err)
	}
	viewerSess, err := svc.Login(ctx, "viewer1", "viewer-strong-pass-123", "127.0.0.3", "test")
	if err != nil {
		t.Fatalf("viewer Login failed: %v", err)
	}
	if _, err := svc.UpdateUser(ctx, viewer.ID, "Viewer One", storage.RoleViewer, false); err != nil {
		t.Fatalf("UpdateUser deactivate failed: %v", err)
	}
	if _, err := svc.Authenticate(ctx, viewerSess.SessionToken); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("deactivated user session Authenticate got err=%v, want ErrUnauthenticated", err)
	}
	if _, err := svc.Login(ctx, "viewer1", "viewer-strong-pass-123", "127.0.0.3", "test"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("deactivated user Login got err=%v, want ErrInvalidCredentials", err)
	}
}

func TestSessionRotationIdleExpiryAndCSRF(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	svc, _ := openTestAuthService(t, clock, "bootstrap-secret-123", 4*time.Hour, 90*time.Minute, 5)
	bootRes, err := svc.Bootstrap(ctx, "bootstrap-secret-123", "admin", "Admin", "very-strong-pass-123", "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("Bootstrap failed: %v", err)
	}

	if !ValidatePreAuthCSRF(bootRes.CSRFToken, bootRes.CSRFToken) {
		t.Fatal("ValidatePreAuthCSRF rejected valid matching tokens")
	}
	if ValidatePreAuthCSRF("short", "short") || ValidatePreAuthCSRF(bootRes.CSRFToken, strings.Repeat("x", len(bootRes.CSRFToken))) {
		t.Fatal("ValidatePreAuthCSRF accepted invalid tokens")
	}

	authCtx, err := svc.Authenticate(ctx, bootRes.SessionToken)
	if err != nil {
		t.Fatalf("initial Authenticate failed: %v", err)
	}
	if authCtx.Rotated {
		t.Fatal("fresh session unexpectedly rotated")
	}
	if !ValidateCSRF(authCtx.Session, bootRes.CSRFToken, bootRes.CSRFToken) {
		t.Fatal("ValidateCSRF rejected valid token pair")
	}
	if ValidateCSRF(authCtx.Session, "wrong-"+bootRes.CSRFToken, "wrong-"+bootRes.CSRFToken) {
		t.Fatal("ValidateCSRF accepted token whose hash does not match session")
	}

	// Advance 35 minutes -> triggers token rotation.
	now = now.Add(35 * time.Minute)
	if _, err := svc.AuthenticateWithCSRF(ctx, bootRes.SessionToken, "invalid", bootRes.CSRFToken); !errors.Is(err, ErrInvalidCSRF) {
		t.Fatalf("invalid CSRF before rotation: %v", err)
	}
	rotCtx, err := svc.AuthenticateWithCSRF(ctx, bootRes.SessionToken, bootRes.CSRFToken, bootRes.CSRFToken)
	if err != nil {
		t.Fatalf("Authenticate at 35m failed: %v", err)
	}
	if !rotCtx.Rotated || rotCtx.RotatedSessionToken == "" || rotCtx.RotatedCSRFToken == "" {
		t.Fatalf("expected session rotation after 35m, got %+v", rotCtx)
	}
	if _, err := svc.Authenticate(ctx, bootRes.SessionToken); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("old rotated session token got err=%v, want ErrUnauthenticated", err)
	}
	if !rotCtx.Session.ExpiresAt.Equal(bootRes.Session.ExpiresAt) {
		t.Fatalf("rotation changed the original deadline from %s to %s", bootRes.Session.ExpiresAt, rotCtx.Session.ExpiresAt)
	}
	if !ValidateCSRF(rotCtx.Session, rotCtx.RotatedCSRFToken, rotCtx.RotatedCSRFToken) {
		t.Fatal("ValidateCSRF failed on rotated CSRF token")
	}
	if ValidateCSRF(rotCtx.Session, bootRes.CSRFToken, bootRes.CSRFToken) {
		t.Fatal("ValidateCSRF accepted stale CSRF token after rotation")
	}

	// Advance past idle TTL (91 minutes from last activity).
	now = now.Add(91 * time.Minute)
	if _, err := svc.Authenticate(ctx, rotCtx.RotatedSessionToken); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("idle expired session got err=%v, want ErrUnauthenticated", err)
	}

	// Verify LogoutAll invalidates newly issued session immediately.
	loginRes, err := svc.Login(ctx, "admin", "very-strong-pass-123", "127.0.0.1", "test")
	if err != nil {
		t.Fatalf("re-login failed: %v", err)
	}
	if err := svc.LogoutAll(ctx, loginRes.User.ID); err != nil {
		t.Fatalf("LogoutAll failed: %v", err)
	}
	if _, err := svc.Authenticate(ctx, loginRes.SessionToken); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("revoked session after LogoutAll got err=%v, want ErrUnauthenticated", err)
	}
}

func TestConcurrentBootstrapCreatesOneAdministratorAndSession(t *testing.T) {
	ctx := context.Background()
	svc, _ := openTestAuthService(t, nil, "bootstrap-secret-123", time.Hour, time.Hour, 5)
	type completion struct {
		auth AuthResult
		err  error
	}
	start := make(chan struct{})
	results := make(chan completion, 2)
	for _, name := range []string{"admin1", "admin2"} {
		go func(name string) {
			<-start
			result, err := svc.Bootstrap(ctx, "bootstrap-secret-123", name, name, "very-strong-pass-123", "127.0.0.1", "test")
			results <- completion{result, err}
		}(name)
	}
	close(start)
	var accepted, rejected int
	for range 2 {
		completed := <-results
		switch {
		case completed.err == nil:
			accepted++
			session, err := svc.Authenticate(ctx, completed.auth.SessionToken)
			if err != nil || session.User.ID != completed.auth.User.ID {
				t.Errorf("first user session was not created with the account: %v", err)
			}
		case errors.Is(completed.err, ErrAlreadyBootstrapped):
			rejected++
		default:
			t.Errorf("unexpected bootstrap error: %v", completed.err)
		}
	}
	count, err := svc.repo.CountUsers(ctx)
	if err != nil || count != 1 || accepted != 1 || rejected != 1 {
		t.Fatalf("accepted=%d rejected=%d users=%d err=%v", accepted, rejected, count, err)
	}
}

func TestSessionRotationCompareAndSwapAndAbsoluteExpiry(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	ctx := context.Background()
	svc, _ := openTestAuthService(t, func() time.Time { return now }, "bootstrap-secret-123", time.Hour, 2*time.Hour, 5)
	boot, err := svc.Bootstrap(ctx, "bootstrap-secret-123", "admin", "Admin", "very-strong-pass-123", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(45 * time.Minute)
	first, err := svc.Authenticate(ctx, boot.SessionToken)
	if err != nil || !first.Rotated {
		t.Fatalf("expected rotation: %v", err)
	}
	err = svc.repo.RotateSession(ctx, boot.Session.ID, boot.Session.TokenHash, HashToken("losing-session"), HashToken("losing-csrf"), now)
	if !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("stale compare-and-swap should fail: %v", err)
	}
	if _, err := svc.Authenticate(ctx, first.RotatedSessionToken); err != nil {
		t.Fatalf("winning replacement token was not preserved: %v", err)
	}
	legacy := first.Session
	legacy.ID = "legacy-session"
	legacy.TokenHash = HashToken("legacy-raw-token")
	legacy.ExpiresAt = boot.Session.ExpiresAt.Add(time.Hour)
	if err := svc.repo.CreateSession(ctx, legacy); err != nil {
		t.Fatal(err)
	}
	now = boot.Session.ExpiresAt
	if _, err := svc.Authenticate(ctx, first.RotatedSessionToken); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("token should expire exactly at its absolute deadline: %v", err)
	}
	if _, err := svc.Authenticate(ctx, "legacy-raw-token"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("previously extended token should expire at its original deadline: %v", err)
	}
	if _, err := svc.StreamActor(ctx, legacy); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("previously extended streaming session should expire at its original deadline: %v", err)
	}
}

func TestActiveSessionStillRotatesPeriodically(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, _ := openTestAuthService(t, func() time.Time { return now }, "bootstrap-secret-123", time.Hour, 15*time.Minute, 5)
	initial, err := svc.Bootstrap(ctx, "bootstrap-secret-123", "admin", "Admin", "very-strong-pass-123", "127.0.0.1", "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, elapsed := range []time.Duration{5, 10, 15, 20, 25} {
		now = initial.Session.CreatedAt.Add(elapsed * time.Minute)
		current, err := svc.Authenticate(ctx, initial.SessionToken)
		if err != nil || current.Rotated || !current.Session.LastSeenAt.Equal(now) ||
			!current.Session.RotatedAt.Equal(initial.Session.CreatedAt) {
			t.Fatalf("activity at %s should update idle time only: %v", elapsed*time.Minute, err)
		}
	}
	now = initial.Session.CreatedAt.Add(30 * time.Minute)
	rotated, err := svc.Authenticate(ctx, initial.SessionToken)
	if err != nil || !rotated.Rotated || !rotated.Session.RotatedAt.Equal(now) {
		t.Fatalf("continuously active session did not rotate at 30m: %v", err)
	}
	now = now.Add(5 * time.Minute)
	current, err := svc.Authenticate(ctx, rotated.RotatedSessionToken)
	if err != nil || current.Rotated || !current.Session.RotatedAt.Equal(rotated.Session.RotatedAt) {
		t.Fatalf("valid replacement unexpectedly rotated again after 5m: %v", err)
	}
}
