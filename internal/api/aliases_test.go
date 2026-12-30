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

func TestSeriesSearchAliasesAPI(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "aliases-api.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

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

	rfPayload, _ := json.Marshal(map[string]any{"name": "Mangas", "path": t.TempDir(), "media_type": "manga"})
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

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-aot', ?, 'Attaque des Titans', 'L''Attaque des Titans', 'attaque des titans', 'manga', 'ended', 1, 2013, 'Pika', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)

	// PATCH search_aliases persists normalized aliases.
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/series/ser-aot", bytes.NewBufferString(`{"search_aliases":["Shingeki no Kyojin","Attack on Titan","shingeki no kyojin"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var patched struct {
		SearchAliases []string `json:"search_aliases"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &patched))
	assert.Equal(t, []string{"Shingeki no Kyojin", "Attack on Titan"}, patched.SearchAliases)

	// Exceeding max 10 aliases returns 400 Bad Request.
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/series/ser-aot", bytes.NewBufferString(`{"search_aliases":["a1","a2","a3","a4","a5","a6","a7","a8","a9","a10","a11"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}
