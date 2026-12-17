package httpapi

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/db-manager/db-manager/internal/auth"
	"github.com/db-manager/db-manager/internal/storage"
	"github.com/gin-gonic/gin"
)

const (
	ContextKeyAuthUser    = "auth_user"
	ContextKeyAuthSession = "auth_session"
	contextKeyRotatedCSRF = "rotated_csrf"
	HeaderCSRFToken       = "X-CSRF-Token"

	secureSessionCookieName = "__Host-dbm_session"
	devSessionCookieName    = "dbm_session"
	secureCSRFCookieName    = "__Host-dbm_csrf"
	devCSRFCookieName       = "dbm_csrf"
)

// CookiePolicy controls __Host- Secure cookie behavior.
// TODO(security): secure=false is only for local 127.0.0.1 HTTP development and testing; HTTPS deployments must keep secure=true.
type CookiePolicy struct {
	Secure     bool
	MaxAgeSecs int
}

func (p CookiePolicy) sessionCookieName() string {
	if p.Secure {
		return secureSessionCookieName
	}
	return devSessionCookieName
}

func (p CookiePolicy) csrfCookieName() string {
	if p.Secure {
		return secureCSRFCookieName
	}
	return devCSRFCookieName
}

func (p CookiePolicy) setSessionCookies(c *gin.Context, sessionToken, csrfToken string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     p.sessionCookieName(),
		Value:    sessionToken,
		Path:     "/",
		MaxAge:   p.MaxAgeSecs,
		HttpOnly: true,
		Secure:   p.Secure,
		SameSite: http.SameSiteLaxMode,
	})
	p.setCSRFCookie(c, csrfToken)
}

func (p CookiePolicy) setCSRFCookie(c *gin.Context, csrfToken string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     p.csrfCookieName(),
		Value:    csrfToken,
		Path:     "/",
		MaxAge:   p.MaxAgeSecs,
		HttpOnly: false,
		Secure:   p.Secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (p CookiePolicy) clearSessionCookies(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     p.sessionCookieName(),
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   p.Secure,
		SameSite: http.SameSiteLaxMode,
	})
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     p.csrfCookieName(),
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: false,
		Secure:   p.Secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// RateLimitMiddleware applies per-IP request rate limiting across all API routes.
func RateLimitMiddleware(limiter *auth.IPRateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		if limiter != nil && !limiter.Allow(c.ClientIP()) {
			WriteError(c, http.StatusTooManyRequests, ErrRateLimited, "rate limit exceeded; wait briefly and retry")
			return
		}
		c.Next()
	}
}

// RequirePreAuthCSRF verifies double-submit CSRF tokens for unauthenticated POST setup/login endpoints.
func RequirePreAuthCSRF(cookies CookiePolicy) gin.HandlerFunc {
	return func(c *gin.Context) {
		headerToken := c.GetHeader(HeaderCSRFToken)
		cookieToken, err := c.Cookie(cookies.csrfCookieName())
		if err != nil || !auth.ValidatePreAuthCSRF(headerToken, cookieToken) {
			WriteError(c, http.StatusForbidden, ErrPermissionDenied, "invalid or missing CSRF token")
			return
		}
		c.Next()
	}
}

// RequireAuth authenticates server-side sessions and validates CSRF on state-changing HTTP methods.
func RequireAuth(authSvc *auth.Service, cookies CookiePolicy) gin.HandlerFunc {
	return func(c *gin.Context) {
		if authSvc == nil {
			WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "authentication service is not configured")
			return
		}
		rawToken, err := c.Cookie(cookies.sessionCookieName())
		if err != nil || rawToken == "" {
			WriteError(c, http.StatusUnauthorized, ErrUnauthorized, "authentication required")
			return
		}

		var authCtx auth.AuthContext
		if isStateChangingMethod(c.Request.Method) {
			headerToken := c.GetHeader(HeaderCSRFToken)
			cookieToken, _ := c.Cookie(cookies.csrfCookieName())
			authCtx, err = authSvc.AuthenticateWithCSRF(c.Request.Context(), rawToken, headerToken, cookieToken)
		} else {
			authCtx, err = authSvc.Authenticate(c.Request.Context(), rawToken)
		}
		if err != nil {
			switch {
			case errors.Is(err, auth.ErrInvalidCSRF):
				WriteError(c, http.StatusForbidden, ErrPermissionDenied, "invalid or missing CSRF token")
			case errors.Is(err, auth.ErrUnauthenticated):
				// A concurrent request may already have installed replacement cookies.
				WriteError(c, http.StatusUnauthorized, ErrUnauthorized, "session is invalid or expired")
			default:
				WriteError(c, http.StatusServiceUnavailable, ErrServiceUnavailable, "session validation is unavailable")
			}
			return
		}

		if strings.HasPrefix(authCtx.User.ID, storage.DatabaseSessionPrefix) && c.FullPath() != "/api/v1/auth/logout" {
			sessionCtx, active := authSvc.DatabaseSessionContext(authCtx.User.ID)
			if !active {
				WriteError(c, http.StatusUnauthorized, ErrUnauthorized, "session is invalid or expired")
				return
			}
			ctx, cancel := context.WithCancel(c.Request.Context())
			defer cancel()
			stop := context.AfterFunc(sessionCtx, cancel)
			defer stop()
			c.Request = c.Request.WithContext(ctx)
		}

		if authCtx.Rotated {
			remaining := authCtx.Session.ExpiresAt.Sub(authCtx.Session.LastSeenAt)
			rotationCookies := cookies
			rotationCookies.MaxAgeSecs = int((remaining + time.Second - 1) / time.Second)
			rotationCookies.setSessionCookies(c, authCtx.RotatedSessionToken, authCtx.RotatedCSRFToken)
			c.Set(contextKeyRotatedCSRF, authCtx.RotatedCSRFToken)
		}

		c.Set(ContextKeyAuthUser, authCtx.User)
		c.Set(ContextKeyAuthSession, authCtx.Session)
		c.Next()
	}
}

// RequireRole restricts an authenticated route to users carrying one of the permitted roles.
func RequireRole(roles ...storage.UserRole) gin.HandlerFunc {
	return func(c *gin.Context) {
		user, ok := currentAuthUser(c)
		if !ok {
			WriteError(c, http.StatusUnauthorized, ErrUnauthorized, "authentication required")
			return
		}
		if !slices.Contains(roles, user.Role) {
			WriteError(c, http.StatusForbidden, ErrPermissionDenied, "administrator role is required for this action")
			return
		}
		c.Next()
	}
}

func currentAuthUser(c *gin.Context) (storage.User, bool) {
	v, ok := c.Get(ContextKeyAuthUser)
	if !ok {
		return storage.User{}, false
	}
	u, ok := v.(storage.User)
	return u, ok
}

func isStateChangingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}
