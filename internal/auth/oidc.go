package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/oauth2"
)

// OIDCConfig holds OpenID Connect provider settings.
type OIDCConfig struct {
	Enabled      bool   `json:"enabled"`
	DisplayName  string `json:"display_name"`
	IssuerURL    string `json:"issuer_url"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret,omitempty"`
	HasSecret    bool   `json:"has_secret"`
	Scopes       string `json:"scopes"`
	AdminGroup   string `json:"admin_group"`
	AutoRegister bool   `json:"auto_register"`
}

// DiscoveryResult contains key metadata returned by an OIDC discovery document.
type DiscoveryResult struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
}

// GetOIDCConfig returns the active OIDC configuration from DB,
// bootstrapping from GUTTARR_OIDC_* environment variables if DB config is empty.
func (s *Service) GetOIDCConfig(ctx context.Context) (*OIDCConfig, error) {
	var cfg OIDCConfig
	var enabled, autoReg int

	err := s.db.QueryRowContext(ctx, `
		SELECT enabled, display_name, issuer_url, client_id, client_secret, scopes, admin_group, auto_register
		FROM oidc_config WHERE id = 1`,
	).Scan(&enabled, &cfg.DisplayName, &cfg.IssuerURL, &cfg.ClientID, &cfg.ClientSecret, &cfg.Scopes, &cfg.AdminGroup, &autoReg)
	if err != nil {
		return nil, fmt.Errorf("load oidc config: %w", err)
	}

	cfg.Enabled = enabled == 1
	cfg.AutoRegister = autoReg == 1
	cfg.HasSecret = cfg.ClientSecret != ""

	// Allow env-based bootstrap when not yet configured in the UI.
	if cfg.IssuerURL == "" {
		if envIssuer := strings.TrimSpace(os.Getenv("GUTTARR_OIDC_ISSUER_URL")); envIssuer != "" {
			cfg.IssuerURL = envIssuer
			cfg.ClientID = strings.TrimSpace(os.Getenv("GUTTARR_OIDC_CLIENT_ID"))
			cfg.ClientSecret = strings.TrimSpace(os.Getenv("GUTTARR_OIDC_CLIENT_SECRET"))
			cfg.HasSecret = cfg.ClientSecret != ""
			if name := strings.TrimSpace(os.Getenv("GUTTARR_OIDC_DISPLAY_NAME")); name != "" {
				cfg.DisplayName = name
			} else {
				cfg.DisplayName = "Authentik"
			}
			if adminGroup := strings.TrimSpace(os.Getenv("GUTTARR_OIDC_ADMIN_GROUP")); adminGroup != "" {
				cfg.AdminGroup = adminGroup
			}
			cfg.Enabled = cfg.IssuerURL != "" && cfg.ClientID != ""
		}
	}

	return &cfg, nil
}

// UpdateOIDCConfig persists OIDC settings. If ClientSecret is empty, the existing secret is preserved.
func (s *Service) UpdateOIDCConfig(ctx context.Context, cfg OIDCConfig) error {
	if cfg.DisplayName == "" {
		cfg.DisplayName = "SSO"
	}
	if cfg.Scopes == "" {
		cfg.Scopes = "openid profile email groups"
	}

	if cfg.ClientSecret == "" {
		var existingSecret string
		_ = s.db.QueryRowContext(ctx, "SELECT client_secret FROM oidc_config WHERE id = 1").Scan(&existingSecret)
		cfg.ClientSecret = existingSecret
	}

	enabledInt := 0
	if cfg.Enabled {
		enabledInt = 1
	}
	autoRegInt := 0
	if cfg.AutoRegister {
		autoRegInt = 1
	}

	_, err := s.db.ExecContext(ctx, `
		UPDATE oidc_config
		SET enabled = ?, display_name = ?, issuer_url = ?, client_id = ?, client_secret = ?,
		    scopes = ?, admin_group = ?, auto_register = ?, updated_at = ?
		WHERE id = 1`,
		enabledInt, strings.TrimSpace(cfg.DisplayName), strings.TrimSpace(cfg.IssuerURL),
		strings.TrimSpace(cfg.ClientID), cfg.ClientSecret, strings.TrimSpace(cfg.Scopes),
		strings.TrimSpace(cfg.AdminGroup), autoRegInt, time.Now().UTC(),
	)
	if err != nil {
		return fmt.Errorf("update oidc config: %w", err)
	}
	return nil
}

// TestOIDCDiscovery fetches and validates an issuer's .well-known/openid-configuration.
func (s *Service) TestOIDCDiscovery(ctx context.Context, issuerURL string) (*DiscoveryResult, error) {
	issuerURL = strings.TrimSpace(issuerURL)
	if issuerURL == "" {
		return nil, errors.New("issuer URL is required")
	}

	provider, err := oidc.NewProvider(ctx, issuerURL)
	if err != nil {
		return nil, fmt.Errorf("oidc discovery failed: %w", err)
	}

	endpoint := provider.Endpoint()
	return &DiscoveryResult{
		Issuer:                issuerURL,
		AuthorizationEndpoint: endpoint.AuthURL,
		TokenEndpoint:         endpoint.TokenURL,
	}, nil
}

// BeginOIDCAuth initiates an OIDC Authorization Code flow with PKCE S256.
func (s *Service) BeginOIDCAuth(ctx context.Context, redirectURI string) (authURL, state, verifier string, err error) {
	cfg, err := s.GetOIDCConfig(ctx)
	if err != nil {
		return "", "", "", err
	}
	if !cfg.Enabled || cfg.IssuerURL == "" || cfg.ClientID == "" {
		return "", "", "", errors.New("oidc is not enabled or configured")
	}

	provider, err := oidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		return "", "", "", fmt.Errorf("discover oidc provider: %w", err)
	}

	state, err = randomHex(24)
	if err != nil {
		return "", "", "", err
	}
	verifier = oauth2.GenerateVerifier()

	oauthCfg := buildOAuth2Config(cfg, provider, redirectURI)
	authURL = oauthCfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier))
	return authURL, state, verifier, nil
}

