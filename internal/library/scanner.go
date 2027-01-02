package library

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/google/uuid"
)

// ScanResult summarizes a disk scan operation.
type ScanResult struct {
	SeriesScanned int `json:"series_scanned"`
	FilesFound    int `json:"files_found"`
	FilesMatched  int `json:"files_matched"`
}

var (
	// Use Unicode-aware boundaries ((?:^|[^\p{L}\p{N}]) / (?:[^\p{L}\p{N}]|$)) instead of ASCII \b,
	// because Go's RE2 treats accented letters (e.g. "è" in "intègres") as non-word characters.
	// Group 1 captures the matched token itself (for positional precedence), group 2 captures the optional number.
	reSpecial   = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])((?:(?-i:THS)|HS|Hors[- .]?S[eé]rie)(?:[\s._]*(?:T(?:ome)?\.?|Vol(?:ume)?\.?|#)?\s*0*(\d{1,3}(?:\.\d{1,2})?))?)(?:[^\p{L}\p{N}]|$)`)
	reOmnibus   = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])((?:(?-i:TINT)|INT|Int[eé]grale|Omnibus)(?:[\s._]*(?:T(?:ome)?\.?|Vol(?:ume)?\.?|#)?\s*0*(\d{1,3}(?:\.\d{1,2})?))?)(?:[^\p{L}\p{N}]|$)`)
	reTomeNum   = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])((?:T(?:ome)?\.?\s*|Vol(?:ume)?\.?\s*|v|#)\s*0*(\d+(?:\.\d+)?))(?:[^\p{L}\p{N}]|$)`)
	reHashNum   = regexp.MustCompile(`(#\s*0*(\d+(?:\.\d+)?))(?:[^\p{L}\p{N}]|$)`)
	reBracketYr = regexp.MustCompile(`[\(\[]\s*(?:19|20)\d{2}\s*[\)\]]`)
	reBareNum   = regexp.MustCompile(`0*(\d+(?:\.\d+)?)`)
)

type existingBookFile struct {
	id                string
	issueID           string
	manuallyUnmatched bool
}

// ScanSeries scans a single series directory on disk and matches archive files to issues.
// Files already assigned to a valid issue slot are never reassigned; only newly discovered or
// currently unmatched files are matched by filename. Missing files are pruned and orphan
// 'downloaded' issues without any attached file are reconciled back to wanted/unmonitored.
func (s *Service) ScanSeries(ctx context.Context, seriesID string) (*ScanResult, error) {
	detail, err := s.GetSeries(ctx, seriesID)
	if err != nil {
		return nil, err
	}

	seriesDir := filepath.Join(detail.RootFolderPath, detail.FolderName)
	result := &ScanResult{SeriesScanned: 1}

	info, err := os.Stat(seriesDir)
	if err != nil || !info.IsDir() {
		return result, nil
	}

	// Load existing book_files before walking (and close rows before issuing further queries).
	existingByPath := make(map[string]existingBookFile)
	fRows, err := s.db.QueryContext(ctx, `
		SELECT id, COALESCE(issue_id, ''), COALESCE(manually_unmatched, 0), relative_path
		FROM book_files WHERE series_id = ?`, seriesID)
	if err != nil {
		return nil, err
	}
	for fRows.Next() {
		var id, issueID, relPath string
		var manuallyUnmatched int
		if scanErr := fRows.Scan(&id, &issueID, &manuallyUnmatched, &relPath); scanErr != nil {
			_ = fRows.Close()
			return nil, scanErr
		}
		existingByPath[filepath.ToSlash(relPath)] = existingBookFile{
			id:                id,
			issueID:           issueID,
			manuallyUnmatched: manuallyUnmatched == 1,
		}
	}
	if err := fRows.Err(); err != nil {
		_ = fRows.Close()
		return nil, err
	}
	_ = fRows.Close()

	// Build lookup maps for issues: key = "type|normalizedNumber" and fallback "normalizedNumber".
	validIssueIDs := make(map[string]bool, len(detail.Issues))
	issueByTypeAndNum := make(map[string]string, len(detail.Issues))
	issueByNum := make(map[string]string, len(detail.Issues))
	var oneShotIDs []string
	hasRegularSeriesIssue := false
	for _, iss := range detail.Issues {
		validIssueIDs[iss.ID] = true
		normNum := normalizeIssueNumber(iss.Number)
		issueByTypeAndNum[iss.IssueType+"|"+normNum] = iss.ID
		switch iss.IssueType {
		case "volume", "issue":
			issueByNum[normNum] = iss.ID
			hasRegularSeriesIssue = true
		case "oneshot":
			issueByNum[normNum] = iss.ID
			oneShotIDs = append(oneShotIDs, iss.ID)
		}
	}
	singleOneShotID := ""
	if len(oneShotIDs) == 1 && !hasRegularSeriesIssue {
		singleOneShotID = oneShotIDs[0]
	}

	now := time.Now().UTC()
	seenPaths := make(map[string]bool, len(existingByPath))
	hadWalkErr := false

	err = filepath.WalkDir(seriesDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			hadWalkErr = true
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			// Symlinks or special entries may represent untraversed folders/files; skip pruning.
			hadWalkErr = true
			return nil
		}

		ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(d.Name())), ".")
		switch ext {
		case "cbz", "cbr", "pdf", "epub":
		default:
			return nil
		}

		relPath, err := filepath.Rel(seriesDir, path)
		if err != nil {
			hadWalkErr = true
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			hadWalkErr = true
			return nil
		}

		relSlash := filepath.ToSlash(relPath)
		seenPaths[relSlash] = true
		result.FilesFound++

		detectedFormat := files.DetectArchiveFormat(path)

		// Preserve existing valid slot assignments: never reassign an already-matched file on rescan.
		if ex, exists := existingByPath[relSlash]; exists && ex.issueID != "" && validIssueIDs[ex.issueID] {
			result.FilesMatched++
			if _, err := s.db.ExecContext(ctx, `
				UPDATE book_files SET format = ?, size_bytes = ?
				WHERE id = ?`, detectedFormat, fi.Size(), ex.id); err != nil {
				return err
			}
			_, _ = s.db.ExecContext(ctx, `
				UPDATE issues SET status = 'downloaded', updated_at = ?
				WHERE id = ? AND status != 'downloaded'`, now, ex.issueID)
			return nil
		}

		// Preserve explicit manual unmatches across disk scans until the user matches or deletes the file.
		if ex, exists := existingByPath[relSlash]; exists && ex.manuallyUnmatched && ex.issueID == "" {
			if _, err := s.db.ExecContext(ctx, `
				UPDATE book_files SET format = ?, size_bytes = ?
				WHERE id = ?`, detectedFormat, fi.Size(), ex.id); err != nil {
				return err
			}
			return nil
		}

		base := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
		matchedIssueID := matchFilenameToIssue(base, issueByTypeAndNum, issueByNum, singleOneShotID, detail.Title, detail.ProviderTitle, detail.FolderName)

		var issueIDArg any
		if matchedIssueID != "" {
			issueIDArg = matchedIssueID
			result.FilesMatched++
		}

		_, err = s.db.ExecContext(ctx, `
			INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(series_id, relative_path) DO UPDATE SET
				issue_id = COALESCE(book_files.issue_id, excluded.issue_id),
				format = excluded.format,
				size_bytes = excluded.size_bytes`,
			uuid.NewString(), seriesID, issueIDArg, relSlash, detectedFormat, fi.Size(), now,
		)
		if err != nil {
			return err
		}

		if matchedIssueID != "" {
			_, _ = s.db.ExecContext(ctx, `
				UPDATE issues SET status = 'downloaded', updated_at = ?
				WHERE id = ? AND status != 'downloaded'`, now, matchedIssueID)
		}

		return nil
	})
	if err != nil {
		return nil, err
	}

	if !hadWalkErr {
		for relSlash, ex := range existingByPath {
			if !seenPaths[relSlash] {
				if _, err := s.db.ExecContext(ctx, "DELETE FROM book_files WHERE id = ? AND relative_path = ?", ex.id, relSlash); err != nil {
					return nil, err
				}
			}
		}

		// Reconcile any issue stuck in 'downloaded' status without an attached file.
		if _, err := s.db.ExecContext(ctx, `
			UPDATE issues
			SET status = CASE WHEN monitored = 1 THEN 'wanted' ELSE 'unmonitored' END,
			    updated_at = ?
			WHERE series_id = ?
			  AND status = 'downloaded'
			  AND NOT EXISTS (SELECT 1 FROM book_files bf WHERE bf.issue_id = issues.id)`,
			now, seriesID,
		); err != nil {
			return nil, err
		}
	}

	return result, nil
}

