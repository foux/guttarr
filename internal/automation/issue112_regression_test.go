package automation_test

import (
	"context"
	"fmt"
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

func TestPackMatchingWithArcSubNumbersAndHistoryInheritance(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tmp := t.TempDir()
	libRoot := filepath.Join(tmp, "library")
	ddlDir := filepath.Join(tmp, "direct-dl")
	require.NoError(t, os.MkdirAll(libRoot, 0o755))
	require.NoError(t, os.MkdirAll(ddlDir, 0o755))

	db, err := database.Open(ctx, filepath.Join(tmp, "pack_arc.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template)
		VALUES ('rf-us', 'US Comics', ?, 'comic', 'comicvine', '{Series Title} #{Issue:000}.{Ext}')`, libRoot)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, start_year, language_iso)
		VALUES ('ser-hih', 'rf-us', 'Hellboy in Hell', 'hellboy in hell', 'Hellboy in Hell', 'comic', 'comicvine', 1, 2012, 'EN')`)
	require.NoError(t, err)

	for i := 1; i <= 10; i++ {
		_, err = db.ExecContext(ctx, `
			INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
			VALUES (?, 'ser-hih', ?, ?, ?, 'issue', ?, 1, 'wanted')`,
			fmt.Sprintf("iss-hih-%d", i), fmt.Sprintf("%d", i), i, fmt.Sprintf("Issue %d", i),
			fmt.Sprintf("%d-06-01", 2012+(i-1)/3))
		require.NoError(t, err)
	}

	// Simulate a completed direct-download pack directory containing all 10 issues,
	// including issues 7 & 8 whose arc subtitles end in "01" and "02".
	packDir := filepath.Join(ddlDir, "dl-hih-pack")
	require.NoError(t, os.MkdirAll(packDir, 0o755))
	packFilenames := []string{
		"Hellboy in Hell 001 (2012) (digital) (Son of Ultron II-Empire).cbz",
		"Hellboy in Hell 002 (2013) (digital) (Son of Ultron II-Empire).cbz",
		"Hellboy in Hell 003 (2013) (digital) (Son of Ultron II-Empire).cbz",
		"Hellboy in Hell 004 (2013) (digital) (Son of Ultron II-Empire).cbz",
		"Hellboy in Hell 005 (2013) (digital) (Son of Ultron II-Empire).cbz",
		"Hellboy in Hell 006 (2014) (digital) (Son of Ultron II-Empire).cbz",
		"Hellboy in Hell 007 - The Hounds of Pluto 01 (2015) (digital) (Son of Ultron II-Empire).cbz",
		"Hellboy in Hell 008 - The Hounds of Pluto 02 (2015) (digital) (Son of Ultron II-Empire).cbz",
		"Hellboy in Hell 009 (2016) (digital) (Son of Ultron II-Empire).cbz",
		"Hellboy in Hell 010 (2016) (digital) (Son of Ultron II-Empire).cbz",
	}
	cbzBytes := makeValidCBZ(t)
	for _, fn := range packFilenames {
		require.NoError(t, os.WriteFile(filepath.Join(packDir, fn), cbzBytes, 0o644))
	}

	// Seed GetComics config + completed direct_downloads row + pack-level download_history grab row.
	idxSvc := indexer.NewService(db, nil)
	_, err = idxSvc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:         true,
		BaseURL:         "https://getcomics.org",
		DownloadDir:     ddlDir,
		RemoveCompleted: true,
		MaxConcurrent:   1,
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO direct_downloads (id, series_id, title, source_name, page_url, dest_dir, root_dir, status, save_path, downloaded_bytes, total_bytes, created_at, updated_at)
		VALUES ('dd-hih', 'ser-hih', 'Hellboy in Hell #1 – 10 (2012-2016)', 'GetComics', 'https://getcomics.org/other-comics/hellboy-in-hell-1-10/', ?, ?, 'completed', ?, 1000, 1000, ?, ?)`,
		packDir, ddlDir, packDir, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, guid, release_title, indexer_name, protocol, status, created_at)
		VALUES ('dh-hih-pack', 'ser-hih', NULL, 'getcomics:99910', 'Hellboy in Hell #1 – 10 (2012-2016)', 'GetComics', 'ddl', 'grabbed', ?)`,
		now)
	require.NoError(t, err)

	dlSvc := downloader.NewService(db, nil)
	dlSvc.SetDataDir(tmp)
	fileSvc := files.NewService(db, jobs.NewTracker())
	autoSvc := automation.NewService(db, nil, fileSvc, idxSvc, dlSvc, nil, jobs.NewTracker())

	// 1. InspectDownload must match every single file 001..010 to its exact issue, including 007 -> #7 and 008 -> #8.
	insp, err := autoSvc.InspectDownload(ctx, downloader.DirectClientID, "Hellboy in Hell #1 – 10 (2012-2016)", packDir)
	require.NoError(t, err)
	require.Len(t, insp.Files, 10)
	byName := make(map[string]automation.ImportFileCandidate, len(insp.Files))
	for _, f := range insp.Files {
		byName[f.RelativeName] = f
	}
	assert.Equal(t, "iss-hih-7", byName[packFilenames[6]].IssueID, "007 - The Hounds of Pluto 01 must match issue #7, not #1")
	assert.False(t, byName[packFilenames[6]].AltFormatSkipped)
	assert.Equal(t, "iss-hih-8", byName[packFilenames[7]].IssueID, "008 - The Hounds of Pluto 02 must match issue #8, not #2")
	assert.False(t, byName[packFilenames[7]].AltFormatSkipped)

	// 2. Auto-import must import all 10 issues, remove temp folder, and inherit GetComics / ddl in download_history!
	impTask, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "ok", impTask.LastStatus)
	assert.Equal(t, "10 imported", impTask.LastMessage)

	var downloadedCount int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM issues WHERE series_id = 'ser-hih' AND status = 'downloaded'").Scan(&downloadedCount))
	assert.Equal(t, 10, downloadedCount)

	// Verify download_history rows for all 10 imported pack issues recorded GetComics / ddl (never manual / torrent).
	rows, err := db.QueryContext(ctx, "SELECT issue_id, indexer_name, protocol, status FROM download_history WHERE series_id = 'ser-hih' AND issue_id IS NOT NULL AND issue_id != ''")
	require.NoError(t, err)
	var histRows []struct{ issID, idxName, proto, status string }
	for rows.Next() {
		var r struct{ issID, idxName, proto, status string }
		require.NoError(t, rows.Scan(&r.issID, &r.idxName, &r.proto, &r.status))
		histRows = append(histRows, r)
	}
	_ = rows.Close()
	require.Len(t, histRows, 10)
	for _, r := range histRows {
		assert.Equal(t, "GetComics", r.idxName, "pack issue %s history must inherit GetComics indexer", r.issID)
		assert.Equal(t, "ddl", r.proto, "pack issue %s history must inherit ddl protocol", r.issID)
		assert.Equal(t, "imported", r.status)
	}

	// Verify digits inside series title ("District 14 03 (2011).cbz") and "(of 04)" denominators match cleanly too.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, start_year, language_iso)
		VALUES ('ser-d14', 'rf-us', 'District 14', 'district 14', 'District 14', 'bd', 'bedetheque', 1, 2007, 'FR')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-d14-1', 'ser-d14', '1', 1, 'Tome 1', 'volume', '2007-01-01', 1, 'wanted'),
		       ('iss-d14-3', 'ser-d14', '3', 3, 'Tome 3', 'volume', '2009-01-01', 1, 'wanted'),
		       ('iss-d14-4', 'ser-d14', '4', 4, 'Tome 4', 'volume', '2010-01-01', 1, 'wanted')`)
	require.NoError(t, err)

	d14Dir := filepath.Join(ddlDir, "d14-check")
	require.NoError(t, os.MkdirAll(d14Dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(d14Dir, "District 14 03 (2009).cbz"), cbzBytes, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(d14Dir, "District 14 001 (of 04) (2007).cbz"), cbzBytes, 0o644))

	d14Insp, err := autoSvc.InspectDownload(ctx, "", "District 14", d14Dir)
	require.NoError(t, err)
	require.Len(t, d14Insp.Files, 2)
	d14ByName := make(map[string]automation.ImportFileCandidate, 2)
	for _, f := range d14Insp.Files {
		d14ByName[f.RelativeName] = f
	}
	assert.Equal(t, "iss-d14-3", d14ByName["District 14 03 (2009).cbz"].IssueID, "must skip 14 inside series title and pick 03")
	assert.Equal(t, "iss-d14-1", d14ByName["District 14 001 (of 04) (2007).cbz"].IssueID, "must pick 001 instead of denominator 04")
}

func TestSameFormatCollisionPreservesDownloadFolder(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	libRoot := filepath.Join(tmp, "library")
	ddlDir := filepath.Join(tmp, "direct-dl")
	require.NoError(t, os.MkdirAll(libRoot, 0o755))
	require.NoError(t, os.MkdirAll(ddlDir, 0o755))

	db, err := database.Open(ctx, filepath.Join(tmp, "collision.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template)
		VALUES ('rf-us', 'US Comics', ?, 'comic', 'comicvine', '{Series Title} #{Issue:000}.{Ext}')`, libRoot)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, start_year, language_iso)
		VALUES ('ser-col', 'rf-us', 'Hellboy in Hell', 'hellboy in hell', 'Hellboy in Hell', 'comic', 'comicvine', 1, 2012, 'EN')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-col-1', 'ser-col', '1', 1, 'Issue 1', 'issue', '2012-12-01', 1, 'wanted'),
		       ('iss-col-2', 'ser-col', '2', 2, 'Issue 2', 'issue', '2013-01-01', 1, 'wanted')`)
	require.NoError(t, err)

	// Two distinct CBZ files both mapping to issue #1 (same format!) plus a normal issue #2.
	packDir := filepath.Join(ddlDir, "dl-collision")
	require.NoError(t, os.MkdirAll(packDir, 0o755))
	cbzBytes := makeValidCBZ(t)
	file1A := filepath.Join(packDir, "Hellboy in Hell #001 (2012) A.cbz")
	file1B := filepath.Join(packDir, "Hellboy in Hell #001 (2012) B.cbz")
	file2 := filepath.Join(packDir, "Hellboy in Hell #002 (2013).cbz")
	require.NoError(t, os.WriteFile(file1A, cbzBytes, 0o644))
	require.NoError(t, os.WriteFile(file1B, cbzBytes, 0o644))
	require.NoError(t, os.WriteFile(file2, cbzBytes, 0o644))

	idxSvc := indexer.NewService(db, nil)
	_, err = idxSvc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:         true,
		BaseURL:         "https://getcomics.org",
		DownloadDir:     ddlDir,
		RemoveCompleted: true,
		MaxConcurrent:   1,
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO direct_downloads (id, series_id, title, source_name, page_url, dest_dir, root_dir, status, save_path, downloaded_bytes, total_bytes, created_at, updated_at)
		VALUES ('dd-col', 'ser-col', 'Hellboy in Hell #1-2 (2012)', 'GetComics', 'https://getcomics.org/post/1/', ?, ?, 'completed', ?, 1000, 1000, ?, ?)`,
		packDir, ddlDir, packDir, now, now)
	require.NoError(t, err)

	dlSvc := downloader.NewService(db, nil)
	dlSvc.SetDataDir(tmp)
	fileSvc := files.NewService(db, jobs.NewTracker())
	autoSvc := automation.NewService(db, nil, fileSvc, idxSvc, dlSvc, nil, jobs.NewTracker())

	// Inspect: second same-format file must be an unmatched conflict, NOT AltFormatSkipped!
	insp, err := autoSvc.InspectDownload(ctx, downloader.DirectClientID, "Hellboy in Hell #1-2 (2012)", packDir)
	require.NoError(t, err)
	require.Len(t, insp.Files, 3)

	byBase := make(map[string]automation.ImportFileCandidate, len(insp.Files))
	for _, f := range insp.Files {
		byBase[f.RelativeName] = f
	}
	assert.Equal(t, "iss-col-1", byBase["Hellboy in Hell #001 (2012) A.cbz"].IssueID)
	assert.False(t, byBase["Hellboy in Hell #001 (2012) B.cbz"].AltFormatSkipped, "same-format duplicate must never be marked AltFormatSkipped")
	assert.Empty(t, byBase["Hellboy in Hell #001 (2012) B.cbz"].IssueID, "same-format collision must become unmatched for manual review")
	assert.Contains(t, strings.ToLower(byBase["Hellboy in Hell #001 (2012) B.cbz"].Note), "conflict")

	// Auto-import: imports #1 (A) and #2, and MUST KEEP packDir & file1B intact on disk!
	impTask, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "2 imported", impTask.LastMessage)

	_, statErr := os.Stat(file1B)
	assert.NoError(t, statErr, "unimported colliding file must NEVER be deleted by remove_completed")

	// Re-inspect AFTER #1 is now on disk: the colliding file (B) must have AlreadyOnDisk=false and
	// AlreadyImported=false cleared so Manual Import counts it as a remaining unmatched file.
	inspAfter, err := autoSvc.InspectDownload(ctx, downloader.DirectClientID, "Hellboy in Hell #1-2 (2012)", packDir)
	require.NoError(t, err)
	byBaseAfter := make(map[string]automation.ImportFileCandidate, len(inspAfter.Files))
	for _, f := range inspAfter.Files {
		byBaseAfter[f.RelativeName] = f
	}
	assert.True(t, byBaseAfter["Hellboy in Hell #001 (2012) A.cbz"].AlreadyOnDisk)
	assert.Empty(t, byBaseAfter["Hellboy in Hell #001 (2012) B.cbz"].IssueID)
	assert.False(t, byBaseAfter["Hellboy in Hell #001 (2012) B.cbz"].AlreadyOnDisk, "conflict must clear AlreadyOnDisk")
	assert.False(t, byBaseAfter["Hellboy in Hell #001 (2012) B.cbz"].AlreadyImported, "conflict must clear AlreadyImported")
}

