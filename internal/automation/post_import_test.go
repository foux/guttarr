package automation_test

import (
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
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAutoAndManualImportPostImportActionsQBitAndSAB(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "post-import-auto.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	qbitDLDir := filepath.Join(tmp, "downloads", "qbit")
	sabDLDir := filepath.Join(tmp, "downloads", "sab")
	require.NoError(t, os.MkdirAll(libDir, 0o755))
	require.NoError(t, os.MkdirAll(qbitDLDir, 0o755))
	require.NoError(t, os.MkdirAll(sabDLDir, 0o755))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  libDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00}.{Ext}",
	})
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(libDir, "Alix"), 0o755))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-alix', ?, 'Alix', 'Alix', 'alix', 'bd', 'bedetheque', 'continuing', 'Casterman', 1948, 1, ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-alix', '1', 1, 'volume', 'Tome 1', '1956-01-01', 1, 'wanted', ?, ?),
		       ('iss-2', 'ser-alix', '2', 2, 'volume', 'Tome 2', '1957-01-01', 1, 'wanted', ?, ?),
		       ('iss-3', 'ser-alix', '3', 3, 'volume', 'Tome 3', '1958-01-01', 1, 'wanted', ?, ?),
		       ('iss-4', 'ser-alix', '4', 4, 'volume', 'Tome 4', '1959-01-01', 1, 'wanted', ?, ?)`,
		now, now, now, now, now, now, now, now)
	require.NoError(t, err)

	// 1. Clean qBittorrent single file (should auto-import AND move to "guttarr-imported", keeping file on disk).
	qbitCleanFile := filepath.Join(qbitDLDir, "Alix.T01.FR.cbz")
	createMinimalCBZ(t, qbitCleanFile)

	// 2. Partial qBittorrent pack (1 matched + 1 unmatched -> imports T02, MUST NOT move torrent yet!).
	qbitPartialDir := filepath.Join(qbitDLDir, "Alix.T02.And.Bonus")
	require.NoError(t, os.MkdirAll(qbitPartialDir, 0o755))
	createMinimalCBZ(t, filepath.Join(qbitPartialDir, "Alix.T02.cbz"))
	bonusFile := filepath.Join(qbitPartialDir, "Unknown_Extra.cbz")
	createMinimalCBZ(t, bonusFile)

	// 3. Clean SABnzbd release folder (should auto-import, delete from SAB history, AND delete folder on disk!).
	sabReleaseDir := filepath.Join(sabDLDir, "Alix.T03.FR.NZB")
	require.NoError(t, os.MkdirAll(sabReleaseDir, 0o755))
	createMinimalCBZ(t, filepath.Join(sabReleaseDir, "Alix.T03.cbz"))

	var mu sync.Mutex
	torrents := []torrentStub{
		{Hash: "h-clean", Name: "Alix.T01.FR.cbz", State: "uploading", Progress: 1.0, ContentPath: qbitCleanFile, Category: "guttarr"},
		{Hash: "h-partial", Name: "Alix.T02.And.Bonus", State: "uploading", Progress: 1.0, ContentPath: qbitPartialDir, Category: "guttarr"},
	}
	movedCategories := map[string]string{}
	sabDeletedIDs := []string{}
	sabSlots := []map[string]any{
		{"nzo_id": "SAB_nzo_t03", "name": "Alix.T03.FR.NZB", "category": "guttarr", "status": "Completed", "bytes": 100000, "storage": sabReleaseDir},
	}

	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, r *http.Request) {
		wantCat := r.URL.Query().Get("category")
		mu.Lock()
		filtered := make([]torrentStub, 0, len(torrents))
		for _, it := range torrents {
			if wantCat == "" || it.Category == wantCat {
				filtered = append(filtered, it)
			}
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(filtered)
	})
	qbitMux.HandleFunc("/api/v2/torrents/setCategory", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		hash := r.FormValue("hashes")
		cat := r.FormValue("category")
		mu.Lock()
		movedCategories[hash] = cat
		for i := range torrents {
			if torrents[i].Hash == hash {
				torrents[i].Category = cat
			}
		}
		mu.Unlock()
		_, _ = w.Write([]byte("Ok."))
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	sabSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("mode") {
		case "queue":
			_ = json.NewEncoder(w).Encode(map[string]any{"queue": map[string]any{"kbpersec": "0", "slots": []any{}}})
		case "history":
			if q.Get("name") == "delete" {
				id := q.Get("value")
				mu.Lock()
				sabDeletedIDs = append(sabDeletedIDs, id)
				next := make([]map[string]any, 0, len(sabSlots))
				for _, s := range sabSlots {
					if s["nzo_id"] != id {
						next = append(next, s)
					}
				}
				sabSlots = next
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"status": true})
				return
			}
			mu.Lock()
			snap := append([]map[string]any(nil), sabSlots...)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"history": map[string]any{"slots": snap}})
		}
	}))
	defer sabSrv.Close()

	dlSvc := downloader.NewService(db, qbitSrv.Client())
	qbitClient, err := dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Category: "guttarr", PostImportCategory: "guttarr-imported",
		Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	_, err = dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "SABnzbd", ClientType: "sabnzbd", URL: sabSrv.URL,
		APIKey: "sab-secret", Category: "guttarr", RemoveCompleted: true,
		Priority: 2, Enabled: true,
	})
	require.NoError(t, err)

	libSvc := library.NewService(db, metadata.NewManager(db, nil))
	fileSvc := files.NewService(db)
	autoSvc := automation.NewService(db, libSvc, fileSvc, indexer.NewService(db, nil), dlSvc, nil)

	// --- Run Auto-Import ---
	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "3 imported", task.LastMessage)

	mu.Lock()
	assert.Equal(t, "guttarr-imported", movedCategories["h-clean"], "clean qBittorrent download must move to post_import_category")
	assert.NotContains(t, movedCategories, "h-partial", "partial download with unmatched file must NOT move category yet")
	assert.Equal(t, []string{"SAB_nzo_t03"}, sabDeletedIDs, "clean SABnzbd download must be removed from history")
	mu.Unlock()

	// qBittorrent file MUST remain on disk (seeding), while SABnzbd release folder MUST be deleted on disk!
	_, err = os.Stat(qbitCleanFile)
	assert.NoError(t, err, "qBittorrent torrent file must stay on disk for seeding")
	_, err = os.Stat(sabReleaseDir)
	assert.True(t, os.IsNotExist(err), "SABnzbd completed release folder must be deleted after import")

	// Library CBZ for T03 must exist and remain intact after NZB folder deletion.
	_, err = os.Stat(filepath.Join(libDir, "Alix", "Alix - T03.cbz"))
	assert.NoError(t, err)

	// --- Now Manual Import the remaining unmatched file from h-partial with ApplyPostImport=true ---
	manualRes, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		ReleaseTitle:    "Alix.T02.And.Bonus",
		ClientID:        qbitClient.ID,
		DownloadID:      "h-partial",
		ApplyPostImport: true,
		Items: []automation.ManualImportItem{
			{Path: bonusFile, SeriesID: "ser-alix", IssueID: "iss-4"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, manualRes.Imported)
	assert.Empty(t, manualRes.Errors)
	assert.Contains(t, manualRes.PostImportAction, "guttarr-imported")

	mu.Lock()
	assert.Equal(t, "guttarr-imported", movedCategories["h-partial"], "manual import with ApplyPostImport=true must move torrent category")
	mu.Unlock()
}

func TestPostImportSafetyGuardsAndAutoImportRetry(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "post-import-guards.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	dlDir := filepath.Join(tmp, "downloads")
	require.NoError(t, os.MkdirAll(filepath.Join(libDir, "Alix"), 0o755))
	require.NoError(t, os.MkdirAll(dlDir, 0o755))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  libDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00}.{Ext}",
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-alix', ?, 'Alix', 'Alix', 'alix', 'bd', 'bedetheque', 'continuing', 'Casterman', 1948, 1, ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-alix', '1', 1, 'volume', 'Tome 1', '1956-01-01', 1, 'wanted', ?, ?),
		       ('iss-2', 'ser-alix', '2', 2, 'volume', 'Tome 2', '1957-01-01', 1, 'wanted', ?, ?),
		       ('iss-3', 'ser-alix', '3', 3, 'volume', 'Tome 3', '1958-01-01', 1, 'wanted', ?, ?)`,
		now, now, now, now, now, now)
	require.NoError(t, err)

	// 1. Auto-import retry when qBittorrent setCategory transiently fails with HTTP 500.
	retryFile := filepath.Join(dlDir, "Alix.T01.cbz")
	createMinimalCBZ(t, retryFile)

	// 2. Mismatched download ownership test files (download A vs download B).
	dirA := filepath.Join(dlDir, "DownloadA")
	dirB := filepath.Join(dlDir, "DownloadB")
	require.NoError(t, os.MkdirAll(dirA, 0o755))
	require.NoError(t, os.MkdirAll(dirB, 0o755))
	fileB := filepath.Join(dirB, "Unmatched_B.cbz")
	createMinimalCBZ(t, fileB)

	// 3. Parent symlink pointing into library root folder (MUST be rejected before SABnzbd history delete!).
	symlinkParent := filepath.Join(dlDir, "sneaky-link")
	require.NoError(t, os.Symlink(libDir, symlinkParent))
	symlinkTarget := filepath.Join(symlinkParent, "Alix")
	victimFile := filepath.Join(libDir, "Alix", "KeepMe.cbz")
	createMinimalCBZ(t, victimFile)

	var mu sync.Mutex
	setCatAttempts := 0
	moved := map[string]string{}
	torrents := []torrentStub{
		{Hash: "h-retry", Name: "Alix.T01.cbz", State: "uploading", Progress: 1.0, ContentPath: retryFile, Category: "guttarr"},
		{Hash: "h-a", Name: "DownloadA", State: "uploading", Progress: 1.0, ContentPath: dirA, Category: "guttarr"},
		{Hash: "h-b", Name: "DownloadB", State: "uploading", Progress: 1.0, ContentPath: dirB, Category: "guttarr"},
	}
	sabDeleteCalls := 0
	sabSlots := []map[string]any{
		{"nzo_id": "SAB_symlink", "name": "Unmatched_Symlink_NZB", "category": "guttarr", "status": "Completed", "bytes": 1000, "storage": symlinkTarget},
	}

	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, r *http.Request) {
		wantCat := r.URL.Query().Get("category")
		mu.Lock()
		out := make([]torrentStub, 0, len(torrents))
		for _, it := range torrents {
			if wantCat == "" || it.Category == wantCat {
				out = append(out, it)
			}
		}
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(out)
	})
	qbitMux.HandleFunc("/api/v2/torrents/setCategory", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		hash := r.FormValue("hashes")
		cat := r.FormValue("category")
		mu.Lock()
		setCatAttempts++
		failFirst := hash == "h-retry" && setCatAttempts == 1
		if !failFirst {
			moved[hash] = cat
			for i := range torrents {
				if torrents[i].Hash == hash {
					torrents[i].Category = cat
				}
			}
		}
		mu.Unlock()
		if failFirst {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("Ok."))
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	sabSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("mode") {
		case "queue":
			_ = json.NewEncoder(w).Encode(map[string]any{"queue": map[string]any{"kbpersec": "0", "slots": []any{}}})
		case "history":
			if q.Get("name") == "delete" {
				mu.Lock()
				sabDeleteCalls++
				mu.Unlock()
				_ = json.NewEncoder(w).Encode(map[string]any{"status": true})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"history": map[string]any{"slots": sabSlots}})
		}
	}))
	defer sabSrv.Close()

	dlSvc := downloader.NewService(db, qbitSrv.Client())
	qbitClient, err := dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Category: "guttarr", PostImportCategory: "guttarr-imported",
		Priority: 1, Enabled: true,
	})
	require.NoError(t, err)
	sabClient, err := dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "SABnzbd", ClientType: "sabnzbd", URL: sabSrv.URL,
		APIKey: "sab-key", Category: "guttarr", RemoveCompleted: true,
		Priority: 2, Enabled: true,
	})
	require.NoError(t, err)

	autoSvc := automation.NewService(db, library.NewService(db, metadata.NewManager(db, nil)), files.NewService(db), indexer.NewService(db, nil), dlSvc, nil)

	// Run 1: imports T01, first setCategory fails with HTTP 500 -> queued for retry.
	r1, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "1 imported", r1.LastMessage)
	mu.Lock()
	assert.Equal(t, 1, setCatAttempts)
	assert.Empty(t, moved["h-retry"])
	mu.Unlock()

	// Run 2: 0 new imports, but pending post-import action is retried and succeeds!
	r2, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "0 imported", r2.LastMessage)
	mu.Lock()
	assert.Equal(t, 2, setCatAttempts)
	assert.Equal(t, "guttarr-imported", moved["h-retry"], "pending post-import action must be retried on next run")
	mu.Unlock()

	// Manual import importing file from DownloadB while passing DownloadA's ID -> MUST reject post-import on DownloadA!
	mRes, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		ReleaseTitle:    "DownloadA",
		ClientID:        qbitClient.ID,
		DownloadID:      "h-a",
		ApplyPostImport: true,
		Items:           []automation.ManualImportItem{{Path: fileB, SeriesID: "ser-alix", IssueID: "iss-2"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, mRes.Imported)
	require.NotEmpty(t, mRes.Errors)
	assert.Contains(t, mRes.Errors[0], "does not belong to download")
	mu.Lock()
	assert.Empty(t, moved["h-a"], "mismatched download must never be moved")
	mu.Unlock()

	// Manual import targeting SABnzbd item whose local path traverses a parent symlink into library ->
	// MUST refuse BEFORE deleting SABnzbd history AND leave library intact!
	sRes, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		ReleaseTitle:    "Unmatched_Symlink_NZB",
		ClientID:        sabClient.ID,
		DownloadID:      "SAB_symlink",
		ApplyPostImport: true,
		Items:           []automation.ManualImportItem{{Path: filepath.Join(symlinkTarget, "KeepMe.cbz"), SeriesID: "ser-alix", IssueID: "iss-3"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, sRes.Imported)
	require.NotEmpty(t, sRes.Errors)
	assert.Contains(t, sRes.Errors[0], "symlinked path component")
	mu.Lock()
	assert.Equal(t, 0, sabDeleteCalls, "SABnzbd history delete must not run when path pre-validation fails")
	mu.Unlock()
	_, err = os.Stat(victimFile)
	assert.NoError(t, err, "library file behind parent symlink must never be deleted")
}
