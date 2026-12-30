package auth

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/guttarr/guttarr/internal/netutil"
	"github.com/guttarr/guttarr/internal/redact"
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
	if cfg.ClientSecret != "" {
		dec, decErr := s.secrets.Decrypt(cfg.ClientSecret)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt oidc client secret: %w", decErr)
		}
		cfg.ClientSecret = dec
	}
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
			if rawAuto := strings.ToLower(strings.TrimSpace(os.Getenv("GUTTARR_OIDC_AUTO_REGISTER"))); rawAuto != "" {
				cfg.AutoRegister = rawAuto == "1" || rawAuto == "true" || rawAuto == "yes"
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

	cfg.IssuerURL = strings.TrimSpace(cfg.IssuerURL)
	if cfg.IssuerURL != "" {
		if _, err := netutil.ValidateHTTPURL(cfg.IssuerURL); err != nil {
			return fmt.Errorf("issuer URL: %w", err)
		}
	}

	if cfg.ClientSecret == "" {
		var existingSecret string
		if scanErr := s.db.QueryRowContext(ctx, "SELECT client_secret FROM oidc_config WHERE id = 1").Scan(&existingSecret); scanErr != nil && !errors.Is(scanErr, sql.ErrNoRows) {
			return fmt.Errorf("load existing oidc client secret: %w", scanErr)
		}
		if existingSecret != "" {
			dec, decErr := s.secrets.Decrypt(existingSecret)
			if decErr != nil {
				return fmt.Errorf("decrypt existing oidc client secret: %w", decErr)
			}
			cfg.ClientSecret = dec
		}
	}

	encSecret, encErr := s.secrets.Encrypt(cfg.ClientSecret)
	if encErr != nil {
		return fmt.Errorf("encrypt oidc client secret: %w", encErr)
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
		strings.TrimSpace(cfg.ClientID), encSecret, strings.TrimSpace(cfg.Scopes),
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
	if _, err := netutil.ValidateHTTPURL(issuerURL); err != nil {
		return nil, fmt.Errorf("issuer URL: %w", err)
	}

	provider, err := oidc.NewProvider(ctx, issuerURL)
	if err != nil {
		return nil, fmt.Errorf("oidc discovery failed: %w", redact.Error(err))
	}

	endpoint := provider.Endpoint()
	return &DiscoveryResult{
		Issuer:                issuerURL,
		AuthorizationEndpoint: endpoint.AuthURL,
		TokenEndpoint:         endpoint.TokenURL,
	}, nil
}

// BeginOIDCAuth initiates an OIDC Authorization Code flow with PKCE S256 and a random nonce.
func (s *Service) BeginOIDCAuth(ctx context.Context, redirectURI string) (authURL, state, verifier, nonce string, err error) {
	cfg, err := s.GetOIDCConfig(ctx)
	if err != nil {
		return "", "", "", "", err
	}
	if !cfg.Enabled || cfg.IssuerURL == "" || cfg.ClientID == "" {
		return "", "", "", "", errors.New("oidc is not enabled or configured")
	}

	if _, err := netutil.ValidateHTTPURL(cfg.IssuerURL); err != nil {
		return "", "", "", "", fmt.Errorf("issuer URL: %w", err)
	}

	provider, err := oidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		return "", "", "", "", fmt.Errorf("discover oidc provider: %w", redact.Error(err))
	}

	state, err = randomHex(24)
	if err != nil {
		return "", "", "", "", err
	}
	nonce, err = randomHex(24)
	if err != nil {
		return "", "", "", "", err
	}
	verifier = oauth2.GenerateVerifier()

	oauthCfg := buildOAuth2Config(cfg, provider, redirectURI)
	authURL = oauthCfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oidc.Nonce(nonce))
	return authURL, state, verifier, nonce, nil
}

