package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOneShotSettingsAndPatchIssueTypeAPI(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "oneshot-api.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	srv := api.NewServer(api.Options{
		DB:              db,
		Version:         "0.5.0-test",
		MetadataManager: metadata.NewManager(db, nil),
	})

	// Setup admin & capture cookie.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"foux","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// 1. PUT /api/v1/settings/file-management persists oneshot_naming_template.
	settingsPayload := `{
		"series_folder_template": "{Series Title} ({Year})",
		"file_naming_template": "{Series Title} - T{Issue:00}.{Ext}",
		"oneshot_naming_template": "{Series Title} ({Year}).{Ext}",
		"use_hardlinks": true,
		"auto_convert_mode": "cbr_to_cbz",
		"embed_comicinfo": true,
		"auto_sync_comicinfo": true
	}`
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/file-management", bytes.NewBufferString(settingsPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"oneshot_naming_template":"{Series Title} ({Year}).{Ext}"`)

	// 2. Seed a root folder, series, and issue, then toggle issue_type via PATCH /api/v1/issues/{id}.
	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '', ?, ?)`, t.TempDir(), now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, start_year, monitored, created_at, updated_at)
		VALUES ('s-1', 'rf-1', 'Arca (2023)', 'Arca', 'arca', 'comic', 'comicvine', 'ended', 2023, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, monitored, status, created_at, updated_at)
		VALUES ('i-1', 's-1', '1', 1, 'issue', 'Arca', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)

	req = httptest.NewRequest(http.MethodPatch, "/api/v1/issues/i-1", bytes.NewBufferString(`{"issue_type":"oneshot"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var updatedIssue struct {
		ID        string `json:"id"`
		IssueType string `json:"issue_type"`
		Monitored bool   `json:"monitored"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &updatedIssue))
	assert.Equal(t, "oneshot", updatedIssue.IssueType)
	assert.True(t, updatedIssue.Monitored, "monitored state must remain unchanged when omitted")

	// Series GET now reports is_one_shot: true.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/series/s-1", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"is_one_shot":true`)

	// Invalid issue_type returns 400.
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/issues/i-1", bytes.NewBufferString(`{"issue_type":"bogus"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}