// ScanAll scans every series currently in the library.
func (s *Service) ScanAll(ctx context.Context) (*ScanResult, error) {
	all, err := s.ListSeries(ctx, ListFilter{})
	if err != nil {
		return nil, err
	}
	total := &ScanResult{}
	for _, sr := range all {
		res, err := s.ScanSeries(ctx, sr.ID)
		if err != nil {
			return nil, err
		}
		total.SeriesScanned += res.SeriesScanned
		total.FilesFound += res.FilesFound
		total.FilesMatched += res.FilesMatched
	}
	return total, nil
}

type tokenCandidate struct {
	kind  string // "special" | "omnibus" | "volume"
	start int
	prio  int
	num   string
}

func findTokenCandidate(re *regexp.Regexp, s, kind string, prio int) (tokenCandidate, bool) {
	loc := re.FindStringSubmatchIndex(s)
	if len(loc) < 4 || loc[2] < 0 {
		return tokenCandidate{}, false
	}
	num := ""
	if len(loc) >= 6 && loc[4] >= 0 {
		num = s[loc[4]:loc[5]]
	}
	return tokenCandidate{kind: kind, start: loc[2], prio: prio, num: num}, true
}

func isUnicodeWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func hasUnicodeWordBoundaries(s string, start, end int) bool {
	if start > 0 {
		r, _ := utf8.DecodeLastRuneInString(s[:start])
		if isUnicodeWordRune(r) {
			return false
		}
	}
	if end < len(s) {
		r, _ := utf8.DecodeRuneInString(s[end:])
		if isUnicodeWordRune(r) {
			return false
		}
	}
	return true
}

