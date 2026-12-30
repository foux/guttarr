package metadata_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/guttarr/guttarr/internal/metadata"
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
					<dt>Couleurs</dt><dd><a href="/auteur-1.html">Leo</a></dd>
					<dt></dt><dd><a href="/auteur-2.html">Scarlett</a></dd>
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

func TestBedethequeRealModernMarkupAndGetIssue(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/serie-186-BD-___10000.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<section class="bdt-ah bdt-ah--serie">
				<h1><span class="bdt-ah-type">Série :</span><a href="https://www.bedetheque.com/serie-186-BD-Alix.html">Alix</a></h1>
				<div class="bdt-ah-by">
					<span class="bdt-sh-genres">
						<a class="bdt-tag bdt-sh-genre" href="/search/albums?RechStyle=Histoire">Histoire</a>
					</span>
					· <b class="bdt-sh-parution">Série en cours </b> · 1956-2026
				</div>
				<div class="bdt-ah-meta">
					<ul class="bdt-ah-pastilles">
						<li title="Nombre de tomes de la série">45 tomes</li>
						<li title="Origine de la série">Franco-Belge</li>
						<li title="Langue de parution">Français</li>
					</ul>
				</div>
			</section>
			<section class="bdt bdt-dense bdt-sh-pres">
				<div class="bdt-sh-pres-texte">
					<div class="bdt-sh-meta">
						<a class="bdt-tag" href="/search/albums?RechMotCle=Antiquite">Antiquité</a>
						<a class="bdt-tag" href="/search/albums?RechMotCle=Rome">Rome</a>
						<a href="#" class="bdt-tag bdt-tag--ajout">Mot clé</a>
					</div>
					<p class="bdt-sh-resume">Personnage de l'antiquité créé par J. Martin en 1948.</p>
				</div>
			</section>
			<article class="bdt-edition bdt-edition--detail">
				<a itemprop="url" href="https://www.bedetheque.com/BD-Alix-Tome-1-Alix-l-intrepide-27141.html"><span itemprop="name">1<span class="bdt-numa"></span>. Alix l'intrépide</span></a>
				<dl class="bdt-sheet bdt-sheet--compact">
					<dt>Évaluation</dt>
					<dd class="bdt-sh-eval">
						<ul class="unit-rating"><li class="current-rating">Currently 3.98/10</li></ul>
						<p class="message">Note: <strong>4.0</strong>/5 (102 votes)</p>
					</dd>
					<dt>Scénario</dt>
					<dd><a href="/auteur-105.html"><span itemprop="author">Martin, Jacques</span></a></dd>
					<dt>Dessin</dt>
					<dd><a href="/auteur-105.html"><span itemprop="illustrator">Martin, Jacques</span></a></dd>
					<dt>Couleurs</dt>
					<dd><a href="/auteur-999.html"><span itemprop="illustrator">Wesel, Bruno</span></a></dd>
					<dt>Dépôt légal</dt>
					<dd>01/1956 <meta itemprop="datePublished" content="1956-01-01"></dd>
					<dt>Éditeur</dt>
					<dd><span itemprop="publisher">Lombard</span></dd>
					<dt>Collection</dt>
					<dd><a href="/search">Collection du Lombard</a></dd>
				</dl>
			</article>
		</body></html>`))
	})
	mux.HandleFunc("/BD-_-27141.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><head>
			<link rel="canonical" href="https://www.bedetheque.com/BD-Alix-Tome-1-Alix-l-intrepide-27141.html" />
		</head><body>
			<div class="bdt-ah-resume-bloc">
				<p class="bdt-ah-resume" id="p-serie"><span itemprop="description">53 av. J.-C., Alix est un jeune esclave dans les ruines de Khorsabad.</span></p>
			</div>
		</body></html>`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewBedethequeProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "bedetheque", Enabled: true, BaseURL: srv.URL}

	details, err := provider.GetSeries(context.Background(), cfg, "186")
	require.NoError(t, err)
	assert.Equal(t, "Histoire", details.Genres)
	assert.Equal(t, "Franco-Belge, Antiquité, Rome", details.Tags)
	assert.Equal(t, "fr", details.LanguageISO)
	assert.Equal(t, "Personnage de l'antiquité créé par J. Martin en 1948.", details.Synopsis)
	assert.InDelta(t, 4.0, details.CommunityRating, 0.001)
	require.Len(t, details.Issues, 1)
	assert.Equal(t, "Jacques Martin", details.Issues[0].Writers)
	assert.Equal(t, "Jacques Martin", details.Issues[0].Artists, "Colorist with itemprop=illustrator must not pollute Artists")
	assert.Equal(t, "Bruno Wesel", details.Issues[0].Colorists)
	assert.Equal(t, "Collection du Lombard", details.Issues[0].Imprint)
	assert.InDelta(t, 4.0, details.Issues[0].CommunityRating, 0.001)

	issDetail, err := provider.GetIssue(context.Background(), cfg, "27141")
	require.NoError(t, err)
	assert.Equal(t, "53 av. J.-C., Alix est un jeune esclave dans les ruines de Khorsabad.", issDetail.Summary)
	assert.Equal(t, "https://www.bedetheque.com/BD-Alix-Tome-1-Alix-l-intrepide-27141.html", issDetail.ExternalURL)
}

