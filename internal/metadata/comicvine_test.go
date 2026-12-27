package metadata_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/foux/guttarr/internal/metadata"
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
