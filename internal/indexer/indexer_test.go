package indexer_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/foux/guttarr/internal/database"
	"github.com/foux/guttarr/internal/indexer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseReleaseTitle(t *testing.T) {
	bd := indexer.ParseReleaseTitle("Alix.T45.Le.secret.de.Cesar.2026.FRENCH.CBZ-TeamBD")
	assert.Equal(t, "45", bd.IssueNumber)
	assert.Equal(t, "volume", bd.IssueType)
	assert.Equal(t, "cbz", bd.Format)
	assert.Equal(t, "FR", bd.Language)
	assert.Equal(t, 2026, bd.Year)

	comic := indexer.ParseReleaseTitle("Saga #067 (2026) (Digital) (CBR)")
	assert.Equal(t, "67", comic.IssueNumber)
	assert.Equal(t, "cbr", comic.Format)

	hs := indexer.ParseReleaseTitle("Blacksad HS1 - L'Histoire des aquarelles [PDF][FR]")
	assert.Equal(t, "special", hs.IssueType)
	assert.Equal(t, "HS1", hs.IssueNumber)
	assert.Equal(t, "pdf", hs.Format)

	// Ensure dot-separated year after tome number (e.g. T06.2020) is NOT parsed as decimal "6.2020".
	scene := indexer.ParseReleaseTitle("Les.vieux.fourneaux.T06.2020.FRENCH.HYBRID.COMIC.CBZ.eBook-TONER")
	assert.Equal(t, "6", scene.IssueNumber)
	assert.Equal(t, 2020, scene.Year)
	assert.Equal(t, "cbz", scene.Format)
}

func TestProwlarrSyncAndSearchAndTorznab(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "idx.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Mock Prowlarr server.
	pMux := http.NewServeMux()
	pMux.HandleFunc("/api/v1/system/status", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "prowlarr-secret", r.Header.Get("X-Api-Key"))
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.30.2"})
	})
	pMux.HandleFunc("/api/v1/indexer", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"id": 1, "name": "YGG", "enable": true, "protocol": "torrent"},
			{"id": 2, "name": "NZBGeek", "enable": true, "protocol": "usenet"},
		})
	})
	pMux.HandleFunc("/api/v1/search", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"guid":        "p-1",
				"title":       "Alix.T45.Le.secret.de.Cesar.2026.FRENCH.CBZ",
				"indexer":     "YGG",
				"protocol":    "torrent",
				"downloadUrl": "https://prowlarr.local/download/1",
				"size":        142000000,
				"seeders":     24,
			},
		})
	})
	pSrv := httptest.NewServer(pMux)
	defer pSrv.Close()

	// Mock manual Torznab RSS server.
	tSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <item>
      <title>Alix - Tome 45 [PDF][FR]</title>
      <guid>t-1</guid>
      <enclosure url="https://tracker.local/dl/45.torrent" length="98000000" />
      <torznab:attr name="seeders" value="8" />
    </item>
  </channel>
</rss>`))
	}))
	defer tSrv.Close()

	svc := indexer.NewService(db, pSrv.Client())

	_, err = svc.UpdateProwlarrConfig(ctx, true, pSrv.URL, "prowlarr-secret", "7030,7020")
	require.NoError(t, err)

	ver, err := svc.TestProwlarr(ctx)
	require.NoError(t, err)
	assert.Equal(t, "Prowlarr v1.30.2", ver)

	synced, err := svc.SyncProwlarrIndexers(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, synced)

	_, err = svc.CreateIndexer(ctx, "ManualTracker", "torznab", tSrv.URL, "tk-key", "7030")
	require.NoError(t, err)

	rels, err := svc.SearchReleases(ctx, "Alix 45")
	require.NoError(t, err)
	require.Len(t, rels, 2)
	// CBZ ranks higher than PDF.
	assert.Equal(t, "cbz", rels[0].Parsed.Format)
	assert.Equal(t, "pdf", rels[1].Parsed.Format)
}
