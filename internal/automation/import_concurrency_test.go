package automation

import (
	"archive/zip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/jobs"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createMinimalTestCBZ(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("page001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte{0xFF, 0xD8, 0xFF, 0xD9})
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}

type stubQbitTorrent struct {
	Hash        string  `json:"hash"`
	Name        string  `json:"name"`
	State       string  `json:"state"`
	Progress    float64 `json:"progress"`
	Size        int64   `json:"size"`
	ContentPath string  `json:"content_path"`
	Category    string  `json:"category"`
}

func setupConcurrencyTestEnv(t *testing.T, torrents *[]stubQbitTorrent) (context.Context, *sql.DB, string, string, *Service, string) {
	t.Helper()
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "concurrency.db"))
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

	var qMu sync.Mutex
	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		qMu.Lock()
		cp := append([]stubQbitTorrent(nil), (*torrents)...)
		qMu.Unlock()
		_ = json.NewEncoder(w).Encode(cp)
	})
	qbitSrv := httptest.NewServer(qbitMux)
	t.Cleanup(qbitSrv.Close)

	dlSvc := downloader.NewService(db, qbitSrv.Client())
	client, err := dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	require.NoError(t, os.MkdirAll(filepath.Join(libDir, "Monstress"), 0o755))
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-mon', ?, 'Monstress', 'Monstress', 'monstress', 'bd', 'continuing', 1, 2015, 'Image', 'comicvine', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	for _, iss := range []struct {
		id, num, title string
		order          float64
	}{
		{"iss-7", "7", "Devourer", 7},
		{"iss-8", "8", "Inferno", 8},
	} {
		_, err = db.ExecContext(ctx, `
			INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
			VALUES (?, 'ser-mon', ?, ?, ?, 'volume', '2026-01-01', 1, 'wanted', ?, ?)`,
			iss.id, iss.num, iss.order, iss.title, now, now)
		require.NoError(t, err)
	}

	jt := jobs.NewTracker()
	metaMgr := metadata.NewManager(db, nil)
	libSvc := library.NewService(db, metaMgr)
	fileSvc := files.NewService(db, jt)
	idxSvc := indexer.NewService(db, nil)
	autoSvc := NewService(db, libSvc, fileSvc, idxSvc, dlSvc, nil, jt)

	return ctx, db, libDir, dlDir, autoSvc, client.ID
}

