package automation_test

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeMarkedCBZ(t *testing.T, marker string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("page001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte("JPEG-" + marker))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestSearchWantedPackSupportAndSingleGrabDedup(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "wanted_packs.db"))
	require.NoError(t, err)
	defer func() {
		cancel()
		_ = db.Close()
	}()

	var searchHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/" && r.URL.Query().Get("s") != "":
			searchHits.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body>
				<article id="post-9001" class="post">
					<h1 class="post-title"><a href="` + srv.URL + `/dc/hellblazer-special-bad-blood-1-4-2000/">Hellblazer Special - Bad Blood #1-4 (2000)</a></h1>
					<p class="post-excerpt">Size : 85 MB</p>
				</article>
			</body></html>`))
		case r.URL.Path == "/dc/hellblazer-special-bad-blood-1-4-2000/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/badblood.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case r.URL.Path == "/dl/badblood.cbz":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(makeMarkedCBZ(t, "badblood"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, base_url = ?, max_concurrent = 1 WHERE id = 1`, srv.URL)
	require.NoError(t, err)

	// Seed root folder, series "Hellblazer Special: Bad Blood" (2000), and 4 wanted issues (#1-#4).
	rfDir := filepath.Join(tmp, "Comics")
	require.NoError(t, os.MkdirAll(rfDir, 0o755))
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, created_at, updated_at)
		VALUES ('rf-1', 'Comics', ?, 'comic', 'comicvine', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, rfDir)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, start_year, language_iso, monitored, created_at, updated_at)
		VALUES ('ser-hb', 'rf-1', 'Hellblazer Special Bad Blood', 'Hellblazer Special: Bad Blood', 'hellblazer special bad blood', 'comic', 'comicvine', 2000, 'en', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	for i := 1; i <= 4; i++ {
		_, err = db.ExecContext(ctx, `
			INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
			VALUES (?, 'ser-hb', ?, ?, 'issue', '', '2000-09-01', 1, 'wanted', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`,
			"iss-hb-"+string(rune('0'+i)), string(rune('0'+i)), float64(i))
		require.NoError(t, err)
	}

	idxSvc := indexer.NewService(db, srv.Client())
	idxSvc.SetAllowPrivateGetComicsForTest(true)
	dlSvc := downloader.NewService(db, srv.Client())
	dlSvc.SetDataDir(tmp)
	dlSvc.SetAllowPrivateDirectDownloadsForTest(true)
	autoSvc := automation.NewService(db, nil, files.NewService(db), idxSvc, dlSvc, nil)

	// 1. Default pack_policy = 'skip' -> must NOT grab the pack.
	_, err = autoSvc.UpdateRSSSettings(ctx, automation.RSSPackPolicySkip, 0)
	require.NoError(t, err)
	task, err := autoSvc.RunTaskNow(ctx, "search_wanted")
	require.NoError(t, err)
	assert.Equal(t, "0 grabbed", task.LastMessage)

	// 2. Enable pack_policy = 'majority' -> grabs the #1-4 pack ONCE even though all 4 issues are wanted!
	_, err = autoSvc.UpdateRSSSettings(ctx, automation.RSSPackPolicyMajority, 0)
	require.NoError(t, err)
	task, err = autoSvc.RunTaskNow(ctx, "search_wanted")
	require.NoError(t, err)
	assert.Equal(t, "1 grabbed", task.LastMessage)

	var dlCount int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM direct_downloads").Scan(&dlCount))
	assert.Equal(t, 1, dlCount, "pack covering 4 wanted issues must only be grabbed once")

	var downloadingIssues int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM issues WHERE series_id = 'ser-hb' AND status = 'downloading'").Scan(&downloadingIssues))
	assert.Equal(t, 4, downloadingIssues, "all 4 covered issues must be marked downloading")
}

func TestSearchWantedRetriesFailedHistoryUpToCap(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "failed_history.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/" && r.URL.Query().Get("s") != "":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body>
				<article id="post-7777" class="post">
					<h1 class="post-title"><a href="` + srv.URL + `/dc/saga-1-2012/">Saga #1 (2012)</a></h1>
				</article>
			</body></html>`))
		case r.URL.Path == "/dc/saga-1-2012/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/saga1.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case r.URL.Path == "/dl/saga1.cbz":
			_, _ = w.Write(makeMarkedCBZ(t, "saga1"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, base_url = ?, max_concurrent = 1, max_retries = 3 WHERE id = 1`, srv.URL)
	require.NoError(t, err)

	rfDir := filepath.Join(tmp, "Comics")
	require.NoError(t, os.MkdirAll(rfDir, 0o755))
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, created_at, updated_at)
		VALUES ('rf-1', 'Comics', ?, 'comic', 'comicvine', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, rfDir)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, start_year, language_iso, monitored, created_at, updated_at)
		VALUES ('ser-saga', 'rf-1', 'Saga', 'Saga', 'saga', 'comic', 'comicvine', 2012, 'en', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-saga-1', 'ser-saga', '1', 1, 'issue', '', '2012-03-14', 1, 'wanted', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)

	// Seed a single failed history row (failed_attempts = 1 < max_retries = 3) -> MUST be retried!
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, guid, release_title, indexer_name, protocol, status, failed_attempts, created_at)
		VALUES ('dh-fail-1', 'ser-saga', 'iss-saga-1', 'getcomics:7777', 'Saga #1 (2012)', 'GetComics', 'ddl', 'failed', 1, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)

	idxSvc := indexer.NewService(db, srv.Client())
	idxSvc.SetAllowPrivateGetComicsForTest(true)
	dlSvc := downloader.NewService(db, srv.Client())
	dlSvc.SetDataDir(tmp)
	dlSvc.SetAllowPrivateDirectDownloadsForTest(true)
	autoSvc := automation.NewService(db, nil, files.NewService(db), idxSvc, dlSvc, nil)

	task, err := autoSvc.RunTaskNow(ctx, "search_wanted")
	require.NoError(t, err)
	assert.Equal(t, "1 grabbed", task.LastMessage, "single failed attempt under max_retries must be eligible for re-grab")

	// Reset issue to wanted, mark history as exhausted (failed_attempts = 3 >= max_retries) -> MUST be skipped!
	_, err = db.ExecContext(ctx, "UPDATE issues SET status = 'wanted' WHERE id = 'iss-saga-1'")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "UPDATE download_history SET status = 'failed', failed_attempts = 3 WHERE guid = 'getcomics:7777'")
	require.NoError(t, err)

	task2, err := autoSvc.RunTaskNow(ctx, "search_wanted")
	require.NoError(t, err)
	assert.Equal(t, "0 grabbed", task2.LastMessage, "exhausted failed release must not loop infinitely")
}

