package automation_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type torrentStub struct {
	Hash        string  `json:"hash"`
	Name        string  `json:"name"`
	State       string  `json:"state"`
	Progress    float64 `json:"progress"`
	Size        int64   `json:"size"`
	ContentPath string  `json:"content_path"`
	Category    string  `json:"category"`
	AddedOn     int64   `json:"added_on,omitempty"`
}

func setupImportTestEnv(t *testing.T, torrents *[]torrentStub) (context.Context, *sql.DB, string, string, *automation.Service, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	libDir := filepath.Join(tmp, "library")
	dlDir := filepath.Join(tmp, "downloads")
	require.NoError(t, os.MkdirAll(libDir, 0o755))
	require.NoError(t, os.MkdirAll(dlDir, 0o755))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  libDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00} - {Issue Title}.{Ext}",
	})
	require.NoError(t, err)

	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(*torrents)
	})
	qbitSrv := httptest.NewServer(qbitMux)
	t.Cleanup(qbitSrv.Close)

	dlSvc := downloader.NewService(db, qbitSrv.Client())
	client, err := dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	metaMgr := metadata.NewManager(db, nil)
	libSvc := library.NewService(db, metaMgr)
	fileSvc := files.NewService(db)
	idxSvc := indexer.NewService(db, nil)
	autoSvc := automation.NewService(db, libSvc, fileSvc, idxSvc, dlSvc, nil)

	// Store root folder id in a table or return it; we return client.ID & rf.ID via libDir/dlDir.
	_ = rf
	return ctx, db, libDir, dlDir, autoSvc, client.ID
}

func seedSeriesWithIssues(t *testing.T, ctx context.Context, db *sql.DB, libDir, seriesID, title, folder string, issues []struct{ id, num, title string }) {
	t.Helper()
	var rfID string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT id FROM root_folders LIMIT 1").Scan(&rfID))
	require.NoError(t, os.MkdirAll(filepath.Join(libDir, folder), 0o755))
	now := time.Now().UTC()
	_, err := db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, 'bd', 'continuing', 1, 2018, 'Dupuis', 'bedetheque', ?, ?)`,
		seriesID, rfID, folder, title, title, now, now,
	)
	require.NoError(t, err)
	for i, iss := range issues {
		_, err = db.ExecContext(ctx, `
			INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, 'volume', '2026-01-01', 1, 'wanted', ?, ?)`,
			iss.id, seriesID, iss.num, float64(i+1), iss.title, now, now,
		)
		require.NoError(t, err)
	}
}

func TestAutoImportSwappedWordsAndDisambiguationYear(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, dlDir, autoSvc, clientID := setupImportTestEnv(t, &torrents)

	seedSeriesWithIssues(t, ctx, db, libDir, "ser-gaston", "Gaston (2018)", "Gaston (2018)", []struct{ id, num, title string }{
		{"iss-22", "22", "Le Retour de Lagaffe"},
		{"iss-23", "23", "Des boum et des paf"},
	})

	// Real-world C411 swapped-word case: download_history has "Des.Boum.et.des.Paf.Delaf.Trondheim"
	// while qBittorrent torrent name has "Delaf.Trondheim.Des.Boum.et.des.Paf".
	torrentFile := filepath.Join(dlDir, "Gaston.T23.Delaf.Trondheim.Des.Boum.et.des.Paf.2026.FR.[CBZ]-DOOM.cbz")
	createMinimalCBZ(t, torrentFile)

	now := time.Now().UTC()
	_, err := db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-gaston', 'ser-gaston', 'iss-23', 'Gaston.T23.Des.Boum.et.des.Paf.Delaf.Trondheim.2026.FR.[CBZ]-DOOM', 'C411', 'torrent', ?, 'grabbed', ?)`,
		clientID, now,
	)
	require.NoError(t, err)

	torrents = []torrentStub{
		{
			Hash:        "h-gaston",
			Name:        "Gaston.T23.Delaf.Trondheim.Des.Boum.et.des.Paf.2026.FR.[CBZ]-DOOM.cbz",
			State:       "uploading",
			Progress:    1.0,
			Size:        128000,
			ContentPath: torrentFile,
			Category:    "guttarr",
		},
	}

	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "ok", task.LastStatus)
	assert.Equal(t, "1 imported", task.LastMessage)

	var status string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-23'").Scan(&status))
	assert.Equal(t, "downloaded", status)

	var histStatus string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM download_history WHERE id = 'dh-gaston'").Scan(&histStatus))
	assert.Equal(t, "imported", histStatus)

	// Also verify fallback WITHOUT download_history matches "Gaston (2018)" via normalized title stripping "(2018)".
	torrentFile22 := filepath.Join(dlDir, "Gaston.T22.Le.Retour.de.Lagaffe.CBZ")
	createMinimalCBZ(t, torrentFile22)
	insp, err := autoSvc.InspectDownload(ctx, clientID, "Gaston.T22.Le.Retour.de.Lagaffe.CBZ", torrentFile22)
	require.NoError(t, err)
	require.Len(t, insp.Files, 1)
	assert.Equal(t, "ser-gaston", insp.Files[0].SeriesID)
	assert.Equal(t, "iss-22", insp.Files[0].IssueID)
	assert.True(t, insp.Files[0].DefaultSelected)
}

