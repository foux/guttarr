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

func TestAutoSearchWantedRejectsFalsePositivesAndRespectsFilters(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "search-wanted.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue:00}.{Ext}', ?, ?)`,
		tmp, now, now)
	require.NoError(t, err)

	// Bedetheque series -> default language FR.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-marques', 'rf-1', 'Marqués', 'Marqués', 'marqués', 'bd', 'bedetheque', 'continuing', 'Delcourt', 2021, 1, ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, writers, artists, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-m2', 'ser-marques', '2', 2, 'volume', 'Tome 2', 'David Hine, Brian Haberlin', 'Brian Haberlin', '2022-03-23', 1, 'wanted', ?, ?),
		       ('iss-m-hs2', 'ser-marques', '2', 102, 'special', 'Hors-Série 2', 'David Hine', 'Brian Haberlin', '2022-05-01', 1, 'wanted', ?, ?)`,
		now, now, now, now)
	require.NoError(t, err)

	var feedMu sync.Mutex
	prowlarrResp := []map[string]any{
		// 1. Stemmed false positive ("Marque.Pages" != "Marqués").
		{
			"guid": "fake-marque-pages", "title": "Marque.Pages.Disney.Les.Grands.Classiques.T2.Tracy.De.Sousa.2020.FR.[PDF]-NoTag",
			"indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:111", "seeders": 30, "size": 3995801,
		},
		// 2. Unrelated series containing the word "marques" in the middle.
		{
			"guid": "fake-grandes-marques", "title": "Les.Grandes.Marques.de.Voitures.T02.2022.FR.[CBZ]-NoTag",
			"indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:222", "seeders": 25, "size": 50000000,
		},
		// 3. Language mismatch (DE != FR).
		{
			"guid": "wrong-lang-de", "title": "Marques.T02.2022.DE.GERMAN.[CBZ]-NoTag",
			"indexer": "V3X", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:333", "seeders": 20, "size": 120000000,
		},
	}

	pSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		feedMu.Lock()
		defer feedMu.Unlock()
		_ = json.NewEncoder(w).Encode(prowlarrResp)
	}))
	defer pSrv.Close()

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

	autoSvc := automation.NewService(db, library.NewService(db, nil), files.NewService(db, nil), idxSvc, dlSvc, nil)

	// Pass 1: only false positives / wrong language exist -> MUST grab 0.
	task1, err := autoSvc.RunTaskNow(ctx, "search_wanted")
	require.NoError(t, err)
	assert.Equal(t, "ok", task1.LastStatus)
	assert.Equal(t, "0 grabbed", task1.LastMessage)
	assert.Empty(t, grabbedURLs)

	// Pass 2: add a valid FR release (plus a low-seeder CBZ when min_seeders=2).
	_, err = autoSvc.UpdateRSSSettings(ctx, automation.RSSPackPolicySkip, 2)
	require.NoError(t, err)
	feedMu.Lock()
	prowlarrResp = append(prowlarrResp,
		map[string]any{
			"guid": "low-seed-cbz", "title": "Marques.T02.2022.FR.[CBZ]-ZeroSeed",
			"indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:444", "seeders": 0, "size": 150000000,
		},
		map[string]any{
			"guid": "good-marques-t02", "title": "Les.Marques.T02.2022.FR.[CBZ]-Good",
			"indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:555", "seeders": 12, "size": 155000000,
		},
	)
	feedMu.Unlock()

	task2, err := autoSvc.RunTaskNow(ctx, "search_wanted")
	require.NoError(t, err)
	assert.Equal(t, "1 grabbed", task2.LastMessage)
	require.Equal(t, []string{"magnet:?xt=urn:btih:555"}, grabbedURLs)

	// Verify volume #2 is downloading, special #2 stayed wanted, and GUID was recorded in download_history.
	var volStatus, spStatus, storedGUID string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-m2'").Scan(&volStatus))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-m-hs2'").Scan(&spStatus))
	require.NoError(t, db.QueryRowContext(ctx, "SELECT guid FROM download_history WHERE issue_id = 'iss-m2'").Scan(&storedGUID))
	assert.Equal(t, "downloading", volStatus)
	assert.Equal(t, "wanted", spStatus, "volume T02 must not grab special #2")
	assert.Equal(t, "good-marques-t02", storedGUID, "auto-search grab must record GUID in download_history")

	// Pass 3: even if volume #2 is reset to wanted, search_wanted must NOT re-grab a release already in download_history.
	_, err = db.ExecContext(ctx, "UPDATE issues SET status = 'wanted' WHERE id = 'iss-m2'")
	require.NoError(t, err)
	task3, err := autoSvc.RunTaskNow(ctx, "search_wanted")
	require.NoError(t, err)
	assert.Equal(t, "0 grabbed", task3.LastMessage)
	assert.Len(t, grabbedURLs, 1)
}

func TestRSSSyncStrictSeriesPrefixMatching(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "rss-strict.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue:00}.{Ext}', ?, ?)`,
		tmp, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-marques', 'rf-1', 'Marqués', 'Marqués', 'marqués', 'bd', 'bedetheque', 'continuing', 'Delcourt', 2021, 1, ?, ?),
		       ('ser-saga', 'rf-1', 'Saga', 'Saga', 'saga', 'comic', 'comicvine', 'continuing', 'Image', 2012, 1, ?, ?),
		       ('ser-alix', 'rf-1', 'Alix', 'Alix', 'alix', 'bd', 'bedetheque', 'continuing', 'Casterman', 1948, 1, ?, ?),
		       ('ser-hulk', 'rf-1', 'Hulk', 'Hulk', 'hulk', 'comic', 'comicvine', 'continuing', 'Marvel', 2008, 1, ?, ?),
		       ('ser-crusaders', 'rf-1', 'Crusaders', 'Crusaders', 'crusaders', 'bd', 'bedetheque', 'ended', 'Soleil', 2018, 1, ?, ?),
		       ('ser-terminus', 'rf-1', 'Terminus 1', 'Terminus 1', 'terminus 1', 'bd', 'bedetheque', 'continuing', 'Dargaud', 2020, 1, ?, ?),
		       ('ser-coeur', 'rf-1', 'Example Series', 'Example Series', 'example series', 'bd', 'bedetheque', 'continuing', 'Dargaud', 2020, 1, ?, ?)`,
		now, now, now, now, now, now, now, now, now, now, now, now, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, writers, artists, status, monitored, created_at, updated_at)
		VALUES ('iss-m2', 'ser-marques', '2', 2, 'volume', 'Tome 2', 'David Hine, Brian Haberlin', 'Brian Haberlin', 'wanted', 1, ?, ?),
		       ('iss-s1', 'ser-saga', '1', 1, 'volume', '', 'Brian K. Vaughan', 'Fiona Staples', 'wanted', 1, ?, ?),
		       ('iss-s2', 'ser-saga', '2', 2, 'volume', '', 'Brian K. Vaughan', 'Fiona Staples', 'wanted', 1, ?, ?),
		       ('iss-a5', 'ser-alix', '5', 5, 'volume', 'La Griffe noire', 'Jacques Martin', 'Jacques Martin', 'wanted', 1, ?, ?),
		       ('iss-h1', 'ser-hulk', '1', 1, 'volume', '', 'Jeph Loeb', 'Ed McGuinness', 'wanted', 1, ?, ?),
		       ('iss-h3', 'ser-hulk', '3', 3, 'volume', '', 'Jeph Loeb', 'Ed McGuinness', 'wanted', 1, ?, ?),
		       ('iss-c-int', 'ser-crusaders', 'INT', 100, 'omnibus', 'Intégrale', 'Christophe Bec', 'Leno Carvalho', 'wanted', 1, ?, ?),
		       ('iss-term1', 'ser-terminus', '1', 1, 'volume', 'L''Homme du désert', 'Auteur', 'Dessinateur', 'wanted', 1, ?, ?),
		       ('iss-coeur1', 'ser-coeur', '1', 1, 'volume', 'Le Cœur du monde', 'Auteur', 'Dessinateur', 'wanted', 1, ?, ?)`,
		now, now, now, now, now, now, now, now, now, now, now, now, now, now, now, now, now, now)
	require.NoError(t, err)

	pSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			// Must be UNMATCHED (false positives):
			{"guid": "fp-marque-pages", "title": "Marque.Pages.Disney.Les.Grands.Classiques.T2.2020.FR.PDF", "indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:1", "seeders": 10},
			{"guid": "fp-grandes-marques", "title": "Les.Grandes.Marques.de.Voitures.T02.2022.FR.CBZ", "indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:2", "seeders": 10},
			{"guid": "fp-marques-pages", "title": "Marques.Pages.Disney.T02.2022.FR.CBZ", "indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:3", "seeders": 10},
			{"guid": "fp-saga-etoiles", "title": "La.Saga.des.Etoiles.T02.EN.CBZ", "indexer": "GC", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:4", "seeders": 10},
			{"guid": "fp-space-hulk", "title": "Space.Hulk.V3.EN.PDF", "indexer": "GC", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:5", "seeders": 10},
			{"guid": "fp-alix-senator", "title": "Alix.Senator.T05.FR.CBZ", "indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:6", "seeders": 10},
			// Must GRAB (legitimate matches):
			{"guid": "ok-les-marques", "title": "Les.Marques.T02.2022.FR.CBZ", "indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:7", "seeders": 10},
			{"guid": "ok-marvel-hulk", "title": "Marvel.-.Hulk.Vol.01.Red.Hulk.2009.EN.CBZ", "indexer": "GC", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:8", "seeders": 10},
			{"guid": "ok-crusaders-int", "title": "Crusaders.Bec.Carvalho.[INTEGRALE].2019.FR.[PDF]-Folkscanomy", "indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:9", "seeders": 10},
			{"guid": "ok-bracket-saga", "title": "[Saga] #001 (2012) [EN] [CBZ]", "indexer": "GC", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:10", "seeders": 10},
			{"guid": "ok-terminus-album", "title": "Terminus.1.L'Homme.du.desert.2026.FR.CBZ", "indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:11", "seeders": 10},
			{"guid": "ok-coeur-ligature", "title": "Example.Series.Le.Cœur.du.monde.2026.FR.CBZ", "indexer": "C411", "protocol": "torrent", "downloadUrl": "magnet:?xt=urn:btih:12", "seeders": 10},
		})
	}))
	defer pSrv.Close()

	idxSvc := indexer.NewService(db, pSrv.Client())
	_, err = idxSvc.UpdateProwlarrConfig(ctx, true, pSrv.URL, "secret", "7030")
	require.NoError(t, err)

	autoSvc := automation.NewService(db, library.NewService(db, nil), files.NewService(db, nil), idxSvc, downloader.NewService(db, nil), nil)
	res, err := autoSvc.PreviewRSSSync(ctx, nil)
	require.NoError(t, err)

	byGUID := make(map[string]automation.RSSSyncItemDecision, len(res.Items))
	for _, it := range res.Items {
		byGUID[it.GUID] = it
	}

	assert.Equal(t, "unmatched", byGUID["fp-marque-pages"].Decision)
	assert.Equal(t, "unmatched", byGUID["fp-grandes-marques"].Decision)
	assert.Equal(t, "unmatched", byGUID["fp-marques-pages"].Decision)
	assert.Equal(t, "unmatched", byGUID["fp-saga-etoiles"].Decision)
	assert.Equal(t, "unmatched", byGUID["fp-space-hulk"].Decision)
	assert.Equal(t, "unmatched", byGUID["fp-alix-senator"].Decision)

	assert.Equal(t, "grab", byGUID["ok-les-marques"].Decision)
	assert.Equal(t, "ser-marques", byGUID["ok-les-marques"].SeriesID)
	assert.Equal(t, "grab", byGUID["ok-marvel-hulk"].Decision)
	assert.Equal(t, "ser-hulk", byGUID["ok-marvel-hulk"].SeriesID)
	assert.Equal(t, "grab", byGUID["ok-crusaders-int"].Decision)
	assert.Equal(t, "ser-crusaders", byGUID["ok-crusaders-int"].SeriesID)
	assert.Equal(t, "grab", byGUID["ok-bracket-saga"].Decision)
	assert.Equal(t, "ser-saga", byGUID["ok-bracket-saga"].SeriesID)
	assert.Equal(t, "grab", byGUID["ok-terminus-album"].Decision)
	assert.Equal(t, "ser-terminus", byGUID["ok-terminus-album"].SeriesID)
	assert.Equal(t, "grab", byGUID["ok-coeur-ligature"].Decision)
	assert.Equal(t, "ser-coeur", byGUID["ok-coeur-ligature"].SeriesID)
}

