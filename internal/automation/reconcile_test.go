package automation_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImportOntoDifferentIssueClearsOriginalDownloadingStatus(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, dlDir, autoSvc, clientID := setupImportTestEnv(t, &torrents)

	// Case A: Auto-import of an omnibus/pack grabbed from the omnibus issue (INT),
	// whose extracted files match individual volumes T01 & T02.
	seedSeriesWithIssues(t, ctx, db, libDir, "ser-nevada", "Nevada", "Nevada", []struct{ id, num, title string }{
		{"nev-1", "1", "L'étoile solitaire"},
		{"nev-2", "2", "Route 99"},
		{"nev-int", "INT", "Intégrale"},
	})
	now := time.Now().UTC()
	_, err := db.ExecContext(ctx, "UPDATE issues SET issue_type = 'omnibus', status = 'downloading', monitored = 1, updated_at = ? WHERE id = 'nev-int'", now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-nev', 'ser-nevada', 'nev-int', 'Nevada.Duval.Pecau.INTEGRALE.FR.[CBZ]-NOTAG', 'C411', 'torrent', ?, 'grabbed', ?)`,
		clientID, now)
	require.NoError(t, err)

	nevDir := filepath.Join(dlDir, "Nevada.Duval.Pecau.INTEGRALE.FR.[CBZ]-NOTAG")
	require.NoError(t, os.MkdirAll(nevDir, 0o755))
	createMinimalCBZ(t, filepath.Join(nevDir, "Nevada - T01.cbz"))
	createMinimalCBZ(t, filepath.Join(nevDir, "Nevada - T02.cbz"))

	torrents = []torrentStub{
		{
			Hash:        "h-nev",
			Name:        "Nevada.Duval.Pecau.INTEGRALE.FR.[CBZ]-NOTAG",
			State:       "uploading",
			Progress:    1.0,
			Size:        200000,
			ContentPath: nevDir,
			Category:    "guttarr",
		},
	}

	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "ok", task.LastStatus)
	assert.Equal(t, "2 imported", task.LastMessage)

	var st1, st2, stInt string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'nev-1'").Scan(&st1))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'nev-2'").Scan(&st2))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'nev-int'").Scan(&stInt))
	assert.Equal(t, "downloaded", st1)
	assert.Equal(t, "downloaded", st2)
	assert.Equal(t, "wanted", stInt, "originally grabbed omnibus issue must revert from downloading to wanted when files are imported onto other issues")

	// Case B: Manual import where release was grabbed from T02 (now unmonitored),
	// and user manually imports the archive onto INT.
	seedSeriesWithIssues(t, ctx, db, libDir, "ser-cul", "Culottées", "Culottees", []struct{ id, num, title string }{
		{"cul-2", "2", "Tome 2"},
		{"cul-int", "INT", "L'Intégrale"},
	})
	_, err = db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', monitored = 0, updated_at = ? WHERE id = 'cul-2'", now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, "UPDATE issues SET issue_type = 'omnibus' WHERE id = 'cul-int'")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-cul', 'ser-cul', 'cul-2', 'Culottees.Integrale.Penelope.Bagieu.2019.FR.[CBZ]-NOTAG', 'C411', 'torrent', ?, 'grabbed', ?)`,
		clientID, now)
	require.NoError(t, err)

	culFile := filepath.Join(dlDir, "Culottees.Integrale.Penelope.Bagieu.2019.FR.[CBZ]-NOTAG.cbz")
	createMinimalCBZ(t, culFile)

	res, err := autoSvc.ExecuteManualImport(ctx, automation.ManualImportRequest{
		ReleaseTitle: "Culottees.Integrale.Penelope.Bagieu.2019.FR.[CBZ]-NOTAG",
		Items: []automation.ManualImportItem{
			{Path: culFile, SeriesID: "ser-cul", IssueID: "cul-int"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, res.Imported)

	var stCul2, stCulInt string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'cul-2'").Scan(&stCul2))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'cul-int'").Scan(&stCulInt))
	assert.Equal(t, "downloaded", stCulInt)
	assert.Equal(t, "unmonitored", stCul2, "originally grabbed unmonitored issue must revert from downloading to unmonitored")
}

func TestReconcileDownloadingOnQueueRemovalAndGraceWindow(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, dlDir, autoSvc, clientID := setupImportTestEnv(t, &torrents)

	autoSvc.SetWatcherConfig(automation.WatcherConfig{
		GraceWindow: 2 * time.Minute,
	})

	seedSeriesWithIssues(t, ctx, db, libDir, "ser-ll", "Lucky Luke", "Lucky Luke", []struct{ id, num, title string }{
		{"ll-21", "21", "Les collines noires"},
		{"ll-71", "71", "L'artiste peintre"},
		{"ll-72", "72", "La légende de l'Ouest"},
		{"ll-73", "73", "Freshly grabbed"},
	})
	seedSeriesWithIssues(t, ctx, db, libDir, "ser-ybj", "Young Black Jack", "Young Black Jack", []struct{ id, num, title string }{
		{"ybj-1", "1", "Tome 1"},
		{"ybj-2", "2", "Tome 2"},
		{"ybj-3", "3", "Tome 3"},
		{"ybj-4", "4", "Tome 4"},
		{"ybj-5", "5", "Tome 5"},
	})

	oldTime := time.Now().UTC().Add(-10 * time.Minute)
	freshTime := time.Now().UTC()

	// ll-21: actively downloading in qBit under a different scene filename (must STAY downloading!)
	_, err := db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', monitored = 1, updated_at = ? WHERE id = 'll-21'", oldTime)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-ll-21', 'ser-ll', 'll-21', 'Lucky.Luke.T21.Les.Collines.Noires.Goscinny.Morris.1963.FR.[CBZ]-TONER', 'C411', 'torrent', ?, 'grabbed', ?)`,
		clientID, oldTime)
	require.NoError(t, err)

	// ll-71: monitored, old, removed from qBit while ll-21 is still downloading (must REVERT to wanted!)
	_, err = db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', monitored = 1, updated_at = ? WHERE id = 'll-71'", oldTime)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-ll-71', 'ser-ll', 'll-71', 'Lucky.Luke.T71.L.Artiste.Peintre.2001.FR.[CBZ]-TONER', 'C411', 'torrent', ?, 'grabbed', ?)`,
		clientID, oldTime)
	require.NoError(t, err)

	// ll-72: unmonitored, old, removed from qBit (must REVERT to unmonitored!)
	_, err = db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', monitored = 0, updated_at = ? WHERE id = 'll-72'", oldTime)
	require.NoError(t, err)

	// ll-73: freshly grabbed (within GraceWindow), not in qBit yet (must STAY downloading!)
	_, err = db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', monitored = 1, updated_at = ? WHERE id = 'll-73'", freshTime)
	require.NoError(t, err)

	// ybj-4: covered by stalled pack T01-T05 still in qBit (must STAY downloading until pack is removed!)
	_, err = db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', monitored = 1, updated_at = ? WHERE id = 'ybj-4'", oldTime)
	require.NoError(t, err)

	torrents = []torrentStub{
		{
			Hash:        "h-ll-21",
			Name:        "Lucky.Luke.Edition.Dupuis.T21.FRENCH.HYBRiD.COMiC.CBZ.eBook-TONER.cbz",
			State:       "downloading",
			Progress:    0.4,
			Size:        105000000,
			ContentPath: filepath.Join(dlDir, "Lucky.Luke.Edition.Dupuis.T21.FRENCH.HYBRiD.COMiC.CBZ.eBook-TONER.cbz"),
			Category:    "guttarr",
		},
		{
			Hash:        "h-ybj-pack",
			Name:        "Young.Black.Jack.T01-T05.FRENCH.CBZ",
			State:       "stalledDL",
			Progress:    0.0,
			Size:        400000000,
			ContentPath: filepath.Join(dlDir, "Young.Black.Jack.T01-T05.FRENCH.CBZ"),
			Category:    "guttarr",
		},
	}

	_, err = autoSvc.CheckQueueSnapshot(ctx)
	require.NoError(t, err)

	statusOf := func(id string) string {
		var st string
		require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = ?", id).Scan(&st))
		return st
	}

	assert.Equal(t, "downloading", statusOf("ll-21"), "renamed active torrent matching series+issue must stay downloading")
	assert.Equal(t, "wanted", statusOf("ll-71"), "removed monitored issue must revert to wanted even when another volume of same series is downloading")
	assert.Equal(t, "unmonitored", statusOf("ll-72"), "removed unmonitored issue must revert to unmonitored")
	assert.Equal(t, "downloading", statusOf("ll-73"), "freshly grabbed issue within grace window must stay downloading")
	assert.Equal(t, "downloading", statusOf("ybj-4"), "issue covered by stalled pack still in client must stay downloading")

	// Now user deletes the stalled pack from qBittorrent -> ybj-4 must revert to wanted!
	torrents = torrents[:1]
	_, err = autoSvc.CheckQueueSnapshot(ctx)
	require.NoError(t, err)
	assert.Equal(t, "wanted", statusOf("ybj-4"), "issue must revert to wanted once its stalled pack is deleted from client")
	assert.Equal(t, "downloading", statusOf("ll-21"))
}

func TestReconcileDownloadingClearsIncompletePackAfterImport(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, dlDir, autoSvc, clientID := setupImportTestEnv(t, &torrents)

	// Deliberately long grace window: already-imported pack must still immediately clear uncovered downloading issues!
	autoSvc.SetWatcherConfig(automation.WatcherConfig{
		GraceWindow: 10 * time.Minute,
	})

	seedSeriesWithIssues(t, ctx, db, libDir, "ser-pack", "Young Black Jack", "Young Black Jack", []struct{ id, num, title string }{
		{"p-3", "3", "Tome 3"},
		{"p-4", "4", "Tome 4"},
		{"p-5", "5", "Tome 5"},
	})

	now := time.Now().UTC()
	// Pack grab marked #3, #4, #5 as downloading with a single series-level download_history row (issue_id IS NULL).
	_, err := db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', monitored = 1, updated_at = ? WHERE id IN ('p-3', 'p-4', 'p-5')", now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-pack', 'ser-pack', NULL, 'Young.Black.Jack.T03-T05.FRENCH.CBZ', 'C411', 'torrent', ?, 'grabbed', ?)`,
		clientID, now)
	require.NoError(t, err)

	// Torrent completes with only T03 and T04 inside (T05 is missing from archive).
	packDir := filepath.Join(dlDir, "Young.Black.Jack.T03-T05.FRENCH.CBZ")
	require.NoError(t, os.MkdirAll(packDir, 0o755))
	createMinimalCBZ(t, filepath.Join(packDir, "Young Black Jack - T03.cbz"))
	createMinimalCBZ(t, filepath.Join(packDir, "Young Black Jack - T04.cbz"))

	torrents = []torrentStub{
		{
			Hash:        "h-pack",
			Name:        "Young.Black.Jack.T03-T05.FRENCH.CBZ",
			State:       "uploading",
			Progress:    1.0,
			Size:        300000,
			ContentPath: packDir,
			Category:    "guttarr",
		},
	}

	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "ok", task.LastStatus)
	assert.Equal(t, "2 imported", task.LastMessage)

	var st3, st4, st5 string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'p-3'").Scan(&st3))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'p-4'").Scan(&st4))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'p-5'").Scan(&st5))
	assert.Equal(t, "downloaded", st3)
	assert.Equal(t, "downloaded", st4)
	assert.Equal(t, "wanted", st5, "missing issue from an already-imported pack must revert to wanted immediately")
}