func TestAutoImportMultiFilePackSkipsExisting(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, dlDir, autoSvc, clientID := setupImportTestEnv(t, &torrents)

	seedSeriesWithIssues(t, ctx, db, libDir, "ser-ybj", "Young Black Jack", "Young Black Jack", []struct{ id, num, title string }{
		{"ybj-1", "1", "Tome 1"},
		{"ybj-2", "2", "Tome 2"},
		{"ybj-3", "3", "Tome 3"},
		{"ybj-4", "4", "Tome 4"},
		{"ybj-5", "5", "Tome 5"},
	})

	// Mark T01 and T02 as already on disk in library.
	now := time.Now().UTC()
	for _, owned := range []struct{ id, rel string }{
		{"ybj-1", "Young Black Jack - T01 - Tome 1.cbz"},
		{"ybj-2", "Young Black Jack - T02 - Tome 2.cbz"},
	} {
		createMinimalCBZ(t, filepath.Join(libDir, "Young Black Jack", owned.rel))
		_, err := db.ExecContext(ctx, `
			INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, is_hardlinked, created_at)
			VALUES (?, 'ser-ybj', ?, ?, 'cbz', 100, 0, ?)`, "bf-"+owned.id, owned.id, owned.rel, now)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, "UPDATE issues SET status = 'downloaded' WHERE id = ?", owned.id)
		require.NoError(t, err)
	}

	// Create a multi-file pack directory containing T01..T05 plus an unrelated extra file.
	packDir := filepath.Join(dlDir, "Young.Black.Jack.Pack.T01-T05.FRENCH")
	require.NoError(t, os.MkdirAll(packDir, 0o755))
	for _, name := range []string{
		"Young Black Jack - T01.cbz",
		"Young Black Jack - T02.cbz",
		"Young Black Jack - T03.cbz",
		"Young Black Jack - T04.cbz",
		"Young Black Jack - T05.cbz",
		"Bonus_Artbook.cbz",
	} {
		createMinimalCBZ(t, filepath.Join(packDir, name))
	}

	// Inspect first: T01 & T02 should be AlreadyOnDisk (DefaultSelected=false), T03..T05 Ready (DefaultSelected=true),
	// Bonus_Artbook unmatched (DefaultSelected=false since ready files exist).
	insp, err := autoSvc.InspectDownload(ctx, clientID, "Young.Black.Jack.Pack.T01-T05.FRENCH", packDir)
	require.NoError(t, err)
	require.Len(t, insp.Files, 6)

	byName := map[string]automation.ImportFileCandidate{}
	for _, f := range insp.Files {
		byName[f.RelativeName] = f
	}
	assert.True(t, byName["Young Black Jack - T01.cbz"].AlreadyOnDisk)
	assert.False(t, byName["Young Black Jack - T01.cbz"].DefaultSelected)
	assert.True(t, byName["Young Black Jack - T02.cbz"].AlreadyOnDisk)
	assert.False(t, byName["Young Black Jack - T02.cbz"].DefaultSelected)
	assert.True(t, byName["Young Black Jack - T03.cbz"].DefaultSelected)
	assert.True(t, byName["Young Black Jack - T04.cbz"].DefaultSelected)
	assert.True(t, byName["Young Black Jack - T05.cbz"].DefaultSelected)
	assert.Empty(t, byName["Bonus_Artbook.cbz"].IssueID)
	assert.False(t, byName["Bonus_Artbook.cbz"].DefaultSelected)

	// Run auto-import: must import exactly 3 files (T03, T04, T05).
	torrents = []torrentStub{
		{
			Hash:        "h-ybj",
			Name:        "Young.Black.Jack.Pack.T01-T05.FRENCH",
			State:       "uploading",
			Progress:    1.0,
			Size:        500000,
			ContentPath: packDir,
			Category:    "guttarr",
		},
	}

	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "3 imported", task.LastMessage)

	var downloadedCount int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM issues WHERE series_id = 'ser-ybj' AND status = 'downloaded'").Scan(&downloadedCount))
	assert.Equal(t, 5, downloadedCount)
}

