package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/foux/guttarr/internal/auth"
)

const (
	oidcStateCookieName    = "guttarr_oidc_state"
	oidcVerifierCookieName = "guttarr_oidc_verifier"
)

type AuthStatusOutput struct {
	Body struct {
		NeedsSetup      bool       `json:"needs_setup"`
		Authenticated   bool       `json:"authenticated"`
		User            *auth.User `json:"user,omitempty"`
		CurrentSession  string     `json:"current_session_id,omitempty"`
		OIDCEnabled     bool       `json:"oidc_enabled"`
		OIDCDisplayName string     `json:"oidc_display_name"`
		OIDCRedirectURI string     `json:"oidc_redirect_uri"`
	}
}

type SetupInput struct {
	Body struct {
		Username string `json:"username" minLength:"1"`
		Password string `json:"password" minLength:"8"`
	}
}

type LoginInput struct {
	Body struct {
		Username   string `json:"username" minLength:"1"`
		Password   string `json:"password" minLength:"1"`
		RememberMe bool   `json:"remember_me"`
	}
}

type AuthUserOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      struct {
		User *auth.User `json:"user"`
	}
}

type LogoutOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
	Body      struct {
		OK bool `json:"ok"`
	}
}

type SessionsOutput struct {
	Body struct {
		CurrentSessionID string         `json:"current_session_id,omitempty"`
		Sessions         []auth.Session `json:"sessions"`
	}
}

type APIKeysOutput struct {
	Body struct {
		Keys []auth.APIKey `json:"keys"`
	}
}

type CreateAPIKeyInput struct {
	Body struct {
		Name string `json:"name" minLength:"1"`
	}
}

type CreateAPIKeyOutput struct {
	Body struct {
		Key    *auth.APIKey `json:"key"`
		RawKey string       `json:"raw_key"`
	}
}

type OIDCConfigOutput struct {
	Body struct {
		Config      auth.OIDCConfig `json:"config"`
		RedirectURI string          `json:"redirect_uri"`
	}
}

type UpdateOIDCConfigInput struct {
	Body struct {
		Enabled      bool   `json:"enabled"`
		DisplayName  string `json:"display_name"`
		IssuerURL    string `json:"issuer_url"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret,omitempty"`
		Scopes       string `json:"scopes"`
		AdminGroup   string `json:"admin_group"`
		AutoRegister bool   `json:"auto_register"`
	}
}

type TestOIDCInput struct {
	Body struct {
		IssuerURL string `json:"issuer_url" minLength:"1"`
	}
}

type TestOIDCOutput struct {
	Body *auth.DiscoveryResult
}

