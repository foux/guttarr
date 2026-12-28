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
	mux.HandleFunc("/bandes_dessinees_A.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<ul>
				<li><a href="https://www.bedetheque.com/serie-186-BD-Alix.html"><span class="bdt-liste-libelle"><b>Alix</b></span></a></li>
				<li><a href="/serie-74-BD-Asterix.html"><span class="bdt-liste-libelle"><b>Astérix</b></span></a></li>
				<li><a href="/serie-187-BD-Alix-Senator.html"><span class="bdt-liste-libelle"><b>Alix Senator</b></span></a></li>
			</ul>
		</body></html>`))
	})
	mux.HandleFunc("/serie-186-BD-___10000.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<section class="bdt-ah bdt-ah--serie">
				<h1><span class="bdt-ah-type">Série :</span><a href="/serie-186-BD-Alix.html">Alix</a></h1>
				<div class="bdt-ah-by">· <b class="bdt-sh-parution">Série en cours</b> · 1956-2026</div>
			</section>
			<a class="bdt-img bdt-ecov"><img src="/media/Couvertures/alix1.jpg" /></a>
			<a itemprop="url" href="https://www.bedetheque.com/BD-Alix-Tome-1-Alix-l-intrepide-27141.html"><span itemprop="name">1<span class="bdt-numa"></span>. Alix l'intrépide</span></a>
			<dl class="bdt-sheet bdt-sheet--compact">
				<dd><span itemprop="author">Jacques Martin</span></dd>
				<dd><meta itemprop="datePublished" content="1956-01-01" /></dd>
				<dd><span itemprop="publisher">Casterman</span></dd>
				<dd><span itemprop="isbn">2203312017</span></dd>
			</dl>
			<a itemprop="url" href="https://www.bedetheque.com/BD-Alix-Tome-2-Le-sphinx-d-or-27142.html"><span itemprop="name">2<span class="bdt-numa">'</span>. Le sphinx d'or</span></a>
			<a itemprop="url" href="https://www.bedetheque.com/BD-Alix-HS1-Guide-27143.html"><span itemprop="name">HS1<span class="bdt-numa"></span>. Hors-série</span></a>
			<a itemprop="url" href="https://www.bedetheque.com/BD-Alix-Rom01-27144.html"><span itemprop="name">Rom01<span class="bdt-numa"></span>. Alix l'intrépide</span></a>
			<a itemprop="url" href="https://www.bedetheque.com/BD-Alix-HS2007-27145.html"><span itemprop="name">HS2007 TL<span class="bdt-numa"></span>. Les Expéditions d'Alix</span></a>
			<a itemprop="url" href="https://www.bedetheque.com/BD-Alix-INT-27146.html"><span itemprop="name">INT en Cof<span class="bdt-numa"></span>. Les Premières Aventures</span></a>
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

	// Test accent-insensitive search ("Asterix" matches "Astérix") & ranking ("Alix" before "Alix Senator").
	alixMatches, err := provider.SearchSeries(context.Background(), cfg, "Alix")
	require.NoError(t, err)
	require.Len(t, alixMatches, 2)
	assert.Equal(t, "186", alixMatches[0].ExternalID)
	assert.Equal(t, "Alix", alixMatches[0].Title)

	asterixMatches, err := provider.SearchSeries(context.Background(), cfg, "Asterix")
	require.NoError(t, err)
	require.Len(t, asterixMatches, 1)
	assert.Equal(t, "Astérix", asterixMatches[0].Title)

	// Test modern bdt-* series page parsing.
	details, err := provider.GetSeries(context.Background(), cfg, "186")
	require.NoError(t, err)
	assert.Equal(t, "Alix", details.Title)
	assert.Equal(t, "continuing", details.Status)
	assert.Equal(t, 1956, details.StartYear)
	require.Len(t, details.Issues, 6)

	assert.Equal(t, "volume", details.Issues[0].IssueType)
	assert.Equal(t, "1", details.Issues[0].Number)
	assert.Equal(t, "Alix l'intrépide", details.Issues[0].Title)
	assert.Equal(t, "1956-01-01", details.Issues[0].ReleaseDate)
	assert.Equal(t, "2203312017", details.Issues[0].ISBN)
	assert.Equal(t, "Jacques Martin", details.Issues[0].Writers)
	assert.Equal(t, "Casterman", details.Publisher)

	assert.Equal(t, "volume", details.Issues[1].IssueType)
	assert.Equal(t, "2", details.Issues[1].Number)

	// Verify specials (HS1, Rom01, HS2007 TL) and omnibus (INT en Cof) are classified outside main volumes.
	byNum := map[string]string{}
	for _, iss := range details.Issues {
		byNum[iss.Number] = iss.IssueType
	}
	assert.Equal(t, "special", byNum["HS1"])
	assert.Equal(t, "special", byNum["Rom01"])
	assert.Equal(t, "special", byNum["HS2007 TL"])
	assert.Equal(t, "omnibus", byNum["INT en Cof"])
}

func TestBedethequeEnrichedComicInfoMetadata(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/serie-1805-BD-___10000.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<section class="bdt-ah bdt-ah--serie">
				<h1><span class="bdt-ah-type">Série :</span><a href="/serie-1805-BD-Aldebaran.html">Aldébaran</a></h1>
				<div class="bdt-ah-by">· <b class="bdt-sh-parution">Série finie</b> · 1994-1998</div>
				<dl class="bdt-sheet">
					<dt>Genre</dt><dd>Science-Fiction, Aventure</dd>
					<dt>Collection</dt><dd>Les Mondes d'Aldébaran</dd>
					<dt>Public</dt><dd>Tous publics</dd>
					<dt>Origine</dt><dd>Europe</dd>
					<dt>Langue</dt><dd>Français</dd>
					<dt>Cycle</dt><dd>Les Mondes d'Aldébaran</dd>
				</dl>
				<span itemprop="ratingValue">4,3</span>
				<p class="serie-synopsis">Sur la planète Aldébaran-4, une colonie humaine affronte la Mantrisse.</p>
			</section>

			<article class="bdt-album">
				<a itemprop="url" href="https://www.bedetheque.com/BD-Aldebaran-Tome-1-La-catastrophe-27141.html"><span itemprop="name">1<span class="bdt-numa"></span>. La catastrophe</span></a>
				<dl class="bdt-sheet bdt-sheet--compact">
					<dt>Scénario</dt><dd><span itemprop="author">Leo</span></dd>
					<dt>Dessin</dt><dd><span itemprop="illustrator">Leo</span></dd>
					<dt>Encrage</dt><dd>Jean Dupont</dd>
					<dt>Couleurs</dt><dd>Leo, Scarlett</dd>
					<dt>Lettrage</dt><dd>Marc Lettre</dd>
					<dt>Couverture</dt><dd>Leo</dd>
					<dt>Direction</dt><dd>Dargaud Editorial</dd>
					<dt>Traduction</dt><dd>Claire Trad</dd>
					<dt>Dépot légal</dt><dd><meta itemprop="datePublished" content="1994-11-07" /></dd>
					<dt>Editeur</dt><dd><span itemprop="publisher">Dargaud</span></dd>
					<dt>Collection</dt><dd>Les Mondes d'Aldébaran</dd>
					<dt>Cycle</dt><dd>Cycle d'Aldébaran</dd>
					<dt>ISBN</dt><dd><span itemprop="isbn">2205042718</span></dd>
				</dl>
				<span itemprop="ratingValue">4.5</span>
				<p class="bdt-album-synopsis">Marc et Kim survivent à la destruction de leur village côtier.</p>
			</article>

			<article class="bdt-album">
				<a itemprop="url" href="/BD-Aldebaran-Tome-2-La-blonde-27142.html"><span itemprop="name">2<span class="bdt-numa"></span>. La blonde</span></a>
				<dl class="bdt-sheet bdt-sheet--compact">
					<dt>Scénario</dt><dd><span itemprop="author">Leo</span></dd>
					<dt>Couleurs</dt><dd>&lt;Quadrichromie&gt;</dd>
					<dt>Public</dt><dd>Ado-adulte</dd>
				</dl>
			</article>
		</body></html>`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewBedethequeProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "bedetheque", Enabled: true, BaseURL: srv.URL}

	details, err := provider.GetSeries(context.Background(), cfg, "1805")
	require.NoError(t, err)
	assert.Equal(t, "Aldébaran", details.Title)
	assert.Equal(t, "ended", details.Status)
	assert.Equal(t, "fr", details.LanguageISO)
	assert.Equal(t, "Science-Fiction, Aventure", details.Genres)
	assert.Equal(t, "Les Mondes d'Aldébaran", details.Imprint)
	assert.Equal(t, "Everyone", details.AgeRating)
	assert.Equal(t, "Europe", details.Tags)
	assert.Equal(t, "Les Mondes d'Aldébaran", details.SeriesGroup)
	assert.InDelta(t, 4.3, details.CommunityRating, 0.001)
	assert.Contains(t, details.Synopsis, "Mantrisse")

	require.Len(t, details.Issues, 2)
	iss1 := details.Issues[0]
	assert.Equal(t, "https://www.bedetheque.com/BD-Aldebaran-Tome-1-La-catastrophe-27141.html", iss1.ExternalURL)
	assert.Equal(t, "Marc et Kim survivent à la destruction de leur village côtier.", iss1.Summary)
	assert.Equal(t, "Leo", iss1.Writers)
	assert.Equal(t, "Leo", iss1.Artists)
	assert.Equal(t, "Jean Dupont", iss1.Inkers)
	assert.Equal(t, "Leo, Scarlett", iss1.Colorists)
	assert.Equal(t, "Marc Lettre", iss1.Letterers)
	assert.Equal(t, "Leo", iss1.CoverArtists)
	assert.Equal(t, "Dargaud Editorial", iss1.Editors)
	assert.Equal(t, "Claire Trad", iss1.Translators)
	assert.Equal(t, "Les Mondes d'Aldébaran", iss1.Imprint)
	assert.Equal(t, "Cycle d'Aldébaran", iss1.StoryArc)
	assert.InDelta(t, 4.5, iss1.CommunityRating, 0.001)

	iss2 := details.Issues[1]
	assert.Equal(t, srv.URL+"/BD-Aldebaran-Tome-2-La-blonde-27142.html", iss2.ExternalURL)
	assert.Empty(t, iss2.Colorists, "placeholder <Quadrichromie> should be ignored")
	assert.Equal(t, "Teen", iss2.AgeRating)
}
