package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/auth"
	"github.com/guttarr/guttarr/internal/netutil"
)

const (
	oidcStateCookieName    = "guttarr_oidc_state"
	oidcVerifierCookieName = "guttarr_oidc_verifier"
	oidcNonceCookieName    = "guttarr_oidc_nonce"
	oidcLinkCookieName     = "guttarr_oidc_link"
)

type AuthStatusOutput struct {
	Body struct {
		NeedsSetup       bool       `json:"needs_setup"`
		Authenticated    bool       `json:"authenticated"`
		User             *auth.User `json:"user,omitempty"`
		CurrentSession   string     `json:"current_session_id,omitempty"`
		OIDCEnabled      bool       `json:"oidc_enabled"`
		OIDCAutoRegister bool       `json:"oidc_auto_register"`
		OIDCDisplayName  string     `json:"oidc_display_name"`
		OIDCRedirectURI  string     `json:"oidc_redirect_uri"`
	}
}

type SetupInput struct {
	Body struct {
		Username string `json:"username" minLength:"1" maxLength:"64"`
		Password string `json:"password" minLength:"8" maxLength:"256"`
	}
}

type LoginInput struct {
	Body struct {
		Username   string `json:"username" minLength:"1"`
		Password   string `json:"password" minLength:"1" maxLength:"4096"`
		RememberMe bool   `json:"remember_me,omitempty"`
	}
}

type ChangePasswordInput struct {
	Body struct {
		CurrentPassword string `json:"current_password,omitempty" maxLength:"4096"`
		NewPassword     string `json:"new_password" minLength:"8" maxLength:"256"`
	}
}

type OKOutput struct {
	Body struct {
		OK bool `json:"ok"`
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
		Name string `json:"name" minLength:"1" maxLength:"100"`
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
		DisplayName  string `json:"display_name,omitempty"`
		IssuerURL    string `json:"issuer_url"`
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret,omitempty"`
		Scopes       string `json:"scopes,omitempty"`
		AdminGroup   string `json:"admin_group,omitempty"`
		AutoRegister bool   `json:"auto_register,omitempty"`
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
		out.Body.OIDCAutoRegister = out.Body.OIDCEnabled && oidcCfg.AutoRegister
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
		meta := metaFromContext(ctx)
		if !s.loginLimiter.Allow(meta.RemoteIP) {
			return nil, huma.Error429TooManyRequests("too many authentication attempts, please wait a minute")
		}

		_, err := s.auth.SetupAdmin(ctx, in.Body.Username, in.Body.Password)
		if errors.Is(err, auth.ErrAlreadyInitialized) {
			s.loginLimiter.RecordFailure(meta.RemoteIP)
			return nil, huma.Error409Conflict("admin account already initialized")
		}
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}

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
		if !s.loginLimiter.Allow(meta.RemoteIP) {
			return nil, huma.Error429TooManyRequests("too many sign-in attempts, please try again shortly")
		}

		user, token, err := s.auth.LoginLocal(ctx, in.Body.Username, in.Body.Password, meta.UserAgent, meta.RemoteIP, in.Body.RememberMe)
		if errors.Is(err, auth.ErrInvalidCredentials) {
			s.loginLimiter.RecordFailure(meta.RemoteIP)
			return nil, huma.Error401Unauthorized("invalid username or password")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("login failed", err)
		}
		s.loginLimiter.ResetFailures(meta.RemoteIP)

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
		OperationID: "auth-change-password",
		Method:      http.MethodPost,
		Path:        "/api/v1/auth/password",
		Summary:     "Set or rotate local password and revoke other active sessions",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *ChangePasswordInput) (*OKOutput, error) {
		user, err := requireAuth(ctx)
		if err != nil {
			return nil, err
		}
		keepSessID := ""
		if sess := sessionFromContext(ctx); sess != nil {
			keepSessID = sess.ID
		}
		err = s.auth.ChangePassword(ctx, user.ID, in.Body.CurrentPassword, in.Body.NewPassword, keepSessID)
		if errors.Is(err, auth.ErrInvalidCredentials) {
			return nil, huma.Error401Unauthorized("current password is incorrect")
		}
		if errors.Is(err, auth.ErrPasswordTooLong) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		out := &OKOutput{}
		out.Body.OK = true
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
		Summary:     "Get OIDC configuration",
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
		Summary:     "Update OIDC configuration",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, in *UpdateOIDCConfigInput) (*OIDCConfigOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if in.Body.Enabled && s.publicURL == "" {
			return nil, huma.Error400BadRequest("GUTTARR_PUBLIC_URL must be configured before enabling OIDC")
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
		if errors.Is(err, netutil.ErrInvalidURL) {
			return nil, huma.Error400BadRequest(err.Error())
		}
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

	huma.Register(s.api, huma.Operation{
		OperationID: "auth-unlink-oidc",
		Method:      http.MethodPost,
		Path:        "/api/v1/auth/oidc/unlink",
		Summary:     "Unlink OIDC identity from current account",
		Tags:        []string{"Auth"},
	}, func(ctx context.Context, _ *struct{}) (*OKOutput, error) {
		user, err := requireAuth(ctx)
		if err != nil {
			return nil, err
		}
		if err := s.auth.UnlinkOIDC(ctx, user.ID); err != nil {
			if errors.Is(err, auth.ErrCannotUnlinkOnlyAuth) {
				return nil, huma.Error400BadRequest(err.Error())
			}
			return nil, huma.Error500InternalServerError("failed to unlink oidc", err)
		}
		out := &OKOutput{}
		out.Body.OK = true
		return out, nil
	})

	// Browser redirect handlers for OIDC Authorization Code + PKCE + Nonce flow.
	s.router.Get("/api/v1/auth/oidc/login", s.handleOIDCLogin)
	s.router.Get("/api/v1/auth/oidc/callback", s.handleOIDCCallback)
}

func buildEphemeralOIDCCookie(name, value string, secure bool, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/api/v1/auth/oidc",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   maxAge,
	}
}