func TestAutoImportMultiFormatDeduplication(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, dlDir, autoSvc, clientID := setupImportTestEnv(t, &torrents)

	seedSeriesWithIssues(t, ctx, db, libDir, "ser-gaston", "Gaston (2018)", "Gaston (2018)", []struct{ id, num, title string }{
		{"iss-23", "23", "Des boum et des paf"},
	})

	multiDir := filepath.Join(dlDir, "Gaston.T23.[CBZ].[CBR].[PDF]-DOOM")
	require.NoError(t, os.MkdirAll(multiDir, 0o755))
	createMinimalCBZ(t, filepath.Join(multiDir, "Gaston.T23.cbz"))
	require.NoError(t, os.WriteFile(filepath.Join(multiDir, "Gaston.T23.cbr"), []byte("fake-cbr"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(multiDir, "Gaston.T23.pdf"), []byte("%PDF-1.4"), 0o644))

	insp, err := autoSvc.InspectDownload(ctx, clientID, "Gaston.T23.[CBZ].[CBR].[PDF]-DOOM", multiDir)
	require.NoError(t, err)
	require.Len(t, insp.Files, 3)

	byFmt := map[string]automation.ImportFileCandidate{}
	for _, f := range insp.Files {
		byFmt[f.Format] = f
	}
	assert.False(t, byFmt["cbz"].AltFormatSkipped)
	assert.True(t, byFmt["cbz"].DefaultSelected)
	assert.True(t, byFmt["cbr"].AltFormatSkipped)
	assert.False(t, byFmt["cbr"].DefaultSelected)
	assert.True(t, byFmt["pdf"].AltFormatSkipped)
	assert.False(t, byFmt["pdf"].DefaultSelected)

	torrents = []torrentStub{
		{
			Hash:        "h-multi",
			Name:        "Gaston.T23.[CBZ].[CBR].[PDF]-DOOM",
			State:       "uploading",
			Progress:    1.0,
			Size:        389000,
			ContentPath: multiDir,
			Category:    "guttarr",
		},
	}

	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "1 imported", task.LastMessage)

	var fmtInDB string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT format FROM book_files WHERE issue_id = 'iss-23'").Scan(&fmtInDB))
	assert.Equal(t, "cbz", fmtInDB)
}

