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

func TestSecurityLot2BrowseRootsConfinementMappingsAndManualImport(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "lot2.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	baseDir := t.TempDir()
	resolvedBase, err := filepath.EvalSymlinks(baseDir)
	require.NoError(t, err)
	allowedRoot := filepath.Join(resolvedBase, "medias")
	outsideRoot := filepath.Join(resolvedBase, "outside")
	require.NoError(t, os.MkdirAll(filepath.Join(allowedRoot, "BDs"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(allowedRoot, "Downloads"), 0o755))
	require.NoError(t, os.MkdirAll(outsideRoot, 0o755))

	outsideCBZ := filepath.Join(outsideRoot, "Secret - T01.cbz")
	writeMinimalCBZ(t, outsideCBZ)

	allowedCBZ := filepath.Join(allowedRoot, "Downloads", "Blacksad - T01.cbz")
	writeMinimalCBZ(t, allowedCBZ)

	symlinkInsideAllowed := filepath.Join(allowedRoot, "Downloads", "Blacksad - T02.cbz")
	require.NoError(t, os.Symlink(outsideCBZ, symlinkInsideAllowed))

	srv := NewServer(Options{
		DB:          db,
		Version:     "0.2.0-test",
		BrowseRoots: []string{allowedRoot},
	})

	// Setup admin and capture cookie.
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/auth/setup",
		bytes.NewBufferString(`{"username":"admin","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// 1. Root folder creation outside BrowseRoots must be rejected (403 Forbidden).
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/root-folders",
		bytes.NewBufferString(`{"name":"Evil","path":"`+outsideRoot+`","media_type":"bd"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// Root folder with traversal naming template must be rejected (400 Bad Request).
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/root-folders",
		bytes.NewBufferString(`{"name":"BadTpl","path":"`+filepath.Join(allowedRoot, "BDs")+`","media_type":"bd","default_naming_template":"../escape.{Ext}"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	// Root folder inside BrowseRoots succeeds.
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/root-folders",
		bytes.NewBufferString(`{"name":"BDs","path":"`+filepath.Join(allowedRoot, "BDs")+`","media_type":"bd"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var createdRF struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &createdRF))

	// Updating root folder to point outside BrowseRoots must be rejected (403 Forbidden).
	req = httptest.NewRequestWithContext(ctx, http.MethodPut, "/api/v1/root-folders/"+createdRF.ID,
		bytes.NewBufferString(`{"name":"BDs","path":"`+outsideRoot+`","media_type":"bd"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// 2. Remote path mapping local_path outside BrowseRoots must be rejected (403 Forbidden).
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/automation/mappings",
		bytes.NewBufferString(`{"client_id":"c1","remote_path":"/downloads","local_path":"`+outsideRoot+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// 3. POST /api/v1/import/inspect WITH client_id pointing outside BrowseRoots must be rejected (403 Forbidden).
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/import/inspect",
		bytes.NewBufferString(`{"client_id":"c1","title":"Secret","save_path":"`+outsideRoot+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// 4. ResolveLocalPath traversal hardening: /downloads/../../outside must not escape local_path.
	mappings := []automation.RemotePathMapping{
		{ClientID: "c1", RemotePath: "/downloads", LocalPath: filepath.Join(allowedRoot, "Downloads")},
	}
	escaped := automation.ResolveLocalPath(mappings, "c1", "/downloads/../../outside/Secret - T01.cbz")
	assert.Empty(t, escaped, "ResolveLocalPath must reject traversal escaping LocalPath")

	// Seed two series + issues to test ExecuteManualImport confinement, symlink rejection, and (series_id, issue_id) ownership.
	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, monitored, created_at, updated_at)
		VALUES ('ser-a', ?, 'Blacksad', 'Blacksad', 'blacksad', 'bd', 'bedetheque', 'continuing', 1, ?, ?),
		       ('ser-b', ?, 'OtherSeries', 'OtherSeries', 'otherseries', 'bd', 'bedetheque', 'continuing', 1, ?, ?)`,
		createdRF.ID, now, now, createdRF.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, monitored, status, created_at, updated_at)
		VALUES ('iss-a1', 'ser-a', '1', 1, 'volume', 'Tome 1', 1, 'wanted', ?, ?),
		       ('iss-b1', 'ser-b', '1', 1, 'volume', 'Other 1', 1, 'downloaded', ?, ?)`,
		now, now, now, now)
	require.NoError(t, err)

	otherSeriesDir := filepath.Join(allowedRoot, "BDs", "OtherSeries")
	require.NoError(t, os.MkdirAll(otherSeriesDir, 0o755))
	otherSeriesFile := filepath.Join(otherSeriesDir, "OtherSeries - T01.cbz")
	writeMinimalCBZ(t, otherSeriesFile)
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES ('bf-b1', 'ser-b', 'iss-b1', 'OtherSeries - T01.cbz', 'cbz', 100, ?)`, now)
	require.NoError(t, err)

	// 5. POST /api/v1/import/manual with path outside BrowseRoots must be rejected (403 Forbidden).
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/import/manual",
		bytes.NewBufferString(`{"items":[{"path":"`+outsideCBZ+`","series_id":"ser-a","issue_id":"iss-a1"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// 6. POST /api/v1/import/manual with symlink inside BrowseRoots pointing outside must be rejected (403 Forbidden).
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/import/manual",
		bytes.NewBufferString(`{"items":[{"path":"`+symlinkInsideAllowed+`","series_id":"ser-a","issue_id":"iss-a1"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// 7. POST /api/v1/import/manual with mismatched (series_id='ser-a', issue_id='iss-b1') and replace_existing=true
	// must NOT delete ser-b's book_file or file on disk!
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/import/manual",
		bytes.NewBufferString(`{"items":[{"path":"`+allowedCBZ+`","series_id":"ser-a","issue_id":"iss-b1","replace_existing":true}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var manualRes automation.ManualImportResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &manualRes))
	assert.Equal(t, 0, manualRes.Imported)
	require.NotEmpty(t, manualRes.Errors)

	// Verify bf-b1 and its file on disk are still untouched!
	_, statErr := os.Stat(otherSeriesFile)
	assert.NoError(t, statErr, "mismatched series_id/issue_id must never delete another series's file")
	var bfCount int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE id = 'bf-b1'").Scan(&bfCount))
	assert.Equal(t, 1, bfCount)

	// 8. Symlink inside allowed root pointing to another regular file inside allowed root must STILL be rejected on manual import!
	internalSymlink := filepath.Join(allowedRoot, "Downloads", "alias.cbz")
	require.NoError(t, os.Symlink(allowedCBZ, internalSymlink))
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/import/manual",
		bytes.NewBufferString(`{"items":[{"path":"`+internalSymlink+`","series_id":"ser-a","issue_id":"iss-a1"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code, "manual import must reject symlinks even when target is inside BrowseRoots")

	// 9. ResolveLocalPath must reject symlink ancestors escaping LocalPath.
	dlSymlink := filepath.Join(allowedRoot, "Downloads", "escape-dir")
	require.NoError(t, os.Symlink(outsideRoot, dlSymlink))
	escapedViaLink := automation.ResolveLocalPath(mappings, "c1", "/downloads/escape-dir/Secret - T01.cbz")
	assert.Empty(t, escapedViaLink, "ResolveLocalPath must reject symlink ancestors escaping LocalPath")

	// 10. Failed replacement (e.g. legacy escaping naming template) must preserve existing file & book_files row!
	_, err = db.ExecContext(ctx, `UPDATE root_folders SET default_naming_template = '../escape/T{Issue:00}.{Ext}' WHERE id = ?`, createdRF.ID)
	require.NoError(t, err)
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/import/manual",
		bytes.NewBufferString(`{"items":[{"path":"`+allowedCBZ+`","series_id":"ser-b","issue_id":"iss-b1","replace_existing":true}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var failedReplaceRes automation.ManualImportResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &failedReplaceRes))
	assert.Equal(t, 0, failedReplaceRes.Imported)
	require.NotEmpty(t, failedReplaceRes.Errors)

	_, statErr = os.Stat(otherSeriesFile)
	assert.NoError(t, statErr, "failed replace_existing must preserve the existing file on disk")
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE id = 'bf-b1'").Scan(&bfCount))
	assert.Equal(t, 1, bfCount, "failed replace_existing must preserve the existing book_files DB row")

	// 11. Free-folder inspection (client_id="") preserves literal backslashes in Linux directory names.
	backslashDir := filepath.Join(allowedRoot, `dir\name`)
	require.NoError(t, os.MkdirAll(backslashDir, 0o755))
	writeMinimalCBZ(t, filepath.Join(backslashDir, "Blacksad - T01.cbz"))
	insp, err := srv.automation.InspectDownload(ctx, "", "dir\\name", backslashDir)
	require.NoError(t, err)
	require.Len(t, insp.Files, 1)
}

func TestSecurityLot2DataDirDeniedWithoutBrowseRoots(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "datadir-deny.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	dataDir := filepath.Join(base, "config")
	mediaDir := filepath.Join(base, "medias")
	require.NoError(t, os.MkdirAll(dataDir, 0o755))
	require.NoError(t, os.MkdirAll(mediaDir, 0o755))
	leakCBZ := filepath.Join(dataDir, "leak.cbz")
	writeMinimalCBZ(t, leakCBZ)

	// BrowseRoots intentionally left empty.
	srv := NewServer(Options{
		DB:      db,
		Version: "0.2.0-test",
		DataDir: dataDir,
	})

	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/auth/setup",
		bytes.NewBufferString(`{"username":"admin","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// POST /api/v1/root-folders inside dataDir -> 403.
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/root-folders",
		bytes.NewBufferString(`{"name":"Config","path":"`+dataDir+`","media_type":"bd"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/root-folders",
		bytes.NewBufferString(`{"name":"ConfigSub","path":"`+filepath.Join(dataDir, "sub")+`","media_type":"bd"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// POST /api/v1/root-folders inside mediaDir -> 200.
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/root-folders",
		bytes.NewBufferString(`{"name":"Medias","path":"`+mediaDir+`","media_type":"bd"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var createdRF struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &createdRF))

	// PUT /api/v1/root-folders/{id} pointing to dataDir -> 403.
	req = httptest.NewRequestWithContext(ctx, http.MethodPut, "/api/v1/root-folders/"+createdRF.ID,
		bytes.NewBufferString(`{"name":"Medias","path":"`+dataDir+`","media_type":"bd"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// POST /api/v1/automation/mappings local_path=dataDir -> 403.
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/automation/mappings",
		bytes.NewBufferString(`{"client_id":"c1","remote_path":"/downloads","local_path":"`+dataDir+`"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// GET /api/v1/filesystem/browse?path=dataDir -> 403.
	req = httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/filesystem/browse?path="+dataDir, nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)

	// POST /api/v1/import/inspect with save_path=dataDir (client_id="" and client_id="c1") -> 403.
	for _, cid := range []string{"", "c1"} {
		req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/import/inspect",
			bytes.NewBufferString(`{"client_id":"`+cid+`","title":"Leak","save_path":"`+dataDir+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(cookie)
		rec = httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusForbidden, rec.Code, "inspect with client_id=%q must forbid dataDir", cid)
	}

	// POST /api/v1/import/manual with path inside dataDir -> 403.
	req = httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/import/manual",
		bytes.NewBufferString(`{"items":[{"path":"`+leakCBZ+`","series_id":"ser-1","issue_id":"iss-1"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusForbidden, rec.Code)
}

func writeMinimalCBZ(t *testing.T, dst string) {
	t.Helper()
	f, err := os.Create(dst)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("01.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}
