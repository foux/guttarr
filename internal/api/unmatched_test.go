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
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeMinimalCBZ(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("page001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00})
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}

func TestUnmatchedBookFilesAPI(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "unmatched-api.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	srv := api.NewServer(api.Options{
		DB:              db,
		Version:         "0.8.0-test",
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
		"name":       "BDs",
		"path":       rootDir,
		"media_type": "bd",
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
	seriesDir := filepath.Join(rootDir, "Asterix - Dargaud (1961)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	fExisting := filepath.Join(seriesDir, "Asterix - T32 Pub.cbz")
	fUnm1 := filepath.Join(seriesDir, "Asterix 032 (2003).cbz")
	fUnm2 := filepath.Join(seriesDir, "Asterix Bonus.cbz")
	fUnm3 := filepath.Join(seriesDir, "Asterix Duplicate.cbz")
	writeMinimalCBZ(t, fExisting)
	writeMinimalCBZ(t, fUnm1)
	writeMinimalCBZ(t, fUnm2)
	writeMinimalCBZ(t, fUnm3)

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-ast', ?, 'Asterix - Dargaud (1961)', 'Asterix', 'asterix', 'bd', 'continuing', 1, 1961, 'Dargaud', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES
			('iss-32pub', 'ser-ast', '32 Pub', 32, 'La rentree gauloise', 'special', '2003-08-27', 1, 'downloaded', ?, ?),
			('iss-hs1', 'ser-ast', 'HS1', 100, 'La marmite', 'special', '1989-03-01', 1, 'wanted', ?, ?)`,
		now, now, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES
			('bf-old', 'ser-ast', 'iss-32pub', 'Asterix - T32 Pub.cbz', 'cbz', 100, ?),
			('bf-unm-1', 'ser-ast', NULL, 'Asterix 032 (2003).cbz', 'cbz', 100, ?),
			('bf-unm-2', 'ser-ast', NULL, 'Asterix Bonus.cbz', 'cbz', 100, ?),
			('bf-unm-3', 'ser-ast', NULL, 'Asterix Duplicate.cbz', 'cbz', 100, ?)`,
		now, now, now, now)
	require.NoError(t, err)

	// 1. GET /api/v1/series includes unmatched_file_count.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/series", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var listResp struct {
		Series []struct {
			ID                 string `json:"id"`
			UnmatchedFileCount int    `json:"unmatched_file_count"`
		} `json:"series"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &listResp))
	require.Len(t, listResp.Series, 1)
	assert.Equal(t, 3, listResp.Series[0].UnmatchedFileCount)

	// 2. GET /api/v1/series/{id} includes unmatched_files.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/series/ser-ast", nil)
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var detailResp struct {
		UnmatchedFileCount int `json:"unmatched_file_count"`
		UnmatchedFiles     []struct {
			ID           string `json:"id"`
			RelativePath string `json:"relative_path"`
		} `json:"unmatched_files"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &detailResp))
	assert.Equal(t, 3, detailResp.UnmatchedFileCount)
	require.Len(t, detailResp.UnmatchedFiles, 3)

	// 3. Unauthenticated match returns 401.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/book-files/bf-unm-1/match", bytes.NewBufferString(`{"issue_id":"iss-hs1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 4. Match with conflict and replace_existing=false returns 409.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/book-files/bf-unm-1/match", bytes.NewBufferString(`{"issue_id":"iss-32pub","replace_existing":false}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusConflict, rec.Code)

	// 5. Match with rename_and_sync=false (default) keeps original filename intact.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/book-files/bf-unm-1/match", bytes.NewBufferString(`{"issue_id":"iss-32pub","replace_existing":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var matchResp1 struct {
		BookFile struct {
			RelativePath string `json:"relative_path"`
		} `json:"book_file"`
		ReplacedCount int  `json:"replaced_count"`
		Renamed       bool `json:"renamed"`
		ComicInfoSync bool `json:"comicinfo_synced"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &matchResp1))
	assert.Equal(t, 1, matchResp1.ReplacedCount)
	assert.False(t, matchResp1.Renamed)
	assert.False(t, matchResp1.ComicInfoSync)
	assert.Equal(t, "Asterix 032 (2003).cbz", matchResp1.BookFile.RelativePath)
	_, err = os.Stat(fUnm1)
	assert.NoError(t, err, "original filename must be preserved when rename_and_sync is false")

	// 6. Match with rename_and_sync=true renames file and embeds ComicInfo.xml.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/book-files/bf-unm-2/match", bytes.NewBufferString(`{"issue_id":"iss-hs1","rename_and_sync":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var matchResp2 struct {
		BookFile struct {
			RelativePath string `json:"relative_path"`
			PageCount    int    `json:"page_count"`
			SizeBytes    int64  `json:"size_bytes"`
		} `json:"book_file"`
		Renamed       bool `json:"renamed"`
		ComicInfoSync bool `json:"comicinfo_synced"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &matchResp2))
	assert.True(t, matchResp2.Renamed)
	assert.True(t, matchResp2.ComicInfoSync)
	assert.Equal(t, 1, matchResp2.BookFile.PageCount)
	assert.NotEqual(t, "Asterix Bonus.cbz", matchResp2.BookFile.RelativePath)
	renamedAbs := filepath.Join(seriesDir, filepath.FromSlash(matchResp2.BookFile.RelativePath))
	renamedInfo, statErr := os.Stat(renamedAbs)
	require.NoError(t, statErr)
	assert.Equal(t, renamedInfo.Size(), matchResp2.BookFile.SizeBytes, "size_bytes must refresh after embedding ComicInfo.xml")
	ci, err := files.ReadComicInfoFromCBZ(renamedAbs)
	require.NoError(t, err)
	require.NotNil(t, ci)
	assert.Equal(t, "Asterix", ci.Series)
	assert.Equal(t, "La marmite", ci.Title)

	// 7. POST /api/v1/book-files/{id}/unmatch detaches file without deleting it from disk.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/book-files/bf-unm-1/unmatch", nil)
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	_, err = os.Stat(fUnm1)
	assert.NoError(t, err)

	// 8. DELETE /api/v1/book-files/{id} deletes single unmatched file.
	req = httptest.NewRequest(http.MethodDelete, "/api/v1/book-files/bf-unm-3", nil)
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	_, err = os.Stat(fUnm3)
	assert.True(t, os.IsNotExist(err))

	// 9. POST /api/v1/book-files/delete bulk deletes unmatched files.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/book-files/delete", bytes.NewBufferString(`{"book_file_ids":["bf-unm-1"]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(adminCookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var bulkDel struct {
		Deleted int `json:"deleted"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &bulkDel))
	assert.Equal(t, 1, bulkDel.Deleted)
	_, err = os.Stat(fUnm1)
	assert.True(t, os.IsNotExist(err))
}
