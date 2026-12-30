package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManualImportReturns409ConflictWhenAlreadyImporting(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "conflict_api.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	dlDir := filepath.Join(tmp, "downloads")
	require.NoError(t, os.MkdirAll(filepath.Join(libDir, "Monstress"), 0o755))
	require.NoError(t, os.MkdirAll(dlDir, 0o755))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'comicvine', '{Series Title} - T{Issue:00}.{Ext}', ?, ?)`,
		libDir, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-mon', 'rf-1', 'Monstress', 'Monstress', 'monstress', 'bd', 'continuing', 1, 2015, 'Image', 'comicvine', ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-7', 'ser-mon', '7', 7, 'Devourer', 'volume', '2026-01-01', 1, 'wanted', ?, ?)`,
		now, now)
	require.NoError(t, err)

	srcFile := filepath.Join(dlDir, "Monstress.T07.cbz")
	f, err := os.Create(srcFile)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("page001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())

	srv := NewServer(Options{DB: db})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Setup admin user.
	resp, err := http.Post(ts.URL+"/api/v1/auth/setup", "application/json", bytes.NewBufferString(`{"username":"admin","password":"strong-password-123"}`))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	cookies := resp.Cookies()
	_ = resp.Body.Close()

	// Hold an active import lease for srcFile on the server's automation service.
	release, err := srv.automation.AcquireImportLeaseForTest(srcFile, "ser-mon", "iss-7", "auto")
	require.NoError(t, err)
	defer release()

	payload, _ := json.Marshal(automation.ManualImportRequest{
		ReleaseTitle: "Monstress.T07.cbz",
		Items: []automation.ManualImportItem{
			{Path: srcFile, SeriesID: "ser-mon", IssueID: "iss-7"},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/v1/import/manual", bytes.NewReader(payload))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = res.Body.Close() }()

	assert.Equal(t, http.StatusConflict, res.StatusCode)
}