func TestEnrichedQueueStatusAndPrioritySort(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, dlDir, autoSvc, _ := setupImportTestEnv(t, &torrents)

	seedSeriesWithIssues(t, ctx, db, libDir, "ser-weh", "World's End Harem", "World's End Harem", []struct{ id, num, title string }{
		{"weh-13", "13", "Tome 13"},
		{"weh-14", "14", "Tome 14"},
		{"weh-15", "15", "Tome 15"},
	})

	// Mark #13 and #12 as already imported in library to verify newest-first tie-breaking within same status.
	now := time.Now().UTC()
	_, err := db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES ('weh-12', 'ser-weh', '12', 0, 'Tome 12', 'volume', '2025-12-01', 1, 'downloaded', ?, ?)`, now, now)
	require.NoError(t, err)
	createMinimalCBZ(t, filepath.Join(libDir, "World's End Harem", "World's End Harem - T12 - Tome 12.cbz"))
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, is_hardlinked, created_at)
		VALUES ('bf-12', 'ser-weh', 'weh-12', 'World''s End Harem - T12 - Tome 12.cbz', 'cbz', 100, 0, ?)`, now)
	require.NoError(t, err)

	createMinimalCBZ(t, filepath.Join(libDir, "World's End Harem", "World's End Harem - T13 - Tome 13.cbz"))
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, is_hardlinked, created_at)
		VALUES ('bf-13', 'ser-weh', 'weh-13', 'World''s End Harem - T13 - Tome 13.cbz', 'cbz', 100, 0, ?)`, now)
	require.NoError(t, err)

	importedOlderFile := filepath.Join(dlDir, "AAA_Worlds.End.Harem.T12.cbz")
	createMinimalCBZ(t, importedOlderFile)

	importedNewerFile := filepath.Join(dlDir, "ZZZ_Worlds.End.Harem.T13.cbz")
	createMinimalCBZ(t, importedNewerFile)

	pendingFile := filepath.Join(dlDir, "Worlds.End.Harem.T14.cbz")
	createMinimalCBZ(t, pendingFile)

	partialDir := filepath.Join(dlDir, "Worlds.End.Harem.T13-T15")
	require.NoError(t, os.MkdirAll(partialDir, 0o755))
	createMinimalCBZ(t, filepath.Join(partialDir, "Worlds.End.Harem.T13.cbz"))
	createMinimalCBZ(t, filepath.Join(partialDir, "Worlds.End.Harem.T15.cbz"))

	unmatchedFile := filepath.Join(dlDir, "Mystery_Album_Without_Series.cbz")
	createMinimalCBZ(t, unmatchedFile)

	// Intentionally scrambled order from download client.
	torrents = []torrentStub{
		{Hash: "0", Name: "AAA_Worlds.End.Harem.T12.cbz", State: "uploading", Progress: 1.0, ContentPath: importedOlderFile, Category: "guttarr", AddedOn: 1700000100},
		{Hash: "1", Name: "ZZZ_Worlds.End.Harem.T13.cbz", State: "uploading", Progress: 1.0, ContentPath: importedNewerFile, Category: "guttarr", AddedOn: 1700000900},
		{Hash: "2", Name: "Worlds.End.Harem.T14.cbz", State: "uploading", Progress: 1.0, ContentPath: pendingFile, Category: "guttarr", AddedOn: 1700000500},
		{Hash: "3", Name: "Mystery_Album_Without_Series.cbz", State: "uploading", Progress: 1.0, ContentPath: unmatchedFile, Category: "guttarr", AddedOn: 1700000400},
		{Hash: "4", Name: "Worlds.End.Harem.T13-T15", State: "uploading", Progress: 1.0, ContentPath: partialDir, Category: "guttarr", AddedOn: 1700000300},
		{Hash: "5", Name: "Active.Download.T99.cbz", State: "downloading", Progress: 0.42, ContentPath: "", Category: "guttarr", AddedOn: 1700001000},
	}

	queue, err := autoSvc.ListEnrichedQueue(ctx)
	require.NoError(t, err)
	require.Len(t, queue, 6)

	assert.Equal(t, "downloading", queue[0].ImportState)
	assert.Equal(t, "needs_manual_import", queue[1].ImportState)
	assert.Equal(t, "partial", queue[2].ImportState)
	assert.Equal(t, "pending_import", queue[3].ImportState)
	assert.Equal(t, "imported", queue[4].ImportState)
	assert.Equal(t, "ZZZ_Worlds.End.Harem.T13.cbz", queue[4].Title, "newer added_on should sort before older within same status")
	assert.Equal(t, "imported", queue[5].ImportState)
	assert.Equal(t, "AAA_Worlds.End.Harem.T12.cbz", queue[5].Title)
}

func TestExecuteManualImportWithOverridesAndReplace(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, dlDir, autoSvc, _ := setupImportTestEnv(t, &torrents)

	seedSeriesWithIssues(t, ctx, db, libDir, "ser-gaston", "Gaston (2018)", "Gaston (2018)", []struct{ id, num, title string }{
		{"iss-22", "22", "Le Retour de Lagaffe"},
		{"iss-23", "23", "Des boum et des paf"},
	})

	fileA := filepath.Join(dlDir, "Unrecognized_A.cbz")
	fileB := filepath.Join(dlDir, "Unrecognized_B.cbz")
	createMinimalCBZ(t, fileA)
	createMinimalCBZ(t, fileB)

	// 1. Duplicate target issue in a single request imports first and reports error on second.
	res, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		ReleaseTitle: "Mystery.Pack",
		Items: []automation.ManualImportItem{
			{Path: fileA, SeriesID: "ser-gaston", IssueID: "iss-22"},
			{Path: fileB, SeriesID: "ser-gaston", IssueID: "iss-22"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Imported)
	require.Len(t, res.Errors, 1)
	assert.Contains(t, res.Errors[0], "duplicate target")

	// 2. Re-importing onto iss-22 without ReplaceExisting skips it.
	res2, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		Items: []automation.ManualImportItem{
			{Path: fileB, SeriesID: "ser-gaston", IssueID: "iss-22", ReplaceExisting: false},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 0, res2.Imported)
	assert.Equal(t, 1, res2.Skipped)

	// 3. Re-importing onto iss-22 WITH ReplaceExisting replaces the existing file cleanly.
	res3, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		Items: []automation.ManualImportItem{
			{Path: fileB, SeriesID: "ser-gaston", IssueID: "iss-22", ReplaceExisting: true},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res3.Imported)
	assert.Empty(t, res3.Errors)

	var count int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE issue_id = 'iss-22'").Scan(&count))
	assert.Equal(t, 1, count)
}