func (s *Server) registerAuthRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "auth-status",
		Method:      http.MethodGet,
		Path:        "/api/v1/auth/status",
		Summary:     "Get authentication status and OIDC availability",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, _ *struct{}) (*AuthStatusOutput, error) {
		needsSetup, err := s.auth.NeedsSetup(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to check setup status", err)
		}
		oidcCfg, err := s.auth.GetOIDCConfig(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load OIDC config", err)
		}

		user := userFromContext(ctx)
		sess := sessionFromContext(ctx)

		out := &AuthStatusOutput{}
		out.Body.NeedsSetup = needsSetup
		out.Body.Authenticated = user != nil
		out.Body.User = user
		if sess != nil {
			out.Body.CurrentSession = sess.ID
		}
		out.Body.OIDCEnabled = oidcCfg.Enabled && oidcCfg.IssuerURL != "" && oidcCfg.ClientID != ""
		out.Body.OIDCDisplayName = oidcCfg.DisplayName
		out.Body.OIDCRedirectURI = s.redirectURIForContext(ctx)
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-setup",
		Method:      http.MethodPost,
		Path:        "/api/v1/auth/setup",
		Summary:     "Create initial admin account",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *SetupInput) (*AuthUserOutput, error) {
		_, err := s.auth.SetupAdmin(ctx, in.Body.Username, in.Body.Password)
		if errors.Is(err, auth.ErrAlreadyInitialized) {
			return nil, huma.Error409Conflict("admin account already initialized")
		}
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}

		meta := metaFromContext(ctx)
		user, token, err := s.auth.LoginLocal(ctx, in.Body.Username, in.Body.Password, meta.UserAgent, meta.RemoteIP, true)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to start admin session", err)
		}

		out := &AuthUserOutput{
			SetCookie: buildSessionCookie(token, meta.Scheme == "https", 30*24*3600),
		}
		out.Body.User = user
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-login",
		Method:      http.MethodPost,
		Path:        "/api/v1/auth/login",
		Summary:     "Sign in with local credentials",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *LoginInput) (*AuthUserOutput, error) {
		meta := metaFromContext(ctx)
		user, token, err := s.auth.LoginLocal(ctx, in.Body.Username, in.Body.Password, meta.UserAgent, meta.RemoteIP, in.Body.RememberMe)
		if errors.Is(err, auth.ErrInvalidCredentials) {
			return nil, huma.Error401Unauthorized("invalid username or password")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("login failed", err)
		}

		maxAge := 24 * 3600
		if in.Body.RememberMe {
			maxAge = 30 * 24 * 3600
		}

		out := &AuthUserOutput{
			SetCookie: buildSessionCookie(token, meta.Scheme == "https", maxAge),
		}
		out.Body.User = user
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-logout",
		Method:      http.MethodPost,
		Path:        "/api/v1/auth/logout",
		Summary:     "Sign out current session",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, _ *struct{}) (*LogoutOutput, error) {
		meta := metaFromContext(ctx)
		if sess := sessionFromContext(ctx); sess != nil {
			if u := userFromContext(ctx); u != nil {
				_ = s.auth.RevokeSession(ctx, u.ID, sess.ID)
			}
		}
		out := &LogoutOutput{
			SetCookie: buildSessionCookie("", meta.Scheme == "https", -1),
		}
		out.Body.OK = true
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-list-sessions",
		Method:      http.MethodGet,
		Path:        "/api/v1/auth/sessions",
		Summary:     "List active sessions for current user",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, _ *struct{}) (*SessionsOutput, error) {
		user, err := requireAuth(ctx)
		if err != nil {
			return nil, err
		}
		sessions, err := s.auth.ListSessions(ctx, user.ID)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list sessions", err)
		}
		out := &SessionsOutput{}
		if sess := sessionFromContext(ctx); sess != nil {
			out.Body.CurrentSessionID = sess.ID
		}
		out.Body.Sessions = sessions
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-revoke-session",
		Method:      http.MethodDelete,
		Path:        "/api/v1/auth/sessions/{id}",
		Summary:     "Revoke an active session",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*struct{}, error) {
		user, err := requireAuth(ctx)
		if err != nil {
			return nil, err
		}
		err = s.auth.RevokeSession(ctx, user.ID, in.ID)
		if errors.Is(err, auth.ErrNotFound) {
			return nil, huma.Error404NotFound("session not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to revoke session", err)
		}
		return nil, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-list-api-keys",
		Method:      http.MethodGet,
		Path:        "/api/v1/auth/api-keys",
		Summary:     "List API keys for current user",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, _ *struct{}) (*APIKeysOutput, error) {
		user, err := requireAuth(ctx)
		if err != nil {
			return nil, err
		}
		keys, err := s.auth.ListAPIKeys(ctx, user.ID)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list api keys", err)
		}
		out := &APIKeysOutput{}
		out.Body.Keys = keys
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-create-api-key",
		Method:      http.MethodPost,
		Path:        "/api/v1/auth/api-keys",
		Summary:     "Create a new API key",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *CreateAPIKeyInput) (*CreateAPIKeyOutput, error) {
		user, err := requireAuth(ctx)
		if err != nil {
			return nil, err
		}
		key, rawKey, err := s.auth.CreateAPIKey(ctx, user.ID, in.Body.Name)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to create api key", err)
		}
		out := &CreateAPIKeyOutput{}
		out.Body.Key = key
		out.Body.RawKey = rawKey
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-delete-api-key",
		Method:      http.MethodDelete,
		Path:        "/api/v1/auth/api-keys/{id}",
		Summary:     "Revoke an API key",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*struct{}, error) {
		user, err := requireAuth(ctx)
		if err != nil {
			return nil, err
		}
		err = s.auth.DeleteAPIKey(ctx, user.ID, in.ID)
		if errors.Is(err, auth.ErrNotFound) {
			return nil, huma.Error404NotFound("api key not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to delete api key", err)
		}
		return nil, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-get-oidc-config",
		Method:      http.MethodGet,
		Path:        "/api/v1/auth/oidc/config",
		Summary:     "Get OIDC configuration (admin)",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, _ *struct{}) (*OIDCConfigOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		cfg, err := s.auth.GetOIDCConfig(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load oidc config", err)
		}
		cfg.ClientSecret = "" // Never leak secret back to UI.
		out := &OIDCConfigOutput{}
		out.Body.Config = *cfg
		out.Body.RedirectURI = s.redirectURIForContext(ctx)
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-update-oidc-config",
		Method:      http.MethodPut,
		Path:        "/api/v1/auth/oidc/config",
		Summary:     "Update OIDC configuration (admin)",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *UpdateOIDCConfigInput) (*OIDCConfigOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		err := s.auth.UpdateOIDCConfig(ctx, auth.OIDCConfig{
			Enabled:      in.Body.Enabled,
			DisplayName:  in.Body.DisplayName,
			IssuerURL:    in.Body.IssuerURL,
			ClientID:     in.Body.ClientID,
			ClientSecret: in.Body.ClientSecret,
			Scopes:       in.Body.Scopes,
			AdminGroup:   in.Body.AdminGroup,
			AutoRegister: in.Body.AutoRegister,
		})
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to save oidc config", err)
		}
		cfg, err := s.auth.GetOIDCConfig(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to reload oidc config", err)
		}
		cfg.ClientSecret = ""
		out := &OIDCConfigOutput{}
		out.Body.Config = *cfg
		out.Body.RedirectURI = s.redirectURIForContext(ctx)
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-test-oidc",
		Method:      http.MethodPost,
		Path:        "/api/v1/auth/oidc/test",
		Summary:     "Test OIDC provider discovery endpoint",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *TestOIDCInput) (*TestOIDCOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.auth.TestOIDCDiscovery(ctx, in.Body.IssuerURL)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &TestOIDCOutput{Body: res}, nil
	})

	// Browser redirect handlers for OIDC Authorization Code + PKCE flow.
	s.router.Get("/api/v1/auth/oidc/login", s.handleOIDCLogin)
	s.router.Get("/api/v1/auth/oidc/callback", s.handleOIDCCallback)
}

