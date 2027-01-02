package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/notify"
	"github.com/google/uuid"
)

// EnrichedQueueItem extends a download client's queue item with Guttarr import state.
type EnrichedQueueItem struct {
	downloader.QueueItem
	LocalPath    string `json:"local_path,omitempty"`
	ImportState  string `json:"import_state"` // importing | downloading | stalled | pending_import | partial | needs_manual_import | imported
	ImportDetail string `json:"import_detail"`
	FileCount    int    `json:"file_count"`
}

// ImportFileCandidate represents one comic archive discovered inside a completed download.
type ImportFileCandidate struct {
	Path             string `json:"path"`
	RelativeName     string `json:"relative_name"`
	Format           string `json:"format"`
	SizeBytes        int64  `json:"size_bytes"`
	SeriesID         string `json:"series_id,omitempty"`
	IssueID          string `json:"issue_id,omitempty"`
	AlreadyOnDisk    bool   `json:"already_on_disk"`
	AlreadyImported  bool   `json:"already_imported,omitempty"`
	Importing        bool   `json:"importing,omitempty"`
	AltFormatSkipped bool   `json:"alt_format_skipped"`
	DefaultSelected  bool   `json:"default_selected"`
	Note             string `json:"note,omitempty"`
}

// ImportInspection describes all comic files discovered for a completed download and their auto-matches.
type ImportInspection struct {
	Title     string                `json:"title"`
	LocalPath string                `json:"local_path"`
	Files     []ImportFileCandidate `json:"files"`
}

// ManualImportItem specifies one user-confirmed file → (series, issue) mapping.
type ManualImportItem struct {
	Path            string `json:"path"`
	SeriesID        string `json:"series_id"`
	IssueID         string `json:"issue_id"`
	ReplaceExisting bool   `json:"replace_existing,omitempty"`
}

// ManualImportRequest executes a manual interactive import.
type ManualImportRequest struct {
	ReleaseTitle    string             `json:"release_title,omitempty"`
	ClientID        string             `json:"client_id,omitempty"`
	DownloadID      string             `json:"download_id,omitempty"`
	ApplyPostImport bool               `json:"apply_post_import,omitempty"`
	Items           []ManualImportItem `json:"items"`
}

// ManualImportResult summarizes a manual import execution.
type ManualImportResult struct {
	Imported         int      `json:"imported"`
	Skipped          int      `json:"skipped"`
	Errors           []string `json:"errors,omitempty"`
	PostImportAction string   `json:"post_import_action,omitempty"`
}

var (
	reStandaloneNum       = regexp.MustCompile(`(?i)(?:^|[\s._\-#(])0*(\d{1,3}(?:\.\d{1,2})?)(?:[\s._\-)]|$)`)
	reTrailingExt         = regexp.MustCompile(`(?i)\.(?:cbz|cbr|pdf|epub)$`)
	reFourDigitYearWord   = regexp.MustCompile(`\b(?:19|20)\d{2}\b`)
	reFrenchElisionImport = regexp.MustCompile(`(?i)\b(?:l|d|qu|n|s|c|j|m|t)'`)
	reTokenWithDecimal    = regexp.MustCompile(`(?:\d+\.\d+|[\p{L}\p{N}]+)`)
	reIsIssueNumToken     = regexp.MustCompile(`^0*(\d{1,3}(?:\.\d{1,2})?)$`)
)

func formatPreferenceRank(ext string) int {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(ext), ".")) {
	case "cbz":
		return 4
	case "cbr":
		return 3
	case "pdf":
		return 2
	case "epub":
		return 1
	default:
		return 0
	}
}

func hasExplicitIssueNumber(num string) bool {
	return num != "" && num != "INT" && num != "HS"
}

func commonLeadingTokenPrefix(na, nb string) string {
	toksA := strings.Fields(na)
	toksB := strings.Fields(nb)
	n := min(len(toksA), len(toksB))
	i := 0
	for i < n && toksA[i] == toksB[i] {
		i++
	}
	if i == 0 {
		return ""
	}
	return strings.Join(toksA[:i], " ")
}

// releaseTitlesConflict reports whether two cleaned release/download titles explicitly identify
// incompatible issues, issue types, or pack ranges (e.g. "#1" vs "#2", "#1" vs "#10",
// "#1-5" vs "#1-10", "#1-10" vs "#1", "#1-5" vs "#1.5", "#1" vs "HS1", or "#1" vs "Vol. 1 (TPB)").
func releaseTitlesConflict(cleanA, cleanB string) bool {
	if cleanA == cleanB {
		return false
	}
	pa := indexer.ParseReleaseTitle(cleanA)
	pb := indexer.ParseReleaseTitle(cleanB)

	// Resolve standalone zero-padded inferred numbers against the peer's explicit series prefix
	// (or shared leading tokens when both are inferred) so series-title numbers like "007" in
	// "James Bond 007 001 (2026)" are never mistaken for the issue number.
	switch {
	case pa.IssueNumberInferred && !pb.IssueNumberInferred:
		if prefixes := indexer.ExtractSeriesPrefixes(cleanB); len(prefixes) > 0 {
			pa = indexer.ResolveParsedForSeries(cleanA, pa, prefixes...)
		}
	case pb.IssueNumberInferred && !pa.IssueNumberInferred:
		if prefixes := indexer.ExtractSeriesPrefixes(cleanA); len(prefixes) > 0 {
			pb = indexer.ResolveParsedForSeries(cleanB, pb, prefixes...)
		}
	case pa.IssueNumberInferred && pb.IssueNumberInferred:
		if prefix := commonLeadingTokenPrefix(normalizeForMatch(cleanA), normalizeForMatch(cleanB)); prefix != "" {
			ra := indexer.ResolveParsedForSeries(cleanA, pa, prefix)
			rb := indexer.ResolveParsedForSeries(cleanB, pb, prefix)
			// Only adopt the prefix-resolved numbers when both titles still resolve to explicit
			// issue numbers after the shared prefix (e.g. "James Bond 007 001" vs "002"), so a
			// shared prefix that consumes the issue number itself (e.g. "Saga 001.5" vs "001.6"
			// or "Saga 001" vs "Saga 001 (TPB)") never clears the parsed issue markers.
			if hasExplicitIssueNumber(ra.IssueNumber) && hasExplicitIssueNumber(rb.IssueNumber) {
				pa, pb = ra, rb
			}
		}
	}

	if pa.IsPack && pb.IsPack {
		if pa.PackEnd > pa.PackStart && pb.PackEnd > pb.PackStart {
			return pa.PackStart != pb.PackStart || pa.PackEnd != pb.PackEnd
		}
		return false
	}

	if pa.IsPack != pb.IsPack {
		other := pb
		if !pa.IsPack {
			other = pa
		}
		if other.IssueType == "special" {
			return true
		}
		if other.IssueType == "volume" && other.IssueNumber != "" {
			return true
		}
		if other.IssueType == "omnibus" && hasExplicitIssueNumber(other.IssueNumber) {
			return true
		}
		return false
	}

	if pa.IssueNumber != "" && pb.IssueNumber != "" {
		if pa.IssueType != pb.IssueType {
			return true
		}
		if hasExplicitIssueNumber(pa.IssueNumber) && hasExplicitIssueNumber(pb.IssueNumber) &&
			normalizeIssueKey(pa.IssueNumber) != normalizeIssueKey(pb.IssueNumber) {
			return true
		}
	}

	if (pa.IssueType == "special") != (pb.IssueType == "special") {
		return true
	}

	return false
}

// releaseTitlesExactMatch reports whether two release/download titles normalize to the same
// non-empty token sequence without any parsed structural conflict (e.g. pack "#1-5" vs decimal "#1.5").
func releaseTitlesExactMatch(a, b string) bool {
	cleanA := reTrailingExt.ReplaceAllString(strings.TrimSpace(a), "")
	cleanB := reTrailingExt.ReplaceAllString(strings.TrimSpace(b), "")
	na := normalizeForMatch(cleanA)
	nb := normalizeForMatch(cleanB)
	if na == "" || nb == "" || na != nb {
		return false
	}
	return !releaseTitlesConflict(cleanA, cleanB)
}

// titlesOverlap compares an indexer release title with a torrent/download name,
// handling punctuation differences, trailing extensions, and reordered words (e.g. C411 swaps).
func titlesOverlap(a, b string) bool {
	cleanA := reTrailingExt.ReplaceAllString(strings.TrimSpace(a), "")
	cleanB := reTrailingExt.ReplaceAllString(strings.TrimSpace(b), "")
	na := normalizeForMatch(cleanA)
	nb := normalizeForMatch(cleanB)
	if na == "" || nb == "" {
		return false
	}
	if releaseTitlesConflict(cleanA, cleanB) {
		return false
	}
	if na == nb {
		return true
	}
	if strings.Contains(" "+na+" ", " "+nb+" ") || strings.Contains(" "+nb+" ", " "+na+" ") {
		return true
	}

	toksA := strings.Fields(na)
	toksB := strings.Fields(nb)
	setA := make(map[string]bool, len(toksA))
	for _, t := range toksA {
		setA[t] = true
	}
	setB := make(map[string]bool, len(toksB))
	for _, t := range toksB {
		setB[t] = true
	}
	minLen := min(len(setA), len(setB))
	if minLen < 3 {
		return false
	}

	common := 0
	for t := range setA {
		if setB[t] {
			common++
		}
	}
	return float64(common)/float64(minLen) >= 0.70
}

type seriesCandidateRow struct {
	id            string
	title         string
	normRaw       string
	normClean     string
	normPublisher string
	authorTokens  map[string]bool
	issueTitles   []string
}

func appendSeriesCandidates(out []seriesCandidateRow, id, title, aliasesRaw, publisher string) []seriesCandidateRow {
	normPub := normalizeForMatch(publisher)
	add := func(label string) {
		normRaw := normalizeForMatch(label)
		normClean := normalizeForMatch(indexer.NormalizeSearchTitle(label))
		if normRaw == "" && normClean == "" {
			return
		}
		out = append(out, seriesCandidateRow{
			id:            id,
			title:         label,
			normRaw:       normRaw,
			normClean:     normClean,
			normPublisher: normPub,
		})
	}
	add(title)
	if trimmed := strings.TrimSpace(aliasesRaw); trimmed != "" && trimmed != "[]" {
		var aliases []string
		if err := json.Unmarshal([]byte(trimmed), &aliases); err == nil {
			for _, a := range aliases {
				add(a)
			}
		}
	}
	return out
}

func populateSeriesContextOnCandidates(candidates []seriesCandidateRow, authorsBySeries map[string]map[string]bool, issueTitlesBySeries map[string][]string) {
	for i := range candidates {
		candidates[i].authorTokens = authorsBySeries[candidates[i].id]
		candidates[i].issueTitles = issueTitlesBySeries[candidates[i].id]
	}
}

func addAuthorTokens(dst map[string]bool, raw string) {
	for _, tok := range strings.Fields(normalizeForMatch(raw)) {
		if len([]rune(tok)) >= 3 {
			dst[tok] = true
		}
	}
}

