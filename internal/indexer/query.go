package indexer

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// SearchQuery describes a single normalized query executed against indexers.
type SearchQuery struct {
	Query        string `json:"query"`
	Reason       string `json:"reason"`
	IsSeriesWide bool   `json:"-"`
}

var (
	// Trailing parenthetical year / disambiguation: "(2018)", "(1999-2005)", "(Série)", or long subtitles like "(Les Aventures Extraordinaires d')".
	reTrailingParenYear = regexp.MustCompile(`\s*\(\s*(?:19|20)\d{2}(?:\s*[-–]\s*(?:19|20)?\d{2,4})?\s*\)\s*$`)
	reTrailingLongParen = regexp.MustCompile(`\s*\([^)]{10,}\)\s*$`)
	// French elided articles at word start: l', d', qu', n', s', c', j', m', t'
	reFrenchElision = regexp.MustCompile(`(?i)\b(?:l|d|qu|n|s|c|j|m|t)['’]`)
	// English possessive / contraction apostrophes: "World's" -> "Worlds", "JoJo's" -> "JoJos", "World'" -> "World"
	reApostropheJoin = regexp.MustCompile(`['’]`)
	// Punctuation to convert to space.
	reSearchPunct = regexp.MustCompile(`[:;!?,"«»—–/\\\[\]{}()]+`)
	reMultiWS     = regexp.MustCompile(`\s+`)
	// Generic issue titles that don't help indexer searches (e.g. "Tome 13", "Volume 2", "#5").
	reGenericIssueTitle = regexp.MustCompile(`(?i)^(?:tome|volume|vol|chapitre|chapter|issue|num[eé]ro|n°|t|v|#)?\.?\s*0*\d+(?:\.\d+)?$`)
)

// NormalizeSearchTitle cleans a series or issue title for tracker/indexer searches:
// strips trailing disambiguation years/subtitles, resolves English possessives ("World's" -> "Worlds")
// and French elisions ("L'Incal" -> "Incal"), and strips noisy punctuation.
func NormalizeSearchTitle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}

	// Strip trailing year/subtitle parentheses (may appear nested/chained).
	for {
		next := reTrailingParenYear.ReplaceAllString(s, "")
		next = reTrailingLongParen.ReplaceAllString(next, "")
		next = strings.TrimSpace(next)
		if next == s {
			break
		}
		s = next
	}

	// Drop French elided prefixes ("L'Iris blanc" -> "Iris blanc", "d'Adèle" -> "Adèle")
	// so single-letter tokens don't break tracker full-text search.
	s = reFrenchElision.ReplaceAllString(s, " ")

	// Join remaining apostrophes without space ("World's End Harem" -> "Worlds End Harem").
	s = reApostropheJoin.ReplaceAllString(s, "")

	// Replace punctuation with spaces (keep hyphens inside words like "Blanc-Sec" or replace spaced hyphens).
	s = strings.ReplaceAll(s, " - ", " ")
	s = reSearchPunct.ReplaceAllString(s, " ")
	s = reMultiWS.ReplaceAllString(strings.TrimSpace(s), " ")
	return s
}

