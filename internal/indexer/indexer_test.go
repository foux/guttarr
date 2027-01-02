package indexer_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseReleaseTitle(t *testing.T) {
	bd := indexer.ParseReleaseTitle("Alix.T45.Le.secret.de.Cesar.2026.FRENCH.CBZ-TeamBD")
	assert.Equal(t, "45", bd.IssueNumber)
	assert.Equal(t, "volume", bd.IssueType)
	assert.Equal(t, "cbz", bd.Format)
	assert.Equal(t, "FR", bd.Language)
	assert.Equal(t, 2026, bd.Year)

	comic := indexer.ParseReleaseTitle("Saga #067 (2026) (Digital) (CBR)")
	assert.Equal(t, "67", comic.IssueNumber)
	assert.Equal(t, "cbr", comic.Format)

	hs := indexer.ParseReleaseTitle("Blacksad HS1 - L'Histoire des aquarelles [PDF][FR]")
	assert.Equal(t, "special", hs.IssueType)
	assert.Equal(t, "HS1", hs.IssueNumber)
	assert.Equal(t, "pdf", hs.Format)

	// Ensure dot-separated year after tome number (e.g. T06.2020) is NOT parsed as decimal "6.2020".
	scene := indexer.ParseReleaseTitle("Les.vieux.fourneaux.T06.2020.FRENCH.HYBRID.COMIC.CBZ.eBook-TONER")
	assert.Equal(t, "6", scene.IssueNumber)
	assert.Equal(t, 2020, scene.Year)
	assert.Equal(t, "cbz", scene.Format)

	// Multi-language detection with zero false positives on normal title words ("de", "en", "It", "Des").
	assert.Equal(t, "DE", indexer.ParseReleaseTitle("One.Piece.T114.2026.DE.CBZ").Language)
	assert.Equal(t, "DE", indexer.ParseReleaseTitle("One Piece 114 [German] (CBZ)").Language)
	assert.Equal(t, "JA", indexer.ParseReleaseTitle("One.Piece.v114.(2026).[JP].cbz").Language)
	assert.Equal(t, "JA", indexer.ParseReleaseTitle("One.Piece.v114.[RAW].cbz").Language)
	assert.Equal(t, "EN", indexer.ParseReleaseTitle("Raw.T01.EN.CBZ").Language)
	assert.Equal(t, "EN", indexer.ParseReleaseTitle("Gaston.T23.[en].CBZ").Language)
	assert.Equal(t, "EN", indexer.ParseReleaseTitle("Batman #150 (2026) (ENG) (CBZ)").Language)
	assert.Equal(t, "", indexer.ParseReleaseTitle("Les.Aventures.de.Tintin.T01.CBZ").Language)
	assert.Equal(t, "", indexer.ParseReleaseTitle("It's.Lonely.at.the.Center.of.the.Earth.2024.CBZ").Language)
	assert.Equal(t, "FR", indexer.ParseReleaseTitle("Gaston.T23.Des.Boum.et.des.Paf.2026.FR.[CBZ]-DOOM").Language)

	// Base scoring is language-neutral (FR and EN with same format/number score equally).
	frRel := indexer.ParseReleaseTitle("Series.T05.FR.CBZ")
	enRel := indexer.ParseReleaseTitle("Series.T05.EN.CBZ")
	assert.Equal(t, frRel.Score, enRel.Score)
}

