package indexer_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeSearchTitle(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"World's End Harem", "Worlds End Harem"},
		{"World’s End Harem", "Worlds End Harem"},
		{"Gaston (2018)", "Gaston"},
		{"Batman (2016)", "Batman"},
		{"Adèle Blanc-Sec (Les Aventures Extraordinaires d')", "Adèle Blanc-Sec"},
		{"L'Incal", "Incal"},
		{"L'Iris blanc", "Iris blanc"},
		{"Young Black Jack", "Young Black Jack"},
	}

	for _, tc := range cases {
		assert.Equal(t, tc.want, indexer.NormalizeSearchTitle(tc.in), "input=%q", tc.in)
	}
}

func TestBuildSearchQueries(t *testing.T) {
	t.Run("apostrophe series with generic issue title", func(t *testing.T) {
		qs := indexer.BuildSearchQueries("World's End Harem", "13", "Tome 13")
		require.Len(t, qs, 2)
		assert.Equal(t, "Worlds End Harem 13", qs[0].Query)
		assert.Equal(t, "Worlds End Harem", qs[1].Query)
	})

	t.Run("disambiguation year series with real album title", func(t *testing.T) {
		qs := indexer.BuildSearchQueries("Gaston (2018)", "23", "Le Retour de Lagaffe")
		require.Len(t, qs, 3)
		assert.Equal(t, "Gaston 23", qs[0].Query)
		assert.Equal(t, "Gaston Le Retour de Lagaffe", qs[1].Query)
		assert.Equal(t, "Gaston", qs[2].Query)
	})

	t.Run("series search without issue number", func(t *testing.T) {
		qs := indexer.BuildSearchQueries("Gaston (2018)", "", "")
		require.Len(t, qs, 1)
		assert.Equal(t, "Gaston", qs[0].Query)
	})
}

func TestParseReleasePackRanges(t *testing.T) {
	p1 := indexer.ParseReleaseTitle("Young.Black.Jack.Pack.T01-T05.FRENCH.CBZ")
	assert.True(t, p1.IsPack)
	assert.Equal(t, 1, p1.PackStart)
	assert.Equal(t, 5, p1.PackEnd)
	assert.Equal(t, "T01–T05", p1.PackLabel)
	assert.True(t, p1.CoversIssue("3"))
	assert.True(t, p1.CoversIssue("05"))
	assert.False(t, p1.CoversIssue("6"))

	p2 := indexer.ParseReleaseTitle("Worlds.End.Harem.Tomes.1.a.16.CBZ")
	assert.True(t, p2.IsPack)
	assert.Equal(t, 1, p2.PackStart)
	assert.Equal(t, 16, p2.PackEnd)
	assert.True(t, p2.CoversIssue("13"))

	p3 := indexer.ParseReleaseTitle("Gaston.Lagaffe.T23.Le.Retour.de.Lagaffe.2023.FRENCH.CBZ")
	assert.False(t, p3.IsPack)
	assert.Equal(t, "23", p3.IssueNumber)
	assert.Equal(t, 2023, p3.Year)
}