func TestRecycleBinIntegrationAcrossReplaceAndDelete(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "recycle_e2e.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "Library")
	seriesDir := filepath.Join(libDir, "Batman (2016)")
	dlDir := filepath.Join(tmp, "Downloads")
	binDir := filepath.Join(tmp, "RecycleBin")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))
	require.NoError(t, os.MkdirAll(dlDir, 0o755))

	fileSvc := files.NewService(db)
	cfg, err := fileSvc.GetSettings(ctx)
	require.NoError(t, err)
	cfg.FileNamingTemplate = "{Series Title} #{Issue:000}.{Ext}"
	cfg.EmbedComicInfo = false
	cfg.UseHardlinks = false
	cfg.RecycleBinEnabled = true
	cfg.RecycleBinPath = binDir
	cfg.RecycleBinCleanupDays = 7
	_, err = fileSvc.UpdateSettings(ctx, *cfg)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'Comics', ?, 'comic', 'comicvine', '', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, libDir)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, start_year, monitored, created_at, updated_at)
		VALUES ('ser-bat', 'rf-1', 'Batman (2016)', 'Batman', 'batman', 'comic', 'comicvine', 2016, 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-bat-1', 'ser-bat', '1', 1, 'issue', '', '2016-06-15', 1, 'downloaded', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)

	// Existing library file Batman #001.cbz (v1)
	oldBytes := makeMarkedCBZ(t, "OLD-V1")
	existingPath := filepath.Join(seriesDir, "Batman #001.cbz")
	require.NoError(t, os.WriteFile(existingPath, oldBytes, 0o644))
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES ('bf-1', 'ser-bat', 'iss-bat-1', 'Batman #001.cbz', 'cbz', ?, CURRENT_TIMESTAMP)`, len(oldBytes))
	require.NoError(t, err)

	// New replacement file (v2) that will resolve to the EXACT SAME filename Batman #001.cbz!
	newBytes := makeMarkedCBZ(t, "NEW-V2-BETTER")
	srcPath := filepath.Join(dlDir, "Batman 001 (2016) (Better).cbz")
	require.NoError(t, os.WriteFile(srcPath, newBytes, 0o644))

	libSvc := library.NewService(db, nil)
	autoSvc := automation.NewService(db, libSvc, fileSvc, nil, nil, nil)

	// 1. ExecuteManualImport with ReplaceExisting=true must recycle OLD-V1 and install NEW-V2!
	res, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		Items: []automation.ManualImportItem{{
			Path:            srcPath,
			SeriesID:        "ser-bat",
			IssueID:         "iss-bat-1",
			ReplaceExisting: true,
		}},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Imported)

	liveBytes, err := os.ReadFile(existingPath)
	require.NoError(t, err)
	assert.Equal(t, newBytes, liveBytes, "library file must now be the new v2 archive")

	recycledPath := filepath.Join(binDir, "Batman (2016)", "Batman #001.cbz")
	recycledBytes, err := os.ReadFile(recycledPath)
	require.NoError(t, err)
	assert.Equal(t, oldBytes, recycledBytes, "replaced v1 archive must be safely moved to Recycle Bin")

	// 2. DeleteIssueFiles must move the live v2 archive to Recycle Bin too (collision-safe name).
	_, deletedCount, err := libSvc.DeleteIssueFiles(ctx, "iss-bat-1")
	require.NoError(t, err)
	assert.Equal(t, 1, deletedCount)
	_, err = os.Stat(existingPath)
	assert.True(t, os.IsNotExist(err))

	stats, err := fileSvc.GetRecycleBinStats(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, stats.FileCount)

	// 3. DeleteSeries with deleteFiles=true moves the remaining series directory to Recycle Bin.
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "extra.cbz"), makeMarkedCBZ(t, "EXTRA"), 0o644))
	require.NoError(t, libSvc.DeleteSeries(ctx, "ser-bat", true))
	_, err = os.Stat(seriesDir)
	assert.True(t, os.IsNotExist(err))
	statsAfterSeries, err := fileSvc.GetRecycleBinStats(ctx)
	require.NoError(t, err)
	assert.Equal(t, 3, statsAfterSeries.FileCount)
}
