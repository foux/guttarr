package metadata

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMangaDexProviderPingSearchAndGetSeries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/ping":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("pong"))
		case r.URL.Path == "/manga" && r.URL.Query().Get("title") == "One Piece":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{
						"id":   "a1c7c817-4e59-43b7-9365-09675a149a6f",
						"type": "manga",
						"attributes": map[string]any{
							"title": map[string]string{"en": "One Piece"},
							"altTitles": []map[string]string{
								{"fr": "One Piece FR"},
								{"ja": "ワンピース"},
							},
							"description": map[string]string{
								"en": "Gol D. Roger was known as the Pirate King.",
								"fr": "Luffy veut devenir le roi des pirates.",
							},
							"year":       1997,
							"lastVolume": "110",
						},
						"relationships": []map[string]any{
							{
								"id":         "cov-1",
								"type":       "cover_art",
								"attributes": map[string]string{"fileName": "main.jpg"},
							},
						},
					},
				},
			})
		case r.URL.Path == "/manga/a1c7c817-4e59-43b7-9365-09675a149a6f":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"id":   "a1c7c817-4e59-43b7-9365-09675a149a6f",
					"type": "manga",
					"attributes": map[string]any{
						"title":         map[string]string{"en": "One Piece"},
						"altTitles":     []map[string]string{{"fr": "One Piece"}},
						"description":   map[string]string{"en": "English synopsis", "fr": "Synopsis français"},
						"status":        "ongoing",
						"year":          1997,
						"contentRating": "safe",
						"tags": []map[string]any{
							{"attributes": map[string]any{"group": "genre", "name": map[string]string{"en": "Adventure"}}},
							{"attributes": map[string]any{"group": "theme", "name": map[string]string{"en": "Pirates"}}},
						},
					},
					"relationships": []map[string]any{
						{"id": "auth-1", "type": "author", "attributes": map[string]string{"name": "Eiichiro Oda"}},
						{"id": "art-1", "type": "artist", "attributes": map[string]string{"name": "Eiichiro Oda"}},
						{"id": "cov-main", "type": "cover_art", "attributes": map[string]string{"fileName": "main.jpg"}},
					},
				},
			})
		case r.URL.Path == "/cover" && r.URL.Query().Get("manga[]") == "a1c7c817-4e59-43b7-9365-09675a149a6f":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"total": 3,
				"data": []map[string]any{
					{"id": "c1-ja", "attributes": map[string]any{"volume": "1", "fileName": "v1-ja.jpg", "locale": "ja"}},
					{"id": "c1-fr", "attributes": map[string]any{"volume": "1", "fileName": "v1-fr.jpg", "locale": "fr"}},
					{"id": "c2-ja", "attributes": map[string]any{"volume": "2", "fileName": "v2-ja.jpg", "locale": "ja"}},
				},
			})
		case r.URL.Path == "/manga/a1c7c817-4e59-43b7-9365-09675a149a6f/aggregate":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"volumes": map[string]any{
					"1": map[string]any{"volume": "1"},
					"2": map[string]any{"volume": "2"},
					"3": map[string]any{"volume": "3"},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	p := NewMangaDexProvider(srv.Client())
	cfg := ProviderConfig{
		ID:                 "mangadex",
		BaseURL:            srv.URL,
		DefaultLanguageISO: "fr",
	}
	ctx := context.Background()

	// 1. TestConnection
	tr, err := p.TestConnection(ctx, cfg)
	require.NoError(t, err)
	assert.True(t, tr.OK)

	// 2. SearchSeries respects DefaultLanguageISO ("fr")
	results, err := p.SearchSeries(ctx, cfg, "One Piece")
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "One Piece FR", results[0].Title)
	assert.Equal(t, "Luffy veut devenir le roi des pirates.", results[0].Synopsis)
	assert.Equal(t, 1997, results[0].StartYear)
	assert.Equal(t, 110, results[0].IssueCount)
	assert.Equal(t, "manga", results[0].MediaType)
	assert.Contains(t, results[0].CoverURL, "main.jpg.256.jpg")

	// 3. GetSeries merges cover volumes (preferring locale "fr" then "ja") with aggregate-only volume 3
	details, err := p.GetSeries(ctx, cfg, "a1c7c817-4e59-43b7-9365-09675a149a6f")
	require.NoError(t, err)
	assert.Equal(t, "One Piece", details.Title)
	assert.Equal(t, "Synopsis français", details.Synopsis)
	assert.Equal(t, "continuing", details.Status)
	assert.Equal(t, "Adventure", details.Genres)
	assert.Equal(t, "Pirates", details.Tags)
	assert.Equal(t, "Everyone", details.AgeRating)
	require.Len(t, details.Issues, 3)
	assert.Equal(t, "1", details.Issues[0].Number)
	assert.Empty(t, details.Issues[0].ReleaseDate, "MangaDex must not fabricate bookstore release dates")
	assert.Contains(t, details.Issues[0].CoverURL, "v1-fr.jpg", "prefers fr cover when default_language_iso=fr")
	assert.Equal(t, "Eiichiro Oda", details.Issues[0].Writers)
	assert.Equal(t, "2", details.Issues[1].Number)
	assert.Contains(t, details.Issues[1].CoverURL, "v2-ja.jpg")
	assert.Equal(t, "3", details.Issues[2].Number)
	assert.Empty(t, details.Issues[2].CoverURL, "aggregate-only volume has no cover yet")
}

func TestMangaDexAggregateFallbackAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manga/webtoon-1":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{
					"id":   "webtoon-1",
					"type": "manga",
					"attributes": map[string]any{
						"title":  map[string]string{"en": "Solo Leveling"},
						"status": "completed",
					},
				},
			})
		case "/cover":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"total": 0, "data": []any{}})
		case "/manga/webtoon-1/aggregate":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"volumes": map[string]any{
					"none": map[string]any{"volume": "none"},
					"1":    map[string]any{"volume": "1"},
					"2":    map[string]any{"volume": "2"},
				},
			})
		case "/manga":
			w.Header().Set("Retry-After", "30")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	p := NewMangaDexProvider(srv.Client())
	cfg := ProviderConfig{ID: "mangadex", BaseURL: srv.URL, DefaultLanguageISO: "en"}
	ctx := context.Background()

	details, err := p.GetSeries(ctx, cfg, "webtoon-1")
	require.NoError(t, err)
	assert.Equal(t, "ended", details.Status)
	require.Len(t, details.Issues, 2)
	assert.Equal(t, "1", details.Issues[0].Number)
	assert.Equal(t, "2", details.Issues[1].Number)

	// 404 -> ErrSeriesNotFound
	_, err = p.GetSeries(ctx, cfg, "missing-id")
	assert.ErrorIs(t, err, ErrSeriesNotFound)

	// 429 -> RateLimitError
	_, err = p.SearchSeries(ctx, cfg, "Solo")
	var rle *RateLimitError
	require.ErrorAs(t, err, &rle)
	assert.Equal(t, "mangadex", rle.Provider)
	assert.Equal(t, 30*time.Second, rle.RetryAfter)
}
