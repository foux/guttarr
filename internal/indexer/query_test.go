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
					"guid": "g-exact", "title": "Gaston.T23.FRENCH.CBZ",
					"indexer": "YGG", "protocol": "torrent", "downloadUrl": "http://dl/exact", "seeders": 12, "size": 5000,
				},
			}
		case "Gaston Le Retour de Lagaffe":
			resp = []map[string]any{
				// Duplicate of g-exact to verify deduplication.
				{
					"guid": "g-exact", "title": "Gaston.T23.FRENCH.CBZ",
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

func TestSearchSmartStrictSeriesYearTPBAndSoleComicVineOneShot(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "smart_strict.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-us', 'Comics', ?, 'comic', 'comicvine', '{Series Title} #{Issue:000}.{Ext}', ?, ?)`, tmp, now, now)
	require.NoError(t, err)

	// 1. Zatanna (1993) #1 (4-issue miniseries).
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-zatanna-93', 'rf-us', 'Zatanna (1993)', 'Zatanna', 'zatanna', 'comic', 'comicvine', 'ended', 'DC Comics', 1993, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-zat-1', 'ser-zatanna-93', '1', 1, 'issue', 'Issue 1', '1993-07-01', 1, 'wanted', ?, ?),
		       ('iss-zat-2', 'ser-zatanna-93', '2', 2, 'issue', 'Issue 2', '1993-08-01', 1, 'wanted', ?, ?)`, now, now, now, now)
	require.NoError(t, err)

	// 2. Hellboy in Hell (2012-2016) #1 and #10.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-hih', 'rf-us', 'Hellboy in Hell', 'Hellboy in Hell', 'hellboy in hell', 'comic', 'comicvine', 'ended', 'Dark Horse', 2012, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-hih-1', 'ser-hih', '1', 1, 'issue', 'The Descent', '2012-12-05', 1, 'wanted', ?, ?),
		       ('iss-hih-10', 'ser-hih', '10', 10, 'issue', 'For Whom the Bell Tolls', '2016-06-01', 1, 'wanted', ?, ?)`, now, now, now, now)
	require.NoError(t, err)

	// 3. Zatanna – Everyday Magic (Comic Vine one-shot stored as single issue_type='issue' #1).
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-zem', 'rf-us', 'Zatanna - Everyday Magic', 'Zatanna – Everyday Magic', 'zatanna everyday magic', 'comic', 'comicvine', 'ended', 'Vertigo', 2003, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-zem-1', 'ser-zem', '1', 1, 'issue', '', '2003-03-01', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)

	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		var resp []map[string]any
		switch {
		case q == "Zatanna 1" || q == "Zatanna":
			resp = []map[string]any{
				{"guid": "zat-kt", "title": "Knight Terrors – Zatanna #1 (2023)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/1"},
				{"guid": "zat-bdth", "title": "Zatanna – Bring Down The House #1 (2024)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/2"},
				{"guid": "zat-dcko", "title": "DC K.O. – Harley Quinn vs. Zatanna #1 (2025)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/3"},
				{"guid": "zat-2026", "title": "Zatanna #1 (2026)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/4"},
				{"guid": "zat-1993", "title": "Zatanna #1 (1993)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/5"},
			}
		case q == "Hellboy in Hell 1" || q == "Hellboy in Hell 10" || q == "Hellboy in Hell":
			resp = []map[string]any{
				{"guid": "hih-tpb", "title": "Hellboy in Hell Vol. 1 – The Descent (TPB)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/tpb"},
				{"guid": "hih-pack", "title": "Hellboy in Hell #1 – 10 (2012-2016)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/pack"},
			}
		case q == "Zatanna Everyday Magic" || q == "Zatanna Everyday Magic 1":
			resp = []map[string]any{
				{"guid": "zem-2003", "title": "Zatanna – Everyday Magic (2003)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/zem"},
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer prowlarr.Close()

	svc := indexer.NewService(db, prowlarr.Client())
	_, err = svc.UpdateProwlarrConfig(ctx, true, prowlarr.URL, "api-key", "7030")
	require.NoError(t, err)

	// Case 1: Zatanna (1993) #1 -> only Zatanna #1 (1993) is Exact; spin-offs and 2026 reboot are NOT MatchesTarget.
	resZat, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-zatanna-93", IssueID: "iss-zat-1", IssueNumber: "1", Smart: true,
	})
	require.NoError(t, err)
	zatByGUID := make(map[string]indexer.Release, len(resZat.Releases))
	for _, r := range resZat.Releases {
		zatByGUID[r.GUID] = r
	}
	assert.True(t, zatByGUID["zat-1993"].MatchesTarget)
	assert.Equal(t, "exact", zatByGUID["zat-1993"].MatchKind)
	assert.False(t, zatByGUID["zat-kt"].MatchesTarget, "spin-off Knight Terrors – Zatanna must not match")
	assert.False(t, zatByGUID["zat-bdth"].MatchesTarget, "spin-off Zatanna – Bring Down The House must not match")
	assert.False(t, zatByGUID["zat-dcko"].MatchesTarget, "crossover DC K.O. – Harley Quinn vs. Zatanna must not match")
	assert.False(t, zatByGUID["zat-2026"].MatchesTarget, "2026 reboot must not match 1993 Zatanna #1")

	// Case 2: Hellboy in Hell #1 -> TPB Vol. 1 must NOT match as exact; #1-10 pack matches as pack.
	resHIH, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-hih", IssueID: "iss-hih-1", IssueNumber: "1", Smart: true,
	})
	require.NoError(t, err)
	hihByGUID := make(map[string]indexer.Release, len(resHIH.Releases))
	for _, r := range resHIH.Releases {
		hihByGUID[r.GUID] = r
	}
	assert.False(t, hihByGUID["hih-tpb"].MatchesTarget, "TPB collected edition must not match single issue #1")
	assert.True(t, hihByGUID["hih-pack"].MatchesTarget)
	assert.Equal(t, "pack", hihByGUID["hih-pack"].MatchKind)

	// Case 2b: Hellboy in Hell #10 (2016) -> pack (2012-2016) must STILL match as pack!
	resHIH10, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-hih", IssueID: "iss-hih-10", IssueNumber: "10", Smart: true,
	})
	require.NoError(t, err)
	var pack10 indexer.Release
	for _, r := range resHIH10.Releases {
		if r.GUID == "hih-pack" {
			pack10 = r
		}
	}
	assert.True(t, pack10.MatchesTarget, "2012-2016 pack must still cover issue #10 released in 2016")
	assert.Equal(t, "pack", pack10.MatchKind)

	// Case 3: Zatanna – Everyday Magic (Comic Vine sole issue #1) -> numberless release matches as exact!
	resZEM, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-zem", IssueID: "iss-zem-1", IssueNumber: "1", Smart: true,
	})
	require.NoError(t, err)
	require.Len(t, resZEM.Releases, 1)
	assert.True(t, resZEM.Releases[0].MatchesTarget, "numberless Comic Vine one-shot release must match sole issue #1")
	assert.Equal(t, "exact", resZEM.Releases[0].MatchKind)
}