func TestReconcileDownloadingSkipsOnClientError(t *testing.T) {
	torrents := []torrentStub{}
	ctx, db, libDir, _, autoSvc, _ := setupImportTestEnv(t, &torrents)

	autoSvc.SetWatcherConfig(automation.WatcherConfig{
		GraceWindow: 10 * time.Millisecond,
	})

	// Add a second enabled client that fails transiently with HTTP 500.
	var failFlag atomic.Bool
	failFlag.Store(true)
	flakyMux := http.NewServeMux()
	flakyMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		if failFlag.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("Ok."))
	})
	flakyMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		if failFlag.Load() {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte("[]"))
	})
	flakySrv := httptest.NewServer(flakyMux)
	defer flakySrv.Close()

	dlSvc := downloader.NewService(db, flakySrv.Client())
	_, err := dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "Flaky qBit", ClientType: "qbittorrent", URL: flakySrv.URL,
		Category: "guttarr", Priority: 2, Enabled: true,
	})
	require.NoError(t, err)

	seedSeriesWithIssues(t, ctx, db, libDir, "ser-err", "Alix", "Alix", []struct{ id, num, title string }{
		{"alix-45", "45", "Le secret"},
	})
	oldTime := time.Now().UTC().Add(-15 * time.Minute)
	_, err = db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', monitored = 1, updated_at = ? WHERE id = 'alix-45'", oldTime)
	require.NoError(t, err)

	// While one enabled client is failing, reconciliation MUST NOT clear downloading status!
	_, err = autoSvc.CheckQueueSnapshot(ctx)
	require.NoError(t, err)

	var status string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'alix-45'").Scan(&status))
	assert.Equal(t, "downloading", status, "transient client failure must not falsely reset downloading status")

	// Once all enabled clients recover and respond cleanly with empty queues, stale issue is cleared!
	failFlag.Store(false)
	_, err = autoSvc.CheckQueueSnapshot(ctx)
	require.NoError(t, err)

	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'alix-45'").Scan(&status))
	assert.Equal(t, "wanted", status, "once all clients respond cleanly without the download, stale downloading issue must revert to wanted")
}
