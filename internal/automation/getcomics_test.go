package automation_test

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeValidCBZ(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte("\xff\xd8\xff\xe0dummy-jpeg"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestGetComicsWantedSearchDirectDownloadAndAutoImport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tmp := t.TempDir()
	libRoot := filepath.Join(tmp, "library")
	ddlDir := filepath.Join(tmp, "direct-dl")
	require.NoError(t, os.MkdirAll(libRoot, 0o755))

	db, err := database.Open(ctx, filepath.Join(tmp, "e2e_gc.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Seed root folder + US comic series (EN) + French series (FR) to verify language filtering.
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template)
		VALUES ('rf-us', 'US Comics', ?, 'comic', 'comicvine', '{series_title} #{issue_number:03d} ({year}).{ext}')`, libRoot)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, language_iso)
		VALUES ('ser-ab', 'rf-us', 'Absolute Batman', 'absolute batman', 'Absolute Batman', 'comic', 'comicvine', 1, 'EN')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-ab-1', 'ser-ab', '1', 1, 'The Zoo', 'issue', '2024-10-09', 1, 'wanted')`)
	require.NoError(t, err)

	// French series that must NOT auto-grab English GetComics releases.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, language_iso)
		VALUES ('ser-fr', 'rf-us', 'Asterix', 'asterix', 'Asterix', 'bd', 'bedetheque', 1, 'FR')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-fr-1', 'ser-fr', '1', 1, 'Asterix le Gaulois', 'volume', '1961-01-01', 1, 'wanted')`)
	require.NoError(t, err)

	cbzBytes := makeValidCBZ(t)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/" && strings.Contains(strings.ToLower(r.URL.Query().Get("s")), "absolute batman"):
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body>
				<article id="post-9001">
					<h1 class="post-title"><a href="` + srv.URL + `/dc/absolute-batman-1-2024/">Absolute Batman #1 (2024)</a></h1>
					<time datetime="2024-10-09">Oct 9</time>
					<p class="post-excerpt">Year : 2024 | Size : 48 MB</p>
				</article>
			</body></html>`))
		case r.URL.Path == "/" && strings.Contains(strings.ToLower(r.URL.Query().Get("s")), "asterix"):
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body>
				<article id="post-9002">
					<h1 class="post-title"><a href="` + srv.URL + `/other/asterix-1/">Asterix #1 (1961)</a></h1>
					<time datetime="2024-01-01">Jan 1</time>
					<p class="post-excerpt">Year : 1961 | Size : 25 MB</p>
				</article>
			</body></html>`))
		case r.URL.Path == "/dc/absolute-batman-1-2024/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body>
				<a class="aio-red" href="` + srv.URL + `/dls/ab1" title="DOWNLOAD NOW">DOWNLOAD NOW</a>
			</body></html>`))
		case r.URL.Path == "/dls/ab1":
			http.Redirect(w, r, srv.URL+"/cdn/Absolute%20Batman%20%23001%20%282024%29.cbz", http.StatusFound)
		case r.URL.Path == "/cdn/Absolute Batman #001 (2024).cbz":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(cbzBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	idxSvc := indexer.NewService(db, srv.Client())
	idxSvc.SetAllowPrivateGetComicsForTest(true)
	_, err = idxSvc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:         true,
		BaseURL:         srv.URL,
		DownloadDir:     ddlDir,
		RemoveCompleted: true,
		MaxConcurrent:   1,
	})
	require.NoError(t, err)

	dlSvc := downloader.NewService(db, srv.Client())
	dlSvc.SetDataDir(tmp)
	dlSvc.SetAllowPrivateDirectDownloadsForTest(true)
	dlSvc.StartDirectManager(ctx)

	fileSvc := files.NewService(db, jobs.NewTracker())
	autoSvc := automation.NewService(db, nil, fileSvc, idxSvc, dlSvc, nil, jobs.NewTracker())

	// 1. Run Wanted Search: must grab Absolute Batman #1 (EN) and skip Asterix #1 (FR).
	task, err := autoSvc.RunTaskNow(ctx, "search_wanted")
	require.NoError(t, err)
	assert.Equal(t, "ok", task.LastStatus)
	assert.Equal(t, "1 grabbed", task.LastMessage)

	var frStatus string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-fr-1'").Scan(&frStatus))
	assert.Equal(t, "wanted", frStatus, "FR series must not auto-grab English GetComics releases")

	// 2. Wait for the built-in direct download to finish.
	deadline := time.Now().Add(5 * time.Second)
	var completedSavePath string
	for time.Now().Before(deadline) {
		q, err := dlSvc.ListQueue(ctx)
		require.NoError(t, err)
		if len(q) == 1 && q[0].Status == "completed" {
			completedSavePath = q[0].SavePath
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	require.NotEmpty(t, completedSavePath, "direct download should reach completed status")

	// 3. Run normal import pipeline (`import_completed`): imports into library & cleans up temporary download folder.
	impTask, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "ok", impTask.LastStatus)
	assert.Contains(t, impTask.LastMessage, "1 imported")

	var abStatus string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-ab-1'").Scan(&abStatus))
	assert.Equal(t, "downloaded", abStatus)

	var relPath string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT relative_path FROM book_files WHERE issue_id = 'iss-ab-1'").Scan(&relPath))
	importedFile := filepath.Join(libRoot, "Absolute Batman", relPath)
	_, err = os.Stat(importedFile)
	require.NoError(t, err, "imported CBZ must exist in library folder")

	// Post-import cleanup removed the temporary download directory and cleared the queue.
	_, err = os.Stat(completedSavePath)
	assert.True(t, os.IsNotExist(err), "temporary direct download folder should be cleaned up after import")
	qAfter, err := dlSvc.ListQueue(ctx)
	require.NoError(t, err)
	assert.Empty(t, qAfter)
}

func TestRunTaskNowPersistsStatusOnCanceledContext(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "cancel_task.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	autoSvc := automation.NewService(db, nil, nil, nil, nil, nil, jobs.NewTracker())

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()

	task, err := autoSvc.RunTaskNow(canceledCtx, "search_wanted")
	require.NoError(t, err)
	require.NotNil(t, task, "RunTaskNow must still return persisted ScheduledTask when caller context is canceled")
	assert.Equal(t, "ok", task.LastStatus, "scheduled task must not remain stuck in 'running' state")
}

func TestGetComicsRSSSyncPreviewAndLiveGrabAutoImport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tmp := t.TempDir()
	libRoot := filepath.Join(tmp, "library")
	ddlDir := filepath.Join(tmp, "direct-dl")
	require.NoError(t, os.MkdirAll(libRoot, 0o755))

	db, err := database.Open(ctx, filepath.Join(tmp, "e2e_gc_rss.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template)
		VALUES ('rf-us', 'US Comics', ?, 'comic', 'comicvine', '{series_title} #{issue_number:03d} ({year}).{ext}')`, libRoot)
	require.NoError(t, err)

	// US series (EN) with #25 wanted, #24 already grabbed in history, and #1-#3 wanted for pack policy test.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, language_iso)
		VALUES ('ser-ab', 'rf-us', 'Absolute Batman', 'absolute batman', 'Absolute Batman', 'comic', 'comicvine', 1, 'EN')`)
	require.NoError(t, err)
	for _, iss := range []struct {
		id, num, title string
		order          int
	}{
		{"iss-ab-1", "1", "The Zoo", 1},
		{"iss-ab-2", "2", "Part Two", 2},
		{"iss-ab-3", "3", "Part Three", 3},
		{"iss-ab-24", "24", "Issue 24", 24},
		{"iss-ab-25", "25", "Issue 25", 25},
	} {
		_, err = db.ExecContext(ctx, `
			INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
			VALUES (?, 'ser-ab', ?, ?, ?, 'issue', '2026-12-01', 1, 'wanted')`,
			iss.id, iss.num, iss.order, iss.title)
		require.NoError(t, err)
	}
	// Pre-seed history with getcomics:414800 to prove cross-channel GUID deduplication.
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, guid, release_title, indexer_name, protocol, status)
		VALUES ('hist-1', 'ser-ab', 'iss-ab-24', 'getcomics:414800', 'Absolute Batman #24 (2026)', 'GetComics', 'ddl', 'grabbed')`)
	require.NoError(t, err)

	// French series (FR) that must reject EN GetComics RSS items.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, language_iso)
		VALUES ('ser-lw', 'rf-us', 'Largo Winch', 'largo winch', 'Largo Winch', 'bd', 'bedetheque', 1, 'FR')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-lw-20', 'ser-lw', '20', 20, '20 Secondes', 'volume', '2015-11-01', 1, 'wanted')`)
	require.NoError(t, err)

	cbzBytes := makeValidCBZ(t)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feed/":
			w.Header().Set("Content-Type", "application/rss+xml; charset=UTF-8")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>GetComics</title>
  <item>
    <title>Absolute Batman #25 (2026)</title>
    <link>` + srv.URL + `/dc/absolute-batman-25-2026/</link>
    <pubDate>Wed, 30 Dec 2026 22:11:29 +0000</pubDate>
    <guid isPermaLink="false">https://getcomics.org/?p=414825</guid>
    <description><![CDATA[<p><strong>Year : </strong>2026 | <strong>Size :</strong> 54 MB</p>]]></description>
  </item>
  <item>
    <title>Absolute Batman #24 (2026)</title>
    <link>` + srv.URL + `/dc/absolute-batman-24-2026/</link>
    <pubDate>Wed, 30 Dec 2026 22:00:00 +0000</pubDate>
    <guid isPermaLink="false">https://getcomics.org/?p=414800</guid>
    <description><![CDATA[<p><strong>Year : </strong>2026 | <strong>Size :</strong> 51 MB</p>]]></description>
  </item>
  <item>
    <title>Absolute Batman #1-3 (2025)</title>
    <link>` + srv.URL + `/dc/absolute-batman-1-3-2025/</link>
    <pubDate>Wed, 30 Dec 2026 21:30:00 +0000</pubDate>
    <guid isPermaLink="false">https://getcomics.org/?p=414810</guid>
    <description><![CDATA[<p><strong>Year : </strong>2025 | <strong>Size :</strong> 160 MB</p>]]></description>
  </item>
  <item>
    <title>Largo Winch #20 (2023)</title>
    <link>` + srv.URL + `/other/largo-winch-20-2023/</link>
    <pubDate>Wed, 30 Dec 2026 21:00:00 +0000</pubDate>
    <guid isPermaLink="false">https://getcomics.org/?p=414801</guid>
    <description><![CDATA[<p><strong>Year : </strong>2023 | <strong>Size :</strong> 62 MB</p>]]></description>
  </item>