// CompleteOIDCAuth exchanges the authorization code, verifies the ID token signature and nonce,
// enforces optional AdminGroup membership, links (when linkUserID != "") or provisions the user,
// and returns a new session token.
func (s *Service) CompleteOIDCAuth(ctx context.Context, redirectURI, code, verifier, expectedNonce, linkUserID, userAgent, ip string) (*User, string, error) {
	if strings.TrimSpace(expectedNonce) == "" {
		return nil, "", ErrInvalidOIDCNonce
	}

	cfg, err := s.GetOIDCConfig(ctx)
	if err != nil {
		return nil, "", err
	}
	if !cfg.Enabled || cfg.IssuerURL == "" || cfg.ClientID == "" {
		return nil, "", errors.New("oidc is not enabled or configured")
	}

	if _, err := netutil.ValidateHTTPURL(cfg.IssuerURL); err != nil {
		return nil, "", fmt.Errorf("issuer URL: %w", err)
	}

	provider, err := oidc.NewProvider(ctx, cfg.IssuerURL)
	if err != nil {
		return nil, "", fmt.Errorf("discover oidc provider: %w", redact.Error(err))
	}

	oauthCfg := buildOAuth2Config(cfg, provider, redirectURI)
	token, err := oauthCfg.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, "", fmt.Errorf("exchange oidc code: %w", redact.Error(err))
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
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(expectedNonce)) != 1 {
		return nil, "", ErrInvalidOIDCNonce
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
	if strings.TrimSpace(claims.Subject) == "" {
		return nil, "", errors.New("oidc id_token missing sub claim")
	}

	// Single-role admin model: when AdminGroup is configured, group membership is mandatory to sign in.
	if requiredGroup := strings.TrimSpace(cfg.AdminGroup); requiredGroup != "" {
		if !slices.Contains(claims.Groups, requiredGroup) {
			return nil, "", ErrOIDCGroupDenied
		}
	}

	user, err := s.findOrProvisionOIDCUser(
		ctx,
		cfg,
		idToken.Issuer,
		claims.Subject,
		claims.PreferredUsername,
		claims.Email,
		claims.Name,
		strings.TrimSpace(linkUserID),
	)
	if err != nil {
		return nil, "", err
	}

	_ = s.PurgeExpiredSessions(ctx)

	sessionToken, err := s.createSession(ctx, user.ID, "oidc", userAgent, ip, longSessionDuration)
	if err != nil {
		return nil, "", err
	}

	return user, sessionToken, nil
}

// UnlinkOIDC detaches the OIDC issuer/subject from userID if a local password is already configured.
func (s *Service) UnlinkOIDC(ctx context.Context, userID string) error {
	var passwordHash string
	err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id = ?", userID).Scan(&passwordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lookup user for oidc unlink: %w", err)
	}
	if passwordHash == "" {
		return ErrCannotUnlinkOnlyAuth
	}

	_, err = s.db.ExecContext(ctx,
		"UPDATE users SET oidc_issuer = '', oidc_subject = '', updated_at = ? WHERE id = ?",
		time.Now().UTC(), userID,
	)
	if err != nil {
		return fmt.Errorf("unlink oidc identity: %w", err)
	}
	return nil
}

