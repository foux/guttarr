package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetComicsSettingsAndDirectQueueAPI(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	allowedRoot := filepath.Join(tmp, "medias")
	allowedDDL := filepath.Join(allowedRoot, "Downloads", "direct")
	require.NoError(t, os.MkdirAll(dataDir, 0o755))
	require.NoError(t, os.MkdirAll(allowedDDL, 0o755))

	db, err := database.Open(ctx, filepath.Join(dataDir, "api_gc.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	srv := api.NewServer(api.Options{
		DB:          db,
		DataDir:     dataDir,
		BrowseRoots: []string{allowedRoot},
	})
	handler := srv.Handler()
	setupReq := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"admin","password":"strong-password-123"}`))
	setupReq.Header.Set("Content-Type", "application/json")
	setupRec := httptest.NewRecorder()
	handler.ServeHTTP(setupRec, setupReq)
	require.Equal(t, http.StatusOK, setupRec.Code)
	cookies := setupRec.Result().Cookies()

	doJSON := func(method, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			require.NoError(t, json.NewEncoder(&buf).Encode(body))
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Guttarr-Request", "1")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// 1. Default GetComics config: off by default, remove_completed = true.
	rec := doJSON(http.MethodGet, "/api/v1/settings/getcomics", nil)
	require.Equal(t, http.StatusOK, rec.Code)
	var cfg struct {
		Enabled         bool   `json:"enabled"`
		BaseURL         string `json:"base_url"`
		DownloadDir     string `json:"download_dir"`
		RemoveCompleted bool   `json:"remove_completed"`
		MaxConcurrent   int    `json:"max_concurrent"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cfg))
	assert.False(t, cfg.Enabled)
	assert.Equal(t, "https://getcomics.org", cfg.BaseURL)
	assert.True(t, cfg.RemoveCompleted)
	assert.Equal(t, 1, cfg.MaxConcurrent)

	// 2. Reject download_dir outside BrowseRoots (403 Forbidden).
	rec = doJSON(http.MethodPut, "/api/v1/settings/getcomics", map[string]any{
		"enabled":      true,
		"base_url":     "https://getcomics.org",
		"download_dir": dataDir,
	})
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// 3. Grab ddl while disabled returns 400.
	rec = doJSON(http.MethodPost, "/api/v1/releases/grab", map[string]any{
		"title":        "Absolute Batman #1",
		"indexer":      "GetComics",
		"protocol":     "ddl",
		"download_url": "https://getcomics.org/dc/absolute-batman-1/",
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 4. Save valid config inside BrowseRoots.
	remFalse := false
	rec = doJSON(http.MethodPut, "/api/v1/settings/getcomics", map[string]any{
		"enabled":          true,
		"base_url":         "https://getcomics.org",
		"download_dir":     allowedDDL,
		"remove_completed": remFalse,
		"max_concurrent":   2,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &cfg))
	assert.True(t, cfg.Enabled)
	assert.Equal(t, allowedDDL, cfg.DownloadDir)
	assert.False(t, cfg.RemoveCompleted)
	assert.Equal(t, 2, cfg.MaxConcurrent)

	// 5. Reject foreign host on ddl grab (400).
	rec = doJSON(http.MethodPost, "/api/v1/releases/grab", map[string]any{
		"title":        "Evil",
		"indexer":      "GetComics",
		"protocol":     "ddl",
		"download_url": "https://evil.example.com/file.cbz",
	})
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// 6. Direct queue control endpoints return 404 for unknown IDs.
	assert.Equal(t, http.StatusNotFound, doJSON(http.MethodPost, "/api/v1/queue/direct/missing-id/cancel", nil).Code)
	assert.Equal(t, http.StatusNotFound, doJSON(http.MethodPost, "/api/v1/queue/direct/missing-id/retry", nil).Code)
	assert.Equal(t, http.StatusNotFound, doJSON(http.MethodDelete, "/api/v1/queue/direct/missing-id", nil).Code)
}