func matchFilenameToIssue(filename string, byTypeAndNum, byNum map[string]string, oneShotAndTitles ...string) string {
	singleOneShotID := ""
	var seriesTitles []string
	if len(oneShotAndTitles) > 0 {
		singleOneShotID = oneShotAndTitles[0]
		if len(oneShotAndTitles) > 1 {
			seriesTitles = oneShotAndTitles[1:]
		}
	}
	candidates := make([]tokenCandidate, 0, 4)
	hasSpecialOrOmnibus := false
	if c, ok := findTokenCandidate(reSpecial, filename, "special", 0); ok {
		candidates = append(candidates, c)
		hasSpecialOrOmnibus = true
	}
	if c, ok := findTokenCandidate(reOmnibus, filename, "omnibus", 1); ok {
		candidates = append(candidates, c)
		hasSpecialOrOmnibus = true
	}
	if c, ok := findTokenCandidate(reTomeNum, filename, "volume", 2); ok {
		candidates = append(candidates, c)
	}
	if c, ok := findTokenCandidate(reHashNum, filename, "volume", 2); ok {
		candidates = append(candidates, c)
	}

	// Evaluate earlier explicit markers first so a leading "T32" / "Vol. 12" is never overridden
	// by words like "Intégrale" or "Hors-Série" appearing later in the album title, while
	// "Intégrale T01" / "Hors-Série T01" still start earlier and match as omnibus/special.
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].start != candidates[j].start {
			return candidates[i].start < candidates[j].start
		}
		return candidates[i].prio < candidates[j].prio
	})

	// If the earliest explicit marker is a special or omnibus (e.g. "HS T01", "Intégrale 01"),
	// only try matching special/omnibus slots and NEVER fall through to volume/oneshot numbers.
	leadingIsSpecialOrOmnibus := len(candidates) > 0 && (candidates[0].kind == "special" || candidates[0].kind == "omnibus")

	for _, c := range candidates {
		switch c.kind {
		case "special":
			if c.num == "" {
				if id, ok := byTypeAndNum["special|hs"]; ok {
					return id
				}
				if id, ok := byTypeAndNum["special|hs1"]; ok {
					return id
				}
				if id, ok := byTypeAndNum["special|1"]; ok {
					return id
				}
			} else {
				norm := normalizeIssueNumber(c.num)
				if id, ok := byTypeAndNum["special|hs"+norm]; ok {
					return id
				}
				if id, ok := byTypeAndNum["special|"+norm]; ok {
					return id
				}
			}
		case "omnibus":
			if c.num != "" {
				norm := normalizeIssueNumber(c.num)
				if id, ok := byTypeAndNum["omnibus|int"+norm]; ok {
					return id
				}
				if id, ok := byTypeAndNum["omnibus|"+norm]; ok {
					return id
				}
			}
			if id, ok := byTypeAndNum["omnibus|int"]; ok {
				return id
			}
		case "volume":
			if leadingIsSpecialOrOmnibus {
				continue
			}
			norm := normalizeIssueNumber(c.num)
			if id, ok := byNum[norm]; ok {
				return id
			}
			// Handle dot-separated scene release year like "T06.2020" -> "6".
			if dot := strings.IndexByte(norm, '.'); dot > 0 {
				frac := norm[dot+1:]
				if len(frac) == 4 && (strings.HasPrefix(frac, "19") || strings.HasPrefix(frac, "20")) {
					if id, ok := byNum[norm[:dot]]; ok {
						return id
					}
				}
			}
		}
	}

	if leadingIsSpecialOrOmnibus {
		return ""
	}

	// Strip parenthesized/bracketed years like "(1994)" before extracting bare issue numbers
	// so "Aldebaran 001 (1994)" matches "1" rather than "1994".
	withoutYears := reBracketYr.ReplaceAllString(filename, " ")
	if locs := reBareNum.FindAllStringSubmatchIndex(withoutYears, -1); len(locs) > 0 {
		for i := len(locs) - 1; i >= 0; i-- {
			loc := locs[i]
			if !hasUnicodeWordBoundaries(withoutYears, loc[0], loc[1]) {
				continue
			}
			if id, ok := byNum[normalizeIssueNumber(withoutYears[loc[2]:loc[3]])]; ok {
				return id
			}
		}
	}

	// Standalone one-shot fallback: when a series has a single oneshot issue (no regular
	// multi-volume issues) and the filename carries no explicit special/omnibus/volume marker
	// and no conflicting standalone number (e.g. "Album 02 (2020).cbz"), match it directly.
	if singleOneShotID != "" && len(candidates) == 0 && !hasSpecialOrOmnibus &&
		!indexer.HasStandaloneIssueNumber(filename, seriesTitles...) {
		return singleOneShotID
	}

	return ""
}

func normalizeIssueNumber(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimLeft(s, "#")
	// Strip leading zeros for pure integer strings ("01" -> "1").
	if len(s) > 1 && s[0] == '0' && s[1] != '.' {
		s = strings.TrimLeft(s, "0")
		if s == "" {
			s = "0"
		}
	}
	return s
}