func (s *Service) findOrProvisionOIDCUser(
	ctx context.Context,
	cfg *OIDCConfig,
	issuer, subject, preferredUsername, email, displayName, linkUserID string,
) (*User, error) {
	now := time.Now().UTC()

	// 1. Explicit linking initiated from an already-authenticated session.
	if linkUserID != "" {
		var existingOwnerID string
		err := s.db.QueryRowContext(ctx,
			"SELECT id FROM users WHERE oidc_issuer = ? AND oidc_subject = ?",
			issuer, subject,
		).Scan(&existingOwnerID)
		if err == nil && existingOwnerID != linkUserID {
			return nil, ErrOIDCAlreadyLinked
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("check oidc subject ownership: %w", err)
		}

		res, err := s.db.ExecContext(ctx, `
			UPDATE users
			SET oidc_issuer = ?,
			    oidc_subject = ?,
			    email = CASE WHEN email = '' THEN ? ELSE email END,
			    display_name = CASE WHEN display_name = '' THEN ? ELSE display_name END,
			    role = 'admin',
			    updated_at = ?
			WHERE id = ?`,
			issuer, subject, strings.TrimSpace(email), strings.TrimSpace(displayName), now, linkUserID,
		)
		if err != nil {
			return nil, fmt.Errorf("link oidc identity: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, ErrNotFound
		}

		return s.loadUserByID(ctx, linkUserID)
	}

	// 2. Standard OIDC login: look up strictly by (oidc_issuer, oidc_subject).
	var user User
	var passwordHash string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, display_name, email, password_hash, oidc_issuer, created_at
		FROM users WHERE oidc_issuer = ? AND oidc_subject = ?`, issuer, subject,
	).Scan(&user.ID, &user.Username, &user.DisplayName, &user.Email, &passwordHash, &user.OIDCIssuer, &user.CreatedAt)
	if err == nil {
		user.Role = "admin"
		user.HasPassword = passwordHash != ""
		return &user, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("lookup oidc user: %w", err)
	}

	// Never implicitly link by matching preferred_username/email against existing local accounts!
	if !cfg.AutoRegister {
		return nil, ErrUnauthorized
	}

	baseUsername := strings.TrimSpace(preferredUsername)
	if baseUsername == "" {
		baseUsername = strings.TrimSpace(email)
	}
	if baseUsername == "" {
		baseUsername = "oidc-" + subject[:min(8, len(subject))]
	}

	username, err := s.allocateUniqueUsername(ctx, baseUsername, subject)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(displayName) == "" {
		displayName = username
	}

	user = User{
		ID:          uuid.NewString(),
		Username:    username,
		DisplayName: strings.TrimSpace(displayName),
		Email:       strings.TrimSpace(email),
		Role:        "admin",
		HasPassword: false,
		OIDCIssuer:  issuer,
		CreatedAt:   now,
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, email, password_hash, role, oidc_issuer, oidc_subject, created_at, updated_at)
		VALUES (?, ?, ?, ?, '', 'admin', ?, ?, ?, ?)`,
		user.ID, user.Username, user.DisplayName, user.Email, issuer, subject, now, now,
	)
	if err != nil {
		return nil, fmt.Errorf("provision oidc user: %w", err)
	}

	return &user, nil
}

func (s *Service) allocateUniqueUsername(ctx context.Context, base, subject string) (string, error) {
	if runes := []rune(base); len(runes) > 48 {
		base = strings.TrimSpace(string(runes[:48]))
	}
	if base == "" {
		base = "oidc-admin"
	}
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE LOWER(username) = LOWER(?)", base).Scan(&count); err != nil {
		return "", fmt.Errorf("check username collision: %w", err)
	}
	if count == 0 {
		return base, nil
	}

	cleanSuffix := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, subject)
	if len(cleanSuffix) > 6 {
		cleanSuffix = cleanSuffix[:6]
	}
	if cleanSuffix != "" {
		cand := base + "-" + strings.ToLower(cleanSuffix)
		if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE LOWER(username) = LOWER(?)", cand).Scan(&count); err == nil && count == 0 {
			return cand, nil
		}
	}

	rnd, err := randomHex(3)
	if err != nil {
		return "", err
	}
	return base + "-" + rnd, nil
}

func (s *Service) loadUserByID(ctx context.Context, id string) (*User, error) {
	var u User
	var passwordHash string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, display_name, email, password_hash, oidc_issuer, created_at
		FROM users WHERE id = ?`, id,
	).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Email, &passwordHash, &u.OIDCIssuer, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.Role = "admin"
	u.HasPassword = passwordHash != ""
	return &u, nil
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
