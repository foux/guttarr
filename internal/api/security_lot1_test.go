package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/auth"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSecurityLot1RateLimitBodyLimitPasswordChangeAndErrorRedaction(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "lot1.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	srv := NewServer(Options{
		DB:        db,
		Version:   "0.2.0-test",
		PublicURL: "https://guttarr.example.com",
	})

	// 1. Setup admin account.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup",
		bytes.NewBufferString(`{"username":"foux","password":"initial-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.10:54321"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	sessCookie1 := rec.Result().Cookies()[0]

	// 2. Request body size limit: valid short password with < 1 MiB padding succeeds (200),
	// whereas > 1 MiB JSON whitespace padding is rejected by maxRequestBodyMiddleware (not password length).
	underLimitPayload := `{"username":"foux","password":"initial-password-123"}` + strings.Repeat(" ", 64*1024)
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/auth/login", strings.NewReader(underLimitPayload))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.98:50000"
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	overLimitPayload := `{"username":"foux","password":"initial-password-123"}` + strings.Repeat(" ", (1<<20)+1024)
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/auth/login", strings.NewReader(overLimitPayload))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.99:50000"
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	assert.Contains(t, strings.ToLower(rec.Body.String()), "too large")

	// 3. Repeated failed login attempts from an IP trigger 429 Too Many Requests, EVEN when rotating X-Forwarded-For from an untrusted peer!
	var saw429 bool
	for i := 0; i < 12; i++ {
		req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/auth/login",
			bytes.NewBufferString(`{"username":"foux","password":"wrong-password"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.51.100.%d", 120+i))
		req.Header.Set("X-Real-IP", fmt.Sprintf("198.51.100.%d", 150+i))
		req.Header.Set("True-Client-IP", fmt.Sprintf("198.51.100.%d", 180+i))
		req.RemoteAddr = "203.0.113.77:40000"
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code == http.StatusTooManyRequests {
			saw429 = true
			break
		}
	}
	assert.True(t, saw429, "expected HTTP 429 after repeated failed login attempts even with spoofed forwarding headers")

	// Different IP can still log in cleanly.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		bytes.NewBufferString(`{"username":"foux","password":"initial-password-123","remember_me":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.11:54321"
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	sessCookie2 := rec.Result().Cookies()[0]

	// 4. POST /api/v1/auth/password rotates password and revokes sessCookie1 while keeping sessCookie2 active.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/password",
		bytes.NewBufferString(`{"current_password":"initial-password-123","new_password":"rotated-password-456"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(sessCookie2)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// sessCookie2 remains authenticated.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/root-folders", nil)
	req.AddCookie(sessCookie2)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)

	// sessCookie1 was revoked.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/root-folders", nil)
	req.AddCookie(sessCookie1)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 5. Outbound Comic Vine & Torznab network errors never leak API keys in HTTP responses.
	deadSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	deadURL := deadSrv.URL
	deadSrv.Close()

	req = httptest.NewRequest(http.MethodPut, "/api/v1/providers/comicvine",
		bytes.NewBufferString(`{"enabled":true,"base_url":"`+deadURL+`","api_key":"CV_TOP_SECRET_KEY_777"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(sessCookie2)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	req = httptest.NewRequest(http.MethodGet, "/api/v1/metadata/search?provider=comicvine&query=Batman", nil)
	req.AddCookie(sessCookie2)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadGateway, rec.Code)
	assert.NotContains(t, rec.Body.String(), "CV_TOP_SECRET_KEY_777")

	req = httptest.NewRequest(http.MethodPost, "/api/v1/indexers",
		bytes.NewBufferString(`{"name":"DeadIdx","protocol":"torznab","url":"`+deadURL+`/api","api_key":"TORZ_SECRET_888"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(sessCookie2)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// Disable Bedetheque / Prowlarr interference; run preview RSS sync against dead Torznab indexer.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/automation/rss/preview", bytes.NewBufferString(`{}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(sessCookie2)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadGateway, rec.Code)
	assert.NotContains(t, rec.Body.String(), "TORZ_SECRET_888")
}

func TestSSERevokedSessionDisconnectAndStreamCap(t *testing.T) {
	origInterval := sseHeartbeatInterval
	origMaxStreams := maxConcurrentSSEStreams
	sseHeartbeatInterval = 25 * time.Millisecond
	maxConcurrentSSEStreams = 1
	t.Cleanup(func() {
		sseHeartbeatInterval = origInterval
		maxConcurrentSSEStreams = origMaxStreams
	})

	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "ssecap.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	srv := NewServer(Options{DB: db})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/v1/auth/setup", "application/json",
		bytes.NewBufferString(`{"username":"admin","password":"strong-password-123"}`))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	cookies := resp.Cookies()
	_ = resp.Body.Close()

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req1, err := http.NewRequestWithContext(reqCtx, http.MethodGet, ts.URL+"/api/v1/jobs/stream", nil)
	require.NoError(t, err)
	for _, c := range cookies {
		req1.AddCookie(c)
	}
	sse1, err := http.DefaultClient.Do(req1)
	require.NoError(t, err)
	defer func() { _ = sse1.Body.Close() }()
	require.Equal(t, http.StatusOK, sse1.StatusCode)

	reader := bufio.NewReader(sse1.Body)
	line, err := reader.ReadString('\n')
	require.NoError(t, err)
	assert.Equal(t, ": connected\n", line)

	// Second concurrent SSE stream exceeds maxConcurrentSSEStreams=1 -> 429 Too Many Requests.
	req2, err := http.NewRequestWithContext(reqCtx, http.MethodGet, ts.URL+"/api/v1/jobs/stream", nil)
	require.NoError(t, err)
	for _, c := range cookies {
		req2.AddCookie(c)
	}
	sse2, err := http.DefaultClient.Do(req2)
	require.NoError(t, err)
	_ = sse2.Body.Close()
	assert.Equal(t, http.StatusTooManyRequests, sse2.StatusCode)

	// Logout revokes session -> open SSE stream must close on the next heartbeat tick!
	logoutReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, ts.URL+"/api/v1/auth/logout", nil)
	require.NoError(t, err)
	logoutReq.Header.Set("X-Guttarr-Request", "1")
	for _, c := range cookies {
		logoutReq.AddCookie(c)
	}
	logoutResp, err := http.DefaultClient.Do(logoutReq)
	require.NoError(t, err)
	var logoutOut struct {
		OK bool `json:"ok"`
	}
	_ = json.NewDecoder(logoutResp.Body).Decode(&logoutOut)
	_ = logoutResp.Body.Close()
	assert.True(t, logoutOut.OK)

	// Drain remaining buffered lines; stream must reach EOF promptly after heartbeat check.
	done := make(chan error, 1)
	go func() {
		for {
			if _, rErr := reader.ReadString('\n'); rErr != nil {
				done <- rErr
				return
			}
		}
	}()
	select {
	case streamErr := <-done:
		assert.ErrorIs(t, streamErr, io.EOF)
	case <-time.After(750 * time.Millisecond):
		t.Fatal("expected SSE stream to terminate promptly with EOF after session revocation")
	}
}