func TestParseReleaseTitleUnicodeAndPrecedence(t *testing.T) {
	// Accented words starting with "int" (e.g. "intègres", "intéressant") must never match INT omnibus.
	lefranc := indexer.ParseReleaseTitle("Lefranc.T32.Les.juges.intègres.2021.FR.CBZ")
	assert.Equal(t, "volume", lefranc.IssueType)
	assert.Equal(t, "32", lefranc.IssueNumber)
	assert.False(t, lefranc.IsPack)

	lefrancFile := indexer.ParseReleaseTitle("Lefranc - T32 - Les juges intègres")
	assert.Equal(t, "volume", lefrancFile.IssueType)
	assert.Equal(t, "32", lefrancFile.IssueNumber)

	// Explicit leading volume number takes precedence over omnibus/special/pack words in the album title.
	titleOmni := indexer.ParseReleaseTitle("Serie.T12.L'Intégrale.du.chaos.2024.FR.CBZ")
	assert.Equal(t, "volume", titleOmni.IssueType)
	assert.Equal(t, "12", titleOmni.IssueNumber)

	titlePack := indexer.ParseReleaseTitle("Alix.T04.Le.Pack.de.glace.2025.FR.CBZ")
	assert.Equal(t, "volume", titlePack.IssueType)
	assert.Equal(t, "4", titlePack.IssueNumber)

	titleSpec := indexer.ParseReleaseTitle("Serie.T05.Hors-Série.mortel.2025.FR.CBZ")
	assert.Equal(t, "volume", titleSpec.IssueType)
	assert.Equal(t, "5", titleSpec.IssueNumber)

	// Regular word "Tint" must not match Guttarr's uppercase "TINT" omnibus token.
	tint := indexer.ParseReleaseTitle("Red.Tint.T01.2024.EN.CBZ")
	assert.Equal(t, "volume", tint.IssueType)
	assert.Equal(t, "1", tint.IssueNumber)

	// Genuine omnibus & special markers still parse accurately.
	omni1 := indexer.ParseReleaseTitle("Lefranc.Intégrale.T01.2020.FR.CBZ")
	assert.Equal(t, "omnibus", omni1.IssueType)
	assert.Equal(t, "INT1", omni1.IssueNumber)

	omniTint := indexer.ParseReleaseTitle("Culottées - TINT - L'Intégrale")
	assert.Equal(t, "omnibus", omniTint.IssueType)
	assert.Equal(t, "INT", omniTint.IssueNumber)

	spec1 := indexer.ParseReleaseTitle("Blacksad.Hors-Série.T01.2020.FR.CBZ")
	assert.Equal(t, "special", spec1.IssueType)
	assert.Equal(t, "HS1", spec1.IssueNumber)

	pack := indexer.ParseReleaseTitle("Lefranc.T01-T37.Integrale.FR.CBZ")
	assert.True(t, pack.IsPack)
	assert.Equal(t, 1, pack.PackStart)
	assert.Equal(t, 37, pack.PackEnd)
	assert.Equal(t, "omnibus", pack.IssueType)

	// Dot-separated 4-digit release years must not be absorbed as omnibus/special numbers.
	omniYear := indexer.ParseReleaseTitle("Serie.Intégrale.2024.FR.CBZ")
	assert.Equal(t, "omnibus", omniYear.IssueType)
	assert.Equal(t, "INT", omniYear.IssueNumber)
	assert.Equal(t, 2024, omniYear.Year)

	hsYear := indexer.ParseReleaseTitle("Serie.HS.2024.FR.CBZ")
	assert.Equal(t, "special", hsYear.IssueType)
	assert.Equal(t, "HS", hsYear.IssueNumber)
	assert.Equal(t, 2024, hsYear.Year)

	// Compact hash markers participate in positional precedence alongside later Vol./T tokens.
	compactHash := indexer.ParseReleaseTitle("Saga#067 Vol.2 (2026) (CBZ)")
	assert.Equal(t, "volume", compactHash.IssueType)
	assert.Equal(t, "67", compactHash.IssueNumber)

	// Collected editions (TPB / HC / Trade Paperback / Compendium) must parse as omnibus,
	// even when "Vol. 1" appears earlier in the title, so they never match single issue #1.
	tpb1 := indexer.ParseReleaseTitle("Hellboy in Hell Vol. 1 – The Descent (TPB)")
	assert.Equal(t, "omnibus", tpb1.IssueType)
	assert.Equal(t, "INT1", tpb1.IssueNumber)
	assert.False(t, tpb1.IsPack)

	tpb2 := indexer.ParseReleaseTitle("Absolute Batman Vol. 1 – The Zoo (TPB) (2025)")
	assert.Equal(t, "omnibus", tpb2.IssueType)
	assert.Equal(t, "INT1", tpb2.IssueNumber)
	assert.Equal(t, 2025, tpb2.Year)

	hc1 := indexer.ParseReleaseTitle("Batman Vol. 2 (HC) (2024)")
	assert.Equal(t, "omnibus", hc1.IssueType)
	assert.Equal(t, "INT2", hc1.IssueNumber)

	comp1 := indexer.ParseReleaseTitle("Invincible Compendium Vol. 1 (2011)")
	assert.Equal(t, "omnibus", comp1.IssueType)
	assert.Equal(t, "INT1", comp1.IssueNumber)

	// Years embedded inside series titles must not shadow the actual publication year.
	sm2099 := indexer.ParseReleaseTitle("Spider-Man 2099 #1 (2015)")
	assert.Equal(t, 2015, sm2099.Year)
	assert.Equal(t, 2015, indexer.ExtractPublicationYear("Spider-Man 2099 #1 (2015)", "Spider-Man 2099"))
	assert.Equal(t, 0, indexer.ExtractPublicationYear("Spider-Man 2099 #1", "Spider-Man 2099"))

	gaston2018 := indexer.ParseReleaseTitle("Gaston (2018) - T23 (2023)")
	assert.Equal(t, 2023, gaston2018.Year)
	assert.Equal(t, 0, indexer.ExtractPublicationYear("Gaston (2018) - T23", "Gaston (2018)"))

	assert.Equal(t, 2020, indexer.ExtractPublicationYear("1984 (2020) FR CBZ", "1984"))
	assert.Equal(t, 0, indexer.ExtractPublicationYear("1984 FR CBZ", "1984"))

	// Trailing language/format tags on numberless releases must not break strict series matching.
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Sol [FR] [CBZ]", []string{"Sol"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Sol.FR.CBZ", []string{"Sol"}, "", nil, nil))

	// Vol. 0 TPB preserves zero as INT0.
	tpb0 := indexer.ParseReleaseTitle("Batman Vol. 0 (TPB)")
	assert.Equal(t, "omnibus", tpb0.IssueType)
	assert.Equal(t, "INT0", tpb0.IssueNumber)

	// Pre-marker series disambiguation years validate against series start year separately from issue year.
	bat100 := indexer.ExtractReleaseYears("Batman (2016) #100 [CBZ]", "Batman")
	assert.Equal(t, 2016, bat100.SeriesYear)
	assert.Equal(t, 0, bat100.IssueYear)
	okBat, _ := indexer.ReleaseYearsMatchIssue(bat100, 2020, 2016)
	assert.True(t, okBat, "Batman (2016) #100 dated 2020 must pass for 2016 Batman series")

	zat2026 := indexer.ExtractReleaseYears("Zatanna (2026) #1", "Zatanna")
	assert.Equal(t, 2026, zat2026.SeriesYear)
	okZat, badY := indexer.ReleaseYearsMatchIssue(zat2026, 1993, 1993)
	assert.False(t, okZat, "Zatanna (2026) #1 must be rejected for 1993 Zatanna series")
	assert.Equal(t, 2026, badY)

	// Missing start_year (0) still rejects mismatched pre-marker year against 1993 issue.
	okZatZeroStart, badYZero := indexer.ReleaseYearsMatchIssue(zat2026, 1993, 0)
	assert.False(t, okZatZeroStart, "Zatanna (2026) #1 must be rejected even when series start_year is 0")
	assert.Equal(t, 2026, badYZero)

	// Pre-marker issue year ("Gaston (2023) T23 FR CBZ") passes when it matches the issue's release year
	// and also follows the missing-date >= start_year - 1 rule when the issue has no release_date.
	gastonPre := indexer.ExtractReleaseYears("Gaston (2023) T23 FR CBZ", "Gaston")
	okGastonPre, _ := indexer.ReleaseYearsMatchIssue(gastonPre, 2023, 1957)
	assert.True(t, okGastonPre, "Gaston (2023) T23 must pass when 2023 matches issue release year")
	okGastonUndated, _ := indexer.ReleaseYearsMatchIssue(gastonPre, 0, 1957)
	assert.True(t, okGastonUndated, "Gaston (2023) T23 must pass for undated issue with start_year 1957")

	// Collected-edition tags before Vol.N match both "Batman" ("Batman HC Vol. 1") and
	// series whose own title contains the collected-edition word ("Invincible Compendium Vol. 1").
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Batman HC Vol. 1 (2024)", []string{"Batman"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Invincible Compendium Vol. 1 (2011)", []string{"Invincible Compendium"}, "", nil, nil))
}