func TestLiveImportingQueueStateSSEAndConcurrencyGuard(t *testing.T) {
	torrents := []stubQbitTorrent{}
	ctx, db, _, dlDir, autoSvc, clientID := setupConcurrencyTestEnv(t, &torrents)

	file7 := filepath.Join(dlDir, "Monstress.T07.cbz")
	file7Alt := filepath.Join(dlDir, "Monstress.T07.alt.cbz")
	file8 := filepath.Join(dlDir, "Monstress.T08.cbz")
	createMinimalTestCBZ(t, file7)
	createMinimalTestCBZ(t, file7Alt)
	createMinimalTestCBZ(t, file8)

	torrents = []stubQbitTorrent{
		{
			Hash:        "h-mon-7",
			Name:        "Monstress.T07.cbz",
			State:       "uploading",
			Progress:    1.0,
			Size:        248000000,
			ContentPath: file7,
			Category:    "guttarr",
		},
	}

	// Prime the queue snapshot & subscribe to SSE updates.
	snap0, err := autoSvc.CheckQueueSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, snap0.Items, 1)
	assert.Equal(t, "pending_import", snap0.Items[0].ImportState)

	subCh, unsub := autoSvc.SubscribeQueue()
	defer unsub()

	entered := make(chan string, 2)
	release := make(chan struct{})
	autoSvc.beforeImportHook = func(_ context.Context, _, _, srcPath string) {
		if srcPath == file7 {
			entered <- srcPath
			<-release
		}
	}

	// Launch auto-import in background; wait until it holds the import lease for file7.
	autoDone := make(chan error, 1)
	go func() {
		_, runErr := autoSvc.RunTaskNow(ctx, "import_completed")
		autoDone <- runErr
	}()

	select {
	case got := <-entered:
		assert.Equal(t, file7, got)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for auto-import to enter active import lease")
	}

	// 1. Live SSE broadcast must have immediately emitted import_state == "importing".
	var sawImportingSSE bool
	sseDeadline := time.After(2 * time.Second)
	for !sawImportingSSE {
		select {
		case snap := <-subCh:
			for _, it := range snap.Items {
				if it.ID == "h-mon-7" && it.ImportState == "importing" {
					assert.Contains(t, it.ImportDetail, "Monstress.T07.cbz")
					sawImportingSSE = true
				}
			}
		case <-sseDeadline:
			t.Fatal("timed out waiting for live SSE QueueSnapshot with import_state=importing")
		}
	}

	// 2. Direct ListEnrichedQueue query also reports import_state == "importing".
	qItems, err := autoSvc.ListEnrichedQueue(ctx)
	require.NoError(t, err)
	require.Len(t, qItems, 1)
	assert.Equal(t, "importing", qItems[0].ImportState)
	assert.Contains(t, qItems[0].ImportDetail, "Monstress.T07.cbz")

	// 3. InspectDownload marks the active file as Importing=true & DefaultSelected=false.
	insp, err := autoSvc.InspectDownload(ctx, clientID, "Monstress.T07.cbz", file7)
	require.NoError(t, err)
	require.Len(t, insp.Files, 1)
	assert.True(t, insp.Files[0].Importing)
	assert.False(t, insp.Files[0].DefaultSelected)
	assert.Equal(t, "Currently importing", insp.Files[0].Note)

	// 4. Concurrent ManualImport targeting the SAME source path is rejected with ErrImportInProgress.
	_, err = autoSvc.ExecuteManualImport(ctx, ManualImportRequest{
		ReleaseTitle: "Monstress.T07.cbz",
		Items: []ManualImportItem{
			{Path: file7, SeriesID: "ser-mon", IssueID: "iss-7"},
		},
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrImportInProgress), "expected ErrImportInProgress, got: %v", err)

	// 5. Concurrent ManualImport targeting a DIFFERENT source path but the SAME (series_id, issue_id) is also rejected.
	_, err = autoSvc.ExecuteManualImport(ctx, ManualImportRequest{
		ReleaseTitle: "Monstress.T07.alt.cbz",
		Items: []ManualImportItem{
			{Path: file7Alt, SeriesID: "ser-mon", IssueID: "iss-7"},
		},
	})
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrImportInProgress), "expected ErrImportInProgress for same target issue, got: %v", err)

	// 6. Mixed ManualImport batch (1 conflicting + 1 non-conflicting) imports the free file and reports error on the conflicting one.
	mixRes, err := autoSvc.ExecuteManualImport(ctx, ManualImportRequest{
		ReleaseTitle: "Monstress.Mixed",
		Items: []ManualImportItem{
			{Path: file7, SeriesID: "ser-mon", IssueID: "iss-7"},
			{Path: file8, SeriesID: "ser-mon", IssueID: "iss-8"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, mixRes.Imported)
	require.Len(t, mixRes.Errors, 1)
	assert.Contains(t, mixRes.Errors[0], "already being imported")

	// 7. Release auto-import -> completes cleanly, lease released, queue transitions to "imported".
	close(release)
	require.NoError(t, <-autoDone)

	var count int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE issue_id = 'iss-7'").Scan(&count))
	assert.Equal(t, 1, count)

	qAfter, err := autoSvc.ListEnrichedQueue(ctx)
	require.NoError(t, err)
	require.Len(t, qAfter, 1)
	assert.Equal(t, "imported", qAfter[0].ImportState)
}

func TestAutoImportSkipsFileBeingManuallyImported(t *testing.T) {
	torrents := []stubQbitTorrent{}
	ctx, db, _, dlDir, autoSvc, _ := setupConcurrencyTestEnv(t, &torrents)

	file7 := filepath.Join(dlDir, "Monstress.T07.cbz")
	file8 := filepath.Join(dlDir, "Monstress.T08.cbz")
	createMinimalTestCBZ(t, file7)
	createMinimalTestCBZ(t, file8)

	torrents = []stubQbitTorrent{
		{
			Hash: "h-7", Name: "Monstress.T07.cbz", State: "uploading",
			Progress: 1.0, Size: 100000, ContentPath: file7, Category: "guttarr",
		},
		{
			Hash: "h-8", Name: "Monstress.T08.cbz", State: "uploading",
			Progress: 1.0, Size: 100000, ContentPath: file8, Category: "guttarr",
		},
	}

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	autoSvc.beforeImportHook = func(_ context.Context, _, _, srcPath string) {
		if srcPath == file7 {
			entered <- struct{}{}
			<-release
		}
	}

	// Start manual import for file7 (without client_id/download_id to verify path-overlap matching too!).
	manualDone := make(chan error, 1)
	go func() {
		_, mErr := autoSvc.ExecuteManualImport(ctx, ManualImportRequest{
			ReleaseTitle: "Monstress.T07.cbz",
			Items:        []ManualImportItem{{Path: file7, SeriesID: "ser-mon", IssueID: "iss-7"}},
		})
		manualDone <- mErr
	}()

	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for manual import to start")
	}

	// Queue must show h-7 as "importing" (matched via path overlap) and h-8 as "pending_import".
	qItems, err := autoSvc.ListEnrichedQueue(ctx)
	require.NoError(t, err)
	require.Len(t, qItems, 2)
	assert.Equal(t, "h-7", qItems[0].ID, "importing item must sort first in queue")
	assert.Equal(t, "importing", qItems[0].ImportState)
	assert.Contains(t, qItems[0].ImportDetail, "Manual import")
	assert.Equal(t, "h-8", qItems[1].ID)
	assert.Equal(t, "pending_import", qItems[1].ImportState)

	// Running auto-import concurrently must skip file7 cleanly (0 errors!) and still import file8.
	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "ok", task.LastStatus)
	assert.Equal(t, "1 imported", task.LastMessage)

	// Finish manual import.
	close(release)
	require.NoError(t, <-manualDone)

	var totalImported int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE series_id = 'ser-mon'").Scan(&totalImported))
	assert.Equal(t, 2, totalImported)
}

