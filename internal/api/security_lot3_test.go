package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupSecurityLot3Server(t *testing.T, publicURL string) (*api.Server, *http.Cookie) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "lot3.db")
	db, err := database.Open(context.Background(), dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	staticFS := fstest.MapFS{
		"index.html": {Data: []byte("<!doctype html><html><body>Guttarr</body></html>")},
	}

	srv := api.NewServer(api.Options{
		DB:        db,
		Version:   "0.3.0-lot3",
		PublicURL: publicURL,
		StaticFS:  staticFS,
	})

	body, _ := json.Marshal(map[string]string{
		"username": "admin",
		"password": "password1234",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var sessCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "guttarr_session" {
			sessCookie = c
		}
	}
	require.NotNil(t, sessCookie)
	return srv, sessCookie
}

func TestSecurityLot3HeadersOnAPIAndSPA(t *testing.T) {
	srv, _ := setupSecurityLot3Server(t, "https://guttarr.example.com")

	for _, path := range []string{"/api/v1/health", "/"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, path)

		assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"), path)
		assert.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"), path)
		assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"), path)
		assert.Equal(t, "camera=(), microphone=(), geolocation=()", rec.Header().Get("Permissions-Policy"), path)

		csp := rec.Header().Get("Content-Security-Policy")
		assert.Contains(t, csp, "default-src 'self'", path)
		assert.Contains(t, csp, "script-src 'self'", path)
		assert.Contains(t, csp, "frame-ancestors 'none'", path)
		assert.Contains(t, csp, "base-uri 'self'", path)
		assert.Contains(t, csp, "form-action 'self'", path)
	}
}