</channel></rss>`))
		case "/dc/absolute-batman-25-2026/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<a class="aio-red" href="` + srv.URL + `/cdn/Absolute%20Batman%20%23025%20%282026%29.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/cdn/Absolute Batman #025 (2026).cbz":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(cbzBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	idxSvc := indexer.NewService(db, srv.Client())
	idxSvc.SetAllowPrivateGetComicsForTest(true)
	_, err = idxSvc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:         true,
		BaseURL:         srv.URL,
		DownloadDir:     ddlDir,
		RemoveCompleted: true,
		MaxConcurrent:   1,
	})
	require.NoError(t, err)

	dlSvc := downloader.NewService(db, srv.Client())
	dlSvc.SetDataDir(tmp)
	dlSvc.SetAllowPrivateDirectDownloadsForTest(true)
	dlSvc.StartDirectManager(ctx)

	fileSvc := files.NewService(db, jobs.NewTracker())
	autoSvc := automation.NewService(db, nil, fileSvc, idxSvc, dlSvc, nil, jobs.NewTracker())

	// 1. Dry-Run Preview with pack_policy = 'skip' and min_seeders = 10 (must NOT block DDL!).
	previewSkip, err := autoSvc.PreviewRSSSync(ctx, &automation.RSSSyncSettings{
		PackPolicy: automation.RSSPackPolicySkip,
		MinSeeders: 10,
	})
	require.NoError(t, err)
	assert.Equal(t, 4, previewSkip.ScannedCount)
	assert.Equal(t, 1, previewSkip.GrabCount)
	assert.Equal(t, 3, previewSkip.SkippedCount)

	byGUID := make(map[string]automation.RSSSyncItemDecision, len(previewSkip.Items))
	for _, it := range previewSkip.Items {
		byGUID[it.GUID] = it
	}
	assert.Equal(t, "grab", byGUID["getcomics:414825"].Decision)
	assert.Equal(t, "ddl", byGUID["getcomics:414825"].Protocol)
	assert.Equal(t, "skip", byGUID["getcomics:414800"].Decision)
	assert.Contains(t, byGUID["getcomics:414800"].Reason, "GUID")
	assert.Equal(t, "skip", byGUID["getcomics:414810"].Decision)
	assert.Contains(t, strings.ToLower(byGUID["getcomics:414810"].Reason), "pack")
	assert.Equal(t, "skip", byGUID["getcomics:414801"].Decision)
	assert.Contains(t, byGUID["getcomics:414801"].Reason, "Language mismatch")

	// 2. Dry-Run Preview with pack_policy = 'any_wanted' -> pack #1-3 also becomes 'grab'.
	previewPack, err := autoSvc.PreviewRSSSync(ctx, &automation.RSSSyncSettings{
		PackPolicy: automation.RSSPackPolicyAnyWanted,
		MinSeeders: 10,
	})
	require.NoError(t, err)
	assert.Equal(t, 2, previewPack.GrabCount)

	// 3. Live RSS Sync with default pack_policy = 'skip': grabs #25 via built-in Direct Downloader and auto-imports it.
	task, err := autoSvc.RunTaskNow(ctx, "rss_sync")
	require.NoError(t, err)
	assert.Equal(t, "ok", task.LastStatus)
	assert.Contains(t, task.LastMessage, "1 grabbed")

	deadline := time.Now().Add(5 * time.Second)
	var savePath string
	for time.Now().Before(deadline) {
		q, err := dlSvc.ListQueue(ctx)
		require.NoError(t, err)
		if len(q) == 1 && q[0].Status == "completed" {
			savePath = q[0].SavePath
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	require.NotEmpty(t, savePath)

	impTask, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "ok", impTask.LastStatus)
	assert.Contains(t, impTask.LastMessage, "1 imported")

	var status25, statusLW string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-ab-25'").Scan(&status25))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-lw-20'").Scan(&statusLW))
	assert.Equal(t, "downloaded", status25)
	assert.Equal(t, "wanted", statusLW, "French series must never grab English GetComics RSS release")
}
