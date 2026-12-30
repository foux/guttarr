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

func TestMetronProviderSearchSeriesGetSeriesAndGetIssue(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "metron-user" || pass != "metron-pass" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.URL.Path == "/publisher/":
			_ = json.NewEncoder(w).Encode(map[string]any{"count": 10, "results": []any{}})
		case r.URL.Path == "/series/" && r.URL.Query().Get("name") == "Saga":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 1,
				"results": []map[string]any{
					{
						"id":           402,
						"series":       "Saga (2012)",
						"year_began":   2012,
						"issue_count":  72,
						"publisher":    map[string]any{"id": 4, "name": "Image Comics"},
						"resource_url": "https://metron.cloud/series/saga-2012/",
					},
				},
			})
		case r.URL.Path == "/series/402/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           402,
				"name":         "Saga",
				"year_began":   2012,
				"year_end":     nil,
				"desc":         "An epic space opera.",
				"publisher":    map[string]any{"id": 4, "name": "Image Comics"},
				"imprint":      map[string]any{"id": 9, "name": "Shadowline"},
				"series_type":  map[string]any{"id": 1, "name": "Ongoing Series"},
				"genres":       []map[string]any{{"id": 1, "name": "Sci-Fi"}, {"id": 2, "name": "Fantasy"}},
				"resource_url": "https://metron.cloud/series/saga-2012/",
			})
		case r.URL.Path == "/issue/" && r.URL.Query().Get("series_id") == "402":
			page := r.URL.Query().Get("page")
			if page == "" || page == "1" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"count": 2,
					"next":  srv.URL + "/issue/?series_id=402&page=2",
					"results": []map[string]any{
						{
							"id":           1001,
							"number":       "1",
							"name":         []string{"Chapter One"},
							"cover_date":   "2012-03-01",
							"store_date":   "2012-03-14",
							"image":        "https://static.metron.cloud/media/issue/saga-1.jpg",
							"resource_url": "https://metron.cloud/issue/saga-2012-1/",
						},
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"count": 2,
				"next":  nil,
				"results": []map[string]any{
					{
						"id":           1002,
						"number":       "2",
						"name":         []string{"Chapter Two"},
						"cover_date":   "2012-04-01",
						"store_date":   "",
						"image":        "https://static.metron.cloud/media/issue/saga-2.jpg",
						"resource_url": "https://metron.cloud/issue/saga-2012-2/",
					},
				},
			})
		case r.URL.Path == "/issue/1001/":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           1001,
				"number":       "1",
				"name":         []string{"Chapter One", "Epilogue"},
				"desc":         "Marko and Alana flee across Cleave.",
				"cover_date":   "2012-03-01",
				"store_date":   "2012-03-14",
				"isbn":         "9781607066019",
				"image":        "https://static.metron.cloud/media/issue/saga-1.jpg",
				"resource_url": "https://metron.cloud/issue/saga-2012-1/",
				"rating":       map[string]any{"id": 4, "name": "Mature"},
				"arcs":         []map[string]any{{"id": 10, "name": "Volume One"}},
				"characters":   []map[string]any{{"id": 1, "name": "Alana"}, {"id": 2, "name": "Marko"}},
				"teams":        []map[string]any{{"id": 5, "name": "The Will's Crew"}},
				"credits": []map[string]any{
					{"creator": "Brian K. Vaughan", "role": []map[string]any{{"id": 1, "name": "Writer"}}},
					{"creator": "Fiona Staples", "role": []map[string]any{{"id": 2, "name": "Artist"}, {"id": 3, "name": "Cover"}}},
					{"creator": "Fonografiks", "role": []map[string]any{{"id": 4, "name": "Letterer"}}},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	p := NewMetronProvider(srv.Client())
	cfg := ProviderConfig{
		ID:       "metron",
		BaseURL:  srv.URL,
		Username: "metron-user",
		APIKey:   "metron-pass",
	}
	ctx := context.Background()

	// 1. TestConnection
	tr, err := p.TestConnection(ctx, cfg)
	require.NoError(t, err)
	assert.True(t, tr.OK)

	// 2. SearchSeries
	results, err := p.SearchSeries(ctx, cfg, "Saga")
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "402", results[0].ExternalID)
	assert.Equal(t, "Saga (2012)", results[0].Title)
	assert.Equal(t, "Image Comics", results[0].Publisher)
	assert.Equal(t, 2012, results[0].StartYear)
	assert.Equal(t, 72, results[0].IssueCount)

	// 3. GetSeries (paginated + fallback cover + store_date/cover_date)
	series, err := p.GetSeries(ctx, cfg, "402")
	require.NoError(t, err)
	assert.Equal(t, "Saga", series.Title)
	assert.Equal(t, "Image Comics", series.Publisher)
	assert.Equal(t, "Shadowline", series.Imprint)
	assert.Equal(t, "continuing", series.Status)
	assert.Equal(t, "Sci-Fi, Fantasy", series.Genres)
	assert.Equal(t, "https://static.metron.cloud/media/issue/saga-1.jpg", series.CoverURL)
	require.Len(t, series.Issues, 2)
	assert.Equal(t, "2012-03-14", series.Issues[0].ReleaseDate, "prefers store_date when present")
	assert.Equal(t, "2012-04-01", series.Issues[1].ReleaseDate, "falls back to cover_date when store_date empty")
	assert.Equal(t, "Chapter One", series.Issues[0].Title)

	// 4. GetIssue (IssueDetailProvider)
	iss, err := p.GetIssue(ctx, cfg, "1001")
	require.NoError(t, err)
	assert.Equal(t, "Chapter One; Epilogue", iss.Title)
	assert.Equal(t, "Marko and Alana flee across Cleave.", iss.Summary)
	assert.Equal(t, "9781607066019", iss.ISBN)
	assert.Equal(t, "Mature", iss.AgeRating)
	assert.Equal(t, "Volume One", iss.StoryArc)
	assert.Equal(t, "Alana, Marko", iss.Characters)
	assert.Equal(t, "The Will's Crew", iss.Teams)
	assert.Equal(t, "Brian K. Vaughan", iss.Writers)
	assert.Equal(t, "Fiona Staples", iss.Artists)
	assert.Equal(t, "Fiona Staples", iss.CoverArtists)
	assert.Equal(t, "Fonografiks", iss.Letterers)
}

func TestMetronProviderAuthAndRateLimitErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/series/" {
			w.Header().Set("Retry-After", "45")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	p := NewMetronProvider(srv.Client())
	ctx := context.Background()

	// Missing credentials
	_, err := p.TestConnection(ctx, ProviderConfig{ID: "metron", BaseURL: srv.URL})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "username and password are required")

	// Unauthorized
	_, err = p.TestConnection(ctx, ProviderConfig{ID: "metron", BaseURL: srv.URL, Username: "u", APIKey: "bad"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "authentication failed")

	// Rate limited -> RateLimitError
	_, err = p.SearchSeries(ctx, ProviderConfig{ID: "metron", BaseURL: srv.URL, Username: "u", APIKey: "ok"}, "Batman")
	var rle *RateLimitError
	require.ErrorAs(t, err, &rle)
	assert.Equal(t, "metron", rle.Provider)
	assert.Equal(t, 45*time.Second, rle.RetryAfter)

	// Rejects non-loopback HTTP URLs to prevent leaking Basic credentials in cleartext
	_, err = p.TestConnection(ctx, ProviderConfig{ID: "metron", BaseURL: "http://metron.cloud/api", Username: "u", APIKey: "ok"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "require HTTPS")

	// Hardcover classification
	assert.Equal(t, "omnibus", classifyMetronIssueType("Hardcover", "1"))
	assert.Equal(t, "omnibus", classifyMetronIssueType("Trade Paperback", "1"))
	assert.Equal(t, "oneshot", classifyMetronIssueType("One-Shot", "1"))
	assert.Equal(t, "special", classifyMetronIssueType("Ongoing Series", "Annual 1"))
}