func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	redirectURI := s.redirectURIForRequest(r)
	authURL, state, verifier, err := s.auth.BeginOIDCAuth(r.Context(), redirectURI)
	if err != nil {
		http.Redirect(w, r, "/?oidc_error="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}

	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     oidcStateCookieName,
		Value:    state,
		Path:     "/api/v1/auth/oidc",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   300,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     oidcVerifierCookieName,
		Value:    verifier,
		Path:     "/api/v1/auth/oidc",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   300,
	})

	http.Redirect(w, r, authURL, http.StatusFound)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	stateCookie, err := r.Cookie(oidcStateCookieName)
	verifierCookie, err2 := r.Cookie(oidcVerifierCookieName)
	if err != nil || err2 != nil || stateCookie.Value == "" || stateCookie.Value != r.URL.Query().Get("state") {
		http.Redirect(w, r, "/?oidc_error="+url.QueryEscape("invalid OIDC state"), http.StatusFound)
		return
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		errMsg := r.URL.Query().Get("error_description")
		if errMsg == "" {
			errMsg = "missing authorization code"
		}
		http.Redirect(w, r, "/?oidc_error="+url.QueryEscape(errMsg), http.StatusFound)
		return
	}

	redirectURI := s.redirectURIForRequest(r)
	_, sessionToken, err := s.auth.CompleteOIDCAuth(
		r.Context(),
		redirectURI,
		code,
		verifierCookie.Value,
		r.UserAgent(),
		r.RemoteAddr,
	)
	if err != nil {
		http.Redirect(w, r, "/?oidc_error="+url.QueryEscape(err.Error()), http.StatusFound)
		return
	}

	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	// Clear ephemeral OIDC cookies.
	http.SetCookie(w, &http.Cookie{Name: oidcStateCookieName, Value: "", Path: "/api/v1/auth/oidc", MaxAge: -1})
	http.SetCookie(w, &http.Cookie{Name: oidcVerifierCookieName, Value: "", Path: "/api/v1/auth/oidc", MaxAge: -1})

	// Set authenticated session cookie.
	sessCookie := buildSessionCookie(sessionToken, secure, 30*24*3600)
	http.SetCookie(w, &sessCookie)
	http.Redirect(w, r, "/", http.StatusFound)
}