func TestYearGuardAndComicVineSoleOneShotInAutoSearchAndRSS(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	libRoot := filepath.Join(tmp, "library")
	ddlDir := filepath.Join(tmp, "direct-dl")
	require.NoError(t, os.MkdirAll(libRoot, 0o755))

	db, err := database.Open(ctx, filepath.Join(tmp, "year_guard.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template)
		VALUES ('rf-us', 'US Comics', ?, 'comic', 'comicvine', '{Series Title} #{Issue:000}.{Ext}')`, libRoot)
	require.NoError(t, err)

	// 1. Zatanna (1993) #1 (should reject 2026 reboot!).
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, start_year, language_iso)
		VALUES ('ser-zat-93', 'rf-us', 'Zatanna', 'zatanna', 'Zatanna (1993)', 'comic', 'comicvine', 1, 1993, 'EN')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-zat-93-1', 'ser-zat-93', '1', 1, 'Issue 1', 'issue', '1993-07-01', 1, 'wanted'),
		       ('iss-zat-93-2', 'ser-zat-93', '2', 2, 'Issue 2', 'issue', '1993-08-01', 1, 'wanted')`)
	require.NoError(t, err)

	// 2. Hellboy in Hell (2012) #10 released in Jan 2016 (should accept 2015 cover-date skew within ±1 year!).
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, start_year, language_iso)
		VALUES ('ser-hih', 'rf-us', 'Hellboy in Hell', 'hellboy in hell', 'Hellboy in Hell', 'comic', 'comicvine', 1, 2012, 'EN')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-hih-1', 'ser-hih', '1', 1, 'The Descent', 'issue', '2012-12-05', 1, 'wanted'),
		       ('iss-hih-10', 'ser-hih', '10', 10, 'For Whom the Bell Tolls', 'issue', '2016-01-06', 1, 'wanted')`)
	require.NoError(t, err)

	// 3. Zatanna – Everyday Magic (Comic Vine one-shot listed as single issue_type='issue' #1 from 2003).
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, start_year, language_iso)
		VALUES ('ser-zem', 'rf-us', 'Zatanna – Everyday Magic', 'zatanna everyday magic', 'Zatanna - Everyday Magic', 'comic', 'comicvine', 1, 2003, 'EN')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-zem-1', 'ser-zem', '1', 1, '', 'issue', '2003-03-01', 1, 'wanted')`)
	require.NoError(t, err)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/feed/" {
			w.Header().Set("Content-Type", "application/rss+xml; charset=UTF-8")
			_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>GetComics</title>
  <item>
    <title>Zatanna #1 (2026)</title>
    <link>` + srv.URL + `/dc/zatanna-1-2026/</link>
    <guid isPermaLink="false">https://getcomics.org/?p=5001</guid>
    <description><![CDATA[<p>Year : 2026 | Size : 30 MB</p>]]></description>
  </item>
  <item>
    <title>Zatanna #1-2 (2026)</title>
    <link>` + srv.URL + `/dc/zatanna-1-2-2026/</link>
    <guid isPermaLink="false">https://getcomics.org/?p=5002</guid>
    <description><![CDATA[<p>Year : 2026 | Size : 60 MB</p>]]></description>
  </item>
  <item>
    <title>Hellboy in Hell #10 (2015)</title>
    <link>` + srv.URL + `/dark-horse/hellboy-in-hell-10-2015/</link>
    <guid isPermaLink="false">https://getcomics.org/?p=5003</guid>
    <description><![CDATA[<p>Year : 2015 | Size : 40 MB</p>]]></description>
  </item>
  <item>
    <title>Zatanna – Everyday Magic (2003)</title>
    <link>` + srv.URL + `/vertigo/zatanna-everyday-magic-2003/</link>
    <guid isPermaLink="false">https://getcomics.org/?p=5004</guid>
    <description><![CDATA[<p>Year : 2003 | Size : 90 MB</p>]]></description>
  </item>