func TestOIDCLinkBoundToInitiatingSession(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "linkbind.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                "http://" + r.Host,
			"authorization_endpoint":                "http://" + r.Host + "/authorize",
			"token_endpoint":                        "http://" + r.Host + "/token",
			"jwks_uri":                              "http://" + r.Host + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	}))
	defer idp.Close()

	srv := NewServer(Options{
		DB:             db,
		PublicURL:      "https://guttarr.example.com",
		TrustedProxies: []string{"192.0.2.0/24"},
	})

	// Setup User A and capture Session A cookie.
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/auth/setup",
		bytes.NewBufferString(`{"username":"alice","password":"alice-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	aliceCookie := rec.Result().Cookies()[0]

	// Enable OIDC config.
	req = httptest.NewRequestWithContext(ctx, http.MethodPut, "/api/v1/auth/oidc/config",
		bytes.NewBufferString(`{"enabled":true,"display_name":"SSO","issuer_url":"`+idp.URL+`","client_id":"guttarr","scopes":"openid profile","auto_register":false}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(aliceCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// User A initiates ?mode=link.
	req = httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/auth/oidc/login?mode=link", nil)
	req.AddCookie(aliceCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	flowCookies := rec.Result().Cookies()

	var stateVal string
	for _, c := range flowCookies {
		if c.Name == oidcStateCookieName {
			stateVal = c.Value
		}
	}
	require.NotEmpty(t, stateVal)

	// Insert User B and log in as User B in another tab.
	bobHash, err := auth.HashPassword("bob-password-123")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, email, password_hash, role)
		VALUES ('user-b', 'bob', 'Bob', 'bob@example.com', ?, 'admin')`, bobHash)
	require.NoError(t, err)

	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/auth/login",
		bytes.NewBufferString(`{"username":"bob","password":"bob-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	bobCookie := rec.Result().Cookies()[0]

	// Completing Alice's pending link callback under Bob's session MUST be rejected before token exchange!
	req = httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/auth/oidc/callback?state="+stateVal+"&code=testcode", nil)
	req.AddCookie(bobCookie)
	for _, c := range flowCookies {
		req.AddCookie(c)
	}
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	assert.Contains(t, rec.Header().Get("Location"), "session")
}

func TestOIDCHTTPLinkGuardCookieFlagsAndUnlinkEndpoint(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "oidchttp.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	srv := NewServer(Options{
		DB:        db,
		PublicURL: "https://guttarr.example.com",
	})

	// 1. Unauthenticated ?mode=link redirects to /?oidc_error=...
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/login?mode=link", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	assert.Contains(t, rec.Header().Get("Location"), "/?oidc_error=")

	// 2. Callback error clears ephemeral OIDC cookies while preserving HttpOnly, Secure, and SameSite=Lax.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/oidc/callback?state=bad", nil)
	req.Header.Set("X-Forwarded-Proto", "https")
	req.AddCookie(&http.Cookie{Name: oidcLinkCookieName, Value: "1"})
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusFound, rec.Code)
	assert.Contains(t, rec.Header().Get("Location"), "/settings/auth?oidc_error=")
	cleared := rec.Result().Cookies()
	require.Len(t, cleared, 4)
	for _, c := range cleared {
		assert.True(t, c.HttpOnly, "cleared cookie %s must preserve HttpOnly", c.Name)
		assert.True(t, c.Secure, "cleared cookie %s must preserve Secure on HTTPS", c.Name)
		assert.Equal(t, http.SameSiteLaxMode, c.SameSite)
		assert.Less(t, c.MaxAge, 0)
	}

	// 3. Setup an OIDC-only user (empty password_hash) and verify /api/v1/auth/oidc/unlink safety guard.
	_, err = db.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, email, password_hash, oidc_issuer, oidc_subject, role)
		VALUES ('oidc-u1', 'ssoadmin', 'SSO Admin', 'sso@example.com', '', 'https://idp.example.com', 'sub-999', 'admin')`)
	require.NoError(t, err)
	_, apiKey, err := srv.auth.CreateAPIKey(ctx, "oidc-u1", "test-key")
	require.NoError(t, err)

	// Unlinking OIDC without a local password set returns 400 Bad Request.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/oidc/unlink", nil)
	req.Header.Set("X-Api-Key", apiKey)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Setting a local password via POST /api/v1/auth/password succeeds without current_password when HasPassword=false.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/password",
		bytes.NewBufferString(`{"new_password":"newly-set-local-password"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", apiKey)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// Unlinking OIDC now succeeds cleanly.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/oidc/unlink", nil)
	req.Header.Set("X-Api-Key", apiKey)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
}
