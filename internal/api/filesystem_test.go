package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/auth"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilesystemBrowseEndpointAuthAndSecurity(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "fs.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	baseDir := t.TempDir()
	resolvedBase, err := filepath.EvalSymlinks(baseDir)
	require.NoError(t, err)
	allowedDir := filepath.Join(resolvedBase, "medias")
	outsideDir := filepath.Join(resolvedBase, "private")
	require.NoError(t, os.MkdirAll(filepath.Join(allowedDir, "BDs", "Tous-publics"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(allowedDir, ".hidden"), 0o755))
	require.NoError(t, os.MkdirAll(outsideDir, 0o755))

	srv := api.NewServer(api.Options{
		DB:          db,
		Version:     "0.1.0-test",
		BrowseRoots: []string{allowedDir},
	})

	// 1. Unauthenticated request returns 401.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/filesystem/browse", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	// 2. Setup admin account and capture session cookie.
	setupBody := bytes.NewBufferString(`{"username":"admin","password":"strong-password-123"}`)
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", setupBody)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	adminCookie := rec.Result().Cookies()[0]

	// 3. Invalid X-Api-Key returns 401; valid X-Api-Key (even on legacy role='user' row) is treated as admin under single-role model.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/filesystem/browse", nil)
	req.Header.Set("X-Api-Key", "gtr_live_invalid")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusUnauthorized, rec.Code)

	authSvc := auth.NewService(db)
	_, err = db.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, email, password_hash, role)
		VALUES ('user-1', 'reader', 'Reader', 'reader@example.com', 'unused', 'user')`)
	require.NoError(t, err)
	_, apiKey, err := authSvc.CreateAPIKey(ctx, "user-1", "admin-key")
	require.NoError(t, err)

	req = httptest.NewRequest(http.MethodGet, "/api/v1/filesystem/browse", nil)
	req.Header.Set("X-Api-Key", apiKey)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// 4. Admin can browse default allowed root.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/filesystem/browse", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Path           string `json:"path"`
		Parent         string `json:"parent"`
		FreeSpaceBytes uint64 `json:"free_space_bytes"`
		Directories    []struct {
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"directories"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	assert.Equal(t, allowedDir, resp.Path)
	assert.Empty(t, resp.Parent)
	assert.Greater(t, resp.FreeSpaceBytes, uint64(0))
	require.Len(t, resp.Directories, 1)
	assert.Equal(t, "BDs", resp.Directories[0].Name)

	// 5. include_hidden=true exposes hidden folders.
	req = httptest.NewRequest(
		http.MethodGet,
		"/api/v1/filesystem/browse?path="+url.QueryEscape(allowedDir)+"&include_hidden=true",
		nil,
	)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Len(t, resp.Directories, 2)

	// 6. Traversal segments return 400 Bad Request.
	req = httptest.NewRequest(
		http.MethodGet,
		"/api/v1/filesystem/browse?path="+url.QueryEscape(allowedDir+"/../private"),
		nil,
	)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusBadRequest, rec.Code)

	// 7. Direct path outside allowed root returns 403 Forbidden.
	req = httptest.NewRequest(
		http.MethodGet,
		"/api/v1/filesystem/browse?path="+url.QueryEscape(outsideDir),
		nil,
	)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusForbidden, rec.Code)

	// 8. Missing directory inside allowed root returns 404 Not Found.
	req = httptest.NewRequest(
		http.MethodGet,
		"/api/v1/filesystem/browse?path="+url.QueryEscape(filepath.Join(allowedDir, "Missing")),
		nil,
	)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}