func TestSearchSmartMultiQueryDeduplicationAndRanking(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "smart_search.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue:00}.{Ext}', ?, ?)`, tmp, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-gaston', 'rf-1', 'Gaston', 'Gaston (2018)', 'gaston (2018)', 'bd', 'bedetheque', 'continuing', 'Dupuis', 2018, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-23', 'ser-gaston', '23', 23, 'volume', 'Le Retour de Lagaffe', '2023-11-22', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)

	var mu sync.Mutex
	seenQueries := make([]string, 0)
	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		mu.Lock()
		seenQueries = append(seenQueries, q)
		mu.Unlock()

		var resp []map[string]any
		switch q {
		case "Gaston 23":
			resp = []map[string]any{
				{
					"guid": "g-exact", "title": "Gaston.Lagaffe.T23.FRENCH.CBZ",
					"indexer": "YGG", "protocol": "torrent", "downloadUrl": "http://dl/exact", "seeders": 12, "size": 5000,
				},
			}
		case "Gaston Le Retour de Lagaffe":
			resp = []map[string]any{
				// Duplicate of g-exact to verify deduplication.
				{
					"guid": "g-exact", "title": "Gaston.Lagaffe.T23.FRENCH.CBZ",
					"indexer": "YGG", "protocol": "torrent", "downloadUrl": "http://dl/exact", "seeders": 12, "size": 5000,
				},
				// Title-only match (no T23 in title!).
				{
					"guid": "g-title", "title": "Gaston - Le Retour de Lagaffe (2023) [FR][CBZ]",
					"indexer": "Sharewood", "protocol": "torrent", "downloadUrl": "http://dl/title", "seeders": 9, "size": 5200,
				},
			}
		case "Gaston":
			resp = []map[string]any{
				// Pack covering T01-T23.
				{
					"guid": "g-pack", "title": "Gaston.Integrale.T01-T23.FRENCH.CBZ",
					"indexer": "YGG", "protocol": "torrent", "downloadUrl": "http://dl/pack", "seeders": 40, "size": 90000,
				},
				// Unrelated issue T22.
				{
					"guid": "g-other", "title": "Gaston.T22.FRENCH.CBZ",
					"indexer": "YGG", "protocol": "torrent", "downloadUrl": "http://dl/other", "seeders": 5, "size": 4000,
				},
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer prowlarr.Close()

	svc := indexer.NewService(db, prowlarr.Client())
	_, err = svc.UpdateProwlarrConfig(ctx, true, prowlarr.URL, "api-key", "7030")
	require.NoError(t, err)

	res, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID:    "ser-gaston",
		IssueID:     "iss-23",
		IssueNumber: "23",
		Smart:       true,
	})
	require.NoError(t, err)

	// Executed all 3 smart queries without "(2018)".
	require.Len(t, res.Queries, 3)
	assert.Len(t, seenQueries, 3)

	// Deduplicated to 4 unique releases, ranked: exact > title > pack > other.
	require.Len(t, res.Releases, 4)
	assert.Equal(t, "g-exact", res.Releases[0].GUID)
	assert.Equal(t, "exact", res.Releases[0].MatchKind)
	assert.True(t, res.Releases[0].MatchesTarget)

	assert.Equal(t, "g-title", res.Releases[1].GUID)
	assert.Equal(t, "title", res.Releases[1].MatchKind)
	assert.True(t, res.Releases[1].MatchesTarget)

	assert.Equal(t, "g-pack", res.Releases[2].GUID)
	assert.Equal(t, "pack", res.Releases[2].MatchKind)
	assert.True(t, res.Releases[2].MatchesTarget)
	assert.True(t, res.Releases[2].Parsed.IsPack)
	assert.Equal(t, "T01–T23", res.Releases[2].Parsed.PackLabel)

	assert.Equal(t, "g-other", res.Releases[3].GUID)
	assert.Equal(t, "", res.Releases[3].MatchKind)
	assert.False(t, res.Releases[3].MatchesTarget)
}