func TestBedethequeSkipsPendingEditionsDeduplicatesAndSanitizesNullDate(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/serie-9-BD-___10000.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<section class="bdt-ah bdt-ah--serie">
				<h1><span class="bdt-ah-type">Série :</span><a href="/serie-9-BD-Spirou-et-Fantasio.html">Spirou et Fantasio</a></h1>
				<div class="bdt-ah-by">· <b class="bdt-sh-parution">Série en cours</b> · 1950-2026</div>
			</section>
			<article class="bdt-edition bdt-edition--detail" id="ed-18736" itemscope itemtype="https://schema.org/Book">
				<div class="bdt-edition-head">
					<h3><a itemprop="url" href="https://www.bedetheque.com/BD-Spirou-et-Fantasio-Tome-7-Le-dictateur-et-le-champignon-18736.html"><span itemprop="name">7<span class="bdt-numa"></span>. Le dictateur et le champignon</span></a></h3>
					<span class="bdt-badge">EO</span>
				</div>
				<dl class="bdt-sheet bdt-sheet--compact">
					<dt>Scénario</dt><dd><span itemprop="author">Franquin, André</span></dd>
					<dt>Dessin</dt><dd><span itemprop="illustrator">Franquin, André</span></dd>
					<dt>Dépôt légal</dt><dd>01/1956 <meta itemprop="datePublished" content="1956-01-01"></dd>
					<dt>Éditeur</dt><dd><span itemprop="publisher">Dupuis</span></dd>
				</dl>
			</article>
			<article class="bdt-edition bdt-edition--detail is-attente" id="ed-550414" itemscope itemtype="https://schema.org/Book">
				<div class="bdt-edition-head">
					<h3><a itemprop="url" href="https://www.bedetheque.com/BD-Spirou-et-Fantasio-Tome-7-Le-Dictacteur-et-le-Champignon-550414.html"><span itemprop="name">7<span class="bdt-numa"></span>. Le Dictacteur et le Champignon</span></a></h3>
					<span class="bdt-badge bdt-badge--attente">En attente de validation</span>
				</div>
				<dl class="bdt-sheet bdt-sheet--compact">
					<dt>Scénario</dt><dd><span itemprop="author">Franquin, André</span></dd>
					<dt>Dessin</dt><dd><span itemprop="illustrator">Greg</span></dd>
					<dt>Dépôt légal</dt><dd>01/1962 <meta itemprop="datePublished" content="2026-12-02"></dd>
				</dl>
			</article>
			<article class="bdt-edition bdt-edition--detail" id="ed-32825-reprint" itemscope itemtype="https://schema.org/Book">
				<div class="bdt-edition-head">
					<h3><a itemprop="url" href="https://www.bedetheque.com/BD-Spirou-et-Fantasio-Tome-8-La-mauvaise-tete-reprint-99999.html"><span itemprop="name">8<span class="bdt-numa"></span>. La mauvaise tête (Réédition)</span></a></h3>
				</div>
				<dl class="bdt-sheet bdt-sheet--compact">
					<dt>Dépôt légal</dt><dd>01/1980 <meta itemprop="datePublished" content="1980-01-01"></dd>
				</dl>
			</article>
			<article class="bdt-edition bdt-edition--detail" id="ed-32825" itemscope itemtype="https://schema.org/Book">
				<div class="bdt-edition-head">
					<h3><a itemprop="url" href="https://www.bedetheque.com/BD-Spirou-et-Fantasio-Tome-8-La-mauvaise-tete-32825.html"><span itemprop="name">8<span class="bdt-numa"></span>. La mauvaise tête</span></a></h3>
					<span class="bdt-badge">EO</span>
				</div>
				<dl class="bdt-sheet bdt-sheet--compact">
					<dt>Dépôt légal</dt><dd>01/1956 <meta itemprop="datePublished" content="1956-01-01"></dd>
				</dl>
			</article>
			<article class="bdt-edition bdt-edition--detail" id="ed-32556" itemscope itemtype="https://schema.org/Book">
				<div class="bdt-edition-head">
					<h3><a itemprop="url" href="https://www.bedetheque.com/BD-Spirou-et-Fantasio-Tome-9-Sans-date-32556.html"><span itemprop="name">9<span class="bdt-numa"></span>. Sans date</span></a></h3>
				</div>
				<dl class="bdt-sheet bdt-sheet--compact">
					<dt>Dépôt légal</dt><dd><meta itemprop="datePublished" content="NULL"></dd>
				</dl>
			</article>
		</body></html>`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewBedethequeProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "bedetheque", Enabled: true, BaseURL: srv.URL}

	details, err := provider.GetSeries(context.Background(), cfg, "9")
	require.NoError(t, err)
	require.Len(t, details.Issues, 3, "pending and duplicate editions must be filtered/deduplicated")

	// Volume 7 must keep the validated EO #18736 instead of the pending #550414.
	assert.Equal(t, "7", details.Issues[0].Number)
	assert.Equal(t, "18736", details.Issues[0].ExternalID)
	assert.Equal(t, "Le dictateur et le champignon", details.Issues[0].Title)
	assert.Equal(t, "1956-01-01", details.Issues[0].ReleaseDate)
	assert.Equal(t, "André Franquin", details.Issues[0].Artists)

	// Volume 8 must prefer the EO #32825 over an earlier non-EO reprint.
	assert.Equal(t, "8", details.Issues[1].Number)
	assert.Equal(t, "32825", details.Issues[1].ExternalID)
	assert.Equal(t, "La mauvaise tête", details.Issues[1].Title)
	assert.Equal(t, "1956-01-01", details.Issues[1].ReleaseDate)

	// Volume 9 must sanitize literal "NULL" datePublished to empty string.
	assert.Equal(t, "9", details.Issues[2].Number)
	assert.Empty(t, details.Issues[2].ReleaseDate)
}

func TestBedethequeAuthorNormalizationAndMultiAuthorDL(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/serie-5927-BD-___10000.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<section class="bdt-ah bdt-ah--serie">
				<h1><span class="bdt-ah-type">Série :</span><a href="/serie-5927-BD-Boule-et-Bill.html">Boule et Bill</a></h1>
			</section>
			<article class="bdt-edition bdt-edition--detail" id="ed-178991">
				<a itemprop="url" href="https://www.bedetheque.com/BD-Boule-et-Bill-Tome-34-Un-amour-de-cocker-178991.html"><span itemprop="name">34. Un amour de cocker</span></a>
				<span class="bdt-badge">EO</span>
				<dl class="bdt-sheet bdt-sheet--compact">
					<dt>Scénario</dt>
					<dd><a href="/auteur-594.html"><span itemprop="author">Veys, Pierre</span></a></dd>
					<dt></dt>
					<dd><a href="/auteur-6055.html"><span itemprop="author">Aranega, Diego</span></a></dd>
					<dt></dt>
					<dd><a href="/auteur-19881.html"><span itemprop="author">Cric</span></a></dd>
					<dt>Dessin</dt>
					<dd><a href="/auteur-1460.html"><span itemprop="illustrator">Verron, Laurent</span></a></dd>
					<dt>Couleurs</dt>
					<dd><a href="/auteur-10776.html"><span itemprop="illustrator">Ducasse, Julien</span></a></dd>
					<dt></dt>
					<dd><a href="/auteur-2691.html"><span itemprop="illustrator">Ducasse, Anne-Marie</span></a></dd>
					<dt>Lettrage</dt>
					<dd><a href="/auteur-550.html">D&#039;Authenay, Anne-Marie</a></dd>
					<dt>Couverture</dt>
					<dd><a href="/auteur-700.html">Le Moëne, Olivia</a>, <a href="/auteur-701.html">Van Hamme, Jean</a></dd>
					<dt>Encrage</dt>
					<dd><a href="/auteur-7691.html">&lt; Quadrichromie &gt;</a></dd>
				</dl>
			</article>
			<article class="bdt-edition bdt-edition--detail" id="ed-178992">
				<a itemprop="url" href="https://www.bedetheque.com/BD-Boule-et-Bill-Tome-35-Test-178992.html"><span itemprop="name">35. Test Legacy Microdata</span></a>
				<dl class="bdt-sheet bdt-sheet--compact">
					<dd><span itemprop="author">Morvan, Jean-David</span></dd>
					<dd><span itemprop="illustrator">Studio Leonardo</span></dd>
					<dd><span itemprop="colorist">&lt;N&amp;B&gt;</span></dd>
				</dl>
			</article>
		</body></html>`))
	})
	mux.HandleFunc("/BD-_-178991.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><head>
			<link rel="canonical" href="https://www.bedetheque.com/BD-Boule-et-Bill-Tome-34-Un-amour-de-cocker-178991.html" />
		</head><body>
			<article class="bdt-edition bdt-edition--detail" id="ed-178991">
				<dl class="bdt-sheet bdt-sheet--compact">
					<dt>Scénario</dt>
					<dd><a href="/auteur-4623.html">Roba, Jean</a></dd>
					<dt></dt>
					<dd><a href="/auteur-500.html">Rosy, Maurice</a></dd>
					<dt>Couleurs</dt>
					<dd><a href="/auteur-547.html">Studio Leonardo</a></dd>
				</dl>
			</article>
			<article class="bdt-edition bdt-edition--detail" id="ed-339682">
				<dl class="bdt-sheet bdt-sheet--compact">
					<dt>Scénario</dt>
					<dd><a href="/auteur-9999.html">Cazenove, Christophe</a></dd>
					<dt>Couleurs</dt>
					<dd><a href="/auteur-8888.html">Perdriset, Luc</a></dd>
				</dl>
			</article>
		</body></html>`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewBedethequeProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "bedetheque", Enabled: true, BaseURL: srv.URL}

	details, err := provider.GetSeries(context.Background(), cfg, "5927")
	require.NoError(t, err)
	require.Len(t, details.Issues, 2)

	iss34 := details.Issues[0]
	assert.Equal(t, "Pierre Veys, Diego Aranega, Cric", iss34.Writers)
	assert.Equal(t, "Laurent Verron", iss34.Artists)
	assert.Equal(t, "Julien Ducasse, Anne-Marie Ducasse", iss34.Colorists)
	assert.Equal(t, "Anne-Marie D'Authenay", iss34.Letterers)
	assert.Equal(t, "Olivia Le Moëne, Jean Van Hamme", iss34.CoverArtists)
	assert.Empty(t, iss34.Inkers, "spaced placeholder < Quadrichromie > should be stripped")

	iss35 := details.Issues[1]
	assert.Equal(t, "Jean-David Morvan", iss35.Writers)
	assert.Equal(t, "Studio Leonardo", iss35.Artists)
	assert.Empty(t, iss35.Colorists, "placeholder <N&B> should be stripped")

	detail, err := provider.GetIssue(context.Background(), cfg, "178991")
	require.NoError(t, err)
	assert.Equal(t, "Jean Roba, Maurice Rosy", detail.Writers, "reprint <dl> must not pollute primary issue writers")
	assert.Equal(t, "Studio Leonardo", detail.Colorists, "reprint <dl> must not pollute primary issue colorists")
}

func TestBedethequeSoft404ReturnsErrSeriesNotFound(t *testing.T) {
	soft404HTML := `<html><head>
		<title>Bedetheque - BD, Manga, Comics</title>
		<meta property="og:title" content="Bedetheque - BD, Manga, Comics" />
	</head><body>
		<h2>Connexion</h2>
		<h3>Bedetheque</h3>
	</body></html>`

	mux := http.NewServeMux()
	// Deleted/merged series: both ___10000 and fallback _ return generic HTTP 200 shell.
	mux.HandleFunc("/serie-100669-BD-___10000.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(soft404HTML))
	})
	mux.HandleFunc("/serie-100669-BD-_.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(soft404HTML))
	})

	// Empty heading prefix with no albums: also a soft-404.
	mux.HandleFunc("/serie-100671-BD-___10000.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body><h1><span class="bdt-ah-type">Série :</span></h1></body></html>`))
	})
	mux.HandleFunc("/serie-100671-BD-_.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(soft404HTML))
	})

	// ___10000 returns soft-404, but fallback _.html returns the real series.
	mux.HandleFunc("/serie-100670-BD-___10000.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(soft404HTML))
	})
	mux.HandleFunc("/serie-100670-BD-_.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<section class="bdt-ah bdt-ah--serie">
				<h1><span class="bdt-ah-type">Série :</span><a href="/serie-100670-BD-L-Incal.html">L'incal</a></h1>
			</section>
			<article class="bdt-edition">
				<a itemprop="url" href="/BD-L-incal-Tome-1-L-Incal-Noir-13464.html"><span itemprop="name">1. L'Incal Noir</span></a>
			</article>
		</body></html>`))
	})

	// Legitimate upcoming series with a heading and 0 albums yet.
	mux.HandleFunc("/serie-100672-BD-___10000.html", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<html><body>
			<section class="bdt-ah bdt-ah--serie">
				<h1><span class="bdt-ah-type">Série :</span><a href="/serie-100672-BD-Nouvelle-Serie.html">Nouvelle Série</a></h1>
			</section>
		</body></html>`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := metadata.NewBedethequeProvider(srv.Client())
	cfg := metadata.ProviderConfig{ID: "bedetheque", Enabled: true, BaseURL: srv.URL}

	t.Run("deleted or merged series returns ErrSeriesNotFound", func(t *testing.T) {
		details, err := provider.GetSeries(context.Background(), cfg, "100669")
		require.Error(t, err)
		assert.Nil(t, details)
		assert.True(t, errors.Is(err, metadata.ErrSeriesNotFound), "expected ErrSeriesNotFound, got: %v", err)
	})

	t.Run("empty heading without albums returns ErrSeriesNotFound", func(t *testing.T) {
		details, err := provider.GetSeries(context.Background(), cfg, "100671")
		require.Error(t, err)
		assert.Nil(t, details)
		assert.True(t, errors.Is(err, metadata.ErrSeriesNotFound), "expected ErrSeriesNotFound, got: %v", err)
	})

	t.Run("falls back to canonical _.html when ___10000 returns soft-404", func(t *testing.T) {
		details, err := provider.GetSeries(context.Background(), cfg, "100670")
		require.NoError(t, err)
		assert.Equal(t, "L'incal", details.Title)
		require.Len(t, details.Issues, 1)
		assert.Equal(t, "13464", details.Issues[0].ExternalID)
	})

	t.Run("series with valid heading and zero albums succeeds", func(t *testing.T) {
		details, err := provider.GetSeries(context.Background(), cfg, "100672")
		require.NoError(t, err)
		assert.Equal(t, "Nouvelle Série", details.Title)
		assert.Empty(t, details.Issues)
	})
}