func TestParseReleaseTitleStandaloneZeroPaddedIssues(t *testing.T) {
	// Real Usenet / scene US comic releases without '#' prefix.
	cases := []struct {
		title    string
		wantNum  string
		wantType string
		wantFmt  string
		wantYear int
	}{
		{"Absolute.Batman.011.(2025).(Digital).(Shan-Empire).cbz-xpost", "11", "volume", "cbz", 2025},
		{"Absolute Batman 009 (2025) (Digital) (Shan-Empire) (cbz)-xpost", "9", "volume", "cbz", 2025},
		{"Zatanna.001.(2025).(Digital).(PyrateDownUnder).cbz-xpost", "1", "volume", "cbz", 2025},
		{"Zatanna 004 (2025) (digital) (Pyrate-DCP) (cbz) [phZyMDV]-xpost", "4", "volume", "cbz", 2025},
		{"Zatanna.-.Come.Together.001.(1993).cbz-xpost", "1", "volume", "cbz", 1993},
		{"Black.Canary.and.Zatanna.-.Bloodspell.001.cbz-xpost", "1", "volume", "cbz", 0},
		{"Saga 067 (2026) (CBZ)", "67", "volume", "cbz", 2026},
		{"Hellboy in Hell 007 - The Hounds of Pluto 01 (2015) (digital).cbz", "7", "volume", "cbz", 2015},
		{"District 14 001 (of 04) (2007).cbz", "1", "volume", "cbz", 2007},
		{"District.14.001.(2007).cbz", "1", "volume", "cbz", 2007},
		{"District 14 - 001 (2007) (CBZ)", "1", "volume", "cbz", 2007},
		{"100 Bullets 001 (1999) (Digital).cbz", "1", "volume", "cbz", 1999},
		{"Spider-Man 2099 001 (2015) (Digital).cbz", "1", "volume", "cbz", 2015},
		{"Spider-Man 2099 - 001 (2015).cbz", "1", "volume", "cbz", 2015},
		{"Spider-Man.2099.01.(2015).cbz", "1", "volume", "cbz", 2015},
		{"Spider-Man 2099 007 - Part 01.cbz", "7", "volume", "cbz", 2099},
		{"Saga 067 - 2026.cbz", "67", "volume", "cbz", 2026},
		{"Batman.007.2015.cbz", "7", "volume", "cbz", 2015},
		{"Decimal Hero 0007.5 (2020).cbz", "7.5", "volume", "cbz", 2020},
		{"Batman 000.5 (2012) (CBZ)", "0.5", "volume", "cbz", 2012},
		{"Batman 000 (2012) (CBZ)", "0", "volume", "cbz", 2012},
		{"52 001 (2006) (Digital).cbz", "1", "volume", "cbz", 2006},
		{"[Saga] 067 (2026) (CBZ)", "67", "volume", "cbz", 2026},
		{"Batman (2016) 050 (Digital).cbz", "50", "volume", "cbz", 2016},
		// Collected-edition tag still reclassifies zero-padded volume to omnibus.
		{"Absolute Batman 001 (TPB) (2025).cbz", "INT1", "omnibus", "cbz", 2025},
		// Non-zero-padded series numbers, dates, parenthesized counts, ranges, and leading numbers must NOT false-match.
		{"100 Bullets (1999) (CBZ)", "", "volume", "cbz", 1999},
		{"District 14 (2011) FR CBZ", "", "volume", "cbz", 2011},
		{"Spider-Man 2099 (2015) FR CBZ", "", "volume", "cbz", 2099},
		{"Terminus.1.L'Homme.du.desert.2026.FR.CBZ", "", "volume", "cbz", 2026},
		{"Carbone & Silicium (2020) FR CBZ", "", "volume", "cbz", 2020},
		{"Some Comic (of 04) (2025).cbz", "", "volume", "cbz", 2025},
		{"Some Comic of 04 (2025).cbz", "", "volume", "cbz", 2025},
		{"Some Comic 2025-01-15.cbz", "", "volume", "cbz", 2025},
		{"Some Comic 2025.01.15.cbz", "", "volume", "cbz", 2025},
		{"Batman 2025.01.cbz", "", "volume", "cbz", 2025},
		{"Batman 2025-01.cbz", "", "volume", "cbz", 2025},
		{"Some Comic 01-2025.cbz", "", "volume", "cbz", 2025},
		{"Decimal Hero 12.05 (2020).cbz", "", "volume", "cbz", 2020},
		{"Absolute.Batman.001-005.(2025).cbz", "", "volume", "cbz", 2025},
		{"Batman 1-006 (2025).cbz", "", "volume", "cbz", 2025},
		{"Batman 001 - 006 (2025).cbz", "", "volume", "cbz", 2025},
		{"Batman 001 to 005 (2025).cbz", "", "volume", "cbz", 2025},
		{"Batman 001 à 005 (2025).cbz", "", "volume", "cbz", 2025},
		{"Batman 001 a 005 (2025).cbz", "", "volume", "cbz", 2025},
		{"007 - The Hounds of Pluto 01.cbr", "", "volume", "cbr", 0},
		{"(2025) 001.cbz", "", "volume", "cbz", 2025},
	}

	for _, tc := range cases {
		p := indexer.ParseReleaseTitle(tc.title)
		assert.Equal(t, tc.wantNum, p.IssueNumber, "IssueNumber mismatch for %q", tc.title)
		assert.Equal(t, tc.wantType, p.IssueType, "IssueType mismatch for %q", tc.title)
		assert.Equal(t, tc.wantFmt, p.Format, "Format mismatch for %q", tc.title)
		assert.Equal(t, tc.wantYear, p.Year, "Year mismatch for %q", tc.title)
	}

	// Pre-marker series disambiguation year vs post-marker issue year on zero-padded releases.
	bat50 := indexer.ExtractReleaseYears("Batman (2016) 050 (Digital).cbz", "Batman")
	assert.Equal(t, 2016, bat50.SeriesYear)
	assert.Equal(t, 0, bat50.IssueYear)
	okBat, _ := indexer.ReleaseYearsMatchIssue(bat50, 2018, 2016)
	assert.True(t, okBat, "Batman (2016) 050 released in 2018 must pass for 2016 Batman series")

	// Series-aware publication year extraction ignores years embedded inside the series title.
	assert.Equal(t, 0, indexer.ExtractPublicationYear("Spider-Man 2099 007 - Part 01.cbz", "Spider-Man 2099"))
	assert.Equal(t, 2015, indexer.ExtractPublicationYear("Spider-Man 2099 (2015) FR CBZ", "Spider-Man 2099"))
	assert.Equal(t, 2015, indexer.ExtractPublicationYear("Spider-Man 2099 001 (2015) (Digital).cbz", "Spider-Man 2099"))

	// Prefix extraction on series titles containing digits followed by a zero-padded issue number,
	// plus preserved pre-year and full-title fallback prefixes.
	assert.True(t, indexer.MatchesSeriesPrefixStrict("District 14 001 (of 04) (2007).cbz", []string{"District 14"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("District.14.001.(2007).cbz", []string{"District 14"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("District 14 - 001 (2007) (CBZ)", []string{"District 14"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("100 Bullets 001 (1999) (Digital).cbz", []string{"100 Bullets"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Batman.2016.050.(2018).cbz", []string{"Batman"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("James Bond 007.cbz", []string{"James Bond 007"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("James.Bond.007.003.cbz", []string{"James Bond 007"}, "", nil, nil))

	// Series-aware resolution strips inferred zero-padded tokens belonging to the matched series title.
	jbBare := indexer.ResolveParsedForSeries("James Bond 007.cbz", indexer.ParseReleaseTitle("James Bond 007.cbz"), "James Bond 007")
	assert.Equal(t, "", jbBare.IssueNumber)
	assert.False(t, jbBare.IssueNumberInferred)

	jb003 := indexer.ResolveParsedForSeries("James Bond 007 003.cbz", indexer.ParseReleaseTitle("James Bond 007 003.cbz"), "James Bond 007")
	assert.Equal(t, "3", jb003.IssueNumber)

	jbTPB := indexer.ResolveParsedForSeries("James Bond 007 001 (TPB).cbz", indexer.ParseReleaseTitle("James Bond 007 001 (TPB).cbz"), "James Bond 007")
	assert.Equal(t, "omnibus", jbTPB.IssueType)
	assert.Equal(t, "INT1", jbTPB.IssueNumber)

	jbTPBBare := indexer.ResolveParsedForSeries("James Bond 007 (TPB).cbz", indexer.ParseReleaseTitle("James Bond 007 (TPB).cbz"), "James Bond 007")
	assert.Equal(t, "omnibus", jbTPBBare.IssueType)
	assert.Equal(t, "INT", jbTPBBare.IssueNumber)

	jbYears := indexer.ExtractReleaseYears("James Bond 007 (2018) 003 (2019).cbz", "James Bond 007")
	assert.Equal(t, 2018, jbYears.SeriesYear)
	assert.Equal(t, 2019, jbYears.IssueYear)

	// Miniseries arc subtitle matching: Comic Vine "Come Together, Part 1" matches "Zatanna.-.Come.Together.001.(1993).cbz-xpost"
	// without allowing unrelated spin-offs ("Zatanna - Bring Down The House #1", "Zatanna.Special.001.(1987)").
	zatIssueTitles := []string{
		indexer.FoldForTitleMatch("Come Together, Part 1"),
		indexer.FoldForTitleMatch("Come Together, Part 2"),
	}
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Zatanna.-.Come.Together.001.(1993).cbz-xpost", []string{"Zatanna"}, "DC Comics", zatIssueTitles, nil))
	assert.False(t, indexer.MatchesSeriesPrefixStrict("Zatanna – Bring Down The House #1 (2024)", []string{"Zatanna"}, "DC Comics", zatIssueTitles, nil))
	assert.False(t, indexer.MatchesSeriesPrefixStrict("Zatanna.Special.001.(1987).(Digital).(Shadowcat-Empire).cbz-xpost", []string{"Zatanna"}, "DC Comics", zatIssueTitles, nil))
	assert.False(t, indexer.MatchesSeriesPrefixStrict("Black.Canary.and.Zatanna.-.Bloodspell.001.cbz-xpost", []string{"Zatanna"}, "DC Comics", zatIssueTitles, nil))
}

func TestParseReleaseTitleScanRevisionTagsAndDashDelimitedIssues(t *testing.T) {
	// Issue #137: parenthetical/bracketed scan revision tags like (v1), (v2), [v1], [v2]
	// must be ignored as volume numbers so actual issue numbers (like 32) are extracted instead.
	cases := []struct {
		title    string
		wantNum  string
		wantType string
		wantFmt  string
		wantYear int
	}{
		{"[BD Fr] Astérix - 32 - Astérix Et La Rentrée Gauloise (v1).cbr", "32", "volume", "cbr", 0},
		{"[BD Fr] Astérix - 32 - Astérix Et La Rentrée Gauloise [v2].cbr", "32", "volume", "cbr", 0},
		{"[BD Fr] Astérix - 32 - Astérix Et La Rentrée Gauloise (v 2).cbr", "32", "volume", "cbr", 0},
		{"[BD Fr] Astérix - 32 - Astérix Et La Rentrée Gauloise (V2.1).cbr", "32", "volume", "cbr", 0},
		{"Astérix - 32 (v1).cbr", "32", "volume", "cbr", 0},
		{"Astérix - 32 FR.cbr", "32", "volume", "cbr", 0},
		{"Astérix - 32 FR CBZ", "32", "volume", "cbz", 0},
		{"Astérix - 32 FR (v1).cbr", "32", "volume", "cbr", 0},
		{"Astérix - 32 (2003) (v2).cbr", "32", "volume", "cbr", 2003},
		{"Astérix - 32 (Digital v2).cbr", "32", "volume", "cbr", 0},
		{"Astérix - 32 (2003 v2).cbr", "32", "volume", "cbr", 2003},
		{"Astérix.-.32.-.La.Rentree.Gauloise.(v1).cbr", "32", "volume", "cbr", 0},
		{"Astérix - 02 - La Serpe d'or (v2).cbr", "2", "volume", "cbr", 0},
		{"Astérix - T32 - Astérix Et La Rentrée Gauloise (v1).cbr", "32", "volume", "cbr", 0},
		{"Batman (v2) Vol. 5 (2024).cbz", "5", "volume", "cbz", 2024},
		{"District 14 - 3 - Subtitle (v1).cbz", "3", "volume", "cbz", 0},
		{"Series - 12.5 - Interlude [v2].cbz", "12.5", "volume", "cbz", 0},
		{"Series - 12 - 2024 (v1).cbz", "12", "volume", "cbz", 2024},
		{"Series - 12 (TPB) (v2).cbz", "INT12", "omnibus", "cbz", 0},
		// Numberless release with a scan revision tag must NOT produce IssueNumber "1".
		{"[BD Fr] Astérix - Astérix Et La Rentrée Gauloise (v1).cbr", "", "volume", "cbr", 0},
		{"Some One-Shot [v2].cbz", "", "volume", "cbz", 0},
		// Genuine unbracketed manga/comic v-volumes and bracketed pack ranges still work.
		{"One.Piece.v114.(2026).[JP].cbz", "114", "volume", "cbz", 2026},
		{"Batman (Vol. 2) (2024).cbz", "2", "volume", "cbz", 2024},
		// Negative guards for dash-delimited numbers: title words, years, ranges, hyphenated names.
		{"Astérix - 12 Travaux d'Astérix (v1).cbr", "", "volume", "cbr", 0},
		{"Batman - 24 Hours (2020).cbz", "", "volume", "cbz", 2020},
		{"Series - 2025 - Special (v1).cbz", "", "volume", "cbz", 2025},
		{"Series - 1 - 5 (2020).cbz", "", "volume", "cbz", 2020},
		{"Series - 1 — 5 (2020).cbz", "", "volume", "cbz", 2020},
		{"Series - 1-5 (2020).cbz", "", "volume", "cbz", 2020},
		{"Series - 1-5 - Pack (2020).cbz", "INT", "omnibus", "cbz", 2020},
		{"X-23 - Innocence Lost (2005).cbz", "", "volume", "cbz", 2005},
		{"Catch-22 - Edition (2020).cbz", "", "volume", "cbz", 2020},
	}

	for _, tc := range cases {
		p := indexer.ParseReleaseTitle(tc.title)
		assert.Equal(t, tc.wantNum, p.IssueNumber, "IssueNumber mismatch for %q", tc.title)
		assert.Equal(t, tc.wantType, p.IssueType, "IssueType mismatch for %q", tc.title)
		assert.Equal(t, tc.wantFmt, p.Format, "Format mismatch for %q", tc.title)
		assert.Equal(t, tc.wantYear, p.Year, "Year mismatch for %q", tc.title)
	}

	// Revision-only groups like [v2] / (v2) before or after the series name must not break strict matching.
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Saga [v2] #067 (2026).cbz", []string{"Saga"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Saga (v2) 067 (2026).cbz", []string{"Saga"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Saga [v2].cbz", []string{"Saga"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Saga [FR] [v2].cbz", []string{"Saga"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("Batman (v2) Vol. 5 (2024).cbz", []string{"Batman"}, "", nil, nil))
	assert.True(t, indexer.MatchesSeriesPrefixStrict("One Piece [v01-v05] (EN).cbz", []string{"One Piece"}, "", nil, nil))

	// Series containing a zero-padded token followed by a dash-delimited issue number.
	jbDash := indexer.ResolveParsedForSeries("James Bond 007 - 3 - Title (v1).cbz", indexer.ParseReleaseTitle("James Bond 007 - 3 - Title (v1).cbz"), "James Bond 007")
	assert.Equal(t, "3", jbDash.IssueNumber)
	assert.True(t, indexer.MatchesSeriesPrefixStrict("James Bond 007 - 3 - Title (v1).cbz", []string{"James Bond 007"}, "", nil, nil))

	// Bracketed pack range like [v01-v05] is still recognized as a pack.
	packBracket := indexer.ParseReleaseTitle("One Piece [v01-v05] (EN).cbz")
	assert.True(t, packBracket.IsPack)
	assert.Equal(t, 1, packBracket.PackStart)
	assert.Equal(t, 5, packBracket.PackEnd)

	// Series prefix extraction and ResolveParsedForSeries keep issue 32 and prefix "Astérix".
	asterixTitle := "[BD Fr] Astérix - 32 - Astérix Et La Rentrée Gauloise (v1).cbr"
	prefix, hasMarker := indexer.ExtractSeriesPrefix(asterixTitle)
	assert.True(t, hasMarker)
	assert.Equal(t, "Astérix", prefix)
	assert.True(t, indexer.MatchesSeriesPrefixStrict(asterixTitle, []string{"Astérix"}, "Albert René", nil, nil))

	resolved := indexer.ResolveParsedForSeries(asterixTitle, indexer.ParseReleaseTitle(asterixTitle), "Astérix")
	assert.Equal(t, "32", resolved.IssueNumber)

	// Years before vs after dash-delimited issue number with (v1) tag.
	ry := indexer.ExtractReleaseYears("[BD Fr] Astérix (1961) - 32 - Astérix Et La Rentrée Gauloise (2003) (v1).cbr", "Astérix")
	assert.Equal(t, 1961, ry.SeriesYear)
	assert.Equal(t, 2003, ry.IssueYear)
}

func TestFetchRSSFeedQueriesEmptyProwlarrAndTorznab(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "rss.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var prowlarrQuery string
	var torznabHasQ bool

	pSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prowlarrQuery = r.URL.Query().Get("query")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"guid":        "rss-1",
				"title":       "Gaston.T23.FR.CBZ",
				"indexer":     "C411",
				"protocol":    "torrent",
				"downloadUrl": "https://prowlarr.local/dl/1",
				"size":        120000000,
				"seeders":     0,
			},
		})
	}))
	defer pSrv.Close()

	tSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		torznabHasQ = r.URL.Query().Has("q")
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <item>
      <title>One.Piece.T114.DE.CBZ</title>
      <guid>rss-2</guid>
      <enclosure url="https://tracker.local/dl/114.torrent" length="98000000" />
    </item>
    <item>
      <title>Gaston.T23.FR.CBZ</title>
      <guid>rss-1</guid>
      <enclosure url="https://tracker.local/dl/dup.torrent" length="120000000" />
    </item>
  </channel>
</rss>`))
	}))
	defer tSrv.Close()

	svc := indexer.NewService(db, pSrv.Client())
	_, err = svc.UpdateProwlarrConfig(ctx, true, pSrv.URL, "secret", "7030,7020")
	require.NoError(t, err)
	_, err = svc.CreateIndexer(ctx, "Manual", "torznab", tSrv.URL, "tk", "7030")
	require.NoError(t, err)

	rels, err := svc.FetchRSSFeed(ctx)
	require.NoError(t, err)
	assert.Equal(t, "", prowlarrQuery)
	assert.False(t, torznabHasQ, "RSS feed query to Torznab should omit 'q' parameter")
	require.Len(t, rels, 2, "duplicate GUID across Prowlarr and Torznab must be deduplicated")
}

func TestProwlarrSyncAndSearchAndTorznab(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "idx.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Mock Prowlarr server.
	pMux := http.NewServeMux()
	pMux.HandleFunc("/api/v1/system/status", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "prowlarr-secret", r.Header.Get("X-Api-Key"))
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.30.2"})
	})
	pMux.HandleFunc("/api/v1/indexer", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"id": 1, "name": "YGG", "enable": true, "protocol": "torrent"},
			{"id": 2, "name": "NZBGeek", "enable": true, "protocol": "usenet"},
		})
	})
	pMux.HandleFunc("/api/v1/search", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"guid":        "p-1",
				"title":       "Alix.T45.Le.secret.de.Cesar.2026.FRENCH.CBZ",
				"indexer":     "YGG",
				"protocol":    "torrent",
				"downloadUrl": "https://prowlarr.local/download/1",
				"size":        142000000,
				"seeders":     24,
			},
		})
	})
	pSrv := httptest.NewServer(pMux)
	defer pSrv.Close()

	// Mock manual Torznab RSS server.
	tSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <item>
      <title>Alix - Tome 45 [PDF][FR]</title>
      <guid>t-1</guid>
      <enclosure url="https://tracker.local/dl/45.torrent" length="98000000" />
      <torznab:attr name="seeders" value="8" />
    </item>
  </channel>
</rss>`))
	}))
	defer tSrv.Close()

	svc := indexer.NewService(db, pSrv.Client())

	_, err = svc.UpdateProwlarrConfig(ctx, true, pSrv.URL, "prowlarr-secret", "7030,7020")
	require.NoError(t, err)

	ver, err := svc.TestProwlarr(ctx)
	require.NoError(t, err)
	assert.Equal(t, "Prowlarr v1.30.2", ver)

	synced, err := svc.SyncProwlarrIndexers(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, synced)

	_, err = svc.CreateIndexer(ctx, "ManualTracker", "torznab", tSrv.URL, "tk-key", "7030")
	require.NoError(t, err)

	rels, err := svc.SearchReleases(ctx, "Alix 45")
	require.NoError(t, err)
	require.Len(t, rels, 2)
	// CBZ ranks higher than PDF.
	assert.Equal(t, "cbz", rels[0].Parsed.Format)
	assert.Equal(t, "pdf", rels[1].Parsed.Format)
}

