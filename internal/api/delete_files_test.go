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

func TestDeleteSeriesAndIssueFilesAPI(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "delete-api.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	srv := api.NewServer(api.Options{
		DB:              db,
		Version:         "0.2.0-test",
		MetadataManager: metadata.NewManager(db, nil),
	})

	// Setup admin user.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"foux","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	adminCookie := rec.Result().Cookies()[0]

	// Create root folder.
	rootDir := t.TempDir()
	rfPayload, _ := json.Marshal(map[string]any{
		"name":       "Comics",
		"path":       rootDir,
		"media_type": "comic",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/root-folders", bytes.NewReader(rfPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var rf struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rf))

	now := time.Now().UTC()
	dir1 := filepath.Join(rootDir, "Hulk - Marvel (2014)")
	require.NoError(t, os.MkdirAll(dir1, 0o755))
	f1 := filepath.Join(dir1, "Hulk - T01.cbz")
	f2 := filepath.Join(dir1, "Hulk - T02.cbz")
	f3 := filepath.Join(dir1, "Hulk - T03.cbz")
	require.NoError(t, os.WriteFile(f1, []byte("cbz1"), 0o644))
	require.NoError(t, os.WriteFile(f2, []byte("cbz2"), 0o644))
	require.NoError(t, os.WriteFile(f3, []byte("cbz3"), 0o644))

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-1', ?, 'Hulk - Marvel (2014)', 'Hulk', 'hulk', 'comic', 'ended', 1, 2014, 'Marvel', 'comicvine', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES
			('iss-1', 'ser-1', '1', 1, 'Issue 1', 'volume', '2014-04-16', 1, 'downloaded', ?, ?),
			('iss-2', 'ser-1', '2', 2, 'Issue 2', 'volume', '2014-05-07', 0, 'downloaded', ?, ?),
			('iss-3', 'ser-1', '3', 3, 'Issue 3', 'volume', '2014-05-21', 1, 'downloaded', ?, ?)`,
		now, now, now, now, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES
			('bf-1', 'ser-1', 'iss-1', 'Hulk - T01.cbz', 'cbz', 4, ?),
			('bf-2', 'ser-1', 'iss-2', 'Hulk - T02.cbz', 'cbz', 4, ?),
			('bf-3', 'ser-1', 'iss-3', 'Hulk - T03.cbz', 'cbz', 4, ?)`,
		now, now, now)
	require.NoError(t, err)

	// Unauthenticated requests must get 401 Unauthorized.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/issues/iss-1/file", nil)
	req.Header.Set("X-Guttarr-Request", "1")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	req = httptest.NewRequest(http.MethodPost, "/api/v1/issues/delete-files", bytes.NewBufferString(`{"issue_ids":["iss-2"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Missing CSRF header on cookie-authenticated mutation must get 403 Forbidden.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/issues/iss-1/file", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Admin deletes single issue file -> 200, status becomes wanted, file removed from disk.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/issues/iss-1/file", nil)
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var updatedIss struct {
		Status string `json:"status"`
		File   any    `json:"file"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &updatedIss))
	assert.Equal(t, "wanted", updatedIss.Status)
	assert.Nil(t, updatedIss.File)
	_, statErr := os.Stat(f1)
	assert.True(t, os.IsNotExist(statErr))

	// Admin bulk-deletes iss-2 (has file) + iss-1 (already deleted -> skipped).
	req = httptest.NewRequest(http.MethodPost, "/api/v1/issues/delete-files", bytes.NewBufferString(`{"issue_ids":["iss-2","iss-1"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var bulkOut struct {
		Deleted int `json:"deleted"`
		Skipped int `json:"skipped"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &bulkOut))
	assert.Equal(t, 1, bulkOut.Deleted)
	assert.Equal(t, 1, bulkOut.Skipped)
	_, statErr = os.Stat(f2)
	assert.True(t, os.IsNotExist(statErr))

	// Symlinked series directory must return 400 Bad Request when delete_files=true.
	outsideDir := t.TempDir()
	require.NoError(t, os.Symlink(outsideDir, filepath.Join(rootDir, "SymSeries")))
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-sym', ?, 'SymSeries', 'Sym', 'sym', 'comic', 'ended', 1, 2014, 'Marvel', 'comicvine', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/series/ser-sym?delete_files=true", nil)
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Admin deletes series with delete_files=true -> series directory (including f3) deleted.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/series/ser-1?delete_files=true", nil)
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusNoContent, rec.Code)
	_, statErr = os.Stat(dir1)
	assert.True(t, os.IsNotExist(statErr))
}