func TestSearchSmartYearInTitleMetronOmnibusCoveredPackBoundsAndFreeSearch(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "smart_edge.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-us', 'Comics', ?, 'comic', 'comicvine', '{Series Title} #{Issue:000}.{Ext}', ?, ?)`, tmp, now, now)
	require.NoError(t, err)

	// 1. Spider-Man 2099 (year embedded in series title!) #1 (2015).
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-sm2099', 'rf-us', 'Spider-Man 2099', 'Spider-Man 2099', 'spider-man 2099', 'comic', 'comicvine', 'ended', 'Marvel', 2015, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-sm2099-1', 'ser-sm2099', '1', 1, 'issue', 'Issue 1', '2015-10-01', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)

	// 2. Metron omnibus stored with issue_type='omnibus' and numeric number='1'.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-bat-hc', 'rf-us', 'Batman', 'Batman', 'batman', 'comic', 'metron', 'continuing', 'DC Comics', 2024, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-bat-omni1', 'ser-bat-hc', '1', 1, 'omnibus', 'Volume 1', '2024-05-01', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)

	// 3. Long-running series with #1 (2012), #2 (2013), #10 (2020) for pack covered-issue bounds check.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-span', 'rf-us', 'SpanSeries', 'SpanSeries', 'spanseries', 'comic', 'comicvine', 'continuing', 'Image', 2012, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-sp-1', 'ser-span', '1', 1, 'issue', 'One', '2012-03-01', 1, 'wanted', ?, ?),
		       ('iss-sp-2', 'ser-span', '2', 2, 'issue', 'Two', '2013-03-01', 1, 'wanted', ?, ?),
		       ('iss-sp-10', 'ser-span', '10', 10, 'issue', 'Ten', '2020-03-01', 1, 'wanted', ?, ?)`, now, now, now, now, now, now)
	require.NoError(t, err)

	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		var resp []map[string]any
		switch {
		case q == "Spider-Man 2099 1" || q == "Spider-Man 2099":
			resp = []map[string]any{
				{"guid": "sm-2015", "title": "Spider-Man 2099 #1 (2015)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/sm"},
			}
		case q == "Batman 1" || q == "Batman":
			resp = []map[string]any{
				{"guid": "bat-hc1", "title": "Batman Vol. 1 (HC) (2024)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/hc"},
			}
		case q == "SpanSeries 1" || q == "SpanSeries":
			resp = []map[string]any{
				{"guid": "span-bad-pack", "title": "SpanSeries #1-2 (2020)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/spbad"},
				{"guid": "span-good-pack", "title": "SpanSeries #1-2 (2012-2013)", "indexer": "GetComics", "protocol": "ddl", "downloadUrl": "http://dl/spgood"},
			}
		case q == "Blacksad HS1":
			resp = []map[string]any{
				{"guid": "bs-hs1", "title": "Blacksad HS1 (2020) FR CBZ", "indexer": "YGG", "protocol": "torrent", "downloadUrl": "http://dl/hs1"},
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer prowlarr.Close()

	svc := indexer.NewService(db, prowlarr.Client())
	_, err = svc.UpdateProwlarrConfig(ctx, true, prowlarr.URL, "api-key", "7030")
	require.NoError(t, err)

	// 1. Spider-Man 2099 #1 (2015) must match as exact (2099 in title must not trigger year mismatch).
	resSM, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-sm2099", IssueID: "iss-sm2099-1", IssueNumber: "1", Smart: true,
	})
	require.NoError(t, err)
	require.Len(t, resSM.Releases, 1)
	assert.True(t, resSM.Releases[0].MatchesTarget)
	assert.Equal(t, "exact", resSM.Releases[0].MatchKind)

	// 2. Metron omnibus with numeric number "1" matches "Batman Vol. 1 (HC) (2024)".
	resBat, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-bat-hc", IssueID: "iss-bat-omni1", IssueNumber: "1", Smart: true,
	})
	require.NoError(t, err)
	require.Len(t, resBat.Releases, 1)
	assert.True(t, resBat.Releases[0].MatchesTarget)
	assert.Equal(t, "exact", resBat.Releases[0].MatchKind)

	// 3. Pack bounds computed from covered issues (#1-#2 = 2012-2013), NOT series-wide (#10 = 2020).
	resSpan, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-span", IssueID: "iss-sp-1", IssueNumber: "1", Smart: true,
	})
	require.NoError(t, err)
	spanByGUID := make(map[string]indexer.Release, len(resSpan.Releases))
	for _, r := range resSpan.Releases {
		spanByGUID[r.GUID] = r
	}
	assert.True(t, spanByGUID["span-good-pack"].MatchesTarget)
	assert.Equal(t, "pack", spanByGUID["span-good-pack"].MatchKind)
	assert.False(t, spanByGUID["span-bad-pack"].MatchesTarget, "2020 pack for 2012-2013 issues must not match even though #10 is 2020")

	// 4. Free-text SearchReleases with target "HS1" (no IssueID) retains target match flag.
	freeRels, err := svc.SearchReleases(ctx, "Blacksad HS1", "HS1")
	require.NoError(t, err)
	require.Len(t, freeRels, 1)
	assert.True(t, freeRels[0].MatchesTarget, "SearchReleases without IssueID must keep matching HS1")
	assert.Equal(t, "exact", freeRels[0].MatchKind)
}

func TestSearchSmartRanksBySeriesEffectiveLanguage(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "lang_rank.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, created_at, updated_at)
		VALUES ('rf-1', 'Comics', '/tmp/comics', 'comic', 'comicvine', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)

	// Series 1: Comic Vine series inheriting 'en' from metadata_providers.default_language_iso.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, start_year, language_iso, monitored, created_at, updated_at)
		VALUES ('ser-ab', 'rf-1', 'Absolute Batman', 'Absolute Batman', 'absolute batman', 'comic', 'comicvine', 2024, '', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES
			('iss-ab-1', 'ser-ab', '1', 1, 'issue', 'The Zoo', '2024-10-09', 1, 'wanted', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			('iss-ab-11', 'ser-ab', '11', 11, 'issue', '', '2025-08-01', 1, 'wanted', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)

	// Series 2: Explicit French override (language_iso = 'fr').
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, start_year, language_iso, monitored, created_at, updated_at)
		VALUES ('ser-fr', 'rf-1', 'Lanfeust', 'Lanfeust', 'lanfeust', 'bd', 'bedetheque', 1994, 'fr', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-fr-1', 'ser-fr', '1', 1, 'volume', '', '1994-09-01', 1, 'wanted', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)

	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		var resp []map[string]any
		switch {
		case q == "Absolute Batman 1" || q == "Absolute Batman":
			resp = []map[string]any{
				{"guid": "ab-fr-cbz", "title": "Absolute.Batman.T01.2024.FRENCH.CBZ", "indexer": "ABNormal", "protocol": "torrent", "seeders": 10, "downloadUrl": "http://dl/fr"},
				{"guid": "ab-fr-unknown", "title": "Absolute Batman T01 (2024) FRENCH", "indexer": "DirectFR", "protocol": "ddl", "seeders": 0, "downloadUrl": "http://dl/fr-unk"},
				{"guid": "ab-untagged-cbz", "title": "Absolute Batman #1 (2024).cbz", "indexer": "Nzb.su", "protocol": "usenet", "seeders": 0, "downloadUrl": "http://dl/untag"},
				{"guid": "ab-multi-cbz", "title": "Absolute Batman #1 (2024) MULTI CBZ", "indexer": "YGG", "protocol": "torrent", "seeders": 5, "downloadUrl": "http://dl/multi"},
				{"guid": "ab-en-cbz", "title": "Absolute Batman #1 (2024) ENGLISH CBZ", "indexer": "Nzb.su", "protocol": "usenet", "seeders": 0, "downloadUrl": "http://dl/en-cbz"},
				{"guid": "ab-en-other", "title": "Absolute Batman #11 (2025) ENGLISH CBZ", "indexer": "Nzb.su", "protocol": "usenet", "seeders": 50, "downloadUrl": "http://dl/en-other"},
			}
		case q == "Lanfeust 1" || q == "Lanfeust":
			resp = []map[string]any{
				{"guid": "lf-en-cbz", "title": "Lanfeust #1 (1994) ENGLISH CBZ", "indexer": "TrackerEN", "protocol": "torrent", "seeders": 20, "downloadUrl": "http://dl/lf-en"},
				{"guid": "lf-fr-cbz", "title": "Lanfeust T01 (1994) FRENCH CBZ", "indexer": "TrackerFR", "protocol": "torrent", "seeders": 5, "downloadUrl": "http://dl/lf-fr"},
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer prowlarr.Close()

	var gcServer *httptest.Server
	gcServer = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		if r.URL.Query().Get("s") == "Absolute Batman 1" {
			_, _ = w.Write([]byte(`<html><body>
				<article id="post-414655" class="post">
					<h1 class="post-title"><a href="` + gcServer.URL + `/dc/absolute-batman-1-2024/">Absolute Batman #1 (2024)</a></h1>
					<p class="post-excerpt">Size : 53 MB</p>
				</article>
			</body></html>`))
			return
		}
		_, _ = w.Write([]byte(`<html><body></body></html>`))
	}))
	defer gcServer.Close()

	svc := indexer.NewService(db, prowlarr.Client())
	svc.SetAllowPrivateGetComicsForTest(true)
	_, err = svc.UpdateProwlarrConfig(ctx, true, prowlarr.URL, "api-key", "7030")
	require.NoError(t, err)
	_, err = svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled: true, BaseURL: gcServer.URL, MaxConcurrent: 1, MaxRetries: 3,
	})
	require.NoError(t, err)

	// 1. On EN Comic Vine series (passing only IssueID to verify fallback series meta load too):
	resEN, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		IssueID: "iss-ab-1", IssueNumber: "1", Smart: true,
	})
	require.NoError(t, err)
	require.Len(t, resEN.Releases, 7, "all languages must remain visible in interactive search")

	order := make([]string, len(resEN.Releases))
	for i, r := range resEN.Releases {
		order[i] = r.GUID
	}
	assert.Equal(t, []string{
		"ab-en-cbz",        // EN CBZ exact (305)
		"ab-multi-cbz",     // MULTI CBZ exact (280)
		"getcomics:414655", // EN GetComics unknown-format exact (265) -> beats FR CBZ!
		"ab-untagged-cbz",  // Untagged CBZ exact (255)
		"ab-fr-cbz",        // FR CBZ exact (205) -> mismatched, still above Other
		"ab-fr-unknown",    // FR unknown exact (165) -> mismatched, still above EN CBZ Other!
		"ab-en-other",      // EN CBZ Other (105)
	}, order)

	// 2. On FR series, French CBZ outranks English CBZ even with fewer seeders.
	resFR, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-fr", IssueID: "iss-fr-1", IssueNumber: "1", Smart: true,
	})
	require.NoError(t, err)
	require.Len(t, resFR.Releases, 2)
	assert.Equal(t, "lf-fr-cbz", resFR.Releases[0].GUID)
	assert.Equal(t, "lf-en-cbz", resFR.Releases[1].GUID)
}

func TestSearchSmartZeroPaddedUsenetAndMiniseriesArcSubtitles(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "zero_padded.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, created_at, updated_at)
		VALUES ('rf-us', 'Comics', '/tmp/comics', 'comic', 'comicvine', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)

	// 1. Zatanna (1993) miniseries with Comic Vine issue titles "Come Together, Part 1..4".
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, publisher, start_year, language_iso, monitored, created_at, updated_at)
		VALUES ('ser-zat93', 'rf-us', 'Zatanna (1993)', 'Zatanna', 'zatanna', 'comic', 'comicvine', 'DC Comics', 1993, '', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES
			('iss-zat93-1', 'ser-zat93', '1', 1, 'issue', 'Come Together, Part 1', '1993-07-01', 1, 'wanted', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			('iss-zat93-2', 'ser-zat93', '2', 2, 'issue', 'Come Together, Part 2', '1993-08-01', 1, 'wanted', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)

	// 2. Absolute Batman (2024) with issue #11 (2025).
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, publisher, start_year, language_iso, monitored, created_at, updated_at)
		VALUES ('ser-ab24', 'rf-us', 'Absolute Batman', 'Absolute Batman', 'absolute batman', 'comic', 'comicvine', 'DC Comics', 2024, '', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
		       ('ser-jb007', 'rf-us', 'James Bond 007', 'James Bond 007', 'james bond 007', 'comic', 'comicvine', 'Dynamite', 2018, '', 1, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES
			('iss-ab24-1', 'ser-ab24', '1', 1, 'issue', 'The Zoo', '2024-10-09', 1, 'wanted', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			('iss-ab24-11', 'ser-ab24', '11', 11, 'issue', '', '2025-08-13', 1, 'wanted', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP),
			('iss-jb007-7', 'ser-jb007', '7', 7, 'issue', '', '2019-05-01', 1, 'wanted', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)

	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		var resp []map[string]any
		switch {
		case q == "Zatanna 1" || q == "Zatanna Come Together Part 1" || q == "Zatanna":
			resp = []map[string]any{
				{"guid": "zat-ct-001", "title": "Zatanna.-.Come.Together.001.(1993).cbz-xpost", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/zat-ct-1"},
				{"guid": "zat-2025-001", "title": "Zatanna.001.(2025).(Digital).(PyrateDownUnder).cbz-xpost", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/zat-25-1"},
				{"guid": "zat-spec-001", "title": "Zatanna.Special.001.(1987).(Digital).(Shadowcat-Empire).cbz-xpost", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/zat-sp-1"},
				{"guid": "zat-bc-001", "title": "Black.Canary.and.Zatanna.-.Bloodspell.001.cbz-xpost", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/zat-bc-1"},
				{"guid": "zat-ripper", "title": "Zatanna.&.The.Ripper.v04.(TPB).(2024).(Pyrate-DCP).cbz-xpost", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/zat-rip"},
			}
		case q == "Absolute Batman 11" || q == "Absolute Batman":
			resp = []map[string]any{
				{"guid": "ab-011", "title": "Absolute.Batman.011.(2025).(Digital).(Shan-Empire).cbz-xpost", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/ab-11"},
				{"guid": "ab-010", "title": "Absolute.Batman.010.(2025).(Digital).(Shan-Empire).cbz-xpost", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/ab-10"},
			}
		case q == "James Bond 007 7" || q == "James Bond 007":
			resp = []map[string]any{
				{"guid": "jb-bare", "title": "James Bond 007.cbz", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/jb-bare"},
				{"guid": "jb-003", "title": "James Bond 007 003.cbz", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/jb-3"},
				{"guid": "jb-007", "title": "James Bond 007 007 (2019).cbz", "indexer": "Nzb.su", "protocol": "usenet", "downloadUrl": "http://dl/jb-7"},
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer prowlarr.Close()

	svc := indexer.NewService(db, prowlarr.Client())
	_, err = svc.UpdateProwlarrConfig(ctx, true, prowlarr.URL, "api-key", "7030")
	require.NoError(t, err)

	// 1. Zatanna (1993) #1 -> ONLY Zatanna.-.Come.Together.001.(1993).cbz-xpost is Exact #1!
	resZat, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-zat93", IssueID: "iss-zat93-1", IssueNumber: "1", Smart: true,
	})
	require.NoError(t, err)
	zatByGUID := make(map[string]indexer.Release, len(resZat.Releases))
	for _, r := range resZat.Releases {
		zatByGUID[r.GUID] = r
	}
	assert.Equal(t, "zat-ct-001", resZat.Releases[0].GUID, "Zatanna.-.Come.Together.001.(1993) must rank #1")
	assert.True(t, zatByGUID["zat-ct-001"].MatchesTarget)
	assert.Equal(t, "exact", zatByGUID["zat-ct-001"].MatchKind)
	assert.Equal(t, "1", zatByGUID["zat-ct-001"].Parsed.IssueNumber)
	assert.False(t, zatByGUID["zat-2025-001"].MatchesTarget, "2025 reboot must not match 1993 miniseries")
	assert.False(t, zatByGUID["zat-spec-001"].MatchesTarget, "1987 special must not match 1993 miniseries")
	assert.False(t, zatByGUID["zat-bc-001"].MatchesTarget, "crossover Bloodspell must not match Zatanna")
	assert.False(t, zatByGUID["zat-ripper"].MatchesTarget, "TPB spin-off must not match Zatanna")

	// 2. Absolute Batman #11 -> Absolute.Batman.011.(2025)... is Exact #11; 010 is Other.
	resAB, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-ab24", IssueID: "iss-ab24-11", IssueNumber: "11", Smart: true,
	})
	require.NoError(t, err)
	require.Len(t, resAB.Releases, 2)
	assert.Equal(t, "ab-011", resAB.Releases[0].GUID)
	assert.True(t, resAB.Releases[0].MatchesTarget)
	assert.Equal(t, "exact", resAB.Releases[0].MatchKind)
	assert.Equal(t, "11", resAB.Releases[0].Parsed.IssueNumber)
	assert.Equal(t, "ab-010", resAB.Releases[1].GUID)
	assert.False(t, resAB.Releases[1].MatchesTarget)
	assert.Equal(t, "10", resAB.Releases[1].Parsed.IssueNumber)

	// 3. Series title with embedded zero-padded token ("James Bond 007"): bare title and issue #3
	//    must NOT match issue #7; only "James Bond 007 007 (2019).cbz" matches #7.
	resJB, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-jb007", IssueID: "iss-jb007-7", IssueNumber: "7", Smart: true,
	})
	require.NoError(t, err)
	jbByGUID := make(map[string]indexer.Release, len(resJB.Releases))
	for _, r := range resJB.Releases {
		jbByGUID[r.GUID] = r
	}
	assert.False(t, jbByGUID["jb-bare"].MatchesTarget, "bare series title James Bond 007.cbz must not match #7")
	assert.Equal(t, "", jbByGUID["jb-bare"].Parsed.IssueNumber)
	assert.False(t, jbByGUID["jb-003"].MatchesTarget, "James Bond 007 003.cbz must not match #7")
	assert.Equal(t, "3", jbByGUID["jb-003"].Parsed.IssueNumber)
	assert.True(t, jbByGUID["jb-007"].MatchesTarget)
	assert.Equal(t, "exact", jbByGUID["jb-007"].MatchKind)
	assert.Equal(t, "7", jbByGUID["jb-007"].Parsed.IssueNumber)
}

func TestExtractSeriesPrefixUnbracketedCategoryLanguagePrefixes(t *testing.T) {
	// Issue #138: unbracketed leading category/language prefixes (eMule/scene/Usenet).
	marquesTitle := "Comics.FR.-.Marqués - 02 (Delcourt) [Digital-2924] (RIP-Club - Prof.X).cbr"
	pMarques := indexer.ParseReleaseTitle(marquesTitle)
	assert.Equal(t, "2", pMarques.IssueNumber)
	assert.Equal(t, "cbr", pMarques.Format)
	assert.Equal(t, "FR", pMarques.Language)
	assert.Equal(t, 0, pMarques.Year)
	assert.True(t, indexer.MatchesSeriesPrefixStrict(marquesTitle, []string{"Marqués"}, "Delcourt", nil, nil))

	positiveCases := []struct {
		title      string
		wantPrefix string
		series     string
	}{
		{marquesTitle, "Marqués", "Marqués"},
		{"BD.FR.-.Astérix - T01 - Astérix le Gaulois.cbr", "Astérix", "Astérix"},
		{"Manga.FR.-.One Piece - T01.cbz", "One Piece", "One Piece"},
		{"Mangas.FR.-.Naruto - T01.cbz", "Naruto", "Naruto"},
		{"BD FR - Astérix - T01.cbz", "Astérix", "Astérix"},
		{"BD Fr - Astérix - 32 - Astérix Et La Rentrée Gauloise (v1).cbr", "Astérix", "Astérix"},
		{"Comics FR - Marqués - 02.cbr", "Marqués", "Marqués"},
		{"Manga FR - Berserk - Vol. 01.cbz", "Berserk", "Berserk"},
		{"Comics EN - Saga #001 (2012).cbz", "Saga", "Saga"},
		{"Comics.FR.Marqués.T02.cbz", "Marqués", "Marqués"},
		{"BD.FR.Astérix.T01.cbz", "Astérix", "Astérix"},
		{"FR - Marqués - 02.cbr", "Marqués", "Marqués"},
		{"FR.-.Marqués.T02.cbr", "Marqués", "Marqués"},
		{"FR : Marqués - T02.cbr", "Marqués", "Marqués"},
		{"EN - Saga #001 (2012).cbz", "Saga", "Saga"},
		{"FRENCH - Astérix - T01.cbz", "Astérix", "Astérix"},
		{"MULTI - Tintin - T01.cbz", "Tintin", "Tintin"},
		{"BD - Astérix - T01.cbz", "Astérix", "Astérix"},
		{"BD.-.Astérix - T01.cbz", "Astérix", "Astérix"},
		{"Comics.-.100 Bullets - 001 (1999).cbz", "100 Bullets", "100 Bullets"},
		{"Comics.FR.-.[Saga] #001 (2012).cbz", "Saga", "Saga"},
		{"[eMule] Comics.FR.-.Marqués - 02.cbr", "Marqués", "Marqués"},
		{"FR - BD - Astérix - T01.cbz", "Astérix", "Astérix"},
		{"FR.BD.-.Astérix - T01.cbz", "Astérix", "Astérix"},
	}

	for _, tc := range positiveCases {
		prefix, hasMarker := indexer.ExtractSeriesPrefix(tc.title)
		assert.True(t, hasMarker, "expected marker for %q", tc.title)
		assert.Equal(t, tc.wantPrefix, prefix, "prefix mismatch for %q", tc.title)
		assert.True(t, indexer.MatchesSeriesPrefixStrict(tc.title, []string{tc.series}, "", nil, nil),
			"MatchesSeriesPrefixStrict must match %q for series %q", tc.title, tc.series)
	}

	// Negative cases: genuine series titles starting with Comics, BD, Manga, or titlecase words
	// like "It", "En", "De" must NEVER be accidentally truncated.
	negativeCases := []struct {
		title      string
		wantPrefix string
		series     string
	}{
		{"Comics Journal #001 (1976).cbz", "Comics Journal", "Comics Journal"},
		{"Comics.Journal.001.(1976).cbz", "Comics.Journal", "Comics Journal"},
		{"Comics Buyer's Guide #010.cbz", "Comics Buyer's Guide", "Comics Buyer's Guide"},
		{"BD Chic - T01.cbz", "BD Chic", "BD Chic"},
		{"BD.Chic.T01.cbz", "BD.Chic", "BD Chic"},
		{"BD.de.voyage.T01.cbz", "BD.de.voyage", "BD de voyage"},
		{"BD en bulles - T01.cbz", "BD en bulles", "BD en bulles"},
		{"Manga Classics - T01.cbz", "Manga Classics", "Manga Classics"},
		{"BD - T01.cbz", "BD", "BD"},
		{"BD - 01.cbz", "BD", "BD"},
		{"Comics - #001 (2020).cbz", "Comics", "Comics"},
		{"Comics - 01 (2020).cbz", "Comics", "Comics"},
		{"It - Chapter One #01.cbz", "It - Chapter One", "It - Chapter One"},
		{"En - Direct #01.cbz", "En - Direct", "En - Direct"},
		{"De - Profundis - T01.cbz", "De - Profundis", "De - Profundis"},
	}

	for _, tc := range negativeCases {
		prefix, _ := indexer.ExtractSeriesPrefix(tc.title)
		assert.Equal(t, tc.wantPrefix, prefix, "unexpected stripping for %q", tc.title)
		assert.True(t, indexer.MatchesSeriesPrefixStrict(tc.title, []string{tc.series}, "", nil, nil),
			"series %q must still match %q", tc.series, tc.title)
	}

	// Ensure a series genuinely titled "Comics - The Anthology" still matches even when bare "Comics -" is present.
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Comics - The Anthology - T01.cbz", []string{"Comics - The Anthology"}, "", nil, nil))
}

func TestSearchSmartIssues137And138EndToEnd(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "issues_137_138.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-bd', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue:00}.{Ext}', ?, ?)`, tmp, now, now)
	require.NoError(t, err)

	// Series 1: Astérix (#1 and #32) for Issue #137.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-asterix', 'rf-bd', 'Astérix', 'Astérix', 'asterix', 'bd', 'bedetheque', 'continuing', 'Albert René', 1961, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-ast-1', 'ser-asterix', '1', 1, 'volume', 'Astérix le Gaulois', '1961-07-01', 1, 'wanted', ?, ?),
		       ('iss-ast-32', 'ser-asterix', '32', 32, 'volume', 'Astérix et la rentrée gauloise', '2003-08-27', 1, 'wanted', ?, ?)`, now, now, now, now)
	require.NoError(t, err)

	// Series 2: Marqués (#2) for Issue #138.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-marques-138', 'rf-bd', 'Marqués', 'Marqués', 'marques', 'bd', 'bedetheque', 'continuing', 'Delcourt', 2021, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-marq-2', 'ser-marques-138', '2', 2, 'volume', 'Tome 2', '2022-03-23', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)

	prowlarr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		var resp []map[string]any
		switch {
		case q == "Astérix 1" || q == "Astérix 32" || q == "Astérix":
			resp = []map[string]any{
				{
					"guid": "ast-32-v1", "title": "[BD Fr] Astérix - 32 - Astérix Et La Rentrée Gauloise (v1).cbr",
					"indexer": "eMule (aMule)", "protocol": "ed2k", "downloadUrl": "ed2k://|file|asterix32.cbr|100|AA|/",
				},
			}
		case q == "Marqués 2" || q == "Marqués":
			resp = []map[string]any{
				{
					"guid": "marq-02-unbracketed", "title": "Comics.FR.-.Marqués - 02 (Delcourt) [Digital-2924] (RIP-Club - Prof.X).cbr",
					"indexer": "eMule (aMule)", "protocol": "ed2k", "downloadUrl": "ed2k://|file|marques02.cbr|100|BB|/",
				},
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer prowlarr.Close()

	svc := indexer.NewService(db, prowlarr.Client())
	_, err = svc.UpdateProwlarrConfig(ctx, true, prowlarr.URL, "api-key", "7030")
	require.NoError(t, err)

	// Issue #137: Searching Astérix #1 must NOT match #32 (v1).
	resAst1, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-asterix", IssueID: "iss-ast-1", IssueNumber: "1", Smart: true,
	})
	require.NoError(t, err)
	require.Len(t, resAst1.Releases, 1)
	assert.False(t, resAst1.Releases[0].MatchesTarget, "(v1) must not falsely match Astérix #1")
	assert.Equal(t, "32", resAst1.Releases[0].Parsed.IssueNumber)

	// Issue #137: Searching Astérix #32 MUST match #32 (v1) as Exact #32!
	resAst32, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-asterix", IssueID: "iss-ast-32", IssueNumber: "32", Smart: true,
	})
	require.NoError(t, err)
	require.Len(t, resAst32.Releases, 1)
	assert.True(t, resAst32.Releases[0].MatchesTarget)
	assert.Equal(t, "exact", resAst32.Releases[0].MatchKind)
	assert.Equal(t, "32", resAst32.Releases[0].Parsed.IssueNumber)

	// Issue #138: Searching Marqués #2 MUST match Comics.FR.-.Marqués - 02 as Exact #2!
	resMarq2, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-marques-138", IssueID: "iss-marq-2", IssueNumber: "2", Smart: true,
	})
	require.NoError(t, err)
	require.Len(t, resMarq2.Releases, 1)
	assert.True(t, resMarq2.Releases[0].MatchesTarget)
	assert.Equal(t, "exact", resMarq2.Releases[0].MatchKind)
	assert.Equal(t, "2", resMarq2.Releases[0].Parsed.IssueNumber)
}