func TestReleaseMetadataNormalizationAndFlags(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "meta.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	pSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{
				"guid":         "p-valid",
				"title":        "Gaston.T23.FR.CBZ",
				"indexer":      "YGG",
				"protocol":     "torrent",
				"downloadUrl":  "https://prowlarr.local/dl/1",
				"infoUrl":      "https://ygg.local/torrent/101",
				"size":         94000000,
				"seeders":      42,
				"leechers":     5,
				"grabs":        618,
				"indexerFlags": []string{"Freeleech", "internal"},
				"publishDate":  "2026-11-15T14:30:00.500Z",
			},
			{
				"guid":        "p-zero",
				"title":       "Gaston.T23.FR.CBR",
				"indexer":     "Sharewood",
				"protocol":    "torrent",
				"downloadUrl": "https://prowlarr.local/dl/2",
				"infoUrl":     "javascript:alert(1)",
				"size":        80000000,
				"seeders":     0,
				"leechers":    1,
				"publishDate": "0001-01-01T00:00:00Z",
			},
		})
	}))
	defer pSrv.Close()

	tSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<?xml version="1.0"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed">
  <channel>
    <item>
      <title>Gaston.T23.FR.PDF</title>
      <guid>t-fl</guid>
      <comments>https://tracker.local/details/42</comments>
      <pubDate>Tue, 10 Nov 2026 12:00:00 +0100</pubDate>
      <enclosure url="https://tracker.local/dl/42.torrent" length="63000000" />
      <torznab:attr name="seeders" value="7" />
      <torznab:attr name="peers" value="2" />
      <torznab:attr name="grabs" value="84" />
      <torznab:attr name="downloadvolumefactor" value="0" />
    </item>
    <item>
      <title>Gaston.T23.EN.EPUB</title>
      <guid>t-hl</guid>
      <pubDate>Tue, 10 Nov 2026 12:00:00 EST</pubDate>
      <enclosure url="https://tracker.local/dl/43.torrent" length="41000000" />
      <torznab:attr name="seeders" value="2" />
      <torznab:attr name="downloadvolumefactor" value="0.5" />
    </item>
    <item>
      <title>Gaston.T23.EN.CBR</title>
      <guid>t-quarter</guid>
      <pubDate>not-a-date</pubDate>
      <enclosure url="https://tracker.local/dl/44.torrent" length="42000000" />
      <torznab:attr name="seeders" value="4" />
      <torznab:attr name="downloadvolumefactor" value="0.25" />
    </item>
  </channel>
