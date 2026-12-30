package automation_test

import (
	"archive/zip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/notify"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createMinimalCBZ(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("page01.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte("fake-image"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}

func TestCalendarRemotePathMappingAndAutoImport(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "auto.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Seed root folder + series + issue with release date in October 2026.
	libDir := filepath.Join(tmp, "library")
	require.NoError(t, os.MkdirAll(libDir, 0o755))
	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{Name: "BDs", Path: libDir, MediaType: "bd"})
	require.NoError(t, err)

	seriesDir := filepath.Join(libDir, "Alix (1965)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-1', ?, 'Alix (1965)', 'Alix', 'alix', 'bd', 'continuing', 1, 1965, 'Casterman', 'bedetheque', ?, ?)`,
		rf.ID, now, now,
	)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-45', 'ser-1', '45', 45, 'Le secret de César', 'volume', '2026-10-07', 1, 'downloading', ?, ?)`,
		now, now,
	)
	require.NoError(t, err)

	// Prepare completed download file on local disk.
	localDLDir := filepath.Join(tmp, "downloads", "complete", "guttarr")
	require.NoError(t, os.MkdirAll(localDLDir, 0o755))
	completedCBZ := filepath.Join(localDLDir, "Alix.T45.Le.secret.de.Cesar.CBZ")
	createMinimalCBZ(t, completedCBZ)

	// Mock qBittorrent reporting remote path /downloads/complete/guttarr/...
	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"hash":         "hash45",
				"name":         "Alix.T45.Le.secret.de.Cesar.CBZ",
				"state":        "uploading",
				"progress":     1.0,
				"size":         12345,
				"content_path": "/downloads/complete/guttarr/Alix.T45.Le.secret.de.Cesar.CBZ",
				"category":     "guttarr",
			},
		})
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	// Mock webhook notification receiver.
	var notifHits atomic.Int32
	notifSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		notifHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer notifSrv.Close()

	dlSvc := downloader.NewService(db, qbitSrv.Client())
	client, err := dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-1', 'ser-1', 'iss-45', 'Alix.T45.Le.secret.de.Cesar.CBZ-SHARIF', 'YGG', 'torrent', ?, 'grabbed', ?)`,
		client.ID, now,
	)
	require.NoError(t, err)

	notSvc := notify.NewService(db, notifSrv.Client())
	_, err = notSvc.CreateChannel(ctx, notify.Channel{
		Name: "Hook", Provider: "webhook", URL: notifSrv.URL, OnImport: true, Enabled: true,
	})
	require.NoError(t, err)

	metaMgr := metadata.NewManager(db, nil)
	libSvc := library.NewService(db, metaMgr)
	fileSvc := files.NewService(db)
	idxSvc := indexer.NewService(db, nil)
	autoSvc := automation.NewService(db, libSvc, fileSvc, idxSvc, dlSvc, notSvc)

	// 1. Calendar lists issue #45 in October 2026.
	cal, err := autoSvc.ListCalendar(ctx, "2026-10-01", "2026-10-31")
	require.NoError(t, err)
	require.Len(t, cal, 1)
	assert.Equal(t, "Alix", cal[0].SeriesTitle)
	assert.Equal(t, "45", cal[0].IssueNumber)

	// 2. Remote Path Mapping translates /downloads/complete/guttarr -> localDLDir.
	_, err = autoSvc.CreateMapping(ctx, client.ID, "/downloads/complete/guttarr", localDLDir)
	require.NoError(t, err)

	// 3. Running import_completed imports the CBZ, embeds ComicInfo.xml, updates status to downloaded, and fires notification.
	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "ok", task.LastStatus)
	assert.Contains(t, task.LastMessage, "1 imported")

	var status string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-45'").Scan(&status))
	assert.Equal(t, "downloaded", status)

	var relPath string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT relative_path FROM book_files WHERE issue_id = 'iss-45'").Scan(&relPath))
	filePath := filepath.Join(seriesDir, relPath)
	_, err = os.Stat(filePath)
	require.NoError(t, err)

	ci, err := files.ReadComicInfoFromCBZ(filePath)
	require.NoError(t, err)
	assert.Equal(t, "Alix", ci.Series)
	assert.Equal(t, "45", ci.Number)

	assert.Equal(t, int32(1), notifHits.Load())

	// 4. Re-running import_completed when the torrent is still seeding and already imported
	// must NOT deadlock SQLite's single-connection pool and must skip re-importing.
	ctx2, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	task2, err := autoSvc.RunTaskNow(ctx2, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "ok", task2.LastStatus)
	assert.Equal(t, "0 imported", task2.LastMessage)
}