func TestSecurityLot3CSRFProtection(t *testing.T) {
	srv, sessCookie := setupSecurityLot3Server(t, "https://guttarr.example.com")

	// Create an API key (with valid anti-CSRF header) so we can verify X-Api-Key bypass.
	createKeyBody := []byte(`{"name":"prowlarr-sync"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/api-keys", bytes.NewReader(createKeyBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.Header.Set("Origin", "https://guttarr.example.com")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(sessCookie)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var keyResp struct {
		RawKey string `json:"raw_key"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &keyResp))
	require.NotEmpty(t, keyResp.RawKey)

	// 1. Cookie-authenticated mutation without X-Guttarr-Request -> 403.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.AddCookie(sessCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Contains(t, rec.Body.String(), "X-Guttarr-Request")

	// 2. Sibling subdomain Sec-Fetch-Site: same-site -> 403.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.Header.Set("X-Guttarr-Request", "1")
	req.Header.Set("Sec-Fetch-Site", "same-site")
	req.AddCookie(sessCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// 3. Cross-site Sec-Fetch-Site -> 403.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
	req.Header.Set("X-Guttarr-Request", "1")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.AddCookie(sessCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// 4. Sibling subdomain Origin mismatch and "null" Origin -> 403.
	for _, badOrigin := range []string{"https://other.example.com", "http://guttarr.example.com", "null"} {
		req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil)
		req.Header.Set("X-Guttarr-Request", "1")
		req.Header.Set("Origin", badOrigin)
		req.AddCookie(sessCookie)
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code, badOrigin)
	}

	// 5. Unauthenticated login POST from cross-origin / same-site -> 403.
	loginBody := []byte(`{"username":"admin","password":"password1234"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "https://evil.example.com")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader(loginBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-site")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// 6. X-Api-Key mutation works without X-Guttarr-Request header.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/api-keys", bytes.NewReader([]byte(`{"name":"second-key"}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", keyResp.RawKey)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestSecurityLot3SafeCBLContentDisposition(t *testing.T) {
	srv, sessCookie := setupSecurityLot3Server(t, "https://guttarr.example.com")

	adversarialXML := `<ReadingList><Name>Test "Evil"&#13;&#10;/..\path</Name><Books></Books></ReadingList>`
	payload, _ := json.Marshal(map[string]string{
		"xml": adversarialXML,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/reading-lists/import", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(sessCookie)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var imported struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &imported))
	require.NotEmpty(t, imported.ID)

	expReq := httptest.NewRequest(http.MethodGet, "/api/v1/reading-lists/"+imported.ID+"/export", nil)
	expReq.AddCookie(sessCookie)
	expRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(expRec, expReq)
	require.Equal(t, http.StatusOK, expRec.Code)

	cd := expRec.Header().Get("Content-Disposition")
	mediaType, params, err := mime.ParseMediaType(cd)
	require.NoError(t, err, cd)
	assert.Equal(t, "attachment", mediaType)
	assert.NotContains(t, params["filename"], `"`)
	assert.NotContains(t, params["filename"], `/`)
	assert.NotContains(t, params["filename"], `\`)
	assert.NotContains(t, params["filename"], "\r")
	assert.NotContains(t, params["filename"], "\n")
	assert.True(t, len(params["filename"]) > 4)
}

func TestSecurityLot3OIDCRequiresPublicURLAndURLSchemeValidation(t *testing.T) {
	srv, sessCookie := setupSecurityLot3Server(t, "")

	// Enabling OIDC without GUTTARR_PUBLIC_URL must return 400.
	oidcPayload := []byte(`{"enabled":true,"issuer_url":"https://idp.example.com","client_id":"guttarr"}`)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/auth/oidc/config", bytes.NewReader(oidcPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(sessCookie)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.Contains(t, rec.Body.String(), "GUTTARR_PUBLIC_URL")

	// OIDC login and callback refuse to synthesize redirect URI from Host header when PublicURL is empty.
	for _, path := range []string{"/api/v1/auth/oidc/login", "/api/v1/auth/oidc/callback?state=x&code=y"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = "evil.example.com"
		rr := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rr, r)
		assert.Equal(t, http.StatusFound, rr.Code, path)
		assert.Contains(t, rr.Header().Get("Location"), "GUTTARR_PUBLIC_URL", path)
	}

	// When PublicURL and TrustedProxies are unset, HTTPS Origin behind plain HTTP proxy
	// returns an actionable 403 error referencing GUTTARR_PUBLIC_URL / GUTTARR_TRUSTED_PROXIES.
	proxyReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", bytes.NewReader([]byte(`{"username":"admin","password":"password1234"}`)))
	proxyReq.Host = "guttarr.example.com"
	proxyReq.Header.Set("Content-Type", "application/json")
	proxyReq.Header.Set("Origin", "https://guttarr.example.com")
	proxyRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(proxyRec, proxyReq)
	assert.Equal(t, http.StatusForbidden, proxyRec.Code)
	assert.Contains(t, proxyRec.Body.String(), "GUTTARR_PUBLIC_URL")
	assert.Contains(t, proxyRec.Body.String(), "GUTTARR_TRUSTED_PROXIES")

	// Reject non-HTTP(S) schemes on OIDC config, Prowlarr, indexer, download client, and notification channel.
	badCases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPut, "/api/v1/auth/oidc/config", `{"enabled":false,"issuer_url":"file:///etc/passwd","client_id":"c"}`},
		{http.MethodPut, "/api/v1/settings/prowlarr", `{"enabled":true,"url":"javascript:alert(1)","api_key":"k"}`},
		{http.MethodPost, "/api/v1/indexers", `{"name":"bad","protocol":"torznab","url":"ftp://example.com/api"}`},
		{http.MethodPost, "/api/v1/download-clients", `{"name":"bad","client_type":"qbittorrent","url":"file:///tmp","enabled":true}`},
		{http.MethodPost, "/api/v1/notifications", `{"name":"bad","provider":"webhook","url":"gopher://127.0.0.1:70","enabled":true}`},
	}
	for _, tc := range badCases {
		r := httptest.NewRequest(tc.method, tc.path, bytes.NewReader([]byte(tc.body)))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Guttarr-Request", "1")
		r.AddCookie(sessCookie)
		rr := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rr, r)
		assert.Equal(t, http.StatusBadRequest, rr.Code, tc.path)
	}
}