// CompleteOIDCAuth exchanges the authorization code, verifies the ID token,
// provisions/updates the user, and returns a new session token.
func (s *Service) CompleteOIDCAuth(ctx context.Context, redirectURI, code, verifier, userAgent, ip string) (*User, string, error) {
	cfg, err := s.GetOIDCConfig(ctx)
	if err != nil {
		return nil, "", err
	}
	if !cfg.Enabled || cfg.IssuerURL == "" || cfg.ClientID == "" {
		return nil, "", errors.New("oidc is not enabled or configured")
	}

	provider, err := oidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		return nil, "", fmt.Errorf("discover oidc provider: %w", err)
	}

	oauthCfg := buildOAuth2Config(cfg, provider, redirectURI)
	token, err := oauthCfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, "", fmt.Errorf("exchange oidc code: %w", err)
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return nil, "", errors.New("oidc token response missing id_token")
	}

	idVerifier := provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})
	idToken, err := idVerifier.Verify(ctx, rawIDToken)
	if err != nil {
		return nil, "", fmt.Errorf("verify id_token: %w", err)
	}

	var claims struct {
		Subject           string   `json:"sub"`
		PreferredUsername string   `json:"preferred_username"`
		Email             string   `json:"email"`
		Name              string   `json:"name"`
		Groups            []string `json:"groups"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return nil, "", fmt.Errorf("decode id_token claims: %w", err)
	}

	role := "user"
	if cfg.AdminGroup != "" && slices.Contains(claims.Groups, cfg.AdminGroup) {
		role = "admin"
	}

	user, err := s.findOrProvisionOIDCUser(ctx, cfg, idToken.Issuer, claims.Subject, claims.PreferredUsername, claims.Email, claims.Name, role)
	if err != nil {
		return nil, "", err
	}

	sessionToken, err := s.createSession(ctx, user.ID, "oidc", userAgent, ip, longSessionDuration)
	if err != nil {
		return nil, "", err
	}

	return user, sessionToken, nil
}

func (s *Service) findOrProvisionOIDCUser(ctx context.Context, cfg *OIDCConfig, issuer, subject, preferredUsername, email, displayName, role string) (*User, error) {
	var user User
	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, display_name, email, role, oidc_issuer, created_at
		FROM users WHERE oidc_issuer = ? AND oidc_subject = ?`, issuer, subject,
	).Scan(&user.ID, &user.Username, &user.DisplayName, &user.Email, &user.Role, &user.OIDCIssuer, &user.CreatedAt)
	if err == nil {
		// Sync role if admin group is configured.
		if cfg.AdminGroup != "" && user.Role != role {
			_, _ = s.db.ExecContext(ctx, "UPDATE users SET role = ?, updated_at = ? WHERE id = ?", role, time.Now().UTC(), user.ID)
			user.Role = role
		}
		return &user, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("lookup oidc user: %w", err)
	}

	username := strings.TrimSpace(preferredUsername)
	if username == "" {
		username = strings.TrimSpace(email)
	}
	if username == "" {
		username = "oidc-" + subject[:min(8, len(subject))]
	}
	if displayName == "" {
		displayName = username
	}

	// Link to an existing local user with the same username if one exists.
	err = s.db.QueryRowContext(ctx, `
		SELECT id, username, display_name, email, role, created_at
		FROM users WHERE username = ?`, username,
	).Scan(&user.ID, &user.Username, &user.DisplayName, &user.Email, &user.Role, &user.CreatedAt)
	if err == nil {
		_, err = s.db.ExecContext(ctx, `
			UPDATE users SET oidc_issuer = ?, oidc_subject = ?, email = ?, display_name = ?, updated_at = ?
			WHERE id = ?`, issuer, subject, email, displayName, time.Now().UTC(), user.ID)
		if err != nil {
			return nil, fmt.Errorf("link oidc user: %w", err)
		}
		user.OIDCIssuer = issuer
		user.Email = email
		user.DisplayName = displayName
		return &user, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("lookup existing user: %w", err)
	}

	if !cfg.AutoRegister {
		return nil, ErrUnauthorized
	}

	// First user ever created via OIDC automatically gets admin role.
	if needsSetup, _ := s.NeedsSetup(ctx); needsSetup {
		role = "admin"
	}

	now := time.Now().UTC()
	user = User{
		ID:          uuid.NewString(),
		Username:    username,
		DisplayName: displayName,
		Email:       email,
		Role:        role,
		OIDCIssuer:  issuer,
		CreatedAt:   now,
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, email, password_hash, role, oidc_issuer, oidc_subject, created_at, updated_at)
		VALUES (?, ?, ?, ?, '', ?, ?, ?, ?, ?)`,
		user.ID, user.Username, user.DisplayName, user.Email, user.Role, issuer, subject, now, now,
	)
	if err != nil {
		return nil, fmt.Errorf("provision oidc user: %w", err)
	}

	return &user, nil
}

func buildOAuth2Config(cfg *OIDCConfig, provider *oidc.Provider, redirectURI string) oauth2.Config {
	scopes := strings.Fields(cfg.Scopes)
	if len(scopes) == 0 {
		scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	}
	return oauth2.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		RedirectURL:  redirectURI,
		Endpoint:     provider.Endpoint(),
		Scopes:       scopes,
	}
}
