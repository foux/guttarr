package auth_test

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type mockOIDCServer struct {
	server    *httptest.Server
	privKey   *rsa.PrivateKey
	kid       string
	nextNonce string
}

func newMockOIDCServer(t *testing.T, subject, username, email string, groups []string) *mockOIDCServer {
	t.Helper()

	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)

	m := &mockOIDCServer{
		privKey: privKey,
		kid:     "test-key-1",
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                m.server.URL,
			"authorization_endpoint":                m.server.URL + "/authorize",
			"token_endpoint":                        m.server.URL + "/token",
			"jwks_uri":                              m.server.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
			"code_challenge_methods_supported":      []string{"S256"},
		})
	})

	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		pub := &m.privKey.PublicKey
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{
				{
					"kty": "RSA",
					"use": "sig",
					"alg": "RS256",
					"kid": m.kid,
					"n":   base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
				},
			},
		})
	})

	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		require.NotEmpty(t, r.FormValue("code_verifier"), "PKCE code_verifier must be sent")

		claims := map[string]any{
			"iss":                m.server.URL,
			"sub":                subject,
			"aud":                "guttarr-client",
			"exp":                time.Now().Add(time.Hour).Unix(),
			"iat":                time.Now().Unix(),
			"preferred_username": username,
			"email":              email,
			"name":               "Foux Admin",
			"groups":             groups,
		}
		if m.nextNonce != "" {
			claims["nonce"] = m.nextNonce
		}
		idToken := m.signIDToken(t, claims)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "mock-access-token",
			"token_type":   "Bearer",
			"expires_in":   3600,
			"id_token":     idToken,
		})
	})

	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockOIDCServer) signIDToken(t *testing.T, claims map[string]any) string {
	t.Helper()
	headerJSON, err := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": m.kid})
	require.NoError(t, err)
	claimsJSON, err := json.Marshal(claims)
	require.NoError(t, err)

	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	hash := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, m.privKey, crypto.SHA256, hash[:])
	require.NoError(t, err)

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestOIDCDiscoveryAndCompleteFlow(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)
	mockIDP := newMockOIDCServer(t, "oidc-sub-42", "foux", "foux@example.com", []string{"guttarr-admins"})

	// Test discovery endpoint helper.
	disc, err := svc.TestOIDCDiscovery(ctx, mockIDP.server.URL)
	require.NoError(t, err)
	assert.Equal(t, mockIDP.server.URL+"/authorize", disc.AuthorizationEndpoint)
	assert.Equal(t, mockIDP.server.URL+"/token", disc.TokenEndpoint)

	// Save OIDC config.
	err = svc.UpdateOIDCConfig(ctx, auth.OIDCConfig{
		Enabled:      true,
		DisplayName:  "Authentik",
		IssuerURL:    mockIDP.server.URL,
		ClientID:     "guttarr-client",
		ClientSecret: "guttarr-secret",
		Scopes:       "openid profile email groups",
		AdminGroup:   "guttarr-admins",
		AutoRegister: true,
	})
	require.NoError(t, err)

	// Begin OIDC auth generates PKCE verifier, nonce, and authorization URL.
	authURL, state, verifier, nonce, err := svc.BeginOIDCAuth(ctx, "https://guttarr.example.com/api/v1/auth/oidc/callback")
	require.NoError(t, err)
	assert.Contains(t, authURL, mockIDP.server.URL+"/authorize")
	assert.Contains(t, authURL, "code_challenge_method=S256")
	assert.Contains(t, authURL, "nonce="+nonce)
	assert.NotEmpty(t, state)
	assert.NotEmpty(t, verifier)
	assert.NotEmpty(t, nonce)

	// Mismatched nonce must be rejected.
	mockIDP.nextNonce = "wrong-nonce"
	_, _, err = svc.CompleteOIDCAuth(
		ctx,
		"https://guttarr.example.com/api/v1/auth/oidc/callback",
		"mock-auth-code",
		verifier,
		nonce,
		"",
		"Firefox/130",
		"10.0.0.5",
	)
	require.ErrorIs(t, err, auth.ErrInvalidOIDCNonce)

	// Valid nonce succeeds, provisions admin user, and returns session.
	mockIDP.nextNonce = nonce
	user, sessionToken, err := svc.CompleteOIDCAuth(
		ctx,
		"https://guttarr.example.com/api/v1/auth/oidc/callback",
		"mock-auth-code",
		verifier,
		nonce,
		"",
		"Firefox/130",
		"10.0.0.5",
	)
	require.NoError(t, err)
	assert.Equal(t, "foux", user.Username)
	assert.Equal(t, "admin", user.Role)
	assert.NotEmpty(t, sessionToken)

	// Verify session is valid and recorded as OIDC.
	authUser, sess, err := svc.AuthenticateSession(ctx, sessionToken)
	require.NoError(t, err)
	assert.Equal(t, user.ID, authUser.ID)
	assert.Equal(t, "oidc", sess.AuthMethod)
}

