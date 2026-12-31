package metadata_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBedethequeOneShotDetectionAndTitleCleaning(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/serie-70690-BD-___10000.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<section class="bdt-ah bdt-ah--serie">
				<div class="bdt-ah-top">
					<h1>
						<span class="bdt-ah-type">One shot :</span>
						<a href="https://www.bedetheque.com/serie-70690-BD-Carbone-Silicium.html">Carbone &amp; Silicium</a>
					</h1>
				</div>
				<div class="bdt-ah-by">
					<span class="bdt-sh-genres"><a class="bdt-tag bdt-sh-genre">Science-fiction</a></span>
					· <b class="bdt-sh-parution">One shot</b>
					· 2020
				</div>
			</section>
			<article class="bdt-edition bdt-edition--detail" id="ed-400760">
				<h3><a itemprop="url" href="https://www.bedetheque.com/BD-Carbone-Silicium-400760.html"><span itemprop="name"><span class="bdt-numa"></span>Carbone &amp; Silicium</span></a></h3>
				<span class="bdt-badge">EO</span>
				<dl class="bdt-sheet">
					<dt>Scénario</dt><dd><a href="/auteur-1.html">Bablet, Mathieu</a></dd>
					<dt>Éditeur</dt><dd><span itemprop="publisher">Ankama Éditions</span></dd>
					<dt>Parution</dt><dd><meta itemprop="datePublished" content="2020-08-28" />08/2020</dd>
				</dl>
			</article>
			<article class="bdt-edition bdt-edition--detail" id="ed-400999">
				<h3><a itemprop="url" href="https://www.bedetheque.com/BD-Carbone-Silicium-Roman-400999.html"><span itemprop="name">Roman. Carbone &amp; Silicium</span></a></h3>
			</article>
		</body></html>`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewBedethequeProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "bedetheque", Enabled: true, BaseURL: srv.URL}

	details, err := provider.GetSeries(context.Background(), cfg, "70690")
	require.NoError(t, err)

	assert.Equal(t, "Carbone & Silicium", details.Title, "One shot : prefix must be stripped from series title")
	assert.Equal(t, "ended", details.Status, "One-shot series should be marked as ended")
	assert.Equal(t, 2020, details.StartYear)
	require.Len(t, details.Issues, 2)

	assert.Equal(t, "oneshot", details.Issues[0].IssueType)
	assert.Equal(t, "Carbone & Silicium", details.Issues[0].Title)
	assert.Equal(t, "1", details.Issues[0].Number)
	assert.Equal(t, "2020-08-28", details.Issues[0].ReleaseDate)
	assert.Equal(t, "Mathieu Bablet", details.Issues[0].Writers)

	assert.Equal(t, "special", details.Issues[1].IssueType, "non-volume extras like Roman must remain special")
}

func TestMangaDexOneShotDetection(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/manga/os-uuid", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"data": {
				"id": "os-uuid",
				"attributes": {
					"title": {"en": "Look Back"},
					"description": {"en": "A poignant one-shot."},
					"status": "ongoing",
					"year": 2021,
					"contentRating": "safe",
					"tags": [
						{"attributes": {"name": {"en": "Oneshot"}, "group": "format"}},
						{"attributes": {"name": {"en": "Drama"}, "group": "genre"}}
					]
				},
				"relationships": [
					{"type": "author", "attributes": {"name": "Tatsuki Fujimoto"}}
				]
			}
		}`))
	})
	mux.HandleFunc("/cover", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"total": 1,
			"data": [
				{"id": "c1", "attributes": {"volume": "1", "fileName": "cover.jpg", "locale": "en"}}
			]
		}`))
	})
	mux.HandleFunc("/manga/os-uuid/aggregate", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"volumes": {"1": {"volume": "1", "count": 1}}}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewMangaDexProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "mangadex", Enabled: true, BaseURL: srv.URL, DefaultLanguageISO: "en"}

	details, err := provider.GetSeries(context.Background(), cfg, "os-uuid")
	require.NoError(t, err)

	assert.Equal(t, "Look Back", details.Title)
	assert.Equal(t, "ended", details.Status)
	require.Len(t, details.Issues, 1)
	assert.Equal(t, "oneshot", details.Issues[0].IssueType)
}

func TestMangaDexOneShotWithoutVolumesSynthesizesIssue(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/manga/os-novol", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"data": {
				"id": "os-novol",
				"attributes": {
					"title": {"en": "Goodbye, Eri"},
					"description": {"en": "Standalone one-shot."},
					"status": "completed",
					"year": 2022,
					"contentRating": "safe",
					"tags": [
						{"attributes": {"name": {"en": "Oneshot"}, "group": "format"}}
					]
				},
				"relationships": [
					{"type": "author", "attributes": {"name": "Tatsuki Fujimoto"}}
				]
			}
		}`))
	})
	mux.HandleFunc("/cover", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"total": 0, "data": []}`))
	})
	mux.HandleFunc("/manga/os-novol/aggregate", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"volumes": {"none": {"volume": "none", "count": 1}}}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewMangaDexProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "mangadex", Enabled: true, BaseURL: srv.URL, DefaultLanguageISO: "en"}

	details, err := provider.GetSeries(context.Background(), cfg, "os-novol")
	require.NoError(t, err)
	assert.Equal(t, "ended", details.Status)
	require.Len(t, details.Issues, 1)
	assert.Equal(t, "oneshot", details.Issues[0].IssueType)
	assert.Equal(t, "Goodbye, Eri", details.Issues[0].Title)
}

func TestMetronOneShotStatusEnded(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/series/555/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"id": 555,
			"name": "Batman: The Killing Joke",
			"year_began": 1988,
			"series_type": {"name": "One-Shot"},
			"publisher": {"name": "DC Comics"}
		}`))
	})
	mux.HandleFunc("/issue/", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"next": null,
			"results": [
				{"id": 9001, "number": "1", "name": "The Killing Joke", "cover_date": "1988-03-01"}
			]
		}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewMetronProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "metron", Enabled: true, BaseURL: srv.URL, Username: "u", APIKey: "p"}

	details, err := provider.GetSeries(context.Background(), cfg, "555")
	require.NoError(t, err)

	assert.Equal(t, "ended", details.Status)
	require.Len(t, details.Issues, 1)
	assert.Equal(t, "oneshot", details.Issues[0].IssueType)
}