type stubAutoEnrichProvider struct {
	calls atomic.Int32
}

func (p *stubAutoEnrichProvider) ID() string          { return "bedetheque" }
func (p *stubAutoEnrichProvider) DisplayName() string { return "Bedetheque" }
func (p *stubAutoEnrichProvider) TestConnection(context.Context, metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true}, nil
}
func (p *stubAutoEnrichProvider) SearchSeries(context.Context, metadata.ProviderConfig, string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (p *stubAutoEnrichProvider) GetSeries(context.Context, metadata.ProviderConfig, string) (*metadata.SeriesDetails, error) {
	return nil, nil
}
func (p *stubAutoEnrichProvider) GetIssue(context.Context, metadata.ProviderConfig, string) (*metadata.IssueMetadata, error) {
	p.calls.Add(1)
	return &metadata.IssueMetadata{
		ExternalID: "45001",
		Summary:    "Auto-enriched album summary from Bedetheque",
		Writers:    "Valérie Mangin",
		Artists:    "Chrys Millien",
	}, nil
}

func TestAutoImportEnrichesIssueBeforeComicInfo(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "guttarr.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := filepath.Join(tmp, "library")
	seriesDir := filepath.Join(rootDir, "Alix")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue:00}.{Ext}', ?, ?)`, rootDir, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-1', 'rf-1', 'Alix', 'Alix', 'alix', 'bd', 'bedetheque', 'continuing', 'Casterman', 1948, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-45', 'ser-1', '45', 45, 'volume', 'Le secret de César', '2026-10-15', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issue_external_ids (issue_id, provider, external_id, external_url)
		VALUES ('iss-45', 'bedetheque', '45001', 'https://www.bedetheque.com/BD-Alix-45001.html')`)
	require.NoError(t, err)

	localDLDir := filepath.Join(tmp, "downloads")
	require.NoError(t, os.MkdirAll(localDLDir, 0o755))
	createMinimalCBZ(t, filepath.Join(localDLDir, "Alix.T45.cbz"))

	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"hash":         "hash45",
				"name":         "Alix.T45.cbz",
				"state":        "uploading",
				"progress":     1.0,
				"size":         12345,
				"content_path": filepath.Join(localDLDir, "Alix.T45.cbz"),
				"category":     "guttarr",
			},
		})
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
		INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES ('dh-1', 'ser-1', 'iss-45', 'Alix.T45.cbz', 'YGG', 'torrent', ?, 'grabbed', ?)`, client.ID, now)
	require.NoError(t, err)

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.SetRateLimiter(nil)
	stub := &stubAutoEnrichProvider{}
	metaMgr.Register(stub)

	libSvc := library.NewService(db, metaMgr)
	fileSvc := files.NewService(db)
	autoSvc := automation.NewService(db, libSvc, fileSvc, indexer.NewService(db, nil), dlSvc, nil)

	task, err := autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, "ok", task.LastStatus)
	assert.Equal(t, int32(1), stub.calls.Load(), "auto-import should enrich unenriched issue before tagging")

	var relPath string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT relative_path FROM book_files WHERE issue_id = 'iss-45'").Scan(&relPath))
	ci, err := files.ReadComicInfoFromCBZ(filepath.Join(seriesDir, relPath))
	require.NoError(t, err)
	assert.Equal(t, "Auto-enriched album summary from Bedetheque", ci.Summary)
	assert.Equal(t, "Valérie Mangin", ci.Writer)
	assert.Equal(t, "Chrys Millien", ci.Penciller)

	var enrichedNotNull int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT CASE WHEN enriched_at IS NOT NULL THEN 1 ELSE 0 END FROM issues WHERE id = 'iss-45'").Scan(&enrichedNotNull))
	assert.Equal(t, 1, enrichedNotNull)
}
