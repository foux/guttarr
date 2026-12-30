package metadata_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestComicVineSearchAndGetSeries(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/types/", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "secret-cv-key", r.URL.Query().Get("api_key"))
		_ = json.NewEncoder(w).Encode(map[string]any{"status_code": 1, "error": "OK"})
	})
	mux.HandleFunc("/search/", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "volume", r.URL.Query().Get("resources"))
		assert.Equal(t, "Saga", r.URL.Query().Get("query"))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status_code": 1,
			"error":       "OK",
			"results": []map[string]any{
				{
					"id":              49154,
					"name":            "Saga",
					"start_year":      "2012",
					"count_of_issues": 66,
					"deck":            "An epic space opera.",
					"site_detail_url": "https://comicvine.gamespot.com/saga/4050-49154/",
					"publisher":       map[string]any{"name": "Image Comics"},
					"image":           map[string]any{"medium_url": "https://img.example/saga.jpg"},
				},
			},
		})
	})
	mux.HandleFunc("/volume/4050-49154/", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status_code": 1,
			"error":       "OK",
			"results": map[string]any{
				"id":              49154,
				"name":            "Saga",
				"start_year":      "2012",
				"deck":            "An epic space opera.",
				"site_detail_url": "https://comicvine.gamespot.com/saga/4050-49154/",
				"publisher":       map[string]any{"name": "Image Comics"},
				"image":           map[string]any{"medium_url": "https://img.example/saga.jpg"},
			},
		})
	})
	mux.HandleFunc("/issues/", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status_code": 1,
			"error":       "OK",
			"results": []map[string]any{
				{"id": 324191, "issue_number": "1", "name": "Chapter One", "cover_date": "2012-03-14"},
				{"id": 330001, "issue_number": "2", "name": "Chapter Two", "cover_date": "2012-04-11"},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewComicVineProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "comicvine", Enabled: true, BaseURL: srv.URL, APIKey: "secret-cv-key"}

	res, err := provider.TestConnection(context.Background(), cfg)
	require.NoError(t, err)
	assert.True(t, res.OK)

	matches, err := provider.SearchSeries(context.Background(), cfg, "Saga")
	require.NoError(t, err)
	require.Len(t, matches, 1)
	assert.Equal(t, "49154", matches[0].ExternalID)
	assert.Equal(t, "Image Comics", matches[0].Publisher)

	details, err := provider.GetSeries(context.Background(), cfg, "49154")
	require.NoError(t, err)
	assert.Equal(t, "Saga", details.Title)
	assert.Equal(t, 2012, details.StartYear)
	require.Len(t, details.Issues, 2)
	assert.Equal(t, "1", details.Issues[0].Number)
	assert.Equal(t, "Chapter One", details.Issues[0].Title)
}

