package automation_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRSSSyncLanguageFilterPackPoliciesDeduplicationAndIntervalFloor(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmpDir, "rss-sync.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue Number:02}.{ext}', ?, ?)`,
		tmpDir, now, now)
	require.NoError(t, err)

	// Series 1: Gaston (bedetheque -> effective language FR), issue #23 wanted.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-gaston', 'rf-1', 'Gaston', 'Gaston (2018)', 'gaston', 'bd', 'bedetheque', 'continuing', 'Dupuis', 2018, 1, ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, status, monitored, created_at, updated_at)
		VALUES ('iss-g23', 'ser-gaston', '23', 23, 'volume', 'Des boum et des paf', 'wanted', 1, ?, ?)`,
		now, now)
	require.NoError(t, err)

	// Series 2: One Piece (comicvine -> issue_type='issue', overridden to language_iso='fr'),
	// issues #114 wanted (and #1-#5 for pack tests: #3,#4,#5 wanted; #1,#2 downloaded).
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, language_iso, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-op', 'rf-1', 'One Piece', 'One Piece', 'one piece', 'manga', 'comicvine', 'fr', 'continuing', 'Glénat', 1997, 1, ?, ?)`,
		now, now)
	require.NoError(t, err)
	for _, n := range []struct {
		id, num, status string
		hasFile         bool
	}{
		{"iss-op1", "1", "downloaded", true},
		{"iss-op2", "2", "downloaded", true},
		{"iss-op3", "3", "wanted", false},
		{"iss-op4", "4", "wanted", false},
		{"iss-op5", "5", "wanted", false},
		{"iss-op114", "114", "wanted", false},
	} {
		_, err = db.ExecContext(ctx, `
			INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, status, monitored, created_at, updated_at)
			VALUES (?, 'ser-op', ?, 1, 'issue', '', ?, 1, ?, ?)`,
			n.id, n.num, n.status, now, now)
		require.NoError(t, err)
		if n.hasFile {
			_, err = db.ExecContext(ctx, `
				INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
				VALUES (?, 'ser-op', ?, ?, 'cbz', 1000, ?)`,
				"bf-"+n.id, n.id, n.num+".cbz", now)
			require.NoError(t, err)
		}
	}

	// Series 3: Saga (comicvine -> effective language EN), issue #67 wanted.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-saga', 'rf-1', 'Saga', 'Saga', 'saga', 'comic', 'comicvine', 'continuing', 'Image', 2012, 1, ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, status, monitored, created_at, updated_at)
		VALUES ('iss-saga67', 'ser-saga', '67', 67, 'volume', '', 'wanted', 1, ?, ?)`,
		now, now)
	require.NoError(t, err)

	// Mock Prowlarr RSS feed.
	pSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"guid": "gaston-cbz", "title": "Gaston.T23.Des.Boum.et.des.Paf.2026.FR.CBZ",
				"indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:111",
				"size": 128000000, "seeders": 0, // Brand-new 0 seeder release!
			},
			{
				"guid": "gaston-pdf", "title": "Gaston.T23.Des.Boum.et.des.Paf.2026.FR.PDF",
				"indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:222",
				"size": 133000000, "seeders": 15,
			},
			{
				"guid": "op-de", "title": "One.Piece.T114.2026.DE.GERMAN.CBZ",
				"indexer": "V3X", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:333",
				"size": 150000000, "seeders": 40,
			},
			{
				"guid": "op-jp", "title": "One.Piece.T114.2026.[RAW].CBZ",
				"indexer": "V3X", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:444",
				"size": 140000000, "seeders": 50,
			},
			{
				"guid": "op-pack-3of5", "title": "One.Piece.T01-T05.FR.CBZ",
				"indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:555",
				"size": 500000000, "seeders": 12,
			},
			{
				"guid": "saga-untagged", "title": "Saga #067 (2026) (CBZ)",
				"indexer": "GetComics", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:666",
				"size": 80000000, "seeders": 5,
			},
			{
				"guid": "random-1", "title": "Unrelated.Magazine.2026.PDF",
				"indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:777",
				"size": 20000000, "seeders": 10,
			},
		})
	}))
	defer pSrv.Close()

	// Mock qBittorrent server recording grabs.
	var grabMu sync.Mutex
	var grabbedURLs []string
	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "ok", Path: "/"})
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/add", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		grabMu.Lock()
		grabbedURLs = append(grabbedURLs, r.FormValue("urls"))
		grabMu.Unlock()
		_, _ = w.Write([]byte("Ok."))
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	idxSvc := indexer.NewService(db, pSrv.Client())
	_, err = idxSvc.UpdateProwlarrConfig(ctx, true, pSrv.URL, "secret", "7030,7020")
	require.NoError(t, err)

	dlSvc := downloader.NewService(db, qbitSrv.Client())
	_, err = dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Username: "admin", Password: "secret", Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	autoSvc := automation.NewService(db, library.NewService(db, nil), files.NewService(db, nil), idxSvc, dlSvc, notify.NewService(db, nil))

	// 1. Verify default task setup (rss_sync enabled=1 interval=15; search_wanted enabled=0) & 5-min floor.
	tasks, err := autoSvc.ListTasks(ctx)
	require.NoError(t, err)
	taskByID := make(map[string]automation.ScheduledTask, len(tasks))
	for _, tk := range tasks {
		taskByID[tk.ID] = tk
	}
	assert.True(t, taskByID["rss_sync"].Enabled)
	assert.Equal(t, 15, taskByID["rss_sync"].IntervalMinutes)
	assert.False(t, taskByID["search_wanted"].Enabled)

	_, err = autoSvc.UpdateTask(ctx, "rss_sync", true, 2)
	assert.Error(t, err, "rss_sync must reject intervals under 5 minutes")
	_, err = autoSvc.UpdateTask(ctx, "rss_sync", true, 5)
	assert.NoError(t, err)

	// 2. Dry-Run preview with default policy (pack_policy='skip', min_seeders=0):
	//    - Gaston CBZ (0 seeders) -> grab (beats PDF)
	//    - Gaston PDF -> skip (lower quality)
	//    - One Piece DE & RAW -> skip (hard language mismatch != FR)
	//    - One Piece T01-T05 pack -> skip (pack_policy='skip')
	//    - Saga #67 untagged -> grab (untagged allowed)
	//    - Unrelated Magazine -> unmatched
	preview, err := autoSvc.PreviewRSSSync(ctx, nil)
	require.NoError(t, err)
	assert.True(t, preview.DryRun)
	assert.Equal(t, 7, preview.ScannedCount)
	assert.Equal(t, 2, preview.GrabCount)
	assert.Equal(t, 4, preview.SkippedCount)
	assert.Equal(t, 1, preview.UnmatchedCount)
	assert.Empty(t, grabbedURLs, "dry-run must never grab releases")

	byGUID := make(map[string]automation.RSSSyncItemDecision, len(preview.Items))
	for _, it := range preview.Items {
		byGUID[it.GUID] = it
	}
	assert.Equal(t, "grab", byGUID["gaston-cbz"].Decision)
	assert.Equal(t, "skip", byGUID["gaston-pdf"].Decision)
	assert.Equal(t, "skip", byGUID["op-de"].Decision)
	assert.Contains(t, byGUID["op-de"].Reason, "Language mismatch")
	assert.Equal(t, "skip", byGUID["op-jp"].Decision)
	assert.Contains(t, byGUID["op-jp"].Reason, "Language mismatch")
	assert.Equal(t, "skip", byGUID["op-pack-3of5"].Decision)
	assert.Equal(t, "grab", byGUID["saga-untagged"].Decision)
	assert.Equal(t, "unmatched", byGUID["random-1"].Decision)

	// 3. Preview with pack_policy='majority' (3/5 wanted = 60% >= 50%) -> pack is now grabbed too!
	previewMaj, err := autoSvc.PreviewRSSSync(ctx, &automation.RSSSyncSettings{
		PackPolicy: automation.RSSPackPolicyMajority,
		MinSeeders: 0,
	})
	require.NoError(t, err)
	assert.Equal(t, 3, previewMaj.GrabCount)

	// 4. Preview with min_seeders=1 -> Gaston CBZ (0 seeders) skipped, Gaston PDF (15 seeders) wins!
	previewSeed, err := autoSvc.PreviewRSSSync(ctx, &automation.RSSSyncSettings{
		PackPolicy: automation.RSSPackPolicySkip,
		MinSeeders: 1,
	})
	require.NoError(t, err)
	byGUIDSeed := make(map[string]automation.RSSSyncItemDecision, len(previewSeed.Items))
	for _, it := range previewSeed.Items {
		byGUIDSeed[it.GUID] = it
	}
	assert.Equal(t, "skip", byGUIDSeed["gaston-cbz"].Decision)
	assert.Equal(t, "grab", byGUIDSeed["gaston-pdf"].Decision)

	// 5. Persist pack_policy='any_wanted' and run live RSS Sync -> grabs 3 releases, wakes QueueWatcher,
	//    and a second immediate RSS Sync grabs 0 (duplicate GUID + downloading prevention!).
	_, err = autoSvc.UpdateRSSSettings(ctx, automation.RSSPackPolicyAnyWanted, 0)
	require.NoError(t, err)

	taskRes, err := autoSvc.RunTaskNow(ctx, "rss_sync")
	require.NoError(t, err)
	assert.Equal(t, "ok", taskRes.LastStatus)
	assert.Contains(t, taskRes.LastMessage, "3 grabbed")
	assert.Len(t, grabbedURLs, 3)
	assert.Equal(t, automation.WatcherStateActive, autoSvc.WatcherStatus().State, "RSS grab must wake QueueWatcher")

	// Verify grabbing the pack marked ALL covered wanted issues (#3, #4, #5) as 'downloading'.
	for _, id := range []string{"iss-op3", "iss-op4", "iss-op5"} {
		var st string
		require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = ?", id).Scan(&st))
		assert.Equal(t, "downloading", st, "expected pack grab to mark %s as downloading", id)
	}

	// Second run: zero duplicate grabs!
	taskRes2, err := autoSvc.RunTaskNow(ctx, "rss_sync")
	require.NoError(t, err)
	assert.Contains(t, taskRes2.LastMessage, "0 grabbed")
	assert.Len(t, grabbedURLs, 3)
}

func TestRSSSyncTypeGuardSeriesTitleGuardAndNonOverlappingPack(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmpDir, "rss-guards.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'Comics', ?, 'comic', 'comicvine', '{Series Title} - #{Issue Number}.{ext}', ?, ?)`,
		tmpDir, now, now)
	require.NoError(t, err)

	// Series A: only a wanted SPECIAL numbered "1" (no volume #1) + Issue #1 titled "Saga" (repeating series title).
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-sp', 'rf-1', 'Blacksad', 'Blacksad', 'blacksad', 'bd', 'bedetheque', 'continuing', 'Dargaud', 2000, 1, ?, ?),
		       ('ser-saga', 'rf-1', 'Saga', 'Saga', 'saga', 'comic', 'comicvine', 'continuing', 'Image', 2012, 1, ?, ?),
		       ('ser-ov', 'rf-1', 'Overlap', 'Overlap', 'overlap', 'comic', 'comicvine', 'continuing', 'Image', 2020, 1, ?, ?)`,
		now, now, now, now, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, status, monitored, created_at, updated_at)
		VALUES ('iss-sp1', 'ser-sp', '1', 1, 'special', 'Hors Serie 1', 'wanted', 1, ?, ?),
		       ('iss-saga1', 'ser-saga', '1', 1, 'issue', 'Saga', 'wanted', 1, ?, ?),
		       ('iss-ov1', 'ser-ov', '1', 1, 'issue', '', 'wanted', 1, ?, ?),
		       ('iss-ov2', 'ser-ov', '2', 2, 'issue', '', 'wanted', 1, ?, ?)`,
		now, now, now, now, now, now, now, now)
	require.NoError(t, err)

	pSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			// Must NOT match special #1!
			{"guid": "bs-v1", "title": "Blacksad.T01.FR.CBZ", "indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:1", "seeders": 5},
			// Must NOT match issue #1 whose title merely repeats series title "Saga"!
			{"guid": "saga-67", "title": "Saga 067 (2026) (CBZ)", "indexer": "GC", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:2", "seeders": 5},
			// Overlapping single #1 + pack T01-T02 -> only single #1 grabbed, overlapping pack skipped!
			{"guid": "ov-single", "title": "Overlap #01 (2026) (CBZ)", "indexer": "GC", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:3", "seeders": 5},
			{"guid": "ov-pack", "title": "Overlap T01-T02 (2026) (CBZ)", "indexer": "GC", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:4", "seeders": 5},
		})
	}))
	defer pSrv.Close()

	idxSvc := indexer.NewService(db, pSrv.Client())
	_, err = idxSvc.UpdateProwlarrConfig(ctx, true, pSrv.URL, "secret", "7030")
	require.NoError(t, err)

	autoSvc := automation.NewService(db, library.NewService(db, nil), files.NewService(db, nil), idxSvc, downloader.NewService(db, nil), notify.NewService(db, nil))

	res, err := autoSvc.PreviewRSSSync(ctx, &automation.RSSSyncSettings{
		PackPolicy: automation.RSSPackPolicyAnyWanted,
		MinSeeders: 0,
	})
	require.NoError(t, err)

	byGUID := make(map[string]automation.RSSSyncItemDecision, len(res.Items))
	for _, it := range res.Items {
		byGUID[it.GUID] = it
	}
	assert.Equal(t, "unmatched", byGUID["bs-v1"].Decision, "volume T01 must not grab special #1")
	assert.Equal(t, "unmatched", byGUID["saga-67"].Decision, "issue title repeating series title must not match unrelated issue")
	assert.Equal(t, "grab", byGUID["ov-single"].Decision)
	assert.Equal(t, "skip", byGUID["ov-pack"].Decision, "overlapping pack must be skipped when single issue is selected")
}

