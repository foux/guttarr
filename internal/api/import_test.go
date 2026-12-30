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
	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnrichedQueueAndManualImportAPI(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "import_api.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	dlDir := filepath.Join(tmp, "downloads")
	require.NoError(t, os.MkdirAll(filepath.Join(libDir, "Gaston (2018)"), 0o755))
	require.NoError(t, os.MkdirAll(dlDir, 0o755))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue:00} - {Issue Title}.{Ext}', ?, ?)`,
		libDir, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-gaston', 'rf-1', 'Gaston (2018)', 'Gaston (2018)', 'gaston', 'bd', 'continuing', 1, 2018, 'Dupuis', 'bedetheque', ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-23', 'ser-gaston', '23', 23, 'Des boum et des paf', 'volume', '2026-10-21', 1, 'wanted', ?, ?)`,
		now, now)
	require.NoError(t, err)

	mysteryFile := filepath.Join(dlDir, "Album_Sans_Numero.cbz")
	createTestCBZFile(t, mysteryFile)

	// Mock qBittorrent returning one completed unmatched torrent.
	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"hash":         "h1",
				"name":         "Album_Sans_Numero.cbz",
				"state":        "uploading",
				"progress":     1.0,
				"size":         4096,
				"content_path": mysteryFile,
				"category":     "guttarr",
			},
		})
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	srv := api.NewServer(api.Options{DB: db})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Setup admin user.
	resp, err := http.Post(ts.URL+"/api/v1/auth/setup", "application/json", bytes.NewBufferString(`{"username":"admin","password":"strong-password-123"}`))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	cookies := resp.Cookies()
	_ = resp.Body.Close()

	doReq := func(method, path string, body any) *http.Response {
		var r *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		} else {
			r = bytes.NewReader(nil)
		}
		req, reqErr := http.NewRequestWithContext(ctx, method, ts.URL+path, r)
		require.NoError(t, reqErr)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Guttarr-Request", "1")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, doErr := http.DefaultClient.Do(req)
		require.NoError(t, doErr)
		return res
	}

	// Register mock qBittorrent download client.
	r := doReq(http.MethodPost, "/api/v1/download-clients", map[string]any{
		"name":        "qBittorrent",
		"client_type": "qbittorrent",
		"url":         qbitSrv.URL,
		"category":    "guttarr",
		"priority":    1,
		"enabled":     true,
	})
	require.Equal(t, http.StatusOK, r.StatusCode)
	var client struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.NewDecoder(r.Body).Decode(&client))
	_ = r.Body.Close()

	// 1. GET /api/v1/queue returns enriched import_state = "needs_manual_import".
	r = doReq(http.MethodGet, "/api/v1/queue", nil)
	require.Equal(t, http.StatusOK, r.StatusCode)
	var qPayload struct {
		Items []automation.EnrichedQueueItem `json:"items"`
	}
	require.NoError(t, json.NewDecoder(r.Body).Decode(&qPayload))
	_ = r.Body.Close()
	require.Len(t, qPayload.Items, 1)
	assert.Equal(t, "needs_manual_import", qPayload.Items[0].ImportState)
	assert.Equal(t, 1, qPayload.Items[0].FileCount)

	// 2. POST /api/v1/import/inspect discovers the file as unmatched.
	r = doReq(http.MethodPost, "/api/v1/import/inspect", map[string]any{
		"client_id": client.ID,
		"title":     "Album_Sans_Numero.cbz",
		"save_path": mysteryFile,
	})
	require.Equal(t, http.StatusOK, r.StatusCode)
	var insp automation.ImportInspection
	require.NoError(t, json.NewDecoder(r.Body).Decode(&insp))
	_ = r.Body.Close()
	require.Len(t, insp.Files, 1)
	assert.Equal(t, mysteryFile, insp.Files[0].Path)
	assert.Empty(t, insp.Files[0].SeriesID)

	// 3. POST /api/v1/import/manual imports with explicit Series + Issue override.
	r = doReq(http.MethodPost, "/api/v1/import/manual", map[string]any{
		"release_title": "Album_Sans_Numero.cbz",
		"items": []map[string]any{
			{
				"path":      mysteryFile,
				"series_id": "ser-gaston",
				"issue_id":  "iss-23",
			},
		},
	})
	require.Equal(t, http.StatusOK, r.StatusCode)
	var manualRes automation.ManualImportResult
	require.NoError(t, json.NewDecoder(r.Body).Decode(&manualRes))
	_ = r.Body.Close()
	assert.Equal(t, 1, manualRes.Imported)
	assert.Empty(t, manualRes.Errors)

	// 4. GET /api/v1/queue now reports "imported" via download_history!
	r = doReq(http.MethodGet, "/api/v1/queue", nil)
	require.Equal(t, http.StatusOK, r.StatusCode)
	require.NoError(t, json.NewDecoder(r.Body).Decode(&qPayload))
	_ = r.Body.Close()
	require.Len(t, qPayload.Items, 1)
	assert.Equal(t, "imported", qPayload.Items[0].ImportState)
}

func TestManualImportFromArbitraryFolderWithBrowseRoots(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	resolvedTmp, err := filepath.EvalSymlinks(tmp)
	require.NoError(t, err)

	db, err := database.Open(ctx, filepath.Join(resolvedTmp, "folder_import.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	allowedRoot := filepath.Join(resolvedTmp, "medias")
	stagingDir := filepath.Join(allowedRoot, "Staging")
	libDir := filepath.Join(allowedRoot, "BDs")
	outsideDir := filepath.Join(resolvedTmp, "secret")
	require.NoError(t, os.MkdirAll(filepath.Join(libDir, "Gaston (2018)"), 0o755))
	require.NoError(t, os.MkdirAll(stagingDir, 0o755))
	require.NoError(t, os.MkdirAll(outsideDir, 0o755))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue:00} - {Issue Title}.{Ext}', ?, ?)`,
		libDir, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-gaston', 'rf-1', 'Gaston (2018)', 'Gaston (2018)', 'gaston', 'bd', 'continuing', 1, 2018, 'Dupuis', 'bedetheque', ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-23', 'ser-gaston', '23', 23, 'Des boum et des paf', 'volume', '2026-10-21', 1, 'wanted', ?, ?)`,
		now, now)
	require.NoError(t, err)

	stagedFile := filepath.Join(stagingDir, "Gaston.T23.FR.cbz")
	createTestCBZFile(t, stagedFile)

	// Escape symlink inside Staging pointing outside BrowseRoots must be ignored during inspection.
	outsideFile := filepath.Join(outsideDir, "Secret.T01.cbz")
	createTestCBZFile(t, outsideFile)
	require.NoError(t, os.Symlink(outsideFile, filepath.Join(stagingDir, "Escaped.cbz")))

	// Symlinked directory pointing inside BrowseRoots must still descend and find stagedFile.
	aliasDir := filepath.Join(allowedRoot, "StagingAlias")
	require.NoError(t, os.Symlink(stagingDir, aliasDir))

	srv := api.NewServer(api.Options{
		DB:          db,
		BrowseRoots: []string{allowedRoot},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Post(ts.URL+"/api/v1/auth/setup", "application/json", bytes.NewBufferString(`{"username":"admin","password":"strong-password-123"}`))
	require.NoError(t, err)
	cookies := resp.Cookies()
	_ = resp.Body.Close()

	doReq := func(method, path string, body any) *http.Response {
		b, _ := json.Marshal(body)
		req, reqErr := http.NewRequestWithContext(ctx, method, ts.URL+path, bytes.NewReader(b))
		require.NoError(t, reqErr)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Guttarr-Request", "1")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, doErr := http.DefaultClient.Do(req)
		require.NoError(t, doErr)
		return res
	}

	// 1. Folder outside BrowseRoots is rejected with HTTP 403.
	r := doReq(http.MethodPost, "/api/v1/import/inspect", map[string]any{
		"save_path": outsideDir,
	})
	assert.Equal(t, http.StatusForbidden, r.StatusCode)
	_ = r.Body.Close()

	// 2. Folder inside BrowseRoots inspects cleanly without client_id, auto-matches Gaston #23,
	//    and excludes the child symlink pointing outside BrowseRoots.
	r = doReq(http.MethodPost, "/api/v1/import/inspect", map[string]any{
		"save_path": aliasDir,
	})
	require.Equal(t, http.StatusOK, r.StatusCode)
	var insp automation.ImportInspection
	require.NoError(t, json.NewDecoder(r.Body).Decode(&insp))
	_ = r.Body.Close()
	assert.Equal(t, "Staging", insp.Title)
	require.Len(t, insp.Files, 1, "escaped symlink outside BrowseRoots must not be returned")
	assert.Equal(t, "ser-gaston", insp.Files[0].SeriesID)
	assert.Equal(t, "iss-23", insp.Files[0].IssueID)
	assert.True(t, insp.Files[0].DefaultSelected)

	// 3. Execute manual import from that arbitrary folder succeeds.
	r = doReq(http.MethodPost, "/api/v1/import/manual", map[string]any{
		"release_title": insp.Title,
		"items": []map[string]any{
			{
				"path":      insp.Files[0].Path,
				"series_id": insp.Files[0].SeriesID,
				"issue_id":  insp.Files[0].IssueID,
			},
		},
	})
	require.Equal(t, http.StatusOK, r.StatusCode)
	var res automation.ManualImportResult
	require.NoError(t, json.NewDecoder(r.Body).Decode(&res))
	_ = r.Body.Close()
	assert.Equal(t, 1, res.Imported)
}
