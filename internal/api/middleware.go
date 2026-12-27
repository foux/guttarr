package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/foux/guttarr/internal/auth"
)

type ctxKey string

const (
	ctxUserKey    ctxKey = "guttarr_user"
	ctxSessionKey ctxKey = "guttarr_session"
	ctxReqMetaKey ctxKey = "guttarr_req_meta"
)

type requestMeta struct {
	UserAgent string
	RemoteIP  string
	Scheme    string
	Host      string
}

func (s *Server) authContextMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		meta := requestMeta{
			UserAgent: r.UserAgent(),
			RemoteIP:  r.RemoteAddr,
			Scheme:    scheme,
			Host:      r.Host,
		}
		ctx := context.WithValue(r.Context(), ctxReqMetaKey, meta)

		// 1. Check X-Api-Key header.
		if apiKey := strings.TrimSpace(r.Header.Get("X-Api-Key")); apiKey != "" {
			if user, err := s.auth.AuthenticateAPIKey(ctx, apiKey); err == nil {
				ctx = context.WithValue(ctx, ctxUserKey, user)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}

		// 2. Check session cookie.
		if cookie, err := r.Cookie(auth.SessionCookieName); err == nil && cookie.Value != "" {
			if user, sess, err := s.auth.AuthenticateSession(ctx, cookie.Value); err == nil {
				ctx = context.WithValue(ctx, ctxUserKey, user)
				ctx = context.WithValue(ctx, ctxSessionKey, sess)
			}
		}

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func userFromContext(ctx context.Context) *auth.User {
	u, _ := ctx.Value(ctxUserKey).(*auth.User)
	return u
}

func sessionFromContext(ctx context.Context) *auth.Session {
	s, _ := ctx.Value(ctxSessionKey).(*auth.Session)
	return s
}

func metaFromContext(ctx context.Context) requestMeta {
	m, _ := ctx.Value(ctxReqMetaKey).(requestMeta)
	return m
}

func requireAuth(ctx context.Context) (*auth.User, error) {
	u := userFromContext(ctx)
	if u == nil {
		return nil, huma.Error401Unauthorized("authentication required")
	}
	return u, nil
}

func requireAdmin(ctx context.Context) (*auth.User, error) {
	u, err := requireAuth(ctx)
	if err != nil {
		return nil, err
	}
	if u.Role != "admin" {
		return nil, huma.Error403Forbidden("admin privileges required")
	}
	return u, nil
}

func (s *Server) redirectURIForContext(ctx context.Context) string {
	if s.publicURL != "" {
		return s.publicURL + "/api/v1/auth/oidc/callback"
	}
	meta := metaFromContext(ctx)
	if meta.Host != "" {
		return meta.Scheme + "://" + meta.Host + "/api/v1/auth/oidc/callback"
	}
	return "/api/v1/auth/oidc/callback"
}

func (s *Server) redirectURIForRequest(r *http.Request) string {
	if s.publicURL != "" {
		return s.publicURL + "/api/v1/auth/oidc/callback"
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	return scheme + "://" + r.Host + "/api/v1/auth/oidc/callback"
}

func buildSessionCookie(token string, secure bool, maxAgeSeconds int) http.Cookie {
	return http.Cookie{
		Name:     auth.SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   maxAgeSeconds,
	}
}