func TestRSSSyncZeroPaddedUsenetAndMiniseriesArcSubtitles(t *testing.T) {
	ctx := context.Background()
	tmpDir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmpDir, "rss-zero-padded.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'Comics', ?, 'comic', 'comicvine', '{Series Title} #{Issue:000}.{ext}', ?, ?)`,
		tmpDir, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-zat', 'rf-1', 'Zatanna (1993)', 'Zatanna', 'zatanna', 'comic', 'comicvine', 'ended', 'DC Comics', 1993, 1, ?, ?),
		       ('ser-ab', 'rf-1', 'Absolute Batman', 'Absolute Batman', 'absolute batman', 'comic', 'comicvine', 'continuing', 'DC Comics', 2024, 1, ?, ?),
		       ('ser-jb', 'rf-1', 'James Bond 007', 'James Bond 007', 'james bond 007', 'comic', 'comicvine', 'continuing', 'Dynamite', 2018, 1, ?, ?)`,
		now, now, now, now, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, status, monitored, created_at, updated_at)
		VALUES ('iss-zat-1', 'ser-zat', '1', 1, 'issue', 'Come Together, Part 1', '1993-07-01', 'wanted', 1, ?, ?),
		       ('iss-ab-11', 'ser-ab', '11', 11, 'issue', '', '2025-08-13', 'wanted', 1, ?, ?),
		       ('iss-jb-7', 'ser-jb', '7', 7, 'issue', '', '2019-05-01', 'wanted', 1, ?, ?)`,
		now, now, now, now, now, now)
	require.NoError(t, err)

	pSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"guid": "zat-ct-1", "title": "Zatanna.-.Come.Together.001.(1993).cbz-xpost", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/1"},
			{"guid": "zat-2025-1", "title": "Zatanna.001.(2025).(Digital).(PyrateDownUnder).cbz-xpost", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/2"},
			{"guid": "zat-spec-1", "title": "Zatanna.Special.001.(1987).(Digital).(Shadowcat-Empire).cbz-xpost", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/3"},
			{"guid": "ab-11", "title": "Absolute.Batman.011.(2025).(Digital).(Shan-Empire).cbz-xpost", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/4"},
			{"guid": "jb-bare", "title": "James Bond 007.cbz", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/5"},
			{"guid": "jb-003", "title": "James Bond 007 003.cbz", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/6"},
		})
	}))
	defer pSrv.Close()

	idxSvc := indexer.NewService(db, pSrv.Client())
	_, err = idxSvc.UpdateProwlarrConfig(ctx, true, pSrv.URL, "secret", "7030")
	require.NoError(t, err)

	autoSvc := automation.NewService(db, library.NewService(db, nil), files.NewService(db, nil), idxSvc, downloader.NewService(db, nil), notify.NewService(db, nil))

	res, err := autoSvc.PreviewRSSSync(ctx, &automation.RSSSyncSettings{
		PackPolicy: automation.RSSPackPolicySkip,
		MinSeeders: 0,
	})
	require.NoError(t, err)

	byGUID := make(map[string]automation.RSSSyncItemDecision, len(res.Items))
	for _, it := range res.Items {
		byGUID[it.GUID] = it
	}
	assert.Equal(t, "grab", byGUID["zat-ct-1"].Decision, "Zatanna.-.Come.Together.001.(1993) must grab Zatanna (1993) #1")
	assert.Equal(t, "iss-zat-1", byGUID["zat-ct-1"].IssueID)
	assert.Equal(t, "grab", byGUID["ab-11"].Decision, "Absolute.Batman.011.(2025) must grab Absolute Batman #11")
	assert.Equal(t, "iss-ab-11", byGUID["ab-11"].IssueID)
	assert.Equal(t, "skip", byGUID["zat-2025-1"].Decision, "2025 Zatanna #1 must be skipped by year guard for 1993 series")
	assert.Contains(t, byGUID["zat-2025-1"].Reason, "Year mismatch", "skip must be specifically caused by year guard")
	assert.Equal(t, "unmatched", byGUID["zat-spec-1"].Decision, "Zatanna Special must remain unmatched")
	assert.Equal(t, "unmatched", byGUID["jb-bare"].Decision, "bare James Bond 007.cbz must not grab issue #7")
	assert.Equal(t, "unmatched", byGUID["jb-003"].Decision, "James Bond 007 003.cbz must not grab issue #7")
}