func TestBuildSearchQueriesWithAliasesAndSmartSearch(t *testing.T) {
	qs := indexer.BuildSearchQueries("L'Attaque des Titans", "34", "Tome 34", "Shingeki no Kyojin", "Attack on Titan", "shingeki no kyojin")
	got := make([]string, len(qs))
	for i, q := range qs {
		got[i] = q.Query
	}
	assert.Equal(t, []string{
		"Attaque des Titans 34",
		"Attaque des Titans",
		"Shingeki no Kyojin 34",
		"Shingeki no Kyojin",
		"Attack on Titan 34",
		"Attack on Titan",
	}, got)

	// Integration test: SearchSmart loads search_aliases from SQLite and executes them in parallel.
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "alias_search.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-m', 'Mangas', ?, 'manga', 'bedetheque', '{Series Title} - T{Issue:00}.{Ext}', ?, ?)`, tmp, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, search_aliases, created_at, updated_at)
		VALUES ('ser-aot', 'rf-m', 'Attaque des Titans', 'L''Attaque des Titans', 'attaque des titans', 'manga', 'bedetheque', 'ended', 'Pika', 2013, 1, '["Shingeki no Kyojin"]', ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-34', 'ser-aot', '34', 34, 'volume', 'Tome 34', '2021-10-13', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)

	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		var resp []map[string]any
		if q == "Shingeki no Kyojin 34" {
			resp = []map[string]any{
				{
					"guid": "snk-34", "title": "Shingeki.no.Kyojin.T34.FRENCH.CBZ",
					"indexer": "YGG", "protocol": "torrent", "downloadUrl": "http://dl/snk34", "seeders": 15, "size": 95000,
				},
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer prowlarr.Close()

	svc := indexer.NewService(db, prowlarr.Client())
	_, err = svc.UpdateProwlarrConfig(ctx, true, prowlarr.URL, "api-key", "7030")
	require.NoError(t, err)

	res, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID:    "ser-aot",
		IssueID:     "iss-34",
		IssueNumber: "34",
		Smart:       true,
	})
	require.NoError(t, err)
	require.Len(t, res.Releases, 1)
	assert.Equal(t, "snk-34", res.Releases[0].GUID)
	assert.Equal(t, "Shingeki no Kyojin 34", res.Releases[0].MatchedQuery)
	assert.True(t, res.Releases[0].MatchesTarget)
}

func TestExtractSeriesPrefix(t *testing.T) {
	cases := []struct {
		title      string
		wantPrefix string
		wantMarker bool
	}{
		{"Marqués - T02 - Tome 2.cbz", "Marqués", true},
		{"Marque.Pages.Disney.Les.Grands.Classiques.T2.Tracy.De.Sousa.2020.FR.[PDF]-NoTag", "Marque.Pages.Disney.Les.Grands.Classiques", true},
		{"[FR] Marqués - T02.cbz", "Marqués", true},
		{"(BD) Les Marqués T02 FR.cbz", "Les Marqués", true},
		{"[Saga] #001 (2012) [EN] [CBZ]", "Saga", true},
		{"[FR] [Saga] #001 (2012) [CBZ]", "Saga", true},
		{"Crusaders.Bec.Carvalho.[INTEGRALE].2019.FR.[PDF]-Folkscanomy", "Crusaders.Bec.Carvalho", true},
		{"Terminus 1 - T01.cbz", "Terminus 1", true},
		{"Chronosquad-6-Chapeaux.melons.et.hordes.de.huns.[PDF]-NOTAG.pdf", "Chronosquad", true},
		{"Saga 067 (2026) (CBZ)", "Saga", true},
		{"Lucky.Luke.Vu.Par.La.Longue.Marche.De.Lucky.Luke.Matthieu.Bonhomme.2026.FR.[CBZ]-NoD", "Lucky.Luke.Vu.Par.La.Longue.Marche.De.Lucky.Luke.Matthieu.Bonhomme", true},
		{"One.Piece.T01-T05.FR.CBZ", "One.Piece", true},
		{"Young.Black.Jack.Pack.T01-T05.FRENCH", "Young.Black.Jack", true},
		{"Gaston (2018) - T23.cbz", "Gaston (2018)", true},
		{"Unrelated Without Any Marker", "Unrelated Without Any Marker", false},
	}

	for _, tc := range cases {
		prefix, hasMarker := indexer.ExtractSeriesPrefix(tc.title)
		assert.Equal(t, tc.wantMarker, hasMarker, "hasMarker mismatch for %q", tc.title)
		assert.Equal(t, tc.wantPrefix, prefix, "prefix mismatch for %q", tc.title)
	}

	// Verify ExtractSeriesPrefixes retains both standalone-number and pre-year prefixes
	// when a series title contains digits and no explicit issue marker is present.
	assert.Equal(t,
		[]string{"Terminus", "Terminus.1.L'Homme.du.desert"},
		indexer.ExtractSeriesPrefixes("Terminus.1.L'Homme.du.desert.2026.FR.CBZ"),
	)
}

func TestSearchSmartDoesNotBoostUnrelatedSeriesRelease(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "unrelated_search.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue:00}.{Ext}', ?, ?)`, tmp, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-marques', 'rf-1', 'Marqués', 'Marqués', 'marqués', 'bd', 'bedetheque', 'continuing', 'Delcourt', 2021, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-2', 'ser-marques', '2', 2, 'volume', 'Tome 2', '2022-03-23', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)

	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"guid": "fake-disney", "title": "Marque.Pages.Disney.Les.Grands.Classiques.T2.Tracy.De.Sousa.2020.FR.[PDF]-NoTag",
				"indexer": "C411", "protocol": "torrent", "downloadUrl": "http://dl/fake", "seeders": 40, "size": 3995801,
			},
			{
				"guid": "real-marques", "title": "Marques.T02.2022.FR.[CBZ]-Good",
				"indexer": "C411", "protocol": "torrent", "downloadUrl": "http://dl/real", "seeders": 5, "size": 150000000,
			},
		})
	}))
	defer prowlarr.Close()

	svc := indexer.NewService(db, prowlarr.Client())
	_, err = svc.UpdateProwlarrConfig(ctx, true, prowlarr.URL, "api-key", "7030")
	require.NoError(t, err)

	res, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID:    "ser-marques",
		IssueID:     "iss-2",
		IssueNumber: "2",
		Smart:       true,
	})
	require.NoError(t, err)
	require.Len(t, res.Releases, 2)

	assert.Equal(t, "real-marques", res.Releases[0].GUID)
	assert.True(t, res.Releases[0].MatchesTarget)
	assert.Equal(t, "exact", res.Releases[0].MatchKind)

	assert.Equal(t, "fake-disney", res.Releases[1].GUID)
	assert.False(t, res.Releases[1].MatchesTarget, "stemmed false positive must not be flagged as MatchesTarget")
	assert.Equal(t, "", res.Releases[1].MatchKind)
}

func TestHasStandaloneIssueNumber(t *testing.T) {
	assert.False(t, indexer.HasStandaloneIssueNumber("Carbone & Silicium (2020) FR CBZ", "Carbone & Silicium"))
	assert.False(t, indexer.HasStandaloneIssueNumber("District 14 (2011) FR CBZ", "District", "District 14"),
		"longer title containing digits must be stripped before shorter prefix")
	assert.True(t, indexer.HasStandaloneIssueNumber("Sol 02 (2020) FR CBZ", "Sol"))
	assert.True(t, indexer.HasStandaloneIssueNumber("Sol 0002 (2020) FR CBZ", "Sol"),
		"zero-padded 4-digit issue number must be distinguished from a publication year")
	assert.False(t, indexer.HasStandaloneIssueNumber("Sol (1999) FR CBZ", "Sol"))
}