func (s *Service) loadAllSeriesForMatch(ctx context.Context) []seriesCandidateRow {
	rows, err := s.db.QueryContext(ctx, "SELECT id, COALESCE(NULLIF(custom_title, ''), title), title, COALESCE(search_aliases, '[]'), COALESCE(publisher, '') FROM series")
	if err != nil {
		return nil
	}
	var out []seriesCandidateRow
	for rows.Next() {
		var id, effTitle, provTitle, aliasesRaw, publisher string
		if err := rows.Scan(&id, &effTitle, &provTitle, &aliasesRaw, &publisher); err == nil {
			out = appendSeriesCandidates(out, id, effTitle, aliasesRaw, publisher)
			if provTitle != "" && provTitle != effTitle {
				out = appendSeriesCandidates(out, id, provTitle, "", publisher)
			}
		}
	}
	_ = rows.Close()

	authorsBySeries := make(map[string]map[string]bool)
	issueTitlesBySeries := make(map[string][]string)
	if iRows, qErr := s.db.QueryContext(ctx, "SELECT series_id, number, title, COALESCE(writers, ''), COALESCE(artists, '') FROM issues"); qErr == nil {
		for iRows.Next() {
			var sid, num, title, writers, artists string
			if scanErr := iRows.Scan(&sid, &num, &title, &writers, &artists); scanErr == nil {
				if authorsBySeries[sid] == nil {
					authorsBySeries[sid] = make(map[string]bool)
				}
				addAuthorTokens(authorsBySeries[sid], writers)
				addAuthorTokens(authorsBySeries[sid], artists)
				if !indexer.IsGenericIssueTitle(title, num) {
					if folded := indexer.FoldForTitleMatch(title); folded != "" {
						issueTitlesBySeries[sid] = append(issueTitlesBySeries[sid], folded)
					}
				}
			}
		}
		_ = iRows.Close()
	}
	populateSeriesContextOnCandidates(out, authorsBySeries, issueTitlesBySeries)

	// Longest normalized series title/alias first so more specific names win over prefixes.
	sort.SliceStable(out, func(i, j int) bool {
		return len(out[i].normClean) > len(out[j].normClean)
	})
	return out
}

var leadingTitleArticles = []string{"les ", "des ", "the ", "une ", "le ", "la ", "un ", "an ", "l ", "a "}

func stripLeadingArticle(s string) string {
	for _, art := range leadingTitleArticles {
		if strings.HasPrefix(s, art) {
			if rest := strings.TrimSpace(strings.TrimPrefix(s, art)); rest != "" {
				return rest
			}
		}
	}
	return s
}

func prefixVariants(normPrefix, normPub string) []string {
	seen := make(map[string]bool, 6)
	out := make([]string, 0, 6)
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	add(normPrefix)
	add(stripLeadingArticle(normPrefix))
	if normPub != "" {
		if strings.HasPrefix(normPrefix, normPub+" ") {
			noPub := strings.TrimSpace(strings.TrimPrefix(normPrefix, normPub+" "))
			add(noPub)
			add(stripLeadingArticle(noPub))
		}
		if strings.HasSuffix(normPrefix, " "+normPub) {
			noPub := strings.TrimSpace(strings.TrimSuffix(normPrefix, " "+normPub))
			add(noPub)
			add(stripLeadingArticle(noPub))
		}
	}
	return out
}

func candidateTitleVariants(sr seriesCandidateRow) []string {
	seen := make(map[string]bool, 4)
	out := make([]string, 0, 4)
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	add(sr.normRaw)
	add(stripLeadingArticle(sr.normRaw))
	add(sr.normClean)
	add(stripLeadingArticle(sr.normClean))
	return out
}

