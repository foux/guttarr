package automation_test

import (
	"archive/zip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/notify"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createOneShotTestCBZ(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte("fake-jpg"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}

func TestOneShotSmartSearchRSSInspectAndImport(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "oneshot-auto.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	seriesDir := filepath.Join(rootDir, "Carbone & Silicium (2020)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o750))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  rootDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}",
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, language_iso, monitored, created_at, updated_at)
		VALUES ('s-os', ?, 'Carbone & Silicium (2020)', 'Carbone & Silicium', 'carbone & silicium', 'bd', 'bedetheque', 'ended', 'Ankama', 2020, 'fr', 1, ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('i-os', 's-os', '1', 1, 'oneshot', 'Carbone & Silicium', '2020-08-28', 1, 'wanted', ?, ?)`,
		now, now)
	require.NoError(t, err)

	// Mock Torznab indexer serving a numberless One-Shot release.
	var mu sync.Mutex
	var seenQueries []string
	idxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		mu.Lock()
		seenQueries = append(seenQueries, q)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <item>
      <title>Carbone &amp; Silicium (2020) FR CBZ</title>
      <guid>os-guid-1</guid>
      <link>http://example.test/carbone.torrent</link>
      <size>52428800</size>
      <torznab:attr name="seeders" value="15" />
    </item>
  </channel>
</rss>`))
	}))
	defer idxSrv.Close()

	idxSvc := indexer.NewService(db, idxSrv.Client())
	_, err = idxSvc.CreateIndexer(ctx, "MockTracker", "torznab", idxSrv.URL, "key", "7030")
	require.NoError(t, err)

	// 1. SearchSmart must omit "1" from primary query and mark the numberless release as exact match.
	searchRes, err := idxSvc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID:    "s-os",
		IssueID:     "i-os",
		IssueNumber: "1",
		Smart:       true,
	})
	require.NoError(t, err)
	require.NotEmpty(t, searchRes.Queries)
	for _, sq := range searchRes.Queries {
		assert.False(t, strings.HasSuffix(sq.Query, " 1"), "One-Shot search query must not append '1': %q", sq.Query)
	}
	require.Len(t, searchRes.Releases, 1)
	assert.True(t, searchRes.Releases[0].MatchesTarget, "numberless One-Shot release should match target")
	assert.Equal(t, "exact", searchRes.Releases[0].MatchKind)

	// 2. RSS Sync dry-run must match the numberless One-Shot release directly.
	dlSvc := downloader.NewService(db, idxSrv.Client())
	fileSvc := files.NewService(db)
	autoSvc := automation.NewService(db, library.NewService(db, nil), fileSvc, idxSvc, dlSvc, notify.NewService(db, nil))

	rssRes, err := autoSvc.PreviewRSSSync(ctx, nil)
	require.NoError(t, err)
	require.Len(t, rssRes.Items, 1)
	assert.Equal(t, "grab", rssRes.Items[0].Decision, "RSS sync must match numberless one-shot release")
	assert.Equal(t, "s-os", rssRes.Items[0].SeriesID)
	assert.Equal(t, "i-os", rssRes.Items[0].IssueID)

	// 3. InspectDownload must auto-match a numberless downloaded One-Shot CBZ.
	dlDir := filepath.Join(t.TempDir(), "Carbone & Silicium (2020) FR CBZ")
	require.NoError(t, os.MkdirAll(dlDir, 0o750))
	dlFile := filepath.Join(dlDir, "Carbone & Silicium (2020).cbz")
	createOneShotTestCBZ(t, dlFile)

	insp, err := autoSvc.InspectDownload(ctx, "", "Carbone & Silicium (2020) FR CBZ", dlDir)
	require.NoError(t, err)
	require.Len(t, insp.Files, 1)
	assert.Equal(t, "s-os", insp.Files[0].SeriesID)
	assert.Equal(t, "i-os", insp.Files[0].IssueID)

	// 4. ManualImport must use oneshot_naming_template (not T01) and embed Format=One-Shot without <Number>.
	impRes, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		Items: []automation.ManualImportItem{
			{Path: dlFile, SeriesID: "s-os", IssueID: "i-os"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, impRes.Imported)
	assert.Empty(t, impRes.Errors)

	importedPath := filepath.Join(seriesDir, "Carbone & Silicium (2020).cbz")
	assert.FileExists(t, importedPath)
	ci, err := files.ReadComicInfoFromCBZ(importedPath)
	require.NoError(t, err)
	assert.Equal(t, "One-Shot", ci.Format)
	assert.Empty(t, ci.Number)
	assert.Equal(t, 1, ci.Count)
	assert.Equal(t, "Carbone & Silicium", ci.Title)

	// 5. Explicit download-title target (HS1) with generic filename "book.cbz" must match HS1, NOT the one-shot!
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('i-hs1', 's-os', 'HS1', 1, 'special', 'Artbook', '2020-12-01', 1, 'wanted', ?, ?)`,
		now, now)
	require.NoError(t, err)
	hsDir := filepath.Join(t.TempDir(), "Carbone & Silicium HS1 (2020) FR CBZ")
	require.NoError(t, os.MkdirAll(hsDir, 0o750))
	createOneShotTestCBZ(t, filepath.Join(hsDir, "book.cbz"))

	hsInsp, err := autoSvc.InspectDownload(ctx, "", "Carbone & Silicium HS1 (2020) FR CBZ", hsDir)
	require.NoError(t, err)
	require.Len(t, hsInsp.Files, 1)
	assert.Equal(t, "i-hs1", hsInsp.Files[0].IssueID, "explicit torrent title HS1 must win before one-shot fallback")

	// Dotted download title ("Carbone & Silicium.HS1") must NOT strip ".HS1" as an archive extension.
	dottedHSInsp, err := autoSvc.InspectDownload(ctx, "", "Carbone & Silicium.HS1", hsDir)
	require.NoError(t, err)
	require.Len(t, dottedHSInsp.Files, 1)
	assert.Equal(t, "i-hs1", dottedHSInsp.Files[0].IssueID, "dotted .HS1 suffix must be preserved and matched as special")

	// A dotted omnibus marker ("Carbone & Silicium.INT.1") with no omnibus issue in DB must NOT match One-Shot #1.
	unmatchedIntInsp, err := autoSvc.InspectDownload(ctx, "", "Carbone & Silicium.INT.1", hsDir)
	require.NoError(t, err)
	require.Len(t, unmatchedIntInsp.Files, 1)
	assert.Empty(t, unmatchedIntInsp.Files[0].IssueID, "unmatched omnibus marker INT.1 must not match one-shot #1")

	// 6. Conflicting standalone number ("Carbone & Silicium 02 (2020).cbz") must NOT match the one-shot!
	badNumDir := filepath.Join(t.TempDir(), "Carbone & Silicium 02 (2020)")
	require.NoError(t, os.MkdirAll(badNumDir, 0o750))
	createOneShotTestCBZ(t, filepath.Join(badNumDir, "Carbone & Silicium 02 (2020).cbz"))

	badNumInsp, err := autoSvc.InspectDownload(ctx, "", "Carbone & Silicium 02 (2020) FR CBZ", badNumDir)
	require.NoError(t, err)
	require.Len(t, badNumInsp.Files, 1)
	assert.Empty(t, badNumInsp.Files[0].IssueID, "conflicting standalone number 02 must not match one-shot #1")

	// 7. Importing a second oneshot in the same series that collides on destination filename must fail without overwriting issue 1.
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('i-os-2', 's-os', '2', 2, 'oneshot', 'Bonus One-Shot', '2020-09-01', 1, 'wanted', ?, ?)`,
		now, now)
	require.NoError(t, err)
	secondFile := filepath.Join(t.TempDir(), "second.cbz")
	createOneShotTestCBZ(t, secondFile)
	collRes, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		Items: []automation.ManualImportItem{
			{Path: secondFile, SeriesID: "s-os", IssueID: "i-os-2"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 0, collRes.Imported)
	require.NotEmpty(t, collRes.Errors)
	assert.Contains(t, collRes.Errors[0], "already belongs to another issue")
}