func clearEphemeralOIDCCookies(w http.ResponseWriter, secure bool) {
	for _, name := range []string{oidcStateCookieName, oidcVerifierCookieName, oidcNonceCookieName, oidcLinkCookieName} {
		http.SetCookie(w, buildEphemeralOIDCCookie(name, "", secure, -1))
	}
}

func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	isLinkMode := r.URL.Query().Get("mode") == "link"
	var linkUserID, linkSessionID string
	if isLinkMode {
		currUser := userFromContext(r.Context())
		currSess := sessionFromContext(r.Context())
		if currUser == nil || currSess == nil {
			http.Redirect(w, r, "/?oidc_error="+url.QueryEscape("sign in before linking an OIDC account"), http.StatusFound)
			return
		}
		linkUserID = currUser.ID
		linkSessionID = currSess.ID
	}

	redirectURI := s.redirectURIForRequest(r)
	if redirectURI == "" {
		target := "/?oidc_error=" + url.QueryEscape("GUTTARR_PUBLIC_URL must be configured to use OIDC")
		if isLinkMode {
			target = "/settings/auth?oidc_error=" + url.QueryEscape("GUTTARR_PUBLIC_URL must be configured to use OIDC")
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}
	authURL, state, verifier, nonce, err := s.auth.BeginOIDCAuth(r.Context(), redirectURI)
	if err != nil {
		target := "/?oidc_error=" + url.QueryEscape(err.Error())
		if isLinkMode {
			target = "/settings/auth?oidc_error=" + url.QueryEscape(err.Error())
		}
		http.Redirect(w, r, target, http.StatusFound)
		return
	}

	s.oidcFlows.Record(state, isLinkMode, linkUserID, linkSessionID)

	meta := metaFromContext(r.Context())
	secure := meta.Scheme == "https"
	http.SetCookie(w, buildEphemeralOIDCCookie(oidcStateCookieName, state, secure, 300))
	http.SetCookie(w, buildEphemeralOIDCCookie(oidcVerifierCookieName, verifier, secure, 300))
	http.SetCookie(w, buildEphemeralOIDCCookie(oidcNonceCookieName, nonce, secure, 300))
	if isLinkMode {
		http.SetCookie(w, buildEphemeralOIDCCookie(oidcLinkCookieName, "1", secure, 300))
	} else {
		http.SetCookie(w, buildEphemeralOIDCCookie(oidcLinkCookieName, "", secure, -1))
	}

	http.Redirect(w, r, authURL, http.StatusFound)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	meta := metaFromContext(r.Context())
	secure := meta.Scheme == "https"
	cookieLinkMode := false
	if lc, err := r.Cookie(oidcLinkCookieName); err == nil && lc.Value != "" {
		cookieLinkMode = true
	}

	isLinkMode := cookieLinkMode
	errRedirect := func(msg string) {
		clearEphemeralOIDCCookies(w, secure)
		if isLinkMode {
			http.Redirect(w, r, "/settings/auth?oidc_error="+url.QueryEscape(msg), http.StatusFound)
			return
		}
		http.Redirect(w, r, "/?oidc_error="+url.QueryEscape(msg), http.StatusFound)
	}

	redirectURI := s.redirectURIForRequest(r)
	if redirectURI == "" {
		errRedirect("GUTTARR_PUBLIC_URL must be configured to use OIDC")
		return
	}

	stateCookie, err1 := r.Cookie(oidcStateCookieName)
	verifierCookie, err2 := r.Cookie(oidcVerifierCookieName)
	nonceCookie, err3 := r.Cookie(oidcNonceCookieName)
	if err1 != nil || err2 != nil || err3 != nil ||
		stateCookie.Value == "" || nonceCookie.Value == "" ||
		stateCookie.Value != r.URL.Query().Get("state") {
		errRedirect("invalid OIDC state")
		return
	}

	flow, flowOK := s.oidcFlows.Consume(stateCookie.Value)
	if flowOK && flow.isLink {
		isLinkMode = true
	}

	var linkUserID string
	if isLinkMode {
		currentUser := userFromContext(r.Context())
		currentSess := sessionFromContext(r.Context())
		if !flowOK || !flow.isLink || currentUser == nil || currentSess == nil ||
			currentUser.ID != flow.userID || currentSess.ID != flow.sessionID {
			errRedirect("session changed or expired while linking OIDC account")
			return
		}
		linkUserID = currentUser.ID
	}

	code := r.URL.Query().Get("code")
	if code == "" {
		errMsg := r.URL.Query().Get("error_description")
		if errMsg == "" {
			errMsg = "missing authorization code"
		}
		errRedirect(errMsg)
		return
	}

	_, sessionToken, err := s.auth.CompleteOIDCAuth(
		r.Context(),
		redirectURI,
		code,
		verifierCookie.Value,
		nonceCookie.Value,
		linkUserID,
		meta.UserAgent,
		meta.RemoteIP,
	)
	if err != nil {
		errRedirect(err.Error())
		return
	}

	clearEphemeralOIDCCookies(w, secure)

	// Issue fresh authenticated session cookie.
	sessCookie := buildSessionCookie(sessionToken, secure, 30*24*3600)
	http.SetCookie(w, &sessCookie)
	if isLinkMode {
		http.Redirect(w, r, "/settings/auth", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/", http.StatusFound)
}