// FoldForTitleMatch normalizes a string to lowercase ASCII alphanumeric words for fuzzy album-title matching.
func FoldForTitleMatch(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	folded, _, err := transform.String(t, s)
	if err != nil {
		folded = s
	}
	folded = strings.ToLower(folded)
	folded = strings.ReplaceAll(folded, "œ", "oe")
	folded = strings.ReplaceAll(folded, "æ", "ae")
	folded = reFrenchElision.ReplaceAllString(folded, " ")
	folded = reApostropheJoin.ReplaceAllString(folded, "")

	var b strings.Builder
	lastSpace := true
	for _, r := range folded {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

// HasStandaloneIssueNumber reports whether text contains a standalone issue number token
// (such as "02" or zero-padded "0002" in "Sol 0002 (2020)") that is NOT a 4-digit year (1900-2099)
// and NOT part of any known series title (e.g. "14" in "District 14" or "1" in "Terminus 1").
// Used to guard numberless one-shot fallbacks so conflicting numbered files/releases are never
// misassigned to a one-shot slot.
func HasStandaloneIssueNumber(text string, seriesTitles ...string) bool {
	cleaned := reRelExt.ReplaceAllString(strings.TrimSpace(text), "")
	folded := FoldForTitleMatch(cleaned)
	if folded == "" {
		return false
	}

	// Collect, deduplicate, and sort known series titles by descending length so longer titles
	// (e.g. "district 14") are stripped before shorter prefixes (e.g. "district").
	seenTitles := make(map[string]bool, len(seriesTitles)*2)
	candidates := make([]string, 0, len(seriesTitles)*2)
	for _, st := range seriesTitles {
		for _, candidate := range []string{FoldForTitleMatch(st), FoldForTitleMatch(NormalizeSearchTitle(st))} {
			if candidate == "" || seenTitles[candidate] {
				continue
			}
			seenTitles[candidate] = true
			candidates = append(candidates, candidate)
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		return len(candidates[i]) > len(candidates[j])
	})

	padded := " " + folded + " "
	for _, candidate := range candidates {
		padded = strings.ReplaceAll(padded, " "+candidate+" ", " ")
	}

	for _, tok := range strings.Fields(padded) {
		if len(tok) < 1 || len(tok) > 4 {
			continue
		}
		allDigits := true
		for i := 0; i < len(tok); i++ {
			if tok[i] < '0' || tok[i] > '9' {
				allDigits = false
				break
			}
		}
		if !allDigits {
			continue
		}
		// Exempt 4-digit publication years (1900-2099), while flagging zero-padded numbers like "0002".
		if len(tok) == 4 && (strings.HasPrefix(tok, "19") || strings.HasPrefix(tok, "20")) {
			continue
		}
		return true
	}
	return false
}

// IsGenericIssueTitle reports whether an issue title is too short or purely a volume/issue number label.
func IsGenericIssueTitle(issueTitle, issueNumber string) bool {
	cleaned := NormalizeSearchTitle(issueTitle)
	if len([]rune(cleaned)) < 4 {
		return true
	}
	if reGenericIssueTitle.MatchString(cleaned) {
		return true
	}
	if issueNumber != "" && strings.EqualFold(cleaned, strings.TrimSpace(issueNumber)) {
		return true
	}
	return false
}

// BuildSearchQueries produces deduplicated queries optimized for BD/Comics/Manga indexers:
//  1. "{CleanSeries} {IssueNumber}" (targeted by issue number)
//  2. "{CleanSeries} {CleanIssueTitle}" (when issue title is meaningful, catches title-only releases)
//  3. "{CleanSeries}" (series-wide fallback, catches multi-volume packs like T01-T05 & alternate numbering)
//  4. For each configured custom alias: "{CleanAlias} {IssueNumber}" and "{CleanAlias}" (deduplicated).
func BuildSearchQueries(seriesTitle, issueNumber, issueTitle string, aliases ...string) []SearchQuery {
	cleanSeries := NormalizeSearchTitle(seriesTitle)
	if cleanSeries == "" {
		cleanSeries = strings.TrimSpace(seriesTitle)
	}
	if cleanSeries == "" {
		return nil
	}

	num := strings.TrimSpace(issueNumber)
	normalizedChanged := !strings.EqualFold(cleanSeries, strings.TrimSpace(seriesTitle))

	queries := make([]SearchQuery, 0, 3+len(aliases)*2)
	seen := make(map[string]bool)
	add := func(q, reason string, seriesWide bool) {
		q = strings.TrimSpace(reMultiWS.ReplaceAllString(q, " "))
		if q == "" {
			return
		}
		key := strings.ToLower(q)
		if seen[key] {
			return
		}
		seen[key] = true
		queries = append(queries, SearchQuery{Query: q, Reason: reason, IsSeriesWide: seriesWide})
	}

	if num != "" {
		reason := "series + #"
		if normalizedChanged {
			reason = "normalized + #"
		}
		add(cleanSeries+" "+num, reason, false)
	}

	if !IsGenericIssueTitle(issueTitle, num) {
		cleanIssue := NormalizeSearchTitle(issueTitle)
		if cleanIssue != "" && !strings.EqualFold(cleanIssue, cleanSeries) {
			add(cleanSeries+" "+cleanIssue, "series + album title", false)
		}
	}

	seriesReason := "series-wide (packs & variants)"
	if num == "" && normalizedChanged {
		seriesReason = "normalized series"
	} else if num == "" {
		seriesReason = "series"
	}
	add(cleanSeries, seriesReason, true)

	for _, rawAlias := range aliases {
		cleanAlias := NormalizeSearchTitle(rawAlias)
		if cleanAlias == "" {
			cleanAlias = strings.TrimSpace(rawAlias)
		}
		if cleanAlias == "" {
			continue
		}
		if num != "" {
			add(cleanAlias+" "+num, "alias + #", false)
		}
		add(cleanAlias, "alias", false)
	}

	return queries
}

var (
	reDateYear          = regexp.MustCompile(`^(19\d{2}|20\d{2})\b`)
	leadingArticlesFold = []string{"les ", "des ", "the ", "une ", "le ", "la ", "un ", "an ", "l ", "a "}
	// Trailing installment suffixes on already-folded Comic Vine / miniseries issue titles
	// (e.g. "come together part 1" -> "come together", "the hounds of pluto 1" -> "the hounds of pluto").
	reFoldedExplicitArcSuffix = regexp.MustCompile(`\s+(?:(?:part|pt|partie|chapter|chapitre|ch|book|livre|act|acte)\s+(?:\d+|one|two|three|four|five|six|seven|eight|nine|ten|i|ii|iii|iv|v|vi|vii|viii|ix|x)(?:\s+of\s+\d+)?|\d+\s+of\s+\d+|conclusion|finale)$`)
	reFoldedBareNumArcSuffix  = regexp.MustCompile(`\s+\d{1,2}$`)
)

// StripFoldedArcPartSuffix strips a trailing story-arc installment marker (such as "part 1",
// "pt 2", "chapter 3", "1 of 4", "conclusion", or a bare trailing number on multi-word titles)
// from an already-folded issue title. Returns "" when nothing was stripped or the base is too short.
func StripFoldedArcPartSuffix(foldedIssueTitle string) string {
	s := strings.TrimSpace(foldedIssueTitle)
	if s == "" {
		return ""
	}
	if base := strings.TrimSpace(reFoldedExplicitArcSuffix.ReplaceAllString(s, "")); base != s {
		if len([]rune(base)) >= 4 {
			return base
		}
		return ""
	}
	if base := strings.TrimSpace(reFoldedBareNumArcSuffix.ReplaceAllString(s, "")); base != s {
		if len(strings.Fields(base)) >= 2 && len([]rune(base)) >= 4 {
			return base
		}
	}
	return ""
}

// ExtractYearFromDate parses a leading 4-digit publication year (1900-2099) from an issue release_date.
func ExtractYearFromDate(dateStr string) int {
	m := reDateYear.FindStringSubmatch(strings.TrimSpace(dateStr))
	if len(m) < 2 {
		return 0
	}
	y, _ := strconv.Atoi(m[1])
	return y
}

// IsRegularIssueType reports whether a DB issue_type represents a regular single issue/volume/one-shot.
func IsRegularIssueType(issueType string) bool {
	return issueType == "" || issueType == "volume" || issueType == "issue" || issueType == "oneshot"
}

// IssueTypeMatchesRelease reports whether a DB issue_type is compatible with a parsed release type.
func IssueTypeMatchesRelease(issueType, releaseType string) bool {
	switch releaseType {
	case "special":
		return issueType == "special"
	case "omnibus":
		return issueType == "omnibus"
	case "volume":
		return IsRegularIssueType(issueType)
	default:
		return true
	}
}

// IssueNumbersMatch compares normalized issue numbers, treating omnibus numbers equivalently
// with or without the "int" prefix (e.g. Metron "1" vs parsed "int1") when issueType is "omnibus".
func IssueNumbersMatch(issueType, wantNum, parsedNum string) bool {
	if wantNum == "" || parsedNum == "" {
		return false
	}
	if wantNum == parsedNum {
		return true
	}
	if issueType == "omnibus" {
		w := strings.TrimPrefix(wantNum, "int")
		p := strings.TrimPrefix(parsedNum, "int")
		return w != "" && w == p
	}
	return false
}

// ReleaseYearMatchesIssue validates a release's parsed publication year against the target issue's
// release year with a ±1 year tolerance (for cover-date skew). When the issue has no release_date,
// releases predating seriesStartYear - 1 are rejected. Releases without a parsed year always pass.
func ReleaseYearMatchesIssue(releaseYear, issueYear, seriesStartYear int) bool {
	if releaseYear <= 0 {
		return true
	}
	if issueYear > 0 {
		diff := releaseYear - issueYear
		if diff < 0 {
			diff = -diff
		}
		return diff <= 1
	}
	if seriesStartYear > 0 && releaseYear < seriesStartYear-1 {
		return false
	}
	return true
}

// ReleaseYearMatchesPack validates a pack release's parsed year against the span of issue release years
// covered by the pack (with ±1 year tolerance). Falls back to seriesStartYear when issue years are unknown.
func ReleaseYearMatchesPack(releaseYear, minIssueYear, maxIssueYear, seriesStartYear int) bool {
	if releaseYear <= 0 {
		return true
	}
	if minIssueYear > 0 {
		if maxIssueYear < minIssueYear {
			maxIssueYear = minIssueYear
		}
		return releaseYear >= minIssueYear-1 && releaseYear <= maxIssueYear+1
	}
	if seriesStartYear > 0 && releaseYear < seriesStartYear-1 {
		return false
	}
	return true
}

func yearWithinOne(a, b int) bool {
	diff := a - b
	if diff < 0 {
		diff = -diff
	}
	return diff <= 1
}

// ReleaseYearsMatchIssue validates both a pre-marker series/run year and a post-marker issue
// publication year. When only a pre-marker year is present (e.g. "Batman (2016) #100" dated 2020
// or "Gaston (2023) T23" for 1957 Gaston), it is accepted if it matches either seriesStartYear ± 1
// or issueYear ± 1, and rejected if neither matches (including when start_year == 0).
func ReleaseYearsMatchIssue(ry ReleaseYears, issueYear, seriesStartYear int) (bool, int) {
	if ry.SeriesYear > 0 {
		if ry.IssueYear > 0 {
			if seriesStartYear > 0 && !yearWithinOne(ry.SeriesYear, seriesStartYear) {
				return false, ry.SeriesYear
			}
		} else {
			matchedSeries := seriesStartYear > 0 && yearWithinOne(ry.SeriesYear, seriesStartYear)
			matchedIssue := ReleaseYearMatchesIssue(ry.SeriesYear, issueYear, seriesStartYear)
			if !matchedSeries && !matchedIssue {
				return false, ry.SeriesYear
			}
		}
	}
	if !ReleaseYearMatchesIssue(ry.IssueYear, issueYear, seriesStartYear) {
		return false, ry.IssueYear
	}
	return true, 0
}

// ReleaseYearsMatchPack validates both a pre-marker series/run year and a post-marker pack
// publication year (against covered issues [minIssueYear-1, maxIssueYear+1]).
func ReleaseYearsMatchPack(ry ReleaseYears, minIssueYear, maxIssueYear, seriesStartYear int) (bool, int) {
	if ry.SeriesYear > 0 {
		if ry.IssueYear > 0 {
			if seriesStartYear > 0 && !yearWithinOne(ry.SeriesYear, seriesStartYear) {
				return false, ry.SeriesYear
			}
		} else {
			matchedSeries := seriesStartYear > 0 && yearWithinOne(ry.SeriesYear, seriesStartYear)
			matchedSpan := ReleaseYearMatchesPack(ry.SeriesYear, minIssueYear, maxIssueYear, seriesStartYear)
			if !matchedSeries && !matchedSpan {
				return false, ry.SeriesYear
			}
		}
	}
	if !ReleaseYearMatchesPack(ry.IssueYear, minIssueYear, maxIssueYear, seriesStartYear) {
		return false, ry.IssueYear
	}
	return true, 0
}

func stripLeadingArticleFold(s string) string {
	for _, art := range leadingArticlesFold {
		if strings.HasPrefix(s, art) {
			if rest := strings.TrimSpace(strings.TrimPrefix(s, art)); rest != "" {
				return rest
			}
		}
	}
	return s
}

func foldedPrefixVariants(foldedPrefix, foldedPub string) []string {
	seen := make(map[string]bool, 6)
	out := make([]string, 0, 6)
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	add(foldedPrefix)
	add(stripLeadingArticleFold(foldedPrefix))
	if foldedPub != "" {
		if strings.HasPrefix(foldedPrefix, foldedPub+" ") {
			noPub := strings.TrimSpace(strings.TrimPrefix(foldedPrefix, foldedPub+" "))
			add(noPub)
			add(stripLeadingArticleFold(noPub))
		}
		if strings.HasSuffix(foldedPrefix, " "+foldedPub) {
			noPub := strings.TrimSpace(strings.TrimSuffix(foldedPrefix, " "+foldedPub))
			add(noPub)
			add(stripLeadingArticleFold(noPub))
		}
	}
	return out
}

func containsWholeFoldedPhrase(haystack, needle string) bool {
	if haystack == "" || needle == "" {
		return false
	}
	return strings.Contains(" "+haystack+" ", " "+needle+" ")
}

// MatchesSeriesPrefixStrict verifies that a release title's series prefix (before any issue/pack/year marker)
// strictly matches one of the series titles/aliases — allowing optional leading articles, publisher prefix/suffix,
// known album titles, or known author tokens, while rejecting spin-offs, crossovers, and unrelated series
// (e.g. "Knight Terrors – Zatanna #1", "Zatanna – Bring Down The House #1", "DC W.I.P. – Absolute Batman #1").
func MatchesSeriesPrefixStrict(releaseTitle string, seriesTitles []string, publisher string, knownIssueTitles []string, authorTokens map[string]bool) bool {
	prefixes := ExtractSeriesPrefixes(releaseTitle)
	if len(prefixes) == 0 {
		return false
	}

	candSet := make(map[string]bool, len(seriesTitles)*4)
	var cands []string
	addCand := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !candSet[v] {
			candSet[v] = true
			cands = append(cands, v)
		}
	}
	for _, st := range seriesTitles {
		raw := FoldForTitleMatch(st)
		clean := FoldForTitleMatch(NormalizeSearchTitle(st))
		addCand(raw)
		addCand(stripLeadingArticleFold(raw))
		addCand(clean)
		addCand(stripLeadingArticleFold(clean))
	}
	if len(cands) == 0 {
		return false
	}

	foldedPub := FoldForTitleMatch(publisher)

	remainderMatches := func(rem string) bool {
		rem = strings.TrimSpace(rem)
		if rem == "" {
			return false
		}
		for _, it := range knownIssueTitles {
			if it == "" || candSet[it] {
				continue
			}
			if rem == it || containsWholeFoldedPhrase(rem, it) {
				return true
			}
			if arcBase := StripFoldedArcPartSuffix(it); arcBase != "" && !candSet[arcBase] && rem == arcBase {
				return true
			}
		}
		if len(authorTokens) > 0 {
			matched := 0
			for _, w := range strings.Fields(rem) {
				if len([]rune(w)) < 3 {
					continue
				}
				if !authorTokens[w] {
					return false
				}
				matched++
			}
			if matched > 0 {
				return true
			}
		}
		return false
	}

	for _, prefixRaw := range prefixes {
		fPrefix := FoldForTitleMatch(prefixRaw)
		fCleanPrefix := FoldForTitleMatch(NormalizeSearchTitle(prefixRaw))
		if fPrefix == "" && fCleanPrefix == "" {
			continue
		}
		pVars := foldedPrefixVariants(fPrefix, foldedPub)
		if fCleanPrefix != "" && fCleanPrefix != fPrefix {
			pVars = append(pVars, foldedPrefixVariants(fCleanPrefix, foldedPub)...)
		}
		for _, pv := range pVars {
			for _, cv := range cands {
				if pv == cv {
					return true
				}
				if strings.HasPrefix(pv, cv+" ") {
					rem := strings.TrimPrefix(pv, cv+" ")
					if remainderMatches(rem) {
						return true
					}
				}
			}
		}
	}
	return false
}