func TestOIDCNoImplicitUsernameTakeoverAndExplicitLink(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)

	// 1. Create initial local admin account "foux".
	localAdmin, err := svc.SetupAdmin(ctx, "foux", "local-password-123")
	require.NoError(t, err)

	// 2. An external OIDC user also has preferred_username="foux" on the IdP.
	mockIDP := newMockOIDCServer(t, "idp-sub-999", "foux", "impersonator@example.com", []string{"guttarr-admins"})

	// With AutoRegister=false, OIDC login MUST be rejected (never silently linking to local "foux"!).
	require.NoError(t, svc.UpdateOIDCConfig(ctx, auth.OIDCConfig{
		Enabled:      true,
		DisplayName:  "Authentik",
		IssuerURL:    mockIDP.server.URL,
		ClientID:     "guttarr-client",
		ClientSecret: "guttarr-secret",
		AdminGroup:   "guttarr-admins",
		AutoRegister: false,
	}))

	_, _, verifier, nonce, err := svc.BeginOIDCAuth(ctx, "https://guttarr.example.com/api/v1/auth/oidc/callback")
	require.NoError(t, err)
	mockIDP.nextNonce = nonce

	_, _, err = svc.CompleteOIDCAuth(ctx, "https://guttarr.example.com/api/v1/auth/oidc/callback", "code1", verifier, nonce, "", "UA", "10.0.0.9")
	require.ErrorIs(t, err, auth.ErrUnauthorized)

	// Even with AutoRegister=true, an unknown OIDC subject with preferred_username="foux"
	// MUST create a distinct account rather than hijacking localAdmin.
	require.NoError(t, svc.UpdateOIDCConfig(ctx, auth.OIDCConfig{
		Enabled:      true,
		DisplayName:  "Authentik",
		IssuerURL:    mockIDP.server.URL,
		ClientID:     "guttarr-client",
		ClientSecret: "guttarr-secret",
		AdminGroup:   "guttarr-admins",
		AutoRegister: true,
	}))
	_, _, verifier2, nonce2, err := svc.BeginOIDCAuth(ctx, "https://guttarr.example.com/api/v1/auth/oidc/callback")
	require.NoError(t, err)
	mockIDP.nextNonce = nonce2

	autoUser, _, err := svc.CompleteOIDCAuth(ctx, "https://guttarr.example.com/api/v1/auth/oidc/callback", "code2", verifier2, nonce2, "", "UA", "10.0.0.9")
	require.NoError(t, err)
	assert.NotEqual(t, localAdmin.ID, autoUser.ID, "OIDC auto-register must never take over an existing local user")
	assert.NotEqual(t, "foux", autoUser.Username, "disambiguated username expected on collision")
	assert.Equal(t, "admin", autoUser.Role)

	// OIDC-only user without a local password cannot unlink OIDC and lock themselves out.
	err = svc.UnlinkOIDC(ctx, autoUser.ID)
	require.ErrorIs(t, err, auth.ErrCannotUnlinkOnlyAuth)

	// 3. Explicit account linking by the authenticated localAdmin binds their own IdP identity cleanly.
	realFouxIDP := newMockOIDCServer(t, "real-foux-sub", "foux", "foux@example.com", []string{"guttarr-admins"})
	require.NoError(t, svc.UpdateOIDCConfig(ctx, auth.OIDCConfig{
		Enabled:      true,
		DisplayName:  "Authentik",
		IssuerURL:    realFouxIDP.server.URL,
		ClientID:     "guttarr-client",
		ClientSecret: "guttarr-secret",
		AdminGroup:   "guttarr-admins",
		AutoRegister: false,
	}))
	_, _, verifier3, nonce3, err := svc.BeginOIDCAuth(ctx, "https://guttarr.example.com/api/v1/auth/oidc/callback")
	require.NoError(t, err)
	realFouxIDP.nextNonce = nonce3

	linkedUser, _, err := svc.CompleteOIDCAuth(ctx, "https://guttarr.example.com/api/v1/auth/oidc/callback", "code3", verifier3, nonce3, localAdmin.ID, "UA", "10.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, localAdmin.ID, linkedUser.ID)
	assert.Equal(t, realFouxIDP.server.URL, linkedUser.OIDCIssuer)

	// Subsequent normal OIDC login (linkUserID="") signs into localAdmin!
	_, _, verifier4, nonce4, err := svc.BeginOIDCAuth(ctx, "https://guttarr.example.com/api/v1/auth/oidc/callback")
	require.NoError(t, err)
	realFouxIDP.nextNonce = nonce4
	subsequentUser, _, err := svc.CompleteOIDCAuth(ctx, "https://guttarr.example.com/api/v1/auth/oidc/callback", "code4", verifier4, nonce4, "", "UA", "10.0.0.1")
	require.NoError(t, err)
	assert.Equal(t, localAdmin.ID, subsequentUser.ID)

	// Unlinking OIDC succeeds for localAdmin because they have a local password.
	require.NoError(t, svc.UnlinkOIDC(ctx, localAdmin.ID))
}

func TestOIDCAdminGroupActsAsMandatoryAccessGate(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)

	nonMemberIDP := newMockOIDCServer(t, "family-sub-1", "alice", "alice@example.com", []string{"jellyfin-users"})
	require.NoError(t, svc.UpdateOIDCConfig(ctx, auth.OIDCConfig{
		Enabled:      true,
		DisplayName:  "Authentik",
		IssuerURL:    nonMemberIDP.server.URL,
		ClientID:     "guttarr-client",
		ClientSecret: "guttarr-secret",
		AdminGroup:   "guttarr-admins",
		AutoRegister: true,
	}))

	_, _, verifier, nonce, err := svc.BeginOIDCAuth(ctx, "https://guttarr.example.com/api/v1/auth/oidc/callback")
	require.NoError(t, err)
	nonMemberIDP.nextNonce = nonce

	_, _, err = svc.CompleteOIDCAuth(ctx, "https://guttarr.example.com/api/v1/auth/oidc/callback", "code", verifier, nonce, "", "UA", "10.0.0.2")
	require.ErrorIs(t, err, auth.ErrOIDCGroupDenied)
}
