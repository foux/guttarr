package automation_test

import (
	"context"
	"database/sql"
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

func setupSyncedImportTestEnv(t *testing.T) (context.Context, *sql.DB, string, string, *automation.Service, string, func([]torrentStub)) {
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
	_, err = rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  libDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00} - {Issue Title}.{Ext}",
	})
	require.NoError(t, err)

	var mu sync.Mutex
	var torrents []torrentStub
	setTorrents := func(next []torrentStub) {
		mu.Lock()
		torrents = append([]torrentStub(nil), next...)
		mu.Unlock()
	}

	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		snapshot := append([]torrentStub(nil), torrents...)
		mu.Unlock()
		_ = json.NewEncoder(w).Encode(snapshot)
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

	return ctx, db, libDir, dlDir, autoSvc, client.ID, setTorrents
}

func TestImportOfOneIssueLeavesSiblingGrabAlone(t *testing.T) {
	ctx, db, libDir, dlDir, autoSvc, clientID, setTorrents := setupSyncedImportTestEnv(t)

	seedSeriesWithIssues(t, ctx, db, libDir, "ser-nbb", "Hellboy in Hell: Nothing But Blood", "Hellboy in Hell Nothing But Blood",
		[]struct{ id, num, title string }{{"nbb-1", "1", ""}, {"nbb-2", "2", ""}})

	now := time.Now().UTC()
	titles := map[string]string{
		"nbb-1": "Hellboy in Hell – Nothing But Blood #1 (2026)",
		"nbb-2": "Hellboy in Hell – Nothing But Blood #2 (2026)",
	}
	for id, title := range titles {
		_, err := db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', monitored = 1, updated_at = ? WHERE id = ?", now, id)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `
			INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
			VALUES (?, 'ser-nbb', ?, ?, 'GetComics', 'ddl', ?, 'grabbed', ?)`, "dh-"+id, id, title, clientID, now)
		require.NoError(t, err)
	}

	finish := func(id, num string) torrentStub {
		dir := filepath.Join(dlDir, id)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		createMinimalCBZ(t, filepath.Join(dir, "Hellboy in Hell - Nothing But Blood 0"+num+" (of 02) (2026) (digital).cbz"))
		return torrentStub{Hash: "h-" + id, Name: titles[id], State: "uploading", Progress: 1.0, Size: 1000, ContentPath: dir, Category: "guttarr"}
	}
	status := func(q string) (s string) {
		require.NoError(t, db.QueryRowContext(ctx, q).Scan(&s))
		return s
	}

	// #2 finishes first while #1 is still downloading.
	setTorrents([]torrentStub{
		finish("nbb-2", "2"),
		{Hash: "h-nbb-1", Name: titles["nbb-1"], State: "downloading", Progress: 0.4, Size: 1000, Category: "guttarr"},
	})
	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	require.Equal(t, "1 imported", task.LastMessage)
	assert.Equal(t, "imported", status("SELECT status FROM download_history WHERE id = 'dh-nbb-2'"))
	assert.Equal(t, "grabbed", status("SELECT status FROM download_history WHERE id = 'dh-nbb-1'"))
	assert.Equal(t, "downloading", status("SELECT status FROM issues WHERE id = 'nbb-1'"))

	// #1 finishes later and must still import cleanly.
	setTorrents([]torrentStub{finish("nbb-2", "2"), finish("nbb-1", "1")})
	task, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "1 imported", task.LastMessage)
	assert.Equal(t, "downloaded", status("SELECT status FROM issues WHERE id = 'nbb-1'"))
	assert.Equal(t, "imported", status("SELECT status FROM download_history WHERE id = 'dh-nbb-1'"))
}

func TestReconcileDoesNotResetSiblingDownloadingIssueWhenOtherIssueImported(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, dlDir, autoSvc, clientID := setupImportTestEnv(t, &torrents)
	autoSvc.SetWatcherConfig(automation.WatcherConfig{GraceWindow: 5 * time.Minute})

	seedSeriesWithIssues(t, ctx, db, libDir, "ser-nbb", "Hellboy in Hell: Nothing But Blood", "Hellboy in Hell Nothing But Blood",
		[]struct{ id, num, title string }{{"nbb-1", "1", ""}, {"nbb-2", "2", ""}})

	now := time.Now().UTC()
	titles := map[string]string{
		"nbb-1": "Hellboy in Hell – Nothing But Blood #1 (2026)",
		"nbb-2": "Hellboy in Hell – Nothing But Blood #2 (2026)",
	}
	for id, title := range titles {
		_, err := db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', monitored = 1, updated_at = ? WHERE id = ?", now, id)
		require.NoError(t, err)
		_, err = db.ExecContext(ctx, `
			INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
			VALUES (?, 'ser-nbb', ?, ?, 'GetComics', 'ddl', ?, 'grabbed', ?)`, "dh-"+id, id, title, clientID, now)
		require.NoError(t, err)
	}

	// #2 finishes and is in the queue while #1 has not appeared in the download client yet (within grace window).
	dir2 := filepath.Join(dlDir, "nbb-2")
	require.NoError(t, os.MkdirAll(dir2, 0o755))
	createMinimalCBZ(t, filepath.Join(dir2, "Hellboy in Hell - Nothing But Blood 02 (of 02) (2026) (digital).cbz"))
	torrents = []torrentStub{
		{Hash: "h-nbb-2", Name: titles["nbb-2"], State: "uploading", Progress: 1.0, Size: 1000, ContentPath: dir2, Category: "guttarr"},
	}

	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	require.Equal(t, "1 imported", task.LastMessage)

	// Run import_completed a second time while #2 is seeding as ImportState=="imported" and #1 is still within grace window.
	task, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "0 imported", task.LastMessage)

	var st1, dh1 string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'nbb-1'").Scan(&st1))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM download_history WHERE id = 'dh-nbb-1'").Scan(&dh1))
	assert.Equal(t, "downloading", st1, "finished #2 must not cause reconcileDownloadingIssues to reset sibling #1 to wanted")
	assert.Equal(t, "grabbed", dh1)
}

func TestImportLeavesOtherSeriesAndOtherPackGrabsAlone(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, dlDir, autoSvc, clientID := setupImportTestEnv(t, &torrents)

	// Two reboot series with nearly identical pack titles differing only by year.
	seedSeriesWithIssues(t, ctx, db, libDir, "ser-bat-11", "Batman", "Batman (2011)",
		[]struct{ id, num, title string }{{"b11-1", "1", "Issue 1"}})
	seedSeriesWithIssues(t, ctx, db, libDir, "ser-bat-16", "Batman", "Batman (2016)",
		[]struct{ id, num, title string }{{"b16-1", "1", "Issue 1"}})
	_, err := db.ExecContext(ctx, "UPDATE series SET start_year = 2011 WHERE id = 'ser-bat-11'")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "UPDATE series SET start_year = 2016 WHERE id = 'ser-bat-16'")
	require.NoError(t, err)

	// Same series with two distinct packs (#1-3 and #4-6).
	seedSeriesWithIssues(t, ctx, db, libDir, "ser-nbb", "Hellboy in Hell: Nothing But Blood", "Hellboy in Hell Nothing But Blood",
		[]struct{ id, num, title string }{{"nbb-1", "1", ""}, {"nbb-4", "4", ""}})

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-b11', 'ser-bat-11', NULL, 'Batman #1-10 (2011)', 'GetComics', 'ddl', ?, 'grabbed', ?),
		       ('dh-b16', 'ser-bat-16', NULL, 'Batman #1-10 (2016)', 'YGG', 'torrent', ?, 'grabbed', ?),
		       ('dh-pack-1', 'ser-nbb', NULL, 'Hellboy in Hell – Nothing But Blood #1-3 (2026)', 'GetComics', 'ddl', ?, 'grabbed', ?),
		       ('dh-pack-2', 'ser-nbb', NULL, 'Hellboy in Hell – Nothing But Blood #4-6 (2026)', 'GetComics', 'ddl', ?, 'grabbed', ?)`,
		clientID, now, clientID, now, clientID, now, clientID, now)
	require.NoError(t, err)

	b11File := filepath.Join(dlDir, "Batman 001 (2011).cbz")
	createMinimalCBZ(t, b11File)
	res1, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		ReleaseTitle: "Batman #1-10 (2011)",
		Items:        []automation.ManualImportItem{{Path: b11File, SeriesID: "ser-bat-11", IssueID: "b11-1"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res1.Imported)

	nbb1File := filepath.Join(dlDir, "Hellboy in Hell - Nothing But Blood 01 (2026).cbz")
	createMinimalCBZ(t, nbb1File)
	res2, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		ReleaseTitle: "Hellboy in Hell – Nothing But Blood #1-3 (2026)",
		Items:        []automation.ManualImportItem{{Path: nbb1File, SeriesID: "ser-nbb", IssueID: "nbb-1"}},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res2.Imported)

	status := func(id string) (s string) {
		require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM download_history WHERE id = ?", id).Scan(&s))
		return s
	}
	assert.Equal(t, "imported", status("dh-b11"))
	assert.Equal(t, "grabbed", status("dh-b16"), "importing 2011 Batman pack must not mark 2016 Batman pack as imported")
	assert.Equal(t, "imported", status("dh-pack-1"))
	assert.Equal(t, "grabbed", status("dh-pack-2"), "importing pack #1-3 must not mark sibling pack #4-6 as imported")
}

