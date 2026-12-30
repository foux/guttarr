package api_test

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

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createTestCBZFile(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte("img"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}

func TestBulkActionsAPIFlow(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "bulk_api.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.SetRateLimiter(nil)

	srv := api.NewServer(api.Options{
		DB:              db,
		Version:         "test",
		MetadataManager: metaMgr,
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Setup admin user & get session cookie.
	client := &http.Client{}
	setupBody, _ := json.Marshal(map[string]string{
		"username": "admin",
		"password": "supersecretpassword",
	})
	resp, err := client.Post(ts.URL+"/api/v1/auth/setup", "application/json", bytes.NewReader(setupBody))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	cookies := resp.Cookies()
	_ = resp.Body.Close()

	doJSON := func(method, path string, body any) *http.Response {
		var r *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		} else {
			r = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, ts.URL+path, r)
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Guttarr-Request", "1")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := client.Do(req)
		require.NoError(t, err)
		return res
	}

	// Seed root folder, series, issues, and CBZ file directly.
	rootDir := filepath.Join(tmp, "BDs")
	seriesDir := filepath.Join(rootDir, "Blacksad_RAW")
	createTestCBZFile(t, filepath.Join(seriesDir, "Blacksad 01.cbz"))
	now := time.Now().UTC()

	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue:00}.{Ext}', ?, ?)`, rootDir, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-1', 'rf-1', 'Blacksad_RAW', 'Blacksad', 'blacksad', 'bd', 'bedetheque', 'continuing', 'Dargaud', 2000, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-1', '1', 1, 'volume', 'Quelque part', '2000-11-01', 1, 'downloaded', ?, ?),
		       ('iss-2', 'ser-1', '2', 2, 'volume', 'Arctic-Nation', '2003-03-01', 0, 'unmonitored', ?, ?)`, now, now, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES ('bf-1', 'ser-1', 'iss-1', 'Blacksad 01.cbz', 'cbz', 100, ?)`, now)
	require.NoError(t, err)

	// 1. Bulk monitor issues.
	resMon := doJSON(http.MethodPost, "/api/v1/issues/bulk-monitor", map[string]any{
		"issue_ids": []string{"iss-2"},
		"monitored": true,
	})
	require.Equal(t, http.StatusOK, resMon.StatusCode)
	var monOut struct {
		Updated int `json:"updated"`
	}
	require.NoError(t, json.NewDecoder(resMon.Body).Decode(&monOut))
	_ = resMon.Body.Close()
	assert.Equal(t, 1, monOut.Updated)

	// 2. GET /api/v1/bulk/library-status.
	resStatus := doJSON(http.MethodGet, "/api/v1/bulk/library-status", nil)
	require.Equal(t, http.StatusOK, resStatus.StatusCode)
	var statusOut struct {
		Statuses []struct {
			SeriesID               string `json:"series_id"`
			OutdatedComicInfoCount int    `json:"outdated_comicinfo_count"`
			FolderNeedsRename      bool   `json:"folder_needs_rename"`
			NeedsRenameCount       int    `json:"needs_rename_count"`
		} `json:"statuses"`
	}
	require.NoError(t, json.NewDecoder(resStatus.Body).Decode(&statusOut))
	_ = resStatus.Body.Close()
	require.Len(t, statusOut.Statuses, 1)
	assert.Equal(t, 1, statusOut.Statuses[0].OutdatedComicInfoCount)
	assert.True(t, statusOut.Statuses[0].FolderNeedsRename)
	assert.Equal(t, 2, statusOut.Statuses[0].NeedsRenameCount)

	// 3. POST /api/v1/bulk/preview for sync_comicinfo.
	resPrev := doJSON(http.MethodPost, "/api/v1/bulk/preview", map[string]any{
		"action":     "sync_comicinfo",
		"series_ids": []string{"ser-1"},
	})
	require.Equal(t, http.StatusOK, resPrev.StatusCode)
	var prevOut struct {
		TotalEligible int `json:"total_eligible"`
		TotalSkipped  int `json:"total_skipped"`
	}
	require.NoError(t, json.NewDecoder(resPrev.Body).Decode(&prevOut))
	_ = resPrev.Body.Close()
	assert.Equal(t, 1, prevOut.TotalEligible)

	// 4. POST /api/v1/bulk/run returns 202 Accepted with job_id.
	resRun := doJSON(http.MethodPost, "/api/v1/bulk/run", map[string]any{
		"action":     "sync_comicinfo",
		"series_ids": []string{"ser-1"},
	})
	require.Equal(t, http.StatusAccepted, resRun.StatusCode)
	var runOut struct {
		JobID string `json:"job_id"`
		Total int    `json:"total"`
	}
	require.NoError(t, json.NewDecoder(resRun.Body).Decode(&runOut))
	_ = resRun.Body.Close()
	assert.NotEmpty(t, runOut.JobID)
	assert.Equal(t, 1, runOut.Total)

	// Wait until job finishes in /api/v1/jobs.
	deadline := time.Now().Add(5 * time.Second)
	var doneStatus string
	for time.Now().Before(deadline) {
		rj := doJSON(http.MethodGet, "/api/v1/jobs", nil)
		var jobsOut struct {
			Jobs []struct {
				ID        string `json:"id"`
				Status    string `json:"status"`
				Processed int    `json:"processed"`
			} `json:"jobs"`
		}
		require.NoError(t, json.NewDecoder(rj.Body).Decode(&jobsOut))
		_ = rj.Body.Close()
		for _, j := range jobsOut.Jobs {
			if j.ID == runOut.JobID && j.Status != "running" {
				doneStatus = j.Status
				assert.Equal(t, 1, j.Processed)
			}
		}
		if doneStatus != "" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	assert.Equal(t, "completed", doneStatus)
}