func remainderMatchesKnownIssueOrAuthors(rem string, sr seriesCandidateRow) bool {
	rem = strings.TrimSpace(rem)
	if rem == "" {
		return false
	}
	// 1. Remainder matches or contains a known non-generic issue/album title of this series
	//    (folding both operands identically with FoldForTitleMatch so ligatures like œ/oe
	//    and French elisions like l'/d' match consistently, while excluding issue titles
	//    that merely repeat the series title itself).
	foldedRem := indexer.FoldForTitleMatch(rem)
	foldedSeriesRaw := indexer.FoldForTitleMatch(sr.normRaw)
	foldedSeriesClean := indexer.FoldForTitleMatch(sr.normClean)
	if foldedRem != "" {
		for _, it := range sr.issueTitles {
			if it == "" || it == foldedSeriesRaw || it == foldedSeriesClean {
				continue
			}
			if foldedRem == it || containsWholePhrase(foldedRem, it) {
				return true
			}
			if arcBase := indexer.StripFoldedArcPartSuffix(it); arcBase != "" && arcBase != foldedSeriesRaw && arcBase != foldedSeriesClean && foldedRem == arcBase {
				return true
			}
		}
	}
	// 2. Every significant token in the remainder belongs to the series's known writers/artists
	//    (e.g. "Crusaders.Bec.Carvalho.[INTEGRALE]").
	if len(sr.authorTokens) > 0 {
		words := strings.Fields(rem)
		matched := 0
		for _, w := range words {
			if len([]rune(w)) < 3 {
				continue
			}
			if !sr.authorTokens[w] {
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

// matchesSeriesCandidateStrict verifies that the release title's series prefix (before any
// issue/pack/year marker) strictly matches this series candidate — allowing optional leading
// articles, publisher prefixes, known authors, or known album titles, while rejecting
// unrelated releases that merely contain a common word (e.g. "Marque Pages", "Les Grandes Marques",
// "Space Hulk", "Alix Senator").
func matchesSeriesCandidateStrict(sr seriesCandidateRow, text string) bool {
	prefixes := indexer.ExtractSeriesPrefixes(text)
	if len(prefixes) == 0 {
		return false
	}

	cands := candidateTitleVariants(sr)
	if len(cands) == 0 {
		return false
	}

	for _, prefixRaw := range prefixes {
		normPrefix := normalizeForMatch(prefixRaw)
		normCleanPrefix := normalizeForMatch(indexer.NormalizeSearchTitle(prefixRaw))
		if normPrefix == "" && normCleanPrefix == "" {
			continue
		}

		pVars := prefixVariants(normPrefix, sr.normPublisher)
		if normCleanPrefix != "" && normCleanPrefix != normPrefix {
			pVars = append(pVars, prefixVariants(normCleanPrefix, sr.normPublisher)...)
		}

		for _, pv := range pVars {
			for _, cv := range cands {
				if pv == cv {
					return true
				}
				if strings.HasPrefix(pv, cv+" ") {
					rem := strings.TrimPrefix(pv, cv+" ")
					if remainderMatchesKnownIssueOrAuthors(rem, sr) {
						return true
					}
				}
			}
		}
	}
	return false
}

// matchSeriesStrict finds the best strictly matching series ID for a release title
// (used by RSS Sync and Auto-Search to prevent false-positive grabs).
func matchSeriesStrict(seriesList []seriesCandidateRow, text string) string {
	for _, sr := range seriesList {
		if matchesSeriesCandidateStrict(sr, text) {
			return sr.id
		}
	}
	return ""
}

// matchesSeriesStrictForID checks whether a release title strictly matches any title/alias
// belonging to the given seriesID.
func matchesSeriesStrictForID(seriesList []seriesCandidateRow, seriesID, text string) bool {
	for _, sr := range seriesList {
		if sr.id == seriesID && matchesSeriesCandidateStrict(sr, text) {
			return true
		}
	}
	return false
}

func matchSeriesInText(seriesList []seriesCandidateRow, text string) string {
	if sid := matchSeriesStrict(seriesList, text); sid != "" {
		return sid
	}
	// Fallback for local download filenames with arbitrary prefixes (e.g. "AAA_Worlds.End.Harem.T12.cbz"):
	// only allow substring whole-phrase matching for multi-word series titles (>= 2 words) so single-word
	// titles like "Marqués", "Hulk", "Saga", or "Alix" never false-match unrelated downloads.
	normText := normalizeForMatch(text)
	normCleanText := normalizeForMatch(indexer.NormalizeSearchTitle(text))
	if normText == "" {
		return ""
	}
	for _, sr := range seriesList {
		if len(strings.Fields(sr.normRaw)) >= 2 && containsWholePhrase(normText, sr.normRaw) {
			return sr.id
		}
		if len(strings.Fields(sr.normClean)) >= 2 && (containsWholePhrase(normText, sr.normClean) || containsWholePhrase(normCleanText, sr.normClean)) {
			return sr.id
		}
	}
	return ""
}

func containsWholePhrase(haystack, needle string) bool {
	if needle == "" || haystack == "" {
		return false
	}
	return strings.Contains(" "+haystack+" ", " "+needle+" ")
}

type issueCandidateRow struct {
	id         string
	number     string
	normNum    string
	issueType  string
	title      string
	foldedName string
	hasFile    bool
}

func (s *Service) loadSeriesIssuesForMatch(ctx context.Context, seriesID string) []issueCandidateRow {
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.id, i.number, i.issue_type, i.title,
		       EXISTS(SELECT 1 FROM book_files bf WHERE bf.issue_id = i.id) AS has_file
		FROM issues i
		WHERE i.series_id = ?
		ORDER BY i.sort_order ASC`, seriesID)
	if err != nil {
		return nil
	}
	var out []issueCandidateRow
	for rows.Next() {
		var r issueCandidateRow
		var hf int
		if err := rows.Scan(&r.id, &r.number, &r.issueType, &r.title, &hf); err == nil {
			r.normNum = normalizeIssueKey(r.number)
			r.hasFile = hf == 1
			if !indexer.IsGenericIssueTitle(r.title, r.number) {
				r.foldedName = indexer.FoldForTitleMatch(r.title)
			}
			out = append(out, r)
		}
	}
	_ = rows.Close()
	return out
}

func normalizeIssueKey(num string) string {
	cleaned := strings.ToLower(strings.TrimLeft(strings.TrimSpace(num), "#0"))
	if cleaned == "" && strings.TrimSpace(num) != "" {
		return "0"
	}
	return cleaned
}

// extractStandaloneNumberCandidates returns candidate standalone issue numbers from a filename.
// When a known series title appears in the filename, numbers immediately following the series title
// are returned left-to-right so e.g. "Hellboy in Hell 007 - The Hounds of Pluto 01 (2015)" or
// "Miniseries 001 (of 04)" picks 007 / 001 instead of trailing arc part / denominator numbers,
// while still skipping digits inside the series title (e.g. "District 14 03").
func extractStandaloneNumberCandidates(baseNoExt string, seriesTitles []string) []string {
	strippedYear := reFourDigitYearWord.ReplaceAllString(baseNoExt, " ")

	// Tokenize preserving decimal numbers (e.g. "007.5") and folded words (handling accents & apostrophes).
	tokenize := func(s string) []string {
		folded := strings.ReplaceAll(s, "’", "'")
		folded = reFrenchElisionImport.ReplaceAllString(folded, " ")
		folded = strings.ReplaceAll(folded, "'", "")
		rawTokens := reTokenWithDecimal.FindAllString(folded, -1)
		toks := make([]string, 0, len(rawTokens))
		for _, rt := range rawTokens {
			if dotIdx := strings.IndexByte(rt, '.'); dotIdx > 0 {
				frac := rt[dotIdx+1:]
				// Split dot-separated years like "007.2015" into ["007", "2015"] while keeping
				// genuine decimal issue numbers like "0007.5" or "12.50" intact.
				if len(frac) > 2 {
					toks = append(toks, rt[:dotIdx], frac)
					continue
				}
			}
			if reIsIssueNumToken.MatchString(rt) {
				toks = append(toks, rt)
			} else if f := indexer.FoldForTitleMatch(rt); f != "" {
				toks = append(toks, strings.Fields(f)...)
			}
		}
		return toks
	}
	// Keep years when anchoring the series title so titles like "Spider-Man 2099 007 - Part 01" match;
	// keep year-stripped tokens for the leading-number fallback so "2015 007 - Part 01" still picks 007.
	anchorTokens := tokenize(baseNoExt)
	tokens := tokenize(strippedYear)

	// Build candidate series token sequences sorted longest-first.
	type tokSeq struct{ toks []string }
	var seqs []tokSeq
	seenSeq := make(map[string]bool)
	for _, st := range seriesTitles {
		for _, cand := range []string{indexer.FoldForTitleMatch(st), indexer.FoldForTitleMatch(indexer.NormalizeSearchTitle(st))} {
			if cand == "" || seenSeq[cand] {
				continue
			}
			seenSeq[cand] = true
			if fields := strings.Fields(cand); len(fields) > 0 {
				seqs = append(seqs, tokSeq{toks: fields})
			}
		}
	}
	sort.SliceStable(seqs, func(i, j int) bool {
		return len(seqs[i].toks) > len(seqs[j].toks)
	})

	// Locate the longest series title matching as a contiguous token slice in the filename.
	afterSeriesIdx := -1
	for _, seq := range seqs {
		n := len(seq.toks)
		if n == 0 || n > len(anchorTokens) {
			continue
		}
		for start := 0; start <= len(anchorTokens)-n; start++ {
			match := true
			for k := 0; k < n; k++ {
				if anchorTokens[start+k] != seq.toks[k] {
					match = false
					break
				}
			}
			if match {
				afterSeriesIdx = start + n
				break
			}
		}
		if afterSeriesIdx >= 0 {
			break
		}
	}

	var out []string
	if afterSeriesIdx >= 0 {
		// Scan left-to-right immediately after the matched series title.
		for _, tok := range anchorTokens[afterSeriesIdx:] {
			if m := reIsIssueNumToken.FindStringSubmatch(tok); len(m) >= 2 {
				out = append(out, m[1])
			}
		}
		if len(out) > 0 {
			return out
		}
	}

	// Fallback when no series title matched (or no number followed it):
	// if the filename starts directly with a number (e.g. "007 - The Hounds of Pluto 01.cbr"),
	// prioritize that leading number first, then fall back right-to-left.
	if len(tokens) > 0 {
		if m := reIsIssueNumToken.FindStringSubmatch(tokens[0]); len(m) >= 2 {
			out = append(out, m[1])
		}
	}
	matches := reStandaloneNum.FindAllStringSubmatch(strippedYear, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		out = append(out, matches[i][1])
	}
	return out
}

func matchFileAgainstIssues(fileName string, issues []issueCandidateRow, seriesTitles ...string) (issueID string, alreadyOnDisk bool) {
	baseNoExt := reTrailingExt.ReplaceAllString(filepath.Base(strings.TrimSpace(fileName)), "")
	parsed := indexer.ResolveParsedForSeries(baseNoExt, indexer.ParseReleaseTitle(baseNoExt), seriesTitles...)

	// 1. Primary: explicit parsed issue number (T03, #3, Vol.3, HS1, INT1) when not a pack.
	//    Inferred standalone zero-padded numbers (e.g. "007" inside "James Bond 007 001.cbz")
	//    defer to series-aware matching in step 2 so numbers embedded in the series title never shadow
	//    the actual issue number.
	if !parsed.IsPack && parsed.IssueNumber != "" && !parsed.IssueNumberInferred {
		want := normalizeIssueKey(parsed.IssueNumber)
		for _, iss := range issues {
			if indexer.IssueNumbersMatch(iss.issueType, iss.normNum, want) && indexer.IssueTypeMatchesRelease(iss.issueType, parsed.IssueType) {
				return iss.id, iss.hasFile
			}
		}
	}

	// 2. Fallback: standalone number token in filename (prioritizing the first number immediately
	//    following the matched series title, e.g. "Hellboy in Hell 007 - The Hounds of Pluto 01",
	//    "James Bond 007 001.cbz").
	for _, tok := range extractStandaloneNumberCandidates(baseNoExt, seriesTitles) {
		if n, err := strconv.Atoi(strings.Split(tok, ".")[0]); err == nil && n >= 0 && n <= 999 {
			want := normalizeIssueKey(tok)
			for _, iss := range issues {
				if iss.normNum == want && indexer.IssueTypeMatchesRelease(iss.issueType, parsed.IssueType) {
					return iss.id, iss.hasFile
				}
			}
		}
	}

	// 2b. Secondary fallback for inferred zero-padded issue numbers (e.g. omnibus TPB forms
	//     like "Absolute Batman 001 (TPB)" -> INT1) when step 2 did not find a match.
	if !parsed.IsPack && parsed.IssueNumber != "" && parsed.IssueNumberInferred {
		want := normalizeIssueKey(parsed.IssueNumber)
		for _, iss := range issues {
			if indexer.IssueNumbersMatch(iss.issueType, iss.normNum, want) && indexer.IssueTypeMatchesRelease(iss.issueType, parsed.IssueType) {
				return iss.id, iss.hasFile
			}
		}
	}

	// 3. Fallback: non-generic album title contained in filename (e.g. "Le Retour de Lagaffe (2023).cbz"),
	//    excluding issue titles that merely repeat the series title itself (e.g. Issue #1 titled "Saga").
	excluded := make(map[string]bool, len(seriesTitles)*2)
	for _, st := range seriesTitles {
		if raw := indexer.FoldForTitleMatch(st); raw != "" {
			excluded[raw] = true
		}
		if clean := indexer.FoldForTitleMatch(indexer.NormalizeSearchTitle(st)); clean != "" {
			excluded[clean] = true
		}
	}
	foldedFile := indexer.FoldForTitleMatch(baseNoExt)
	if foldedFile != "" {
		bestLen := 0
		var best issueCandidateRow
		for _, iss := range issues {
			if iss.foldedName == "" || excluded[iss.foldedName] || (parsed.IssueType != "volume" && iss.issueType != parsed.IssueType) {
				continue
			}
			if len(iss.foldedName) > bestLen && strings.Contains(foldedFile, iss.foldedName) {
				bestLen = len(iss.foldedName)
				best = iss
			}
		}
		if bestLen > 0 {
			return best.id, best.hasFile
		}
	}

	return "", false
}

// matchOneShotFallback matches a numberless single-album file/download to a series' sole
// oneshot or single Comic Vine #1 issue ONLY after explicit filename, torrent-title, and history-target
// lookups fail, and only when neither the filename nor torrent title carries an explicit
// special/omnibus/volume marker or a conflicting standalone issue number.
func matchOneShotFallback(fileName, downloadTitle string, singleStem bool, seriesTitles []string, issues []issueCandidateRow) (string, bool) {
	var sole *issueCandidateRow
	regularCount := 0
	for i := range issues {
		if isRegularIssueType(issues[i].issueType) {
			sole = &issues[i]
			regularCount++
		}
	}
	if regularCount != 1 || sole == nil || (sole.issueType != "oneshot" && sole.normNum != "1") {
		return "", false
	}

	isCleanNumberless := func(raw string) bool {
		base := reTrailingExt.ReplaceAllString(filepath.Base(strings.TrimSpace(raw)), "")
		if base == "" {
			return true
		}
		p := indexer.ResolveParsedForSeries(base, indexer.ParseReleaseTitle(base), seriesTitles...)
		if p.IsPack || p.IssueNumber != "" || p.IssueType != "volume" {
			return false
		}
		return !indexer.HasStandaloneIssueNumber(base, seriesTitles...)
	}

	if !isCleanNumberless(fileName) {
		return "", false
	}
	if singleStem && strings.TrimSpace(downloadTitle) != "" && !isCleanNumberless(downloadTitle) {
		return "", false
	}
	return sole.id, sole.hasFile
}

type inspectContext struct {
	mappings       []RemotePathMapping
	history        []downloadHistoryEntry
	seriesList     []seriesCandidateRow
	issuesBySeries map[string][]issueCandidateRow
}

func (s *Service) newInspectContext(ctx context.Context) *inspectContext {
	mappings, _ := s.ListMappings(ctx)
	return &inspectContext{
		mappings:       mappings,
		history:        s.loadDownloadHistoryEntries(ctx),
		seriesList:     s.loadAllSeriesForMatch(ctx),
		issuesBySeries: make(map[string][]issueCandidateRow),
	}
}

func (s *Service) getIssuesForInspect(ctx context.Context, ic *inspectContext, sid string) []issueCandidateRow {
	if sid == "" {
		return nil
	}
	if list, ok := ic.issuesBySeries[sid]; ok {
		return list
	}
	list := s.loadSeriesIssuesForMatch(ctx, sid)
	ic.issuesBySeries[sid] = list
	return list
}

// InspectDownload scans a completed download path, auto-matches every comic file to a series/issue,
// and deduplicates multi-format duplicates using format preference (CBZ > CBR > PDF > EPUB).
// Optional pathFilter functions can restrict which discovered file paths are inspected (e.g. BrowseRoots confinement).
func (s *Service) InspectDownload(ctx context.Context, clientID, title, savePath string, pathFilter ...func(string) bool) (*ImportInspection, error) {
	ic := s.newInspectContext(ctx)
	return s.inspectDownloadWithContext(ctx, ic, clientID, title, savePath, pathFilter...)
}

func (s *Service) inspectDownloadWithContext(ctx context.Context, ic *inspectContext, clientID, title, savePath string, pathFilter ...func(string) bool) (*ImportInspection, error) {
	var localPath string
	if strings.TrimSpace(clientID) == "" {
		// Preserve literal backslashes and exact validated local directory names on Linux.
		localPath = filepath.Clean(strings.TrimSpace(savePath))
	} else {
		localPath = ResolveLocalPath(ic.mappings, clientID, savePath)
	}
	comicFiles := collectComicFiles(localPath)
	if len(pathFilter) > 0 && pathFilter[0] != nil {
		filtered := make([]string, 0, len(comicFiles))
		for _, p := range comicFiles {
			if pathFilter[0](p) {
				filtered = append(filtered, p)
			}
		}
		comicFiles = filtered
	}

	insp := &ImportInspection{
		Title:     title,
		LocalPath: localPath,
		Files:     make([]ImportFileCandidate, 0, len(comicFiles)),
	}
	if len(comicFiles) == 0 {
		return insp, nil
	}

	// Sort files deterministically (natural path order).
	sort.Strings(comicFiles)

	// Detect whether all files share a single filename stem (e.g. single file or multi-format CBZ+CBR+PDF of one album).
	distinctStems := make(map[string]bool)
	for _, fPath := range comicFiles {
		base := strings.ToLower(filepath.Base(fPath))
		stem := strings.TrimSuffix(base, strings.ToLower(filepath.Ext(base)))
		distinctStems[stem] = true
	}
	singleStem := len(distinctStems) <= 1

	histSeriesID, histIssueID := matchDownloadHistoryFromEntries(ic.history, title)
	if histSeriesID == "" {
		histSeriesID = matchSeriesInText(ic.seriesList, title)
	}

	for _, fPath := range comicFiles {
		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(fPath)), ".")
		var size int64
		if fi, err := os.Stat(fPath); err == nil {
			size = fi.Size()
		}
		relName := filepath.Base(fPath)
		if localPath != "" && localPath != fPath {
			if rel, err := filepath.Rel(localPath, fPath); err == nil && !strings.HasPrefix(rel, "..") {
				relName = filepath.ToSlash(rel)
			}
		}

		sid := histSeriesID
		if sid == "" {
			sid = matchSeriesInText(ic.seriesList, relName)
		}

		var issID string
		var alreadyOnDisk bool
		issues := s.getIssuesForInspect(ctx, ic, sid)
		if len(issues) > 0 {
			var sTitles []string
			for _, sc := range ic.seriesList {
				if sc.id == sid {
					sTitles = append(sTitles, sc.title)
				}
			}
			issID, alreadyOnDisk = matchFileAgainstIssues(relName, issues, sTitles...)
			// If single-file (or multi-format single album), also try matching against the torrent/folder title,
			// then trust download_history's exact issue_id if still unmatched.
			if issID == "" && singleStem {
				issID, alreadyOnDisk = matchFileAgainstIssues(title, issues, sTitles...)
			}
			if issID == "" && singleStem && histIssueID != "" && sid == histSeriesID {
				for _, iss := range issues {
					if iss.id == histIssueID {
						issID = iss.id
						alreadyOnDisk = iss.hasFile
						break
					}
				}
			}
			// Only fall back to a sole one-shot after explicit filename, download-title,
			// and download-history targets have been tried.
			if issID == "" {
				issID, alreadyOnDisk = matchOneShotFallback(relName, title, singleStem, sTitles, issues)
			}
		}

		alreadyImported := false
		if !alreadyOnDisk && sid != "" && issID != "" {
			latestStatus := latestHistoryStatusFor(ic.history, title, sid, issID)
			if latestStatus == "imported" || latestStatus == "deleted" {
				alreadyImported = true
			}
		}

		insp.Files = append(insp.Files, ImportFileCandidate{
			Path:            fPath,
			RelativeName:    relName,
			Format:          ext,
			SizeBytes:       size,
			SeriesID:        sid,
			IssueID:         issID,
			AlreadyOnDisk:   alreadyOnDisk,
			AlreadyImported: alreadyImported,
			Importing:       s.importGuard.isActive(fPath, sid, issID),
		})
	}

	// Deduplicate multi-format files targeting the exact same (series_id, issue_id):
	// prefer CBZ > CBR > PDF > EPUB so e.g. [CBZ].[CBR].[PDF] automatically picks CBZ.
	// IMPORTANT: Two files of the SAME format targeting the same issue are NOT alternate formats —
	// they signal a matching collision or distinct editions/scans. Never mark same-format collisions
	// as AltFormatSkipped (which would let remove_completed delete unimported files); clear the
	// colliding file's IssueID so it surfaces as an unmatched conflict and preserves the folder.
	indicesByTarget := make(map[string][]int)
	var targetOrder []string
	for i := range insp.Files {
		f := &insp.Files[i]
		if f.SeriesID == "" || f.IssueID == "" {
			continue
		}
		key := f.SeriesID + "|" + f.IssueID
		if _, exists := indicesByTarget[key]; !exists {
			targetOrder = append(targetOrder, key)
		}
		indicesByTarget[key] = append(indicesByTarget[key], i)
	}
	for _, key := range targetOrder {
		idxs := indicesByTarget[key]
		if len(idxs) <= 1 {
			continue
		}
		firstByFmt := make(map[string]int, len(idxs))
		uniqueFmtIdxs := make([]int, 0, len(idxs))
		for _, idx := range idxs {
			fmtKey := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(insp.Files[idx].Format), "."))
			if _, exists := firstByFmt[fmtKey]; !exists {
				firstByFmt[fmtKey] = idx
				uniqueFmtIdxs = append(uniqueFmtIdxs, idx)
			} else {
				insp.Files[idx].IssueID = ""
				insp.Files[idx].AlreadyOnDisk = false
				insp.Files[idx].AlreadyImported = false
				insp.Files[idx].AltFormatSkipped = false
				insp.Files[idx].Note = "Duplicate match conflict — select issue"
			}
		}
		if len(uniqueFmtIdxs) <= 1 {
			continue
		}
		bestIdx := uniqueFmtIdxs[0]
		bestRank := formatPreferenceRank(insp.Files[bestIdx].Format)
		for _, idx := range uniqueFmtIdxs[1:] {
			rank := formatPreferenceRank(insp.Files[idx].Format)
			if rank > bestRank {
				bestIdx = idx
				bestRank = rank
			}
		}
		bestFmtLabel := strings.ToUpper(insp.Files[bestIdx].Format)
		for _, idx := range uniqueFmtIdxs {
			if idx == bestIdx {
				continue
			}
			insp.Files[idx].AltFormatSkipped = true
			insp.Files[idx].Note = fmt.Sprintf("Alt format (%s preferred)", bestFmtLabel)
		}
	}

	// Set DefaultSelected: pre-select matched, non-duplicate-format files that are not yet on disk
	// and were not previously imported/deleted.
	// For unmatched files, pre-select only if there are no ready-to-import matched files (so stray extras in a pack
	// don't block importing the matched volumes).
	readyMatched := 0
	for i := range insp.Files {
		f := &insp.Files[i]
		if !f.AltFormatSkipped && !f.Importing && f.SeriesID != "" && f.IssueID != "" && !f.AlreadyOnDisk && !f.AlreadyImported {
			readyMatched++
		}
	}
	for i := range insp.Files {
		f := &insp.Files[i]
		switch {
		case f.Importing:
			f.DefaultSelected = false
			f.Note = "Currently importing"
		case f.AltFormatSkipped:
			f.DefaultSelected = false
		case f.SeriesID == "" || f.IssueID == "":
			f.DefaultSelected = readyMatched == 0
			if f.Note == "" {
				f.Note = "Select series & issue"
			}
		case f.AlreadyOnDisk:
			f.DefaultSelected = false
			f.Note = "Already on disk"
		case f.AlreadyImported:
			f.DefaultSelected = false
			f.Note = "Previously imported"
		default:
			f.DefaultSelected = true
			f.Note = "Ready to import"
		}
	}

	return insp, nil
}

// ListEnrichedQueue returns the unified download queue annotated with Guttarr import state
// and sorted by actionable priority (importing → downloading → needs_manual_import → partial → pending_import → stalled → imported).
func (s *Service) ListEnrichedQueue(ctx context.Context) ([]EnrichedQueueItem, error) {
	items, _, _, err := s.listEnrichedQueueWithHealth(ctx)
	if err != nil {
		return nil, err
	}
	s.applyActiveImportOverlay(items)
	return items, nil
}

func (s *Service) listEnrichedQueueWithHealth(ctx context.Context) ([]EnrichedQueueItem, bool, int, error) {
	if s.downloaders == nil {
		return []EnrichedQueueItem{}, false, 0, nil
	}
	report, err := s.downloaders.ListQueueWithStatus(ctx)
	if err != nil {
		return nil, false, 0, err
	}
	allHealthy := len(report.FailedClients) == 0
	rawItems := report.Items

	// Load mappings, series matching context, and download history ONCE for the entire queue snapshot.
	var ic *inspectContext
	var mappings []RemotePathMapping
	hasCompleted := false
	for _, item := range rawItems {
		if item.Status == "completed" {
			hasCompleted = true
			break
		}
	}
	if hasCompleted {
		ic = s.newInspectContext(ctx)
		mappings = ic.mappings
	} else {
		mappings, _ = s.ListMappings(ctx)
	}

	var importedTitles []string
	if ic != nil {
		for _, h := range ic.history {
			if (h.status == "imported" || h.status == "deleted") && h.title != "" {
				importedTitles = append(importedTitles, h.title)
			}
		}
	}

	out := make([]EnrichedQueueItem, 0, len(rawItems))
	for _, item := range rawItems {
		localPath := ResolveLocalPath(mappings, item.ClientID, item.SavePath)
		eq := EnrichedQueueItem{
			QueueItem: item,
			LocalPath: localPath,
		}

		if item.Status != "completed" {
			switch item.Status {
			case "stalled":
				eq.ImportState = "stalled"
				eq.ImportDetail = "Stalled (no peers / 0 B/s)"
			case "paused":
				eq.ImportState = "stalled"
				eq.ImportDetail = "Paused in download client"
			case "error":
				eq.ImportState = "stalled"
				eq.ImportDetail = "Download error"
				if strings.TrimSpace(item.ErrorMessage) != "" {
					eq.ImportDetail = strings.TrimSpace(item.ErrorMessage)
				}
			case "queued":
				eq.ImportState = "downloading"
				eq.ImportDetail = "Queued"
			case "retrying":
				eq.ImportState = "downloading"
				if item.MaxRetries > 0 {
					eq.ImportDetail = fmt.Sprintf("Retrying (%d/%d)", item.RetryCount, item.MaxRetries)
				} else {
					eq.ImportDetail = "Retrying"
				}
			default:
				eq.ImportState = "downloading"
				if item.Status != "" {
					eq.ImportDetail = strings.ToUpper(item.Status[:1]) + item.Status[1:]
				} else {
					eq.ImportDetail = "Downloading"
				}
			}
			out = append(out, eq)
			continue
		}

		insp, err := s.inspectDownloadWithContext(ctx, ic, item.ClientID, item.Title, item.SavePath)
		if err != nil || len(insp.Files) == 0 {
			if hasImportedHistoryMatch(importedTitles, item.Title) {
				eq.ImportState = "imported"
				eq.ImportDetail = "Imported into library"
			} else {
				eq.ImportState = "needs_manual_import"
				eq.ImportDetail = "No comic files found at mapped path"
			}
			out = append(out, eq)
			continue
		}

		eq.FileCount = len(insp.Files)
		readyNew := 0
		alreadyOwned := 0
		alreadyImported := 0
		unmatched := 0
		for _, f := range insp.Files {
			if f.AltFormatSkipped {
				continue
			}
			if f.SeriesID == "" || f.IssueID == "" {
				unmatched++
			} else if f.AlreadyOnDisk {
				alreadyOwned++
			} else if f.AlreadyImported {
				alreadyImported++
			} else {
				readyNew++
			}
		}

		switch {
		case readyNew == 0 && unmatched == 0 && (alreadyOwned > 0 || alreadyImported > 0 || hasImportedHistoryMatch(importedTitles, item.Title)):
			eq.ImportState = "imported"
			switch {
			case alreadyOwned == 1:
				eq.ImportDetail = "Imported (1 file in library)"
			case alreadyOwned > 1:
				eq.ImportDetail = fmt.Sprintf("Imported (%d files in library)", alreadyOwned)
			case alreadyImported > 0:
				eq.ImportDetail = "Previously imported (file removed from library)"
			default:
				eq.ImportDetail = "Imported into library"
			}
		case unmatched > 0 && alreadyOwned == 0 && alreadyImported == 0 && readyNew == 0:
			eq.ImportState = "needs_manual_import"
			eq.ImportDetail = fmt.Sprintf("%d unmatched file(s) — select series & issue", unmatched)
		case unmatched > 0 || (readyNew > 0 && (alreadyOwned > 0 || alreadyImported > 0)):
			eq.ImportState = "partial"
			parts := make([]string, 0, 3)
			if readyNew > 0 {
				parts = append(parts, fmt.Sprintf("%d new to import", readyNew))
			}
			if alreadyOwned > 0 {
				parts = append(parts, fmt.Sprintf("%d on disk", alreadyOwned))
			}
			if alreadyImported > 0 {
				parts = append(parts, fmt.Sprintf("%d previously imported", alreadyImported))
			}
			if unmatched > 0 {
				parts = append(parts, fmt.Sprintf("%d unmatched", unmatched))
			}
			eq.ImportDetail = strings.Join(parts, " · ")
		case readyNew > 0:
			eq.ImportState = "pending_import"
			eq.ImportDetail = fmt.Sprintf("Ready: %d file(s) awaiting auto-import", readyNew)
		default:
			eq.ImportState = "needs_manual_import"
			eq.ImportDetail = "Review files to import"
		}

		out = append(out, eq)
	}

	sort.SliceStable(out, func(i, j int) bool {
		ri := importStatePriority(out[i].ImportState)
		rj := importStatePriority(out[j].ImportState)
		if ri != rj {
			return ri < rj
		}
		ai, aj := out[i].AddedAt, out[j].AddedAt
		if ai != nil && aj != nil && !ai.Equal(*aj) {
			return ai.After(*aj)
		}
		if (ai != nil) != (aj != nil) {
			return ai != nil
		}
		return strings.ToLower(out[i].Title) < strings.ToLower(out[j].Title)
	})

	return out, allHealthy, report.QueriedCount, nil
}

func importStatePriority(state string) int {
	switch state {
	case "importing":
		return 0
	case "downloading":
		return 1
	case "needs_manual_import":
		return 2
	case "partial":
		return 3
	case "pending_import":
		return 4
	case "stalled":
		return 5
	case "imported":
		return 6
	default:
		return 7
	}
}

// ExecuteManualImport imports the user-selected file → (series, issue) mappings using the full pipeline
// (hardlink/convert, rename, auto-enrichment, and ComicInfo.xml embedding).
func (s *Service) ExecuteManualImport(ctx context.Context, req ManualImportRequest) (*ManualImportResult, error) {
	if s.files == nil {
		return nil, errors.New("file service unavailable")
	}
	if len(req.Items) == 0 {
		return nil, errors.New("at least one file must be selected for import")
	}

	settings, err := s.files.GetSettings(ctx)
	if err != nil {
		return nil, err
	}

	res := &ManualImportResult{}
	importedPaths := make([]string, 0, len(req.Items))
	seenTargets := make(map[string]bool)
	conflictCount := 0
	attemptedLease := false
	var firstConflictErr error
	queueKey := ""
	if strings.TrimSpace(req.ClientID) != "" && strings.TrimSpace(req.DownloadID) != "" {
		queueKey = strings.TrimSpace(req.ClientID) + "|" + strings.TrimSpace(req.DownloadID)
	}
	type importNotifyBatch struct {
		seriesID     string
		issueIDs     []string
		sourceFormat string
		mixedFormat  bool
	}
	var manualBatches []*importNotifyBatch
	batchBySeries := make(map[string]*importNotifyBatch)

	for itemIdx, item := range req.Items {
		cleanPath := filepath.Clean(strings.TrimSpace(item.Path))
		if cleanPath == "" || !isComicExt(cleanPath) {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: unsupported comic file", item.Path))
			continue
		}
		if strings.TrimSpace(item.SeriesID) == "" || strings.TrimSpace(item.IssueID) == "" {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: series and issue are required", filepath.Base(cleanPath)))
			continue
		}
		targetKey := item.SeriesID + "|" + item.IssueID
		if seenTargets[targetKey] {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: duplicate target issue selected", filepath.Base(cleanPath)))
			continue
		}
		seenTargets[targetKey] = true

		fi, statErr := os.Lstat(cleanPath)
		if statErr != nil || !fi.Mode().IsRegular() {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: regular file not found on disk", filepath.Base(cleanPath)))
			continue
		}

		// Verify (series_id, issue_id) ownership before replacing or importing any file.
		var ownsIssue int
		if err := s.db.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM issues WHERE id = ? AND series_id = ?",
			item.IssueID, item.SeriesID,
		).Scan(&ownsIssue); err != nil || ownsIssue == 0 {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: target issue does not belong to selected series", filepath.Base(cleanPath)))
			continue
		}

		// Check whether target issue already has a file in library.
		var existingFileID, existingRelPath string
		_ = s.db.QueryRowContext(ctx,
			"SELECT id, relative_path FROM book_files WHERE issue_id = ? AND series_id = ? LIMIT 1",
			item.IssueID, item.SeriesID,
		).Scan(&existingFileID, &existingRelPath)

		if existingFileID != "" && !item.ReplaceExisting {
			res.Skipped++
			continue
		}

		srcExt := detectedSourceFormat(cleanPath)

		releaseLease, leaseErr := s.importGuard.acquire(activeImportEntry{
			sourcePath: cleanPath,
			targetKey:  targetKey,
			queueKey:   queueKey,
			fileName:   filepath.Base(cleanPath),
			source:     "manual",
			fileIndex:  itemIdx + 1,
			fileTotal:  len(req.Items),
		})
		if leaseErr != nil {
			conflictCount++
			if firstConflictErr == nil {
				firstConflictErr = leaseErr
			}
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", filepath.Base(cleanPath), leaseErr))
			continue
		}
		attemptedLease = true
		s.broadcastActiveImportOverlay()

		// When replacing an existing file and Recycle Bin is configured, stage the old file first
		// so same-filename replacements (e.g. .cbz -> .cbz) preserve the old file cleanly and roll back on failure.
		var existingSeriesDir, existingFolderName, existingAbs, stagedBackupPath string
		if existingFileID != "" && existingRelPath != "" {
			var rfPath, folderName string
			_ = s.db.QueryRowContext(ctx, `
				SELECT rf.path, s.folder_name
				FROM series s JOIN root_folders rf ON rf.id = s.root_folder_id
				WHERE s.id = ?`, item.SeriesID,
			).Scan(&rfPath, &folderName)
			if rfPath != "" {
				existingSeriesDir = filepath.Join(rfPath, folderName)
				existingFolderName = folderName
				candAbs := filepath.Join(existingSeriesDir, filepath.FromSlash(existingRelPath))
				if files.EnsurePathConfined(existingSeriesDir, candAbs, false) == nil {
					existingAbs = candAbs
				}
			}
		}
		recycleEnabled := settings.RecycleBinEnabled && strings.TrimSpace(settings.RecycleBinPath) != ""
		if existingAbs != "" && recycleEnabled && filepath.Clean(cleanPath) != filepath.Clean(existingAbs) {
			if fi, stErr := os.Lstat(existingAbs); stErr == nil && fi.Mode().IsRegular() && fi.Mode()&os.ModeSymlink == 0 {
				bak := filepath.Join(filepath.Dir(existingAbs), ".guttarr-bak-"+uuid.NewString()[:8])
				if renErr := os.Rename(existingAbs, bak); renErr != nil {
					releaseLease()
					s.broadcastActiveImportOverlay()
					res.Errors = append(res.Errors, fmt.Sprintf("%s: failed to stage existing file for recycle bin: %v", filepath.Base(cleanPath), renErr))
					continue
				}
				stagedBackupPath = bak
			}
		}

		importedRel, err := func() (string, error) {
			defer releaseLease()
			return s.importSingleFile(ctx, settings, item.SeriesID, item.IssueID, cleanPath)
		}()
		if err != nil {
			if stagedBackupPath != "" {
				if restErr := os.Rename(stagedBackupPath, existingAbs); restErr != nil {
					res.Errors = append(res.Errors, fmt.Sprintf("%s: %v (also failed to restore previous file from backup %s: %v)",
						filepath.Base(cleanPath), err, filepath.Base(stagedBackupPath), restErr))
					continue
				}
			}
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", filepath.Base(cleanPath), err))
			continue
		}

		// Clean up or recycle the replaced file and old DB row ONLY after the new import succeeded.
		if stagedBackupPath != "" {
			recycled, _, rbErr := files.MoveFileToRecycleBin(ctx, s.db, stagedBackupPath, existingFolderName, filepath.Base(existingRelPath))
			if rbErr != nil {
				slog.Warn("failed to move replaced file to recycle bin", "file", existingRelPath, "backup", stagedBackupPath, "error", rbErr)
				res.Errors = append(res.Errors, fmt.Sprintf("%s: imported replacement, but failed to move previous file to Recycle Bin (retained backup %s): %v",
					filepath.Base(cleanPath), filepath.Base(stagedBackupPath), rbErr))
			}
			if !recycled && rbErr == nil {
				_ = os.Remove(stagedBackupPath)
			}
		}
		if existingFileID != "" && filepath.ToSlash(existingRelPath) != importedRel {
			if stagedBackupPath == "" && existingAbs != "" {
				recycled, _, rbErr := files.MoveFileToRecycleBin(ctx, s.db, existingAbs, existingFolderName, filepath.Base(existingRelPath))
				if rbErr != nil {
					slog.Warn("failed to move replaced file to recycle bin", "file", existingRelPath, "error", rbErr)
					res.Errors = append(res.Errors, fmt.Sprintf("%s: imported replacement, but failed to move previous file %s to Recycle Bin: %v",
						filepath.Base(cleanPath), filepath.Base(existingRelPath), rbErr))
				} else if !recycled {
					_ = os.Remove(existingAbs)
				}
			}
			_, _ = s.db.ExecContext(ctx, "DELETE FROM book_files WHERE id = ? AND series_id = ?", existingFileID, item.SeriesID)
		}

		s.markHistoryImported(ctx, item.SeriesID, item.IssueID, req.ReleaseTitle, req.ClientID)
		res.Imported++
		importedPaths = append(importedPaths, cleanPath)

		b, ok := batchBySeries[item.SeriesID]
		if !ok {
			b = &importNotifyBatch{seriesID: item.SeriesID, sourceFormat: srcExt}
			batchBySeries[item.SeriesID] = b
			manualBatches = append(manualBatches, b)
		} else if b.sourceFormat != srcExt {
			b.mixedFormat = true
		}
		b.issueIDs = append(b.issueIDs, item.IssueID)
	}

	if res.Imported == 0 && res.Skipped == 0 && conflictCount > 0 && conflictCount == len(res.Errors) {
		return nil, firstConflictErr
	}

	if s.notifier != nil && len(manualBatches) > 0 {
		notifyCtx, cancelNotify := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancelNotify()
		for _, b := range manualBatches {
			ev := notify.Event{
				Type:         notify.EventImport,
				SeriesID:     b.seriesID,
				ReleaseTitle: req.ReleaseTitle,
			}
			if !b.mixedFormat {
				ev.SourceFormat = b.sourceFormat
			}
			if len(b.issueIDs) == 1 {
				ev.IssueID = b.issueIDs[0]
			} else {
				ev.IssueIDs = b.issueIDs
			}
			_ = s.notifier.DispatchEvent(notifyCtx, ev)
		}
	}

	if res.Imported > 0 && len(res.Errors) == 0 && req.ApplyPostImport &&
		strings.TrimSpace(req.ClientID) != "" && strings.TrimSpace(req.DownloadID) != "" && s.downloaders != nil {
		mappings, _ := s.ListMappings(ctx)
		localPath, lookupErr := s.resolveCompletedQueueItemForFiles(ctx, mappings, req.ClientID, req.DownloadID, importedPaths)
		if lookupErr != nil {
			slog.Warn("manual import post-import action rejected",
				"client_id", req.ClientID, "download_id", req.DownloadID, "error", lookupErr)
			res.Errors = append(res.Errors, fmt.Sprintf("post-import action skipped: %v", lookupErr))
		} else {
			desc, postErr := s.applyPostImportAction(ctx, req.ClientID, req.DownloadID, localPath, req.ReleaseTitle, mappings)
			if desc != "" {
				res.PostImportAction = desc
			}
			if postErr != nil {
				if errors.Is(postErr, ErrImportInProgress) {
					s.recordPendingPostImport(req.ClientID+"|"+req.DownloadID, pendingPostImportAction{
						clientID:   req.ClientID,
						downloadID: req.DownloadID,
						title:      req.ReleaseTitle,
						localPath:  localPath,
					})
				}
				slog.Warn("manual import post-import client action failed",
					"client_id", req.ClientID, "download_id", req.DownloadID, "error", postErr)
				res.Errors = append(res.Errors, fmt.Sprintf("post-import action failed: %v", postErr))
			}
		}
	}

	if attemptedLease || res.Imported > 0 {
		refreshCtx, cancelRefresh := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancelRefresh()
		s.refreshQueueAfterImport(refreshCtx)
	}

	return res, nil
}

type downloadHistoryEntry struct {
	seriesID string
	issueID  string
	title    string
	status   string
}

func (s *Service) loadDownloadHistoryEntries(ctx context.Context) []downloadHistoryEntry {
	var history []downloadHistoryEntry
	if hRows, err := s.db.QueryContext(ctx, `
		SELECT COALESCE(series_id, ''), COALESCE(issue_id, ''), release_title, status
		FROM download_history
		WHERE status IN ('grabbed', 'imported', 'deleted')
		ORDER BY created_at DESC, rowid DESC`); err == nil {
		for hRows.Next() {
			var e downloadHistoryEntry
			if err := hRows.Scan(&e.seriesID, &e.issueID, &e.title, &e.status); err == nil {
				history = append(history, e)
			}
		}
		_ = hRows.Close()
	}
	return history
}

func matchDownloadHistoryFromEntries(history []downloadHistoryEntry, releaseTitle string) (seriesID, issueID string) {
	for _, e := range history {
		if e.seriesID == "" {
			continue
		}
		if releaseTitlesExactMatch(e.title, releaseTitle) {
			return e.seriesID, e.issueID
		}
	}
	for _, e := range history {
		if e.seriesID == "" {
			continue
		}
		if titlesOverlap(e.title, releaseTitle) {
			return e.seriesID, e.issueID
		}
	}
	return "", ""
}

// latestHistoryStatusFor returns the status of the newest download_history entry matching
// this completed download and target (seriesID, issueID).
//   - A newer explicit grab ("grabbed") matches either exact issue_id or pack-level (issue_id == "")
//     so explicitly re-grabbing a release always allows auto-import again.
//   - Import suppression ("imported" or "deleted") requires exact per-issue evidence (e.issueID == issueID)
//     so a partial failure on one file of a multi-volume pack never suppresses retrying the failed issue.
func latestHistoryStatusFor(history []downloadHistoryEntry, torrentTitle, seriesID, issueID string) string {
	for _, e := range history {
		if e.seriesID != "" && e.seriesID != seriesID {
			continue
		}
		if e.status == "grabbed" {
			if e.issueID != "" && e.issueID != issueID {
				continue
			}
			if e.issueID == "" && e.seriesID != seriesID {
				continue
			}
			if titlesOverlap(e.title, torrentTitle) {
				return e.status
			}
			continue
		}
		if e.issueID == "" || e.issueID != issueID {
			continue
		}
		if titlesOverlap(e.title, torrentTitle) {
			return e.status
		}
	}
	return ""
}

func hasImportedHistoryMatch(importedTitles []string, torrentTitle string) bool {
	for _, t := range importedTitles {
		if titlesOverlap(t, torrentTitle) {
			return true
		}
	}
	return false
}

func (s *Service) markHistoryImported(ctx context.Context, seriesID, issueID, torrentTitle, clientID string) {
	// Update any matching grabbed history entries (by issue_id or token-overlap title),
	// and always ensure durable per-issue 'imported' evidence exists for issueID while
	// inheriting the original indexer_name and protocol (e.g. GetComics / ddl for pack imports).
	type hRow struct{ id, seriesID, issueID, title, indexerName, protocol string }
	var grabbed []hRow
	if rows, err := s.db.QueryContext(ctx,
		"SELECT id, COALESCE(series_id, ''), COALESCE(issue_id, ''), release_title, COALESCE(indexer_name, ''), COALESCE(protocol, '') FROM download_history WHERE status = 'grabbed' ORDER BY created_at DESC, rowid DESC",
	); err == nil {
		for rows.Next() {
			var r hRow
			if err := rows.Scan(&r.id, &r.seriesID, &r.issueID, &r.title, &r.indexerName, &r.protocol); err == nil {
				grabbed = append(grabbed, r)
			}
		}
		_ = rows.Close()
	}

	now := time.Now().UTC()
	recordedForIssue := false
	inheritedIndexer := ""
	inheritedProtocol := ""
	fuzzyIndexer := ""
	fuzzyProtocol := ""
	for _, g := range grabbed {
		if torrentTitle == "" || !titlesOverlap(g.title, torrentTitle) {
			continue
		}
		exactTitle := releaseTitlesExactMatch(g.title, torrentTitle)
		sameSeries := seriesID == "" || g.seriesID == "" || g.seriesID == seriesID
		sameIssue := issueID == "" || g.issueID == "" || g.issueID == issueID
		// A fuzzy overlap against a grabbed row belonging to another series or another
		// issue is a separate download (e.g. sibling issues or homonymous reboot runs),
		// not this one. Keep exact-title matches so importing a mis-targeted grab or
		// omnibus onto a different issue/series still marks it imported and clears its
		// stale 'downloading' status.
		if (!sameSeries || !sameIssue) && !exactTitle {
			continue
		}
		if sameSeries {
			exactMatch := exactTitle || (issueID != "" && g.issueID == issueID)
			if exactMatch {
				if inheritedIndexer == "" && g.indexerName != "" && g.indexerName != "manual" {
					inheritedIndexer = g.indexerName
				}
				if inheritedProtocol == "" && g.protocol != "" {
					inheritedProtocol = g.protocol
				}
			} else {
				if fuzzyIndexer == "" && g.indexerName != "" && g.indexerName != "manual" {
					fuzzyIndexer = g.indexerName
				}
				if fuzzyProtocol == "" && g.protocol != "" {
					fuzzyProtocol = g.protocol
				}
			}
		}
		_, _ = s.db.ExecContext(ctx, "UPDATE download_history SET status = 'imported' WHERE id = ?", g.id)
		if issueID == "" || g.issueID == issueID {
			recordedForIssue = true
		}
		if g.issueID != "" && g.issueID != issueID {
			s.resetDownloadingIssue(ctx, g.issueID, now)
		}
	}
	if issueID != "" {
		res, err := s.db.ExecContext(ctx, "UPDATE download_history SET status = 'imported' WHERE issue_id = ? AND status = 'grabbed'", issueID)
		if err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				recordedForIssue = true
			}
		}
	}
	if !recordedForIssue && torrentTitle != "" {
		// For subsequent files in a pack (after file #1 flipped the pack's grabbed row to 'imported'),
		// prefer an exact title match from prior history over any fuzzy overlap from grabbed rows.
		if inheritedIndexer == "" || inheritedProtocol == "" {
			type priorRow struct{ seriesID, title, indexerName, protocol string }
			var prior []priorRow
			if pRows, pErr := s.db.QueryContext(ctx, `
				SELECT COALESCE(series_id, ''), release_title, COALESCE(indexer_name, ''), COALESCE(protocol, '')
				FROM download_history
				WHERE status IN ('grabbed', 'imported') AND indexer_name != '' AND indexer_name != 'manual'
				ORDER BY created_at DESC, rowid DESC
				LIMIT 200`); pErr == nil {
				for pRows.Next() {
					var pr priorRow
					if scanErr := pRows.Scan(&pr.seriesID, &pr.title, &pr.indexerName, &pr.protocol); scanErr == nil {
						prior = append(prior, pr)
					}
				}
				_ = pRows.Close()
			}
			priorFuzzyIdx, priorFuzzyProto := "", ""
			for _, pr := range prior {
				if seriesID != "" && pr.seriesID != "" && pr.seriesID != seriesID {
					continue
				}
				if releaseTitlesExactMatch(pr.title, torrentTitle) {
					if inheritedIndexer == "" {
						inheritedIndexer = pr.indexerName
					}
					if inheritedProtocol == "" {
						inheritedProtocol = pr.protocol
					}
					break
				}
				if titlesOverlap(pr.title, torrentTitle) {
					if priorFuzzyIdx == "" {
						priorFuzzyIdx = pr.indexerName
					}
					if priorFuzzyProto == "" {
						priorFuzzyProto = pr.protocol
					}
				}
			}
			if inheritedIndexer == "" {
				if fuzzyIndexer != "" {
					inheritedIndexer = fuzzyIndexer
				} else {
					inheritedIndexer = priorFuzzyIdx
				}
			}
			if inheritedProtocol == "" {
				if fuzzyProtocol != "" {
					inheritedProtocol = fuzzyProtocol
				} else {
					inheritedProtocol = priorFuzzyProto
				}
			}
		}
		if inheritedIndexer == "" || inheritedProtocol == "" {
			if clientID == downloader.DirectClientID {
				if inheritedIndexer == "" {
					inheritedIndexer = "GetComics"
				}
				if inheritedProtocol == "" {
					inheritedProtocol = "ddl"
				}
			} else if clientID != "" && s.downloaders != nil {
				if cfg, cfgErr := s.downloaders.GetClient(ctx, clientID); cfgErr == nil && cfg != nil && inheritedProtocol == "" {
					switch cfg.ClientType {
					case "sabnzbd", "nzbget":
						inheritedProtocol = "usenet"
					case "amule":
						inheritedProtocol = "ed2k"
					}
				}
			}
		}
		if inheritedIndexer == "" {
			inheritedIndexer = "manual"
		}
		if inheritedProtocol == "" {
			inheritedProtocol = "torrent"
		}
		_, _ = s.db.ExecContext(ctx, `
			INSERT INTO download_history (id, series_id, issue_id, release_title, indexer_name, protocol, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?, 'imported', ?)`,
			uuid.NewString(), seriesID, issueID, torrentTitle, inheritedIndexer, inheritedProtocol, now,
		)
	}
}

func (s *Service) runImportCompletedV2(ctx context.Context) (string, error) {
	if s.downloaders == nil || s.files == nil {
		return "0 imported (services unavailable)", nil
	}
	queue, err := s.downloaders.ListQueue(ctx)
	if err != nil {
		return "", err
	}
	settings, err := s.files.GetSettings(ctx)
	if err != nil {
		return "", err
	}

	type downloadTracker struct {
		key              string
		clientID         string
		downloadID       string
		title            string
		localPath        string
		unmatchedCount   int
		importedCount    int
		failedCount      int
		busySkippedCount int
	}
	type importWorkItem struct {
		torrentTitle string
		cand         ImportFileCandidate
		tracker      *downloadTracker
	}
	var work []importWorkItem
	var trackers []*downloadTracker
	liveQueueKeys := make(map[string]bool, len(queue))
	completedByKey := make(map[string]pendingPostImportAction)
	busyKeys := make(map[string]bool)
	skipped := 0

	var ic *inspectContext
	for _, item := range queue {
		liveQueueKeys[item.ClientID+"|"+item.ID] = true
		if item.Status != "completed" || strings.TrimSpace(item.SavePath) == "" {
			continue
		}
		if ic == nil {
			ic = s.newInspectContext(ctx)
		}
		insp, err := s.inspectDownloadWithContext(ctx, ic, item.ClientID, item.Title, item.SavePath)
		if err != nil || len(insp.Files) == 0 {
			continue
		}
		key := item.ClientID + "|" + item.ID
		tr := &downloadTracker{
			key:        key,
			clientID:   item.ClientID,
			downloadID: item.ID,
			title:      item.Title,
			localPath:  insp.LocalPath,
		}
		addedForItem := false
		hasImporting := false
		for _, cand := range insp.Files {
			if cand.AltFormatSkipped {
				continue
			}
			if cand.Importing {
				hasImporting = true
				tr.busySkippedCount++
				skipped++
				continue
			}
			if cand.SeriesID == "" || cand.IssueID == "" {
				tr.unmatchedCount++
				continue
			}
			if cand.AlreadyOnDisk || cand.AlreadyImported {
				skipped++
				continue
			}
			work = append(work, importWorkItem{torrentTitle: item.Title, cand: cand, tracker: tr})
			addedForItem = true
		}
		if hasImporting {
			busyKeys[key] = true
		}
		if addedForItem {
			trackers = append(trackers, tr)
		} else if tr.unmatchedCount == 0 && !hasImporting {
			completedByKey[key] = pendingPostImportAction{
				clientID:   item.ClientID,
				downloadID: item.ID,
				title:      item.Title,
				localPath:  insp.LocalPath,
			}
		}
	}

	// Retry any previously failed post-import actions whose downloads passed the clean-import gate earlier
	// and are still present in the client queue with zero unmatched/pending/busy files.
	if ic != nil {
		s.retryPendingPostImports(ctx, completedByKey, liveQueueKeys, busyKeys, ic.mappings)
	}

	if len(work) == 0 {
		if enriched, allHealthy, queriedClients, eqErr := s.listEnrichedQueueWithHealth(ctx); eqErr == nil {
			s.reconcileDownloadingIssues(ctx, enriched, allHealthy, queriedClients)
		}
		return "0 imported", nil
	}

	jobCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var jobID string
	if s.jobs != nil {
		jobID = s.jobs.StartCancellable("import_completed", "Auto-Import Completed Downloads", len(work), cancel)
	}

	imported := 0
	failed := 0
	var errMsgs []string
	type autoImportBatch struct {
		torrentTitle string
		seriesID     string
		issueIDs     []string
		sourceFormat string
		mixedFormat  bool
	}
	var autoBatches []*autoImportBatch
	autoBatchByKey := make(map[string]*autoImportBatch)

	for idx, w := range work {
		if jobCtx.Err() != nil {
			if jobID != "" {
				s.jobs.FinishWithStats(jobID, "cancelled",
					fmt.Sprintf("Cancelled after %d/%d file(s)", imported, len(work)),
					imported, skipped, errMsgs)
			}
			return fmt.Sprintf("%d imported (cancelled)", imported), nil
		}

		if jobID != "" {
			s.jobs.AdvanceStats(jobID, idx, imported, skipped, failed,
				fmt.Sprintf("Importing %s…", w.cand.RelativeName))
		}

		srcExt := detectedSourceFormat(w.cand.Path)

		queueKey := ""
		if w.tracker != nil {
			queueKey = w.tracker.key
		}
		releaseLease, leaseErr := s.importGuard.acquire(activeImportEntry{
			sourcePath: w.cand.Path,
			targetKey:  w.cand.SeriesID + "|" + w.cand.IssueID,
			queueKey:   queueKey,
			fileName:   w.cand.RelativeName,
			source:     "auto",
			fileIndex:  idx + 1,
			fileTotal:  len(work),
		})
		if leaseErr != nil {
			slog.Info("auto-import skipping file already being imported",
				"title", w.torrentTitle, "file", w.cand.RelativeName, "reason", leaseErr)
			if w.tracker != nil {
				w.tracker.busySkippedCount++
			}
			skipped++
			continue
		}
		s.broadcastActiveImportOverlay()

		_, importErr := func() (string, error) {
			defer releaseLease()
			return s.importSingleFile(jobCtx, settings, w.cand.SeriesID, w.cand.IssueID, w.cand.Path)
		}()
		if importErr != nil {
			slog.Warn("auto-import failed", "title", w.torrentTitle, "file", w.cand.RelativeName, "error", importErr)
			failed++
			if w.tracker != nil {
				w.tracker.failedCount++
			}
			errMsgs = append(errMsgs, fmt.Sprintf("%s: %v", w.cand.RelativeName, importErr))
			if idx+1 < len(work) && work[idx+1].tracker != w.tracker {
				s.refreshQueueAfterImport(jobCtx)
			}
			continue
		}
		clientID := ""
		if w.tracker != nil {
			clientID = w.tracker.clientID
		}
		s.markHistoryImported(jobCtx, w.cand.SeriesID, w.cand.IssueID, w.torrentTitle, clientID)
		imported++
		if w.tracker != nil {
			w.tracker.importedCount++
		}
		if idx+1 < len(work) && work[idx+1].tracker != w.tracker {
			s.refreshQueueAfterImport(jobCtx)
		}

		key := w.torrentTitle + "|" + w.cand.SeriesID
		b, ok := autoBatchByKey[key]
		if !ok {
			b = &autoImportBatch{
				torrentTitle: w.torrentTitle,
				seriesID:     w.cand.SeriesID,
				sourceFormat: srcExt,
			}
			autoBatchByKey[key] = b
			autoBatches = append(autoBatches, b)
		} else if b.sourceFormat != srcExt {
			b.mixedFormat = true
		}
		b.issueIDs = append(b.issueIDs, w.cand.IssueID)
	}

	if s.notifier != nil && len(autoBatches) > 0 {
		notifyCtx, cancelNotify := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancelNotify()
		for _, b := range autoBatches {
			ev := notify.Event{
				Type:         notify.EventImport,
				SeriesID:     b.seriesID,
				ReleaseTitle: b.torrentTitle,
			}
			if !b.mixedFormat {
				ev.SourceFormat = b.sourceFormat
			}
			if len(b.issueIDs) == 1 {
				ev.IssueID = b.issueIDs[0]
			} else {
				ev.IssueIDs = b.issueIDs
			}
			_ = s.notifier.DispatchEvent(notifyCtx, ev)
		}
	}

	// Execute configured post-import client actions (move qBittorrent category / remove completed NZB & folder)
	// ONLY for downloads where every eligible file succeeded and zero unmatched comic files remain.
	// If a transient client/cleanup error occurs after a clean import, retain the pending action for retry
	// on the next import_completed tick without re-importing files.
	if jobCtx.Err() == nil && ic != nil {
		for _, tr := range trackers {
			if tr.importedCount > 0 && tr.failedCount == 0 && tr.unmatchedCount == 0 {
				if tr.busySkippedCount > 0 {
					// A sibling file in this download was being imported concurrently: defer post-import
					// cleanup until the sibling completes instead of dropping it or racing with it.
					s.recordPendingPostImport(tr.key, pendingPostImportAction{
						clientID:   tr.clientID,
						downloadID: tr.downloadID,
						title:      tr.title,
						localPath:  tr.localPath,
					})
					continue
				}
				if _, postErr := s.applyPostImportAction(ctx, tr.clientID, tr.downloadID, tr.localPath, tr.title, ic.mappings); postErr != nil {
					slog.Warn("auto-import post-import client action failed; queued for retry",
						"title", tr.title, "client_id", tr.clientID, "download_id", tr.downloadID, "error", postErr)
					s.recordPendingPostImport(tr.key, pendingPostImportAction{
						clientID:   tr.clientID,
						downloadID: tr.downloadID,
						title:      tr.title,
						localPath:  tr.localPath,
					})
				} else {
					s.clearPendingPostImport(tr.key)
				}
			}
		}
	}

	summary := fmt.Sprintf("%d imported", imported)
	if failed > 0 {
		summary = fmt.Sprintf("%d imported, %d failed (%s)", imported, failed, errMsgs[len(errMsgs)-1])
	}
	if jobID != "" {
		finalStatus := "completed"
		if failed > 0 && imported == 0 {
			finalStatus = "failed"
		}
		s.jobs.FinishWithStats(jobID, finalStatus, summary, imported, skipped, errMsgs)
	}

	if enriched, allHealthy, queriedClients, eqErr := s.listEnrichedQueueWithHealth(ctx); eqErr == nil {
		s.reconcileDownloadingIssues(ctx, enriched, allHealthy, queriedClients)
	}

	return summary, nil
}

func detectedSourceFormat(srcPath string) string {
	if detected := strings.TrimSpace(files.DetectArchiveFormat(srcPath)); detected != "" {
		return detected
	}
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(srcPath)), ".")
}

type pendingPostImportAction struct {
	clientID   string
	downloadID string
	title      string
	localPath  string
}

func (s *Service) recordPendingPostImport(key string, act pendingPostImportAction) {
	s.mu.Lock()
	s.pendingPostImports[key] = act
	s.mu.Unlock()
}

func (s *Service) clearPendingPostImport(key string) {
	s.mu.Lock()
	delete(s.pendingPostImports, key)
	s.mu.Unlock()
}

func (s *Service) retryPendingPostImports(ctx context.Context, completedByKey map[string]pendingPostImportAction, liveQueueKeys map[string]bool, busyKeys map[string]bool, mappings []RemotePathMapping) {
	s.mu.Lock()
	if len(s.pendingPostImports) == 0 {
		s.mu.Unlock()
		return
	}
	snapshot := make(map[string]pendingPostImportAction, len(s.pendingPostImports))
	for k, v := range s.pendingPostImports {
		snapshot[k] = v
	}
	s.mu.Unlock()

	for key := range snapshot {
		if busyKeys[key] {
			// Retain deferred post-import action while a sibling file in this download is still importing.
			continue
		}
		live, stillPresent := completedByKey[key]
		if !stillPresent {
			if liveQueueKeys[key] {
				// Download is still live in the client queue (e.g. transient detail lookup failure
				// left its completed path unresolved); retain the pending action for a later poll.
				continue
			}
			// Download is no longer in the active/completed queue (moved or deleted externally).
			s.clearPendingPostImport(key)
			continue
		}
		if _, err := s.applyPostImportAction(ctx, live.clientID, live.downloadID, live.localPath, live.title, mappings); err != nil {
			slog.Warn("retry of pending post-import action failed",
				"title", live.title, "client_id", live.clientID, "download_id", live.downloadID, "error", err)
			continue
		}
		s.clearPendingPostImport(key)
	}
}

// resolveCompletedQueueItemForFiles verifies that (clientID, downloadID) exists in the live client
// queue with Status=="completed", resolves its authoritative local path, and ensures every imported
// file lies within that download's path (preventing a mismatched request from mutating another download).
func (s *Service) resolveCompletedQueueItemForFiles(ctx context.Context, mappings []RemotePathMapping, clientID, downloadID string, importedPaths []string) (string, error) {
	if s.downloaders == nil {
		return "", errors.New("download service unavailable")
	}
	queue, err := s.downloaders.ListQueue(ctx)
	if err != nil {
		return "", fmt.Errorf("query download queue: %w", err)
	}
	var matched *downloader.QueueItem
	for i := range queue {
		if queue[i].ClientID == clientID && queue[i].ID == downloadID {
			matched = &queue[i]
			break
		}
	}
	if matched == nil {
		return "", fmt.Errorf("download %q not found in client queue", downloadID)
	}
	if matched.Status != "completed" {
		return "", fmt.Errorf("download %q is not completed (status=%s)", downloadID, matched.Status)
	}
	localPath := filepath.Clean(strings.TrimSpace(ResolveLocalPath(mappings, matched.ClientID, matched.SavePath)))
	if localPath == "" || localPath == "." {
		return "", fmt.Errorf("unable to resolve local path for download %q", downloadID)
	}
	for _, p := range importedPaths {
		cleanP := filepath.Clean(strings.TrimSpace(p))
		if cleanP == localPath {
			continue
		}
		if confErr := files.EnsurePathConfined(localPath, cleanP, false); confErr != nil {
			return "", fmt.Errorf("imported file %q does not belong to download %q", filepath.Base(cleanP), downloadID)
		}
	}
	return localPath, nil
}

func (s *Service) applyPostImportAction(ctx context.Context, clientID, downloadID, localPath, title string, mappings []RemotePathMapping) (string, error) {
	if s.downloaders == nil {
		return "", nil
	}
	// Atomically verify no sibling import holds a lease on this download/path and block new imports
	// from starting while client removal / local folder deletion executes.
	queueKey := ""
	if strings.TrimSpace(clientID) != "" && strings.TrimSpace(downloadID) != "" {
		queueKey = strings.TrimSpace(clientID) + "|" + strings.TrimSpace(downloadID)
	}
	releaseCleanup, lockErr := s.importGuard.acquireCleanupLock(queueKey, localPath)
	if lockErr != nil {
		return "", lockErr
	}
	defer releaseCleanup()

	// Pre-validate local path safety BEFORE calling destructive client removal (NZB cleanup
	// or aMule delete) so a protected library root or symlinked path aborts cleanly.
	if cfg, cfgErr := s.downloaders.GetClient(ctx, clientID); cfgErr == nil && cfg != nil &&
		(((cfg.ClientType == "sabnzbd" || cfg.ClientType == "nzbget") && cfg.RemoveCompleted) ||
			(cfg.ClientType == "amule" && cfg.PostImportAction == "delete")) {
		if strings.TrimSpace(localPath) == "" {
			return "", errors.New("missing local path for completed download deletion")
		}
		if _, valErr := s.validateCompletedNZBPath(ctx, localPath, mappings); valErr != nil {
			return "", valErr
		}
	}

	res, err := s.downloaders.PostImportAction(ctx, clientID, downloadID)
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", nil
	}
	desc := res.Description
	if res.ShouldCleanLocal {
		if strings.TrimSpace(localPath) == "" {
			return desc, errors.New("local download path unavailable for cleanup")
		}
		cleaned, cleanErr := s.cleanupCompletedNZBPath(ctx, localPath, mappings)
		if cleanErr != nil {
			slog.Warn("failed to clean up completed NZB local path", "title", title, "path", localPath, "error", cleanErr)
			return desc, cleanErr
		}
		if cleaned {
			if desc != "" {
				desc += " and deleted download folder"
			} else {
				desc = "deleted download folder"
			}
		}
	}
	return desc, nil
}

// rejectSymlinkInPathHierarchy inspects every component from root down to cleanPath with os.Lstat
// so deletion can never traverse or remove files through an intermediate parent symlink.
func rejectSymlinkInPathHierarchy(cleanPath string) error {
	sep := string(os.PathSeparator)
	trimmed := strings.TrimPrefix(cleanPath, sep)
	if trimmed == "" {
		return nil
	}
	cur := ""
	for _, seg := range strings.Split(trimmed, sep) {
		if seg == "" {
			continue
		}
		cur += sep + seg
		fi, err := os.Lstat(cur)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				// Target (or already-removed parent) does not exist on disk.
				return nil
			}
			return fmt.Errorf("inspect path component %q: %w", cur, err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to delete through symlinked path component %q", cur)
		}
	}
	return nil
}

func pathsOverlap(a, b string) bool {
	sep := string(os.PathSeparator)
	return a == b || strings.HasPrefix(a, b+sep) || strings.HasPrefix(b, a+sep)
}

// validateCompletedNZBPath verifies all safety invariants for removing a completed Usenet download
// folder or file on disk: fails closed if library root folders cannot be loaded, rejects symlinks
// in the target or any parent component, rejects top-level paths and remote-path-mapping roots,
// and rejects any lexical or canonical overlap with library root folders.
func (s *Service) validateCompletedNZBPath(ctx context.Context, localPath string, mappings []RemotePathMapping) (string, error) {
	cleanPath := filepath.Clean(strings.TrimSpace(localPath))
	if cleanPath == "" || cleanPath == "." || !filepath.IsAbs(cleanPath) {
		return "", fmt.Errorf("invalid local download path %q", localPath)
	}
	parent := filepath.Dir(cleanPath)
	if parent == cleanPath || filepath.Dir(parent) == parent {
		return "", fmt.Errorf("refusing to delete top-level path %q", cleanPath)
	}

	// Never delete a configured remote path mapping root directory itself (only children inside it).
	for _, m := range mappings {
		mLocal := filepath.Clean(strings.TrimSpace(m.LocalPath))
		if mLocal != "" && cleanPath == mLocal {
			return "", fmt.Errorf("refusing to delete download mapping root %q", cleanPath)
		}
	}

	// Fail closed: if protected library root folders cannot be loaded cleanly, refuse deletion.
	rows, err := s.db.QueryContext(ctx, "SELECT path FROM root_folders")
	if err != nil {
		return "", fmt.Errorf("load protected library roots before cleanup: %w", err)
	}
	var rfPaths []string
	for rows.Next() {
		var p string
		if scanErr := rows.Scan(&p); scanErr != nil {
			_ = rows.Close()
			return "", fmt.Errorf("scan protected library root before cleanup: %w", scanErr)
		}
		if strings.TrimSpace(p) != "" {
			rfPaths = append(rfPaths, filepath.Clean(p))
		}
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		_ = rows.Close()
		return "", fmt.Errorf("iterate protected library roots before cleanup: %w", rowsErr)
	}
	_ = rows.Close()

	// Reject symlinks in every parent component as well as the final target.
	if err := rejectSymlinkInPathHierarchy(cleanPath); err != nil {
		return "", err
	}

	canonTarget := cleanPath
	if resolved, evalErr := filepath.EvalSymlinks(cleanPath); evalErr == nil {
		canonTarget = filepath.Clean(resolved)
	}

	for _, rf := range rfPaths {
		if pathsOverlap(cleanPath, rf) || pathsOverlap(canonTarget, rf) {
			return "", fmt.Errorf("refusing to delete path overlapping library root folder %q", rf)
		}
		if canonRF, evalErr := filepath.EvalSymlinks(rf); evalErr == nil {
			canonRF = filepath.Clean(canonRF)
			if pathsOverlap(cleanPath, canonRF) || pathsOverlap(canonTarget, canonRF) {
				return "", fmt.Errorf("refusing to delete path overlapping library root folder %q", rf)
			}
		}
	}
	return cleanPath, nil
}

// cleanupCompletedNZBPath safely removes a completed Usenet download folder or file on disk
// after its contents have been imported into the library.
func (s *Service) cleanupCompletedNZBPath(ctx context.Context, localPath string, mappings []RemotePathMapping) (bool, error) {
	cleanPath, err := s.validateCompletedNZBPath(ctx, localPath, mappings)
	if err != nil {
		return false, err
	}

	fi, err := os.Lstat(cleanPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return false, fmt.Errorf("refusing to delete symlinked path %q", cleanPath)
	}
	if fi.IsDir() {
		if err := os.RemoveAll(cleanPath); err != nil {
			return false, err
		}
		return true, nil
	}
	if fi.Mode().IsRegular() {
		if err := os.Remove(cleanPath); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, nil
}