func TestImportAndReconcileUnnumberedSiblingIssuesStayIsolated(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, dlDir, autoSvc, clientID := setupImportTestEnv(t, &torrents)
	autoSvc.SetWatcherConfig(automation.WatcherConfig{GraceWindow: 5 * time.Minute})

	// Two unnumbered issues of the same long-titled series whose titles overlap >70%.
	seedSeriesWithIssues(t, ctx, db, libDir, "ser-cap", "The Long Adventures of Captain Morgan", "Captain Morgan",
		[]struct{ id, num, title string }{
			{"cap-a", "A", "L'Étoile du Matin"},
			{"cap-b", "B", "L'Étoile du Soir"},
		})

	now := time.Now().UTC()
	titleA := "The Long Adventures of Captain Morgan - L'Étoile du Matin (2025)"
	titleB := "The Long Adventures of Captain Morgan - L'Étoile du Soir (2025)"

	_, err := db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', monitored = 1, updated_at = ? WHERE id IN ('cap-a', 'cap-b')", now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-cap-a', 'ser-cap', 'cap-a', ?, 'C411', 'torrent', ?, 'grabbed', ?),
		       ('dh-cap-b', 'ser-cap', 'cap-b', ?, 'C411', 'torrent', ?, 'grabbed', ?)`,
		titleA, clientID, now, titleB, clientID, now)
	require.NoError(t, err)

	dirB := filepath.Join(dlDir, "cap-b")
	require.NoError(t, os.MkdirAll(dirB, 0o755))
	createMinimalCBZ(t, filepath.Join(dirB, titleB+".cbz"))

	// B finishes while A is not yet in the client queue (within grace window).
	torrents = []torrentStub{
		{Hash: "h-cap-b", Name: titleB, State: "uploading", Progress: 1.0, Size: 1000, ContentPath: dirB, Category: "guttarr"},
	}

	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	require.Equal(t, "1 imported", task.LastMessage)

	// Re-run while B is seeding as already imported.
	task, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "0 imported", task.LastMessage)

	var stA, dhA, stB, dhB string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'cap-a'").Scan(&stA))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM download_history WHERE id = 'dh-cap-a'").Scan(&dhA))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'cap-b'").Scan(&stB))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM download_history WHERE id = 'dh-cap-b'").Scan(&dhB))
	assert.Equal(t, "downloaded", stB)
	assert.Equal(t, "imported", dhB)
	assert.Equal(t, "downloading", stA, "importing unnumbered sibling B must not reset sibling A to wanted")
	assert.Equal(t, "grabbed", dhA, "importing unnumbered sibling B must not mark sibling A history row as imported")
}
