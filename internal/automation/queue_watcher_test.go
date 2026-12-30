package automation_test

import (
	"archive/zip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/jobs"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/notify"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createWatcherTestCBZ(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("page001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte("fake-jpg"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}

func TestQueueWatcherStalledIdleAndInstantAutoImport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tmpDir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmpDir, "watcher.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rfPath := filepath.Join(tmpDir, "library")
	dlDir := filepath.Join(tmpDir, "downloads")
	require.NoError(t, os.MkdirAll(rfPath, 0o755))
	require.NoError(t, os.MkdirAll(dlDir, 0o755))

	// Seed root folder + series + wanted issue #23.
	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue Number:02} - {Issue Title}.{ext}', ?, ?)`,
		rfPath, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-gaston', 'rf-1', 'Gaston', 'Gaston', 'gaston', 'bd', 'bedetheque', 'continuing', 'Dupuis', 1957, 1, ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, status, monitored, created_at, updated_at)
		VALUES ('iss-23', 'ser-gaston', '23', 23, 'volume', 'Des boum et des paf', 'wanted', 1, ?, ?)`,
		now, now)
	require.NoError(t, err)

	gastonPath := filepath.Join(dlDir, "Gaston.T23.cbz")
	createWatcherTestCBZ(t, gastonPath)

	var qMu sync.Mutex
	torrents := []map[string]any{
		{
			"hash": "ybj-stuck", "name": "Young.Black.Jack.T01-T05", "state": "stalledDL",
			"progress": 0.0, "size": 424000000, "dlspeed": 0, "category": "guttarr",
			"content_path": filepath.Join(dlDir, "Young.Black.Jack.T01-T05"),
		},
	}

	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "ok", Path: "/"})
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		qMu.Lock()
		defer qMu.Unlock()
		_ = json.NewEncoder(w).Encode(torrents)
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	jt := jobs.NewTracker()
	libSvc := library.NewService(db, nil)
	fileSvc := files.NewService(db, jt)
	idxSvc := indexer.NewService(db, nil)
	dlSvc := downloader.NewService(db, qbitSrv.Client())
	notSvc := notify.NewService(db, nil)

	_, err = dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Username: "admin", Password: "secret", Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	autoSvc := automation.NewService(db, libSvc, fileSvc, idxSvc, dlSvc, notSvc, jt)
	autoSvc.SetWatcherConfig(automation.WatcherConfig{
		ActiveInterval:  25 * time.Millisecond,
		CooldownBackoff: []time.Duration{25 * time.Millisecond, 30 * time.Millisecond},
		GraceWindow:     10 * time.Second, // Deliberately long: must end early once download finishes!
		StallTimeout:    80 * time.Millisecond,
	})
	go autoSvc.StartQueueWatcher(ctx)

	// 1. Only a stalled torrent exists -> CheckQueueSnapshot reports stalled item and watcher stays IDLE.
	snap, err := autoSvc.CheckQueueSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, snap.Items, 1)
	assert.Equal(t, "stalled", snap.Items[0].ImportState)
	assert.Equal(t, automation.WatcherStateIdle, snap.Watcher.State)
	assert.Equal(t, 1, snap.Watcher.StalledCount)
	assert.Equal(t, 0, snap.Watcher.ActiveCount)

	// 2. Subscribe to live queue updates, add an active download, and call NotifyGrab -> wakes watcher.
	subCh, unsub := autoSvc.SubscribeQueue()
	defer unsub()

	qMu.Lock()
	torrents = append(torrents, map[string]any{
		"hash": "gaston-23", "name": "Gaston.T23.cbz", "state": "downloading",
		"progress": 0.45, "size": 128000000, "dlspeed": 5000000, "category": "guttarr",
		"content_path": gastonPath,
	})
	qMu.Unlock()
	autoSvc.NotifyGrab()

	// Wait for an active snapshot showing Gaston downloading.
	var sawActive bool
	deadline := time.After(2 * time.Second)
	for !sawActive {
		select {
		case s := <-subCh:
			if s.Watcher.State == automation.WatcherStateActive && s.Watcher.ActiveCount == 1 {
				sawActive = true
			}
		case <-deadline:
			t.Fatal("timed out waiting for active queue snapshot after NotifyGrab")
		}
	}

	// 3. Complete Gaston -> watcher detects transition and triggers instant auto-import!
	qMu.Lock()
	torrents[1]["state"] = "uploading"
	torrents[1]["progress"] = 1.0
	torrents[1]["dlspeed"] = 0
	qMu.Unlock()

	require.Eventually(t, func() bool {
		var count int
		_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE issue_id = 'iss-23'").Scan(&count)
		return count == 1
	}, 3*time.Second, 25*time.Millisecond, "expected instant auto-import when Gaston completed")

	// 4. With only the stalled torrent remaining, watcher must exit the long grace window immediately,
	// step through COOLDOWN, and settle back to IDLE well before the 10s GraceWindow expires.
	var sawCooldown bool
	require.Eventually(t, func() bool {
		select {
		case s := <-subCh:
			if s.Watcher.State == automation.WatcherStateCooldown {
				sawCooldown = true
			}
		default:
		}
		return autoSvc.WatcherStatus().State == automation.WatcherStateIdle
	}, 2*time.Second, 15*time.Millisecond, "expected watcher to cool down and return to idle immediately after completion")
	assert.True(t, sawCooldown, "expected watcher to transition through cooldown state before idle")
}

func TestQueueWatcherSilentStallDetectionAndDisabledAutoImport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tmpDir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmpDir, "watcher-stall.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Disable import_completed task -> completion must NOT auto-import.
	_, err = db.ExecContext(ctx, "UPDATE scheduled_tasks SET enabled = 0 WHERE id = 'import_completed'")
	require.NoError(t, err)

	rfPath := filepath.Join(tmpDir, "library")
	dlDir := filepath.Join(tmpDir, "downloads")
	require.NoError(t, os.MkdirAll(rfPath, 0o755))
	require.NoError(t, os.MkdirAll(dlDir, 0o755))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue Number:02}.{ext}', ?, ?)`,
		rfPath, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-gaston', 'rf-1', 'Gaston', 'Gaston', 'gaston', 'bd', 'bedetheque', 'continuing', 'Dupuis', 1957, 1, ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, status, monitored, created_at, updated_at)
		VALUES ('iss-23', 'ser-gaston', '23', 23, 'volume', 'Des boum et des paf', 'wanted', 1, ?, ?)`,
		now, now)
	require.NoError(t, err)

	gastonPath := filepath.Join(dlDir, "Gaston.T23.cbz")
	createWatcherTestCBZ(t, gastonPath)

	var qMu sync.Mutex
	torrents := []map[string]any{
		{
			"hash": "silent-stuck", "name": "Stuck.As.Downloading.cbz", "state": "downloading",
			"progress": 0.12, "size": 50000000, "dlspeed": 0, "category": "guttarr",
		},
		{
			"hash": "queued-item", "name": "Queued.Waiting.Slot.cbz", "state": "queuedDL",
			"progress": 0.0, "size": 25000000, "dlspeed": 0, "category": "guttarr",
		},
	}

	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "ok", Path: "/"})
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		qMu.Lock()
		defer qMu.Unlock()
		_ = json.NewEncoder(w).Encode(torrents)
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	dlSvc := downloader.NewService(db, qbitSrv.Client())
	_, err = dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Username: "admin", Password: "secret", Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	jt := jobs.NewTracker()
	autoSvc := automation.NewService(db, library.NewService(db, nil), files.NewService(db, jt), indexer.NewService(db, nil), dlSvc, notify.NewService(db, nil), jt)
	autoSvc.SetWatcherConfig(automation.WatcherConfig{
		ActiveInterval:  20 * time.Millisecond,
		CooldownBackoff: []time.Duration{20 * time.Millisecond},
		GraceWindow:     40 * time.Millisecond,
		StallTimeout:    60 * time.Millisecond,
	})
	go autoSvc.StartQueueWatcher(ctx)

	// Initially within StallTimeout -> active, then after 60ms with 0 B/s and no progress -> silent downloading item
	// becomes stalled while queued item stays queued (not relabeled stalled), and watcher returns to idle.
	autoSvc.NotifyGrab()
	require.Eventually(t, func() bool {
		st := autoSvc.WatcherStatus()
		return st.State == automation.WatcherStateIdle && st.StalledCount == 1
	}, 2*time.Second, 20*time.Millisecond, "expected silent 0 B/s download to be detected as stalled and watcher to return to idle")

	snap, err := autoSvc.CheckQueueSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, snap.Items, 2)
	stateByID := make(map[string]string, len(snap.Items))
	for _, it := range snap.Items {
		stateByID[it.ID] = it.ImportState
	}
	assert.Equal(t, "stalled", stateByID["silent-stuck"])
	assert.Equal(t, "downloading", stateByID["queued-item"], "queued item must not be relabeled stalled")
	assert.Equal(t, automation.WatcherStateIdle, snap.Watcher.State)

	// Completing a matched download while import_completed is disabled must NOT trigger instant auto-import.
	qMu.Lock()
	torrents = append(torrents, map[string]any{
		"hash": "gaston-disabled", "name": "Gaston.T23.cbz", "state": "downloading",
		"progress": 0.5, "size": 128000000, "dlspeed": 5000000, "category": "guttarr",
		"content_path": gastonPath,
	})
	qMu.Unlock()
	_, err = autoSvc.CheckQueueSnapshot(ctx)
	require.NoError(t, err)

	qMu.Lock()
	torrents[2]["state"] = "uploading"
	torrents[2]["progress"] = 1.0
	torrents[2]["dlspeed"] = 0
	qMu.Unlock()
	_, err = autoSvc.CheckQueueSnapshot(ctx)
	require.NoError(t, err)

	time.Sleep(120 * time.Millisecond)
	var fileCount int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE issue_id = 'iss-23'").Scan(&fileCount))
	assert.Equal(t, 0, fileCount, "expected no instant auto-import while import_completed is disabled")
	assert.Empty(t, jt.List(), "expected no import background job while import_completed is disabled")
}

func TestQueueWatcherFastUsenetCompletionTriggersInstantAutoImport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tmpDir := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmpDir, "watcher-sab-fast.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rfPath := filepath.Join(tmpDir, "library")
	dlDir := filepath.Join(tmpDir, "downloads", "nzb", "completed", "guttarr", "Gaston.T23")
	require.NoError(t, os.MkdirAll(rfPath, 0o755))
	gastonFile := filepath.Join(dlDir, "Gaston.T23.cbz")
	createWatcherTestCBZ(t, gastonFile)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue Number:02} - {Issue Title}.{ext}', ?, ?)`,
		rfPath, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-gaston', 'rf-1', 'Gaston', 'Gaston', 'gaston', 'bd', 'bedetheque', 'continuing', 'Dupuis', 1957, 1, ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, status, monitored, created_at, updated_at)
		VALUES ('iss-23', 'ser-gaston', '23', 23, 'volume', 'Des boum et des paf', 'wanted', 1, ?, ?)`,
		now, now)
	require.NoError(t, err)

	var hMu sync.Mutex
	historySlots := []map[string]any{}

	sabSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("mode") {
		case "queue":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"queue": map[string]any{"slots": []any{}},
			})
		case "history":
			hMu.Lock()
			defer hMu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"history": map[string]any{"slots": historySlots},
			})
		}
	}))
	defer sabSrv.Close()

	jt := jobs.NewTracker()
	dlSvc := downloader.NewService(db, sabSrv.Client())
	_, err = dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "SABnzbd", ClientType: "sabnzbd", URL: sabSrv.URL,
		APIKey: "sab-key", Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	autoSvc := automation.NewService(db, library.NewService(db, nil), files.NewService(db, jt), indexer.NewService(db, nil), dlSvc, notify.NewService(db, nil), jt)
	autoSvc.SetWatcherConfig(automation.WatcherConfig{
		ActiveInterval:  25 * time.Millisecond,
		CooldownBackoff: []time.Duration{25 * time.Millisecond},
		GraceWindow:     10 * time.Second,
		StallTimeout:    80 * time.Millisecond,
	})
	go autoSvc.StartQueueWatcher(ctx)

	// Wait for initial boot baseline poll to settle in IDLE.
	snap, err := autoSvc.CheckQueueSnapshot(ctx)
	require.NoError(t, err)
	assert.Empty(t, snap.Items)
	assert.Equal(t, automation.WatcherStateIdle, snap.Watcher.State)

	// Simulate an instant (<2s) Usenet download: it finishes directly in SABnzbd history
	// without ever being observed in mode=queue.
	hMu.Lock()
	historySlots = append(historySlots, map[string]any{
		"nzo_id":    "sab-fast-23",
		"name":      "Gaston.T23",
		"category":  "guttarr",
		"status":    "Completed",
		"bytes":     1024,
		"storage":   dlDir,
		"completed": time.Now().UTC().Unix(),
	})
	hMu.Unlock()
	autoSvc.NotifyGrab()

	// Instant auto-import must trigger automatically and import Gaston T23!
	require.Eventually(t, func() bool {
		var count int
		_ = db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE issue_id = 'iss-23'").Scan(&count)
		return count == 1
	}, 3*time.Second, 25*time.Millisecond, "expected instant auto-import for fast Usenet download completing directly in history")

	// Watcher must exit the long 10s grace window early and return to idle.
	require.Eventually(t, func() bool {
		return autoSvc.WatcherStatus().State == automation.WatcherStateIdle
	}, 2*time.Second, 20*time.Millisecond, "expected watcher to settle back to idle after fast Usenet completion")
}
