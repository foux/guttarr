package indexer

import (
	"regexp"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// SearchQuery describes a single normalized query executed against indexers.
type SearchQuery struct {
	Query  string `json:"query"`
	Reason string `json:"reason"`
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
	add := func(q, reason string) {
		q = strings.TrimSpace(reMultiWS.ReplaceAllString(q, " "))
		if q == "" {
			return
		}
		key := strings.ToLower(q)
		if seen[key] {
			return
		}
		seen[key] = true
		queries = append(queries, SearchQuery{Query: q, Reason: reason})
	}

	if num != "" {
		reason := "series + #"
		if normalizedChanged {
			reason = "normalized + #"
		}
		add(cleanSeries+" "+num, reason)
	}

	if !IsGenericIssueTitle(issueTitle, num) {
		cleanIssue := NormalizeSearchTitle(issueTitle)
		if cleanIssue != "" && !strings.EqualFold(cleanIssue, cleanSeries) {
			add(cleanSeries+" "+cleanIssue, "series + album title")
		}
	}

	seriesReason := "series-wide (packs & variants)"
	if num == "" && normalizedChanged {
		seriesReason = "normalized series"
	} else if num == "" {
		seriesReason = "series"
	}
	add(cleanSeries, seriesReason)

	for _, rawAlias := range aliases {
		cleanAlias := NormalizeSearchTitle(rawAlias)
		if cleanAlias == "" {
			cleanAlias = strings.TrimSpace(rawAlias)
		}
		if cleanAlias == "" {
			continue
		}
		if num != "" {
			add(cleanAlias+" "+num, "alias + #")
		}
		add(cleanAlias, "alias")
	}

	return queries
}
