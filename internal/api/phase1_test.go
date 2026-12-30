package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestServer(t *testing.T) *api.Server {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "api.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	return api.NewServer(api.Options{
		DB:        db,
		Version:   "0.1.0-test",
		PublicURL: "https://guttarr.example.com",
	})
}

func TestPhase1AuthAndRootFoldersFlow(t *testing.T) {
	srv := newTestServer(t)

	// 1. Unauthenticated access to root folders returns 401.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/root-folders", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	// 2. Auth status reports needs_setup=true.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/auth/status", nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var status struct {
		NeedsSetup      bool   `json:"needs_setup"`
		Authenticated   bool   `json:"authenticated"`
		OIDCRedirectURI string `json:"oidc_redirect_uri"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &status))
	assert.True(t, status.NeedsSetup)
	assert.False(t, status.Authenticated)
	assert.Equal(t, "https://guttarr.example.com/api/v1/auth/oidc/callback", status.OIDCRedirectURI)

	// 3. Setup initial admin account & capture session cookie.
	setupBody := bytes.NewBufferString(`{"username":"foux","password":"strong-password-123"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", setupBody)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookies := rec.Result().Cookies()
	require.NotEmpty(t, cookies)
	sessionCookie := cookies[0]

	// 4. Create an API key using the session cookie.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/api-keys", bytes.NewBufferString(`{"name":"Prowlarr"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var keyResp struct {
		RawKey string `json:"raw_key"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &keyResp))
	assert.Contains(t, keyResp.RawKey, "gtr_live_")

	// 5. Create a Root Folder authenticated via X-Api-Key.
	dir := t.TempDir()
	rfPayload, _ := json.Marshal(map[string]string{
		"name":                      "BD Franco-Belge",
		"path":                      dir,
		"media_type":                "bd",
		"default_metadata_provider": "bedetheque",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/root-folders", bytes.NewReader(rfPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", keyResp.RawKey)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var created struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	assert.Equal(t, "BD Franco-Belge", created.Name)

	// 6. List Root Folders using session cookie.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/root-folders", nil)
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "BD Franco-Belge")

	// 7. Delete Root Folder.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/root-folders/"+created.ID, nil)
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(sessionCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusNoContent, rec.Code)
}