func TestDeleteIssueFilePreventsAutoReimportOfSeedingTorrent(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "reimport-guard.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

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

	seriesDir := filepath.Join(libDir, "Marqués - Delcourt (2021)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-marques', ?, 'Marqués - Delcourt (2021)', 'Marqués', 'marqués', 'bd', 'bedetheque', 'continuing', 'Delcourt', 2021, 1, ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-m2', 'ser-marques', '2', 2, 'volume', 'Tome 2', '2022-03-23', 1, 'downloading', ?, ?)`,
		now, now)
	require.NoError(t, err)

	fakeFile := filepath.Join(dlDir, "Marque-pages - Les grands classiques T2.cbz")
	createMinimalCBZ(t, fakeFile)

	var torrentsMu sync.Mutex
	torrents := []torrentStub{
		{
			Hash:        "hash-fake-t2",
			Name:        "Marque-pages - Les grands classiques T2.cbz",
			State:       "uploading",
			Progress:    1.0,
			Size:        4000000,
			ContentPath: fakeFile,
			Category:    "guttarr",
		},
	}

	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		torrentsMu.Lock()
		snapshot := append([]torrentStub(nil), torrents...)
		torrentsMu.Unlock()
		_ = json.NewEncoder(w).Encode(snapshot)
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	dlSvc := downloader.NewService(db, qbitSrv.Client())
	client, err := dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, guid, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-fake', 'ser-marques', 'iss-m2', 'fake-guid', 'Marque.Pages.Disney.Les.Grands.Classiques.T2.Tracy.De.Sousa.2020.FR.[CBZ]-NoTag', 'C411', 'torrent', ?, 'grabbed', ?)`,
		client.ID, now)
	require.NoError(t, err)

	libSvc := library.NewService(db, metadata.NewManager(db, nil))
	fileSvc := files.NewService(db)
	autoSvc := automation.NewService(db, libSvc, fileSvc, indexer.NewService(db, nil), dlSvc, nil)

	// 1. First auto-import imports the grabbed torrent.
	t1, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "1 imported", t1.LastMessage)

	// 2. User deletes the bad file in Guttarr UI while the torrent remains seeding in qBittorrent.
	updatedIss, deleted, err := libSvc.DeleteIssueFiles(ctx, "iss-m2")
	require.NoError(t, err)
	assert.Equal(t, 1, deleted)
	assert.Equal(t, "wanted", updatedIss.Status)

	var histStatus string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM download_history WHERE id = 'dh-fake'").Scan(&histStatus))
	assert.Equal(t, "deleted", histStatus)

	// 3. Inspection marks the seeding torrent as AlreadyImported (DefaultSelected=false),
	//    queue shows it as "imported" (NOT "pending_import"), and auto-import MUST NOT re-import it!
	insp, err := autoSvc.InspectDownload(ctx, client.ID, torrents[0].Name, torrents[0].ContentPath)
	require.NoError(t, err)
	require.Len(t, insp.Files, 1)
	assert.False(t, insp.Files[0].AlreadyOnDisk)
	assert.True(t, insp.Files[0].AlreadyImported)
	assert.False(t, insp.Files[0].DefaultSelected)

	queue, err := autoSvc.ListEnrichedQueue(ctx)
	require.NoError(t, err)
	require.Len(t, queue, 1)
	assert.Equal(t, "imported", queue[0].ImportState)

	t2, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "0 imported", t2.LastMessage)

	var fileCount int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE issue_id = 'iss-m2'").Scan(&fileCount))
	assert.Equal(t, 0, fileCount, "deleted issue file must never be auto-reimported from seeding torrent")

	// 3b. Even after 1,050 newer unrelated history rows are inserted, suppression MUST NOT expire.
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO download_history (id, release_title, indexer_name, protocol, status, created_at)
		VALUES (?, ?, 'C411', 'torrent', 'imported', ?)`)
	require.NoError(t, err)
	later := now.Add(time.Minute)
	for i := 0; i < 1050; i++ {
		_, err = stmt.ExecContext(ctx, "dh-filler-"+string(rune('a'+(i%26)))+time.Duration(i).String(), "Unrelated.Release.T01.FR.CBZ", later.Add(time.Duration(i)*time.Second))
		require.NoError(t, err)
	}
	require.NoError(t, stmt.Close())
	require.NoError(t, tx.Commit())

	inspAfterMany, err := autoSvc.InspectDownload(ctx, client.ID, torrents[0].Name, torrents[0].ContentPath)
	require.NoError(t, err)
	require.Len(t, inspAfterMany.Files, 1)
	assert.True(t, inspAfterMany.Files[0].AlreadyImported, "import suppression must not expire after >1000 unrelated history rows")
	assert.False(t, inspAfterMany.Files[0].DefaultSelected)

	// 4. A brand-new legitimate torrent for the same issue IS still auto-imported cleanly!
	goodFile := filepath.Join(dlDir, "Marques.T02.2022.FR.CBZ")
	createMinimalCBZ(t, goodFile)
	torrentsMu.Lock()
	torrents = append(torrents, torrentStub{
		Hash:        "hash-good-t2",
		Name:        "Marques.T02.2022.FR.CBZ",
		State:       "uploading",
		Progress:    1.0,
		Size:        150000000,
		ContentPath: goodFile,
		Category:    "guttarr",
	})
	torrentsMu.Unlock()

	t3, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "1 imported", t3.LastMessage)

	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE issue_id = 'iss-m2'").Scan(&fileCount))
	assert.Equal(t, 1, fileCount)
}

func TestPackPartialFailureStillAllowsRetryAfterRepairAndSuppressesDeletedIssue(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "pack-partial.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	dlDir := filepath.Join(tmp, "downloads")
	packDir := filepath.Join(dlDir, "Alix.Pack.T01-T02.FR")
	require.NoError(t, os.MkdirAll(libDir, 0o755))
	require.NoError(t, os.MkdirAll(packDir, 0o755))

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
		VALUES ('iss-a1', 'ser-alix', '1', 1, 'volume', 'Tome 1', '1956-01-01', 1, 'downloading', ?, ?),
		       ('iss-a2', 'ser-alix', '2', 2, 'volume', 'Tome 2', '1957-01-01', 1, 'downloading', ?, ?)`,
		now, now, now, now)
	require.NoError(t, err)

	// T01 is a valid CBZ, T02 is a corrupt/unreadable CBR (triggers conversion error when AutoConvertMode=cbr_to_cbz).
	t1Path := filepath.Join(packDir, "Alix - T01.cbz")
	t2Path := filepath.Join(packDir, "Alix - T02.cbr")
	createMinimalCBZ(t, t1Path)
	require.NoError(t, os.WriteFile(t2Path, []byte("Rar!\x1a\x07\x00corrupt-payload"), 0o644))

	torrents := []torrentStub{
		{
			Hash:        "hash-alix-pack",
			Name:        "Alix.Pack.T01-T02.FR",
			State:       "uploading",
			Progress:    1.0,
			Size:        200000,
			ContentPath: packDir,
			Category:    "guttarr",
		},
	}
	var torrentsMu sync.Mutex
	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		torrentsMu.Lock()
		snap := append([]torrentStub(nil), torrents...)
		torrentsMu.Unlock()
		_ = json.NewEncoder(w).Encode(snap)
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	dlSvc := downloader.NewService(db, qbitSrv.Client())
	client, err := dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	// Pack grab row has issue_id = NULL.
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, guid, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-pack', 'ser-alix', NULL, 'pack-guid', 'Alix.Pack.T01-T02.FR', 'C411', 'torrent', ?, 'grabbed', ?)`,
		client.ID, now)
	require.NoError(t, err)

	libSvc := library.NewService(db, metadata.NewManager(db, nil))
	fileSvc := files.NewService(db)
	_, err = fileSvc.UpdateSettings(ctx, files.FileManagementSettings{
		SeriesFolderTemplate: "{Series Title}",
		FileNamingTemplate:   "{Series Title} - T{Issue:00}.{Ext}",
		UseHardlinks:         true,
		AutoConvertMode:      "cbr_to_cbz",
		EmbedComicInfo:       true,
	})
	require.NoError(t, err)
	autoSvc := automation.NewService(db, libSvc, fileSvc, indexer.NewService(db, nil), dlSvc, nil)

	// 1. Run 1: T01 succeeds, T02 fails conversion.
	r1, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Contains(t, r1.LastMessage, "1 imported, 1 failed")

	// 2. Repair T02 in place (replace corrupt CBR with valid CBZ) -> Run 2 MUST import T02!
	require.NoError(t, os.Remove(t2Path))
	createMinimalCBZ(t, filepath.Join(packDir, "Alix - T02.cbz"))

	r2, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "1 imported", r2.LastMessage, "repaired pack file must not be suppressed by T01's pack import")

	// 3. Delete T01 in Guttarr -> Run 3 MUST NOT re-import T01!
	_, delCount, err := libSvc.DeleteIssueFiles(ctx, "iss-a1")
	require.NoError(t, err)
	assert.Equal(t, 1, delCount)

	r3, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "0 imported", r3.LastMessage, "deleted issue from pack must stay suppressed")
}