func TestOverlayClearsExpiredImportingAndCleanupGuardProtectsBusySibling(t *testing.T) {
	torrents := []stubQbitTorrent{}
	ctx, db, _, dlDir, autoSvc, clientID := setupConcurrencyTestEnv(t, &torrents)

	packDir := filepath.Join(dlDir, "Monstress.Pack.T07-T08")
	file7 := filepath.Join(packDir, "Monstress.T07.cbz")
	file8 := filepath.Join(packDir, "Monstress.T08.cbz")
	createMinimalTestCBZ(t, file7)
	createMinimalTestCBZ(t, file8)

	fileSingle := filepath.Join(dlDir, "Monstress.T08.cbz")
	createMinimalTestCBZ(t, fileSingle)

	torrents = []stubQbitTorrent{
		{
			Hash: "h-pack", Name: "Monstress.Pack.T07-T08", State: "uploading",
			Progress: 1.0, Size: 200000, ContentPath: packDir, Category: "guttarr",
		},
		{
			Hash: "h-other", Name: "Monstress.T08.cbz", State: "uploading",
			Progress: 1.0, Size: 100000, ContentPath: fileSingle, Category: "guttarr",
		},
	}

	// Prime baseSnap via CheckQueueSnapshot.
	_, err := autoSvc.CheckQueueSnapshot(ctx)
	require.NoError(t, err)

	// 1. Acquire lease on h-pack, broadcast overlay -> h-pack is "importing".
	relA, err := autoSvc.importGuard.acquire(activeImportEntry{
		sourcePath: file7,
		targetKey:  "ser-mon|iss-7",
		queueKey:   clientID + "|h-pack",
		fileName:   "Monstress.T07.cbz",
		source:     "manual",
	})
	require.NoError(t, err)
	autoSvc.broadcastActiveImportOverlay()

	snapA := autoSvc.LastQueueSnapshot()
	require.NotNil(t, snapA)
	stateMap := make(map[string]string)
	for _, it := range snapA.Items {
		stateMap[it.ID] = it.ImportState
	}
	assert.Equal(t, "importing", stateMap["h-pack"])
	assert.Equal(t, "pending_import", stateMap["h-other"])

	// 2. While h-pack holds an active sibling lease, atomic cleanup lock MUST reject cleanup!
	_, cleanupErr := autoSvc.importGuard.acquireCleanupLock(clientID+"|h-pack", packDir)
	require.Error(t, cleanupErr)
	assert.ErrorIs(t, cleanupErr, ErrImportInProgress)

	// 3. Release h-pack lease, acquire h-other lease, and broadcast overlay:
	//    h-pack MUST revert out of "importing" (not stay stuck!) while h-other becomes "importing".
	relA()
	relB, err := autoSvc.importGuard.acquire(activeImportEntry{
		sourcePath: fileSingle,
		targetKey:  "ser-mon|iss-8",
		queueKey:   clientID + "|h-other",
		fileName:   "Monstress.Single.T08.cbz",
		source:     "manual",
	})
	require.NoError(t, err)
	autoSvc.broadcastActiveImportOverlay()

	snapB := autoSvc.LastQueueSnapshot()
	require.NotNil(t, snapB)
	stateMap = make(map[string]string)
	for _, it := range snapB.Items {
		stateMap[it.ID] = it.ImportState
	}
	assert.Equal(t, "pending_import", stateMap["h-pack"], "expired importing state must be cleared on next overlay")
	assert.Equal(t, "importing", stateMap["h-other"])
	relB()

	// 4. Atomic cleanup lock blocks any new import on the same download/path until released.
	relCleanup, err := autoSvc.importGuard.acquireCleanupLock(clientID+"|h-pack", packDir)
	require.NoError(t, err)
	_, blockedErr := autoSvc.importGuard.acquire(activeImportEntry{
		sourcePath: file8,
		targetKey:  "ser-mon|iss-8",
		queueKey:   clientID + "|h-pack",
		fileName:   "Monstress.T08.cbz",
		source:     "auto",
	})
	require.Error(t, blockedErr)
	assert.ErrorIs(t, blockedErr, ErrImportInProgress)
	relCleanup()

	// 5. Verify deferred post-import action is recorded when sibling A is busy during auto-import
	//    of sibling B, retained while A stays busy, and executed once A finishes!
	var categoryMoves []string
	var catMu sync.Mutex
	qbitPostMux := http.NewServeMux()
	qbitPostMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Ok."))
	})
	qbitPostMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]stubQbitTorrent{
			{
				Hash: "h-pack-post", Name: "Monstress.Pack.T07-T08", State: "uploading",
				Progress: 1.0, Size: 200000, ContentPath: packDir, Category: "guttarr",
			},
		})
	})
	qbitPostMux.HandleFunc("/api/v2/torrents/categories", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"guttarr-imported":{"name":"guttarr-imported"}}`))
	})
	qbitPostMux.HandleFunc("/api/v2/torrents/setCategory", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		catMu.Lock()
		categoryMoves = append(categoryMoves, r.FormValue("hashes")+"->"+r.FormValue("category"))
		catMu.Unlock()
		w.WriteHeader(http.StatusOK)
	})
	qbitPostSrv := httptest.NewServer(qbitPostMux)
	defer qbitPostSrv.Close()

	// Update client URL & post_import_category to point to our post-import spy server.
	_, err = db.ExecContext(ctx, "UPDATE download_clients SET url = ?, post_import_category = 'guttarr-imported' WHERE id = ?", qbitPostSrv.URL, clientID)
	require.NoError(t, err)

	// Hold busy lease on file7 (iss-7) while auto-import imports sibling file8 (iss-8).
	relBusy, err := autoSvc.importGuard.acquire(activeImportEntry{
		sourcePath: file7,
		targetKey:  "ser-mon|iss-7",
		queueKey:   clientID + "|h-pack-post",
		fileName:   "Monstress.T07.cbz",
		source:     "manual",
	})
	require.NoError(t, err)

	task1, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "1 imported", task1.LastMessage)

	// Post-import action must NOT have fired yet while sibling file7 is busy, AND must be retained pending.
	catMu.Lock()
	assert.Empty(t, categoryMoves)
	catMu.Unlock()

	// Another auto-import tick while file7 is STILL busy must retain the pending action (not discard it!).
	task2, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "0 imported", task2.LastMessage)
	catMu.Lock()
	assert.Empty(t, categoryMoves)
	catMu.Unlock()

	// Now simulate manual import of file7 completing WITHOUT its own post-import action, then release lease.
	relBusy()
	_, err = autoSvc.ExecuteManualImport(ctx, ManualImportRequest{
		ReleaseTitle: "Monstress.Pack.T07-T08",
		Items:        []ManualImportItem{{Path: file7, SeriesID: "ser-mon", IssueID: "iss-7"}},
	})
	require.NoError(t, err)

	// Next auto-import tick has 0 new work, but MUST execute the retained deferred post-import category move!
	_, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	catMu.Lock()
	assert.Equal(t, []string{"h-pack-post->guttarr-imported"}, categoryMoves)
	catMu.Unlock()
}