</rss>`))
	}))
	defer tSrv.Close()

	svc := indexer.NewService(db, pSrv.Client())
	_, err = svc.UpdateProwlarrConfig(ctx, true, pSrv.URL, "secret", "7030,7020")
	require.NoError(t, err)
	_, err = svc.CreateIndexer(ctx, "ManualTorznab", "torznab", tSrv.URL, "tk", "7030")
	require.NoError(t, err)

	rels, err := svc.SearchReleases(ctx, "Gaston 23")
	require.NoError(t, err)
	require.Len(t, rels, 5)

	byGUID := make(map[string]indexer.Release, len(rels))
	for _, r := range rels {
		byGUID[r.GUID] = r
	}

	pValid := byGUID["p-valid"]
	assert.Equal(t, "2026-11-15T14:30:00Z", pValid.PublishDate)
	assert.Equal(t, "https://ygg.local/torrent/101", pValid.InfoURL)
	assert.Equal(t, 618, pValid.Grabs)
	assert.Equal(t, []string{"freeleech", "internal"}, pValid.IndexerFlags)

	pZero := byGUID["p-zero"]
	assert.Equal(t, "", pZero.PublishDate)
	assert.Equal(t, "", pZero.InfoURL)

	tFL := byGUID["t-fl"]
	assert.Equal(t, "2026-11-10T11:00:00Z", tFL.PublishDate)
	assert.Equal(t, "https://tracker.local/details/42", tFL.InfoURL)
	assert.Equal(t, 84, tFL.Grabs)
	assert.Contains(t, tFL.IndexerFlags, "freeleech")

	tHL := byGUID["t-hl"]
	assert.Equal(t, "2026-11-10T17:00:00Z", tHL.PublishDate)
	assert.Contains(t, tHL.IndexerFlags, "halfleech")

	tQuarter := byGUID["t-quarter"]
	assert.Equal(t, "", tQuarter.PublishDate)
	assert.NotContains(t, tQuarter.IndexerFlags, "halfleech")
	assert.NotContains(t, tQuarter.IndexerFlags, "freeleech")
}
