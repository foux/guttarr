package metadata_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/foux/guttarr/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBedethequeSearchAndGetSeries(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/search/tout", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<ul class="search-list">
				<li><a href="https://www.bedetheque.com/serie-2753-BD-Blacksad.html">Blacksad</a></li>
				<li><a href="/serie-12-BD-Thorgal.html">Thorgal</a></li>
			</ul>
		</body></html>`))
	})
	mux.HandleFunc("/serie-2753-BD-_.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<h1>Blacksad</h1>
			<div class="serie-info">Série en cours</div>
			<p class="serie-synopsis">Un détective félin dans l'Amérique des années 50.</p>
			<ul class="liste-albums">
				<li>
					<a class="titre" href="/BD-Blacksad-Tome-1-album-1001.html">1. Quelque part entre les ombres</a>
					<img data-original="/media/Couvertures/blacksad1.jpg" />
					<span>Dépôt légal : 11/2000</span>
					<span>ISBN : 978-2-205-04965-7</span>
				</li>
				<li>
					<a class="titre" href="/BD-Blacksad-HS1-album-1002.html">HS1. L'Histoire des aquarelles</a>
					<img src="/media/Couvertures/blacksad_hs1.jpg" />
					<span>Dépôt légal : 11/2005</span>
				</li>
				<li>
					<a class="titre" href="/BD-Blacksad-INT-album-1003.html">INT. L'Intégrale</a>
				</li>
			</ul>
		</body></html>`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewBedethequeProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "bedetheque", Enabled: true, BaseURL: srv.URL}

	// Test connectivity.
	res, err := provider.TestConnection(context.Background(), cfg)
	require.NoError(t, err)
	assert.True(t, res.OK)

	// Test search.
	matches, err := provider.SearchSeries(context.Background(), cfg, "Blacksad")
	require.NoError(t, err)
	require.Len(t, matches, 2)
	assert.Equal(t, "2753", matches[0].ExternalID)
	assert.Equal(t, "Blacksad", matches[0].Title)

	// Test series details + album classification (volume, special, omnibus).
	details, err := provider.GetSeries(context.Background(), cfg, "2753")
	require.NoError(t, err)
	assert.Equal(t, "Blacksad", details.Title)
	assert.Equal(t, "continuing", details.Status)
	assert.Equal(t, 2000, details.StartYear)
	assert.Contains(t, details.Synopsis, "détective")
	require.Len(t, details.Issues, 3)

	assert.Equal(t, "volume", details.Issues[0].IssueType)
	assert.Equal(t, "1", details.Issues[0].Number)
	assert.Equal(t, "978-2-205-04965-7", details.Issues[0].ISBN)

	assert.Equal(t, "special", details.Issues[1].IssueType)
	assert.Equal(t, "HS1", details.Issues[1].Number)

	assert.Equal(t, "omnibus", details.Issues[2].IssueType)
	assert.Equal(t, "INT", details.Issues[2].Number)
}
