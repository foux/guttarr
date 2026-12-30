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
	"time"

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeriesCustomTitleAndRenameFolderAPI(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "custom-title-api.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.ExecContext(ctx, `
		UPDATE file_management_settings
		SET series_folder_template = '{Series Title} - {Publisher} ({Year})'
		WHERE id = 1`)
	require.NoError(t, err)

	srv := api.NewServer(api.Options{
		DB:              db,
		Version:         "0.2.0-test",
		MetadataManager: metadata.NewManager(db, nil),
	})

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"foux","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookie := rec.Result().Cookies()[0]

	rootDir := t.TempDir()
	rfPayload, _ := json.Marshal(map[string]any{"name": "BDs", "path": rootDir, "media_type": "bd"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/root-folders", bytes.NewReader(rfPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var rf struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rf))

	oldFolder := "Boule et Bill -02- (Édition actuelle) - Dupuis (1999)"
	require.NoError(t, os.MkdirAll(filepath.Join(rootDir, oldFolder), 0o755))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-bb', ?, ?, 'Boule et Bill -02- (Édition actuelle)', 'boule et bill -02- (édition actuelle)', 'bd', 'continuing', 1, 1999, 'Dupuis', 'bedetheque', ?, ?)`,
		rf.ID, oldFolder, now, now)
	require.NoError(t, err)

	// 1. PATCH custom_title updates effective title and preserves provider_title.
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/series/ser-bb", bytes.NewBufferString(`{"custom_title":"Boule et Bill"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var patched struct {
		Title         string `json:"title"`
		ProviderTitle string `json:"provider_title"`
		CustomTitle   string `json:"custom_title"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &patched))
	assert.Equal(t, "Boule et Bill", patched.Title)
	assert.Equal(t, "Boule et Bill -02- (Édition actuelle)", patched.ProviderTitle)
	assert.Equal(t, "Boule et Bill", patched.CustomTitle)

	// 2. POST /api/v1/series/ser-bb/rename-folder renames the directory on disk and updates DB.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/series/ser-bb/rename-folder", nil)
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var renOut struct {
		Renamed    bool   `json:"renamed"`
		FolderName string `json:"folder_name"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &renOut))
	assert.True(t, renOut.Renamed)
	assert.Equal(t, "Boule et Bill - Dupuis (1999)", renOut.FolderName)
	_, err = os.Stat(filepath.Join(rootDir, "Boule et Bill - Dupuis (1999)"))
	assert.NoError(t, err)
}