func TestComicVineEnrichedMetadataAndGetIssue(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/volume/4050-49154/", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status_code": 1,
			"error":       "OK",
			"results": map[string]any{
				"id":              49154,
				"name":            "Saga",
				"start_year":      "2012",
				"deck":            "",
				"description":     "<p>An <b>epic</b> space opera about two star-crossed soldiers.</p>",
				"site_detail_url": "https://comicvine.gamespot.com/saga/4050-49154/",
				"publisher":       map[string]any{"name": "Image Comics"},
				"image":           map[string]any{"medium_url": "https://img.example/saga.jpg"},
				"concepts": []map[string]any{
					{"name": "Space Opera"},
					{"name": "Creator-Owned"},
				},
			},
		})
	})
	mux.HandleFunc("/issues/", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status_code":             1,
			"error":                   "OK",
			"number_of_total_results": 1,
			"results": []map[string]any{
				{
					"id":              324191,
					"issue_number":    "1",
					"name":            "Chapter One",
					"cover_date":      "2012-03-14",
					"site_detail_url": "https://comicvine.gamespot.com/saga-1-chapter-one/4000-324191/",
					"deck":            "Alana and Marko welcome Hazel.",
					"description":     "<p>Full HTML description</p>",
				},
			},
		})
	})
	mux.HandleFunc("/issue/4000-324191/", func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.URL.Query().Get("field_list"), "person_credits")
		assert.Contains(t, r.URL.Query().Get("field_list"), "character_credits")
		assert.Contains(t, r.URL.Query().Get("field_list"), "story_arc_credits")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status_code": 1,
			"error":       "OK",
			"results": map[string]any{
				"id":              324191,
				"issue_number":    "1",
				"name":            "Chapter One",
				"cover_date":      "2012-03-14",
				"site_detail_url": "https://comicvine.gamespot.com/saga-1-chapter-one/4000-324191/",
				"description":     "<p>Alana and Marko flee Cleave with newborn Hazel.</p>",
				"person_credits": []map[string]any{
					{"name": "Brian K. Vaughan", "role": "writer"},
					{"name": "Fiona Staples", "role": "penciler, inker, colorist, cover"},
					{"name": "Fonografiks", "role": "letterer"},
					{"name": "Eric Stephenson", "role": "editor"},
					{"name": "Marie Trad", "role": "translator"},
				},
				"character_credits": []map[string]any{
					{"name": "Alana"},
					{"name": "Marko"},
					{"name": "Hazel"},
				},
				"team_credits": []map[string]any{
					{"name": "Landfall Coalition"},
					{"name": "Wreath High Command"},
				},
				"location_credits": []map[string]any{
					{"name": "Cleave"},
					{"name": "Landfall"},
				},
				"story_arc_credits": []map[string]any{
					{"name": "Saga Book One"},
				},
				"concept_credits": []map[string]any{
					{"name": "Space Opera"},
					{"name": "First Issue"},
				},
			},
		})
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewComicVineProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "comicvine", Enabled: true, BaseURL: srv.URL, APIKey: "secret-cv-key"}

	details, err := provider.GetSeries(context.Background(), cfg, "49154")
	require.NoError(t, err)
	assert.Equal(t, "en", details.LanguageISO)
	assert.Equal(t, "An epic space opera about two star-crossed soldiers.", details.Synopsis)
	assert.Equal(t, "Space Opera, Creator-Owned", details.Tags)
	require.Len(t, details.Issues, 1)
	assert.Equal(t, "https://comicvine.gamespot.com/saga-1-chapter-one/4000-324191/", details.Issues[0].ExternalURL)
	assert.Equal(t, "Alana and Marko welcome Hazel.", details.Issues[0].Summary)

	enriched, err := provider.GetIssue(context.Background(), cfg, "324191")
	require.NoError(t, err)
	assert.Equal(t, "https://comicvine.gamespot.com/saga-1-chapter-one/4000-324191/", enriched.ExternalURL)
	assert.Equal(t, "Alana and Marko flee Cleave with newborn Hazel.", enriched.Summary)
	assert.Equal(t, "Brian K. Vaughan", enriched.Writers)
	assert.Equal(t, "Fiona Staples", enriched.Artists)
	assert.Equal(t, "Fiona Staples", enriched.Inkers)
	assert.Equal(t, "Fiona Staples", enriched.Colorists)
	assert.Equal(t, "Fonografiks", enriched.Letterers)
	assert.Equal(t, "Fiona Staples", enriched.CoverArtists)
	assert.Equal(t, "Eric Stephenson", enriched.Editors)
	assert.Equal(t, "Marie Trad", enriched.Translators)
	assert.Equal(t, "Alana, Marko, Hazel", enriched.Characters)
	assert.Equal(t, "Landfall Coalition, Wreath High Command", enriched.Teams)
	assert.Equal(t, "Cleave, Landfall", enriched.Locations)
	assert.Equal(t, "Saga Book One", enriched.StoryArc)
	assert.Equal(t, "Space Opera, First Issue", enriched.Tags)
}