</channel></rss>`))
			return
		}
		q := strings.ToLower(r.URL.Query().Get("s"))
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		switch {
		case strings.Contains(q, "everyday magic"):
			_, _ = w.Write([]byte(`<html><body>
				<article id="post-5004">
					<h1 class="post-title"><a href="` + srv.URL + `/vertigo/zatanna-everyday-magic-2003/">Zatanna – Everyday Magic (2003)</a></h1>
					<p class="post-excerpt">Year : 2003 | Size : 90 MB</p>
				</article>
			</body></html>`))
		case strings.Contains(q, "zatanna"):
			_, _ = w.Write([]byte(`<html><body>
				<article id="post-5001">
					<h1 class="post-title"><a href="` + srv.URL + `/dc/zatanna-1-2026/">Zatanna #1 (2026)</a></h1>
					<p class="post-excerpt">Year : 2026 | Size : 30 MB</p>
				</article>
			</body></html>`))
		case strings.Contains(q, "hellboy"):
			_, _ = w.Write([]byte(`<html><body>
				<article id="post-5003">
					<h1 class="post-title"><a href="` + srv.URL + `/dark-horse/hellboy-in-hell-10-2015/">Hellboy in Hell #10 (2015)</a></h1>
					<p class="post-excerpt">Year : 2015 | Size : 40 MB</p>
				</article>
			</body></html>`))
		default:
			_, _ = w.Write([]byte(`<html><body></body></html>`))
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
	fileSvc := files.NewService(db, jobs.NewTracker())
	autoSvc := automation.NewService(db, nil, fileSvc, idxSvc, dlSvc, nil, jobs.NewTracker())

	// 1. RSS Sync Preview:
	//    - Zatanna #1 (2026) and #1-2 (2026) MUST be skipped due to year mismatch!
	//    - Hellboy in Hell #10 (2015) MUST grab (±1 year tolerance against 2016-01-06)!
	//    - Zatanna – Everyday Magic (2003) MUST grab (Comic Vine sole issue #1 fallback)!
	preview, err := autoSvc.PreviewRSSSync(ctx, &automation.RSSSyncSettings{
		PackPolicy: automation.RSSPackPolicyAnyWanted,
		MinSeeders: 0,
	})
	require.NoError(t, err)
	byGUID := make(map[string]automation.RSSSyncItemDecision, len(preview.Items))
	for _, it := range preview.Items {
		byGUID[it.GUID] = it
	}
	assert.Equal(t, "skip", byGUID["getcomics:5001"].Decision, "2026 Zatanna #1 must not grab 1993 Zatanna #1")
	assert.Contains(t, strings.ToLower(byGUID["getcomics:5001"].Reason), "year")
	assert.Equal(t, "skip", byGUID["getcomics:5002"].Decision, "2026 Zatanna pack must not grab 1993 Zatanna")
	assert.Contains(t, strings.ToLower(byGUID["getcomics:5002"].Reason), "year")
	assert.Equal(t, "grab", byGUID["getcomics:5003"].Decision, "±1 year tolerance must accept 2015 release for Jan 2016 issue")
	assert.Equal(t, "grab", byGUID["getcomics:5004"].Decision, "numberless Comic Vine one-shot must match sole issue #1")

	// 2. Auto-Search Wanted:
	//    - Must NOT grab Zatanna #1 (2026) for Zatanna (1993) #1!
	//    - Must grab Hellboy in Hell #10 (2015) and Zatanna – Everyday Magic (2003)!
	task, err := autoSvc.RunTaskNow(ctx, "search_wanted")
	require.NoError(t, err)
	assert.Equal(t, "2 grabbed", task.LastMessage)

	var zatStatus, hih10Status, zemStatus string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-zat-93-1'").Scan(&zatStatus))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-hih-10'").Scan(&hih10Status))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-zem-1'").Scan(&zemStatus))
	assert.Equal(t, "wanted", zatStatus, "Zatanna (1993) #1 must remain wanted when only 2026 reboot is available")
	assert.Equal(t, "downloading", hih10Status)
	assert.Equal(t, "downloading", zemStatus)

	// 3. InspectDownload must also auto-match a numberless Comic Vine sole issue #1 file!
	zemDir := filepath.Join(ddlDir, "zem-file")
	require.NoError(t, os.MkdirAll(zemDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(zemDir, "Zatanna - Everyday Magic (2003).cbz"), makeValidCBZ(t), 0o644))
	insp, err := autoSvc.InspectDownload(ctx, downloader.DirectClientID, "Zatanna – Everyday Magic (2003)", zemDir)
	require.NoError(t, err)
	require.Len(t, insp.Files, 1)
	assert.Equal(t, "ser-zem", insp.Files[0].SeriesID)
	assert.Equal(t, "iss-zem-1", insp.Files[0].IssueID)
}

func TestFourDigitDecimalIssueAndCrossSeriesHistoryScoping(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	libRoot := filepath.Join(tmp, "library")
	dlRoot := filepath.Join(tmp, "dl")
	require.NoError(t, os.MkdirAll(libRoot, 0o755))
	require.NoError(t, os.MkdirAll(dlRoot, 0o755))

	db, err := database.Open(ctx, filepath.Join(tmp, "decimal_scope.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template)
		VALUES ('rf-us', 'US Comics', ?, 'comic', 'comicvine', '{Series Title} #{Issue:000}.{Ext}')`, libRoot)
	require.NoError(t, err)

	// Series with both #7 and #7.5 to test 4-digit zero-padded decimal "0007.5".
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, start_year, language_iso)
		VALUES ('ser-dec', 'rf-us', 'Decimal Hero', 'decimal hero', 'Decimal Hero', 'comic', 'comicvine', 1, 2020, 'EN'),
		       ('ser-bat-11', 'rf-us', 'Batman', 'batman', 'Batman (2011)', 'comic', 'comicvine', 1, 2011, 'EN'),
		       ('ser-bat-16', 'rf-us', 'Batman', 'batman', 'Batman (2016)', 'comic', 'comicvine', 1, 2016, 'EN')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-dec-7', 'ser-dec', '7', 7, 'Issue 7', 'issue', '2020-07-01', 1, 'wanted'),
		       ('iss-dec-75', 'ser-dec', '7.5', 7.5, 'Issue 7.5', 'issue', '2020-07-15', 1, 'wanted'),
		       ('iss-b11-1', 'ser-bat-11', '1', 1, 'Court of Owls', 'issue', '2011-09-01', 1, 'wanted'),
		       ('iss-b16-1', 'ser-bat-16', '1', 1, 'I Am Gotham', 'issue', '2016-06-01', 1, 'wanted')`)
	require.NoError(t, err)

	decDir := filepath.Join(dlRoot, "dec")
	require.NoError(t, os.MkdirAll(decDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(decDir, "Decimal Hero 0007.5 (2020).cbz"), makeValidCBZ(t), 0o644))

	dlSvc := downloader.NewService(db, nil)
	fileSvc := files.NewService(db, jobs.NewTracker())
	autoSvc := automation.NewService(db, nil, fileSvc, indexer.NewService(db, nil), dlSvc, nil, jobs.NewTracker())

	insp, err := autoSvc.InspectDownload(ctx, "", "Decimal Hero", decDir)
	require.NoError(t, err)
	require.Len(t, insp.Files, 1)
	assert.Equal(t, "iss-dec-75", insp.Files[0].IssueID, "0007.5 must match #7.5 instead of #7")

	// Cross-series history scoping: newer grabbed row on ser-bat-16 (YGG/torrent) must NOT leak
	// into ser-bat-11's pack import (which belongs to GetComics/ddl).
	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, guid, release_title, indexer_name, protocol, status, created_at)
		VALUES ('dh-b11', 'ser-bat-11', NULL, 'getcomics:11', 'Batman #1-10 (2011)', 'GetComics', 'ddl', 'grabbed', ?),
		       ('dh-b16', 'ser-bat-16', NULL, 'ygg:16', 'Batman #1-10 (2016)', 'YGG', 'torrent', 'grabbed', ?)`,
		now.Add(-time.Minute), now)
	require.NoError(t, err)

	b11File := filepath.Join(dlRoot, "Batman 001 (2011).cbz")
	require.NoError(t, os.WriteFile(b11File, makeValidCBZ(t), 0o644))

	res, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		ReleaseTitle: "Batman #1-10 (2011)",
		Items:        []automation.ManualImportItem{{Path: b11File, SeriesID: "ser-bat-11", IssueID: "iss-b11-1"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Imported)

	var idxName, proto string
	require.NoError(t, db.QueryRowContext(ctx,
		"SELECT indexer_name, protocol FROM download_history WHERE series_id = 'ser-bat-11' AND issue_id = 'iss-b11-1'",
	).Scan(&idxName, &proto))
	assert.Equal(t, "GetComics", idxName, "must inherit metadata from ser-bat-11, not overlapping ser-bat-16")
	assert.Equal(t, "ddl", proto)

	// Same-series overlapping packs: exact title match ("Batman #1-10 (2011)" GetComics/ddl) must beat
	// a newer overlapping title in the same series ("Batman #1-5 (2011)" YGG/torrent).
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-b11-2', 'ser-bat-11', '2', 2, 'Issue 2', 'issue', '2011-10-01', 1, 'wanted')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, guid, release_title, indexer_name, protocol, status, created_at)
		VALUES ('dh-b11-overlap', 'ser-bat-11', NULL, 'ygg:b11-1-5', 'Batman #1-5 (2011)', 'YGG', 'torrent', 'grabbed', ?)`,
		now.Add(time.Minute))
	require.NoError(t, err)

	b11File2 := filepath.Join(dlRoot, "Batman 002 (2011).cbz")
	require.NoError(t, os.WriteFile(b11File2, makeValidCBZ(t), 0o644))
	res2, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		ReleaseTitle: "Batman #1-10 (2011)",
		Items:        []automation.ManualImportItem{{Path: b11File2, SeriesID: "ser-bat-11", IssueID: "iss-b11-2"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res2.Imported)

	var idxName2, proto2 string
	require.NoError(t, db.QueryRowContext(ctx,
		"SELECT indexer_name, protocol FROM download_history WHERE series_id = 'ser-bat-11' AND issue_id = 'iss-b11-2'",
	).Scan(&idxName2, &proto2))
	assert.Equal(t, "GetComics", idxName2, "exact pack title must beat newer overlapping same-series pack")
	assert.Equal(t, "ddl", proto2)

	// Year-containing series title ("Spider-Man 2099 007 - Part 01.cbz") must still anchor on
	// "Spider-Man 2099" and pick 007 instead of Part 01.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, start_year, language_iso)
		VALUES ('ser-sm2099', 'rf-us', 'Spider-Man 2099', 'spider-man 2099', 'Spider-Man 2099', 'comic', 'comicvine', 1, 2015, 'EN')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-sm-1', 'ser-sm2099', '1', 1, 'Issue 1', 'issue', '2015-10-01', 1, 'wanted'),
		       ('iss-sm-7', 'ser-sm2099', '7', 7, 'Issue 7', 'issue', '2016-02-01', 1, 'wanted')`)
	require.NoError(t, err)

	smDir := filepath.Join(dlRoot, "sm2099")
	require.NoError(t, os.MkdirAll(smDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(smDir, "Spider-Man 2099 007 - Part 01.cbz"), makeValidCBZ(t), 0o644))
	smInsp, err := autoSvc.InspectDownload(ctx, "", "Spider-Man 2099", smDir)
	require.NoError(t, err)
	require.Len(t, smInsp.Files, 1)
	assert.Equal(t, "iss-sm-7", smInsp.Files[0].IssueID, "Spider-Man 2099 007 - Part 01 must match #7, not #1")

	// Dot-separated publication year ("Batman.007.2015.cbz") must NOT split into "007.20" and "15".
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-b11-7', 'ser-bat-11', '7', 7, 'Issue 7', 'issue', '2015-01-01', 1, 'wanted'),
		       ('iss-b11-15', 'ser-bat-11', '15', 15, 'Issue 15', 'issue', '2015-06-01', 1, 'wanted')`)
	require.NoError(t, err)

	dotDir := filepath.Join(dlRoot, "dot-year")
	require.NoError(t, os.MkdirAll(dotDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dotDir, "Batman.007.2015.cbz"), makeValidCBZ(t), 0o644))
	dotInsp, err := autoSvc.InspectDownload(ctx, "", "Batman", dotDir)
	require.NoError(t, err)
	require.Len(t, dotInsp.Files, 1)
	assert.Equal(t, "iss-b11-7", dotInsp.Files[0].IssueID, "Batman.007.2015.cbz must match #7, not #15")

	// Series containing a zero-padded token ("James Bond 007"): importing "James Bond 007 001.cbz"
	// must anchor on the series title and match issue #1 rather than inferred #7.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, start_year, language_iso)
		VALUES ('ser-jb007', 'rf-us', 'James Bond 007', 'james bond 007', 'James Bond 007', 'comic', 'comicvine', 1, 2018, 'EN')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-jb-1', 'ser-jb007', '1', 1, 'Issue 1', 'issue', '2018-11-01', 1, 'wanted'),
		       ('iss-jb-7', 'ser-jb007', '7', 7, 'Issue 7', 'issue', '2019-05-01', 1, 'wanted')`)
	require.NoError(t, err)

	jbDir := filepath.Join(dlRoot, "jb007")
	require.NoError(t, os.MkdirAll(jbDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(jbDir, "James Bond 007 001.cbz"), makeValidCBZ(t), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(jbDir, "James Bond 007 003.cbz"), makeValidCBZ(t), 0o644))
	jbInsp, err := autoSvc.InspectDownload(ctx, "", "James Bond 007", jbDir)
	require.NoError(t, err)
	require.Len(t, jbInsp.Files, 2)
	jbByName := make(map[string]string, len(jbInsp.Files))
	for _, f := range jbInsp.Files {
		jbByName[f.RelativeName] = f.IssueID
	}
	assert.Equal(t, "iss-jb-1", jbByName["James Bond 007 001.cbz"], "James Bond 007 001.cbz must match issue #1, not #7")
	assert.Equal(t, "", jbByName["James Bond 007 003.cbz"], "missing issue #3 must stay unmatched rather than falling back to series-title 007")

	// Unpadded decimal issue ("Decimal Quest 12.05 (2020).cbz") must match #12.05, NOT fractional #5.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, title, sort_title, folder_name, media_type, primary_metadata_provider, monitored, start_year, language_iso)
		VALUES ('ser-dec12', 'rf-us', 'Decimal Quest', 'decimal quest', 'Decimal Quest', 'comic', 'comicvine', 1, 2020, 'EN')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status)
		VALUES ('iss-dec12-5', 'ser-dec12', '5', 5, 'Issue 5', 'issue', '2020-01-01', 1, 'wanted'),
		       ('iss-dec12-1205', 'ser-dec12', '12.05', 12.05, 'Issue 12.05', 'issue', '2020-06-01', 1, 'wanted')`)
	require.NoError(t, err)

	dec12Dir := filepath.Join(dlRoot, "dec12")
	require.NoError(t, os.MkdirAll(dec12Dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dec12Dir, "Decimal Quest 12.05 (2020).cbz"), makeValidCBZ(t), 0o644))
	dec12Insp, err := autoSvc.InspectDownload(ctx, "", "Decimal Quest", dec12Dir)
	require.NoError(t, err)
	require.Len(t, dec12Insp.Files, 1)
	assert.Equal(t, "iss-dec12-1205", dec12Insp.Files[0].IssueID, "Decimal Quest 12.05 must match #12.05, not #5")
}
