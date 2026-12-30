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
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type apiStubProvider struct{}

func (apiStubProvider) ID() string          { return "bedetheque" }
func (apiStubProvider) DisplayName() string { return "Bedetheque" }
func (apiStubProvider) SearchSeries(_ context.Context, _ metadata.ProviderConfig, q string) ([]metadata.SeriesSearchResult, error) {
	return []metadata.SeriesSearchResult{
		{Provider: "bedetheque", ExternalID: "2753", Title: "Blacksad (" + q + ")", MediaType: "bd"},
	}, nil
}
func (apiStubProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, id string) (*metadata.SeriesDetails, error) {
	if id == "missing" {
		return nil, metadata.ErrSeriesNotFound
	}
	return &metadata.SeriesDetails{
		Provider:   "bedetheque",
		ExternalID: id,
		Title:      "Blacksad",
		Publisher:  "Dargaud",
		Status:     "continuing",
		StartYear:  2000,
		MediaType:  "bd",
		Issues: []metadata.IssueMetadata{
			{ExternalID: "1", Number: "1", SortOrder: 1, IssueType: "volume", Title: "Quelque part"},
			{ExternalID: "2", Number: "2", SortOrder: 2, IssueType: "volume", Title: "Arctic-Nation"},
		},
	}, nil
}
func (apiStubProvider) TestConnection(_ context.Context, _ metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true, LatencyMS: 12, Message: "HTTP 200 OK"}, nil
}

func TestPhase2ProvidersAndLibraryFlow(t *testing.T) {
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "phase2.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(apiStubProvider{})

	srv := api.NewServer(api.Options{
		DB:              db,
		Version:         "0.2.0-test",
		MetadataManager: metaMgr,
	})

	// Setup admin and get session cookie.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"foux","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// Create root folder with an existing CBZ file.
	rootDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(rootDir, "Blacksad"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(rootDir, "Blacksad", "Blacksad - T01.cbz"), []byte("cbz"), 0o640))

	rfBody, _ := json.Marshal(map[string]string{"name": "BDs", "path": rootDir, "media_type": "bd"})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/root-folders", bytes.NewReader(rfBody))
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

	// Search metadata.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metadata/search?query=Blacksad&provider=bedetheque", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "2753")

	// Add series from provider.
	addBody, _ := json.Marshal(map[string]string{
		"root_folder_id":   rf.ID,
		"folder_name":      "Blacksad",
		"provider":         "bedetheque",
		"external_id":      "2753",
		"monitor_strategy": "all",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/series", bytes.NewReader(addBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var detail struct {
		ID        string `json:"id"`
		HaveCount int    `json:"have_count"`
		Issues    []struct {
			ID string `json:"id"`
		} `json:"issues"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &detail))
	assert.Equal(t, 1, detail.HaveCount)
	require.Len(t, detail.Issues, 2)

	// Toggle issue monitoring.
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/issues/"+detail.Issues[1].ID, bytes.NewBufferString(`{"monitored":false}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"status":"unmonitored"`)

	// Trigger library scan.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/library/scan", nil)
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"files_matched":1`)

	// Adding a missing/deleted upstream series maps metadata.ErrSeriesNotFound to 404.
	missingBody, _ := json.Marshal(map[string]string{
		"root_folder_id": rf.ID,
		"provider":       "bedetheque",
		"external_id":    "missing",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/series", bytes.NewReader(missingBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusNotFound, rec.Code)
}
