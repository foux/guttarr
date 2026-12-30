package automation_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchAliasesMatchInImportInspectionAndRSSSync(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "aliases-auto.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	dlDir := filepath.Join(tmp, "downloads", "Shingeki.no.Kyojin.T34.FR")
	require.NoError(t, os.MkdirAll(libDir, 0o755))
	require.NoError(t, os.MkdirAll(dlDir, 0o755))
	cbzFile := filepath.Join(dlDir, "Shingeki no Kyojin - T34.cbz")
	require.NoError(t, os.WriteFile(cbzFile, []byte{'P', 'K', 0x03, 0x04, 0, 0}, 0o644))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'Mangas', ?, 'manga', 'bedetheque', '{Series Title} - T{Issue:00}.{Ext}', ?, ?)`, libDir, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, language_iso, monitored, search_aliases, created_at, updated_at)
		VALUES ('ser-aot', 'rf-1', 'Attaque des Titans', 'L''Attaque des Titans', 'attaque des titans', 'manga', 'bedetheque', 'ended', 'Pika', 2013, 'fr', 1, '["Shingeki no Kyojin", "Attack on Titan"]', ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-34', 'ser-aot', '34', 34, 'volume', 'Tome 34', '2021-10-13', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)

	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"guid":        "rss-snk-34",
				"title":       "Shingeki.no.Kyojin.T34.2021.FRENCH.CBZ",
				"indexer":     "YGG",
				"protocol":    "torrent",
				"downloadUrl": "https://prowlarr.local/dl/snk34",
				"size":        98_000_000,
				"seeders":     20,
			},
		})
	}))
	defer prowlarr.Close()

	idxSvc := indexer.NewService(db, prowlarr.Client())
	_, err = idxSvc.UpdateProwlarrConfig(ctx, true, prowlarr.URL, "secret", "7030")
	require.NoError(t, err)

	dlSvc := downloader.NewService(db, prowlarr.Client())
	libSvc := library.NewService(db, metadata.NewManager(db, nil))
	filesSvc := files.NewService(db)
	autoSvc := automation.NewService(db, libSvc, filesSvc, idxSvc, dlSvc, nil)

	// 1. Manual/Auto import inspection matches file uploaded under alias "Shingeki no Kyojin".
	insp, err := autoSvc.InspectDownload(ctx, "", "Shingeki.no.Kyojin.T34.FR", dlDir)
	require.NoError(t, err)
	require.Len(t, insp.Files, 1)
	assert.Equal(t, "ser-aot", insp.Files[0].SeriesID)
	assert.Equal(t, "iss-34", insp.Files[0].IssueID)

	// 2. RSS Sync dry-run preview matches release uploaded under alias "Shingeki no Kyojin".
	rssRes, err := autoSvc.PreviewRSSSync(ctx, nil)
	require.NoError(t, err)
	require.Len(t, rssRes.Items, 1)
	assert.Equal(t, "ser-aot", rssRes.Items[0].SeriesID)
	assert.Equal(t, "iss-34", rssRes.Items[0].IssueID)
	assert.Equal(t, "grab", rssRes.Items[0].Decision)
}
