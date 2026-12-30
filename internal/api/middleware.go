package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/auth"
)

type ctxKey string

const (
	ctxUserKey    ctxKey = "guttarr_user"
	ctxSessionKey ctxKey = "guttarr_session"
	ctxReqMetaKey ctxKey = "guttarr_req_meta"

	defaultMaxRequestBodyBytes = 1 << 20  // 1 MiB default JSON payload limit
	importCBLMaxBodyBytes      = 10 << 20 // 10 MiB limit for large .cbl XML reading lists

	csrfHeaderName = "X-Guttarr-Request"
	cspPolicy      = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' https: http: data:; font-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"
)

type requestMeta struct {
	UserAgent    string
	RemoteIP     string
	Scheme       string
	Host         string
	SessionToken string
	AuthMethod   string // "api_key" | "session" | ""
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", cspPolicy)
		next.ServeHTTP(w, r)
	})
}

func writeJSONError(w http.ResponseWriter, status int, title, detail string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"title":"` + title + `","status":` + httpStatusTextInt(status) + `,"detail":"` + detail + `"}`))
}

func httpStatusTextInt(status int) string {
	switch status {
	case http.StatusUnauthorized:
		return "401"
	case http.StatusForbidden:
		return "403"
	default:
		return "500"
	}
}

func protectOpenAPIMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if p == "/docs" || strings.HasPrefix(p, "/docs/") {
			http.NotFound(w, r)
			return
		}
		if strings.HasPrefix(p, "/openapi") || p == "/schemas" || strings.HasPrefix(p, "/schemas/") {
			if userFromContext(r.Context()) == nil {
				writeJSONError(w, http.StatusUnauthorized, "Unauthorized", "authentication required")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func normalizeOrigin(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, "null") {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", false
	}
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		return scheme + "://" + host + ":" + port, true
	}
	return scheme + "://" + host, true
}

func (s *Server) csrfProtectionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}

		meta := metaFromContext(r.Context())
		if meta.AuthMethod == "api_key" {
			next.ServeHTTP(w, r)
			return
		}

		if sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))); sfs != "" {
			if sfs != "same-origin" && sfs != "none" {
				writeJSONError(w, http.StatusForbidden, "Forbidden", "cross-site request rejected")
				return
			}
		}

		if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
			gotOrigin, ok := normalizeOrigin(origin)
			if !ok {
				writeJSONError(w, http.StatusForbidden, "Forbidden", "invalid request origin")
				return
			}
			expectedRaw := s.publicURL
			if expectedRaw == "" {
				expectedRaw = meta.Scheme + "://" + r.Host
			}
			wantOrigin, wantOK := normalizeOrigin(expectedRaw)
			if !wantOK || gotOrigin != wantOrigin {
				if s.publicURL == "" && wantOK {
					if gu, gErr := url.Parse(gotOrigin); gErr == nil {
						if wu, wErr := url.Parse(wantOrigin); wErr == nil &&
							strings.EqualFold(gu.Host, wu.Host) &&
							!strings.EqualFold(gu.Scheme, wu.Scheme) {
							writeJSONError(w, http.StatusForbidden, "Forbidden", "origin mismatch: behind a TLS reverse proxy, configure GUTTARR_PUBLIC_URL or GUTTARR_TRUSTED_PROXIES")
							return
						}
					}
				}
				writeJSONError(w, http.StatusForbidden, "Forbidden", "origin mismatch")
				return
			}
		}

		hasSessionCookie := meta.AuthMethod == "session"
		if !hasSessionCookie {
			if c, err := r.Cookie(auth.SessionCookieName); err == nil && c.Value != "" {
				hasSessionCookie = true
			}
		}
		if hasSessionCookie && strings.TrimSpace(r.Header.Get(csrfHeaderName)) != "1" {
			writeJSONError(w, http.StatusForbidden, "Forbidden", "missing X-Guttarr-Request anti-CSRF header")
			return
		}

		next.ServeHTTP(w, r)
	})
}

func maxRequestBodyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody {
			limit := int64(defaultMaxRequestBodyBytes)
			if r.URL.Path == "/api/v1/reading-lists/import" {
				limit = importCBLMaxBodyBytes
			}
			r.Body = http.MaxBytesReader(w, r.Body, limit)
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authContextMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remoteIP, scheme := s.resolveRequestClientAndScheme(r)
		meta := requestMeta{
			UserAgent: r.UserAgent(),
			RemoteIP:  remoteIP,
			Scheme:    scheme,
			Host:      r.Host,
		}

		// 1. Check X-Api-Key header.
		if apiKey := strings.TrimSpace(r.Header.Get("X-Api-Key")); apiKey != "" {
			ctx := context.WithValue(r.Context(), ctxReqMetaKey, meta)
			if user, err := s.auth.AuthenticateAPIKey(ctx, apiKey); err == nil {
				meta.AuthMethod = "api_key"
				ctx = context.WithValue(ctx, ctxReqMetaKey, meta)
				ctx = context.WithValue(ctx, ctxUserKey, user)
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}

		// 2. Check session cookie.
		var authUser *auth.User
		var authSess *auth.Session
		if cookie, err := r.Cookie(auth.SessionCookieName); err == nil && cookie.Value != "" {
			if user, sess, err := s.auth.AuthenticateSession(r.Context(), cookie.Value); err == nil {
				authUser = user
				authSess = sess
				meta.SessionToken = cookie.Value
				meta.AuthMethod = "session"
			}
		}

		ctx := context.WithValue(r.Context(), ctxReqMetaKey, meta)
		if authUser != nil {
			ctx = context.WithValue(ctx, ctxUserKey, authUser)
			ctx = context.WithValue(ctx, ctxSessionKey, authSess)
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

// requireAdmin enforces authentication under Guttarr's single-role administrator model.
func requireAdmin(ctx context.Context) (*auth.User, error) {
	return requireAuth(ctx)
}

func (s *Server) redirectURIForContext(_ context.Context) string {
	if s.publicURL != "" {
		return s.publicURL + "/api/v1/auth/oidc/callback"
	}
	return ""
}

func (s *Server) redirectURIForRequest(_ *http.Request) string {
	if s.publicURL != "" {
		return s.publicURL + "/api/v1/auth/oidc/callback"
	}
	return ""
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
