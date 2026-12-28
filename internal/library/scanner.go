package library

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/foux/guttarr/internal/files"
	"github.com/google/uuid"
)

// ScanResult summarizes a disk scan operation.
type ScanResult struct {
	SeriesScanned int `json:"series_scanned"`
	FilesFound    int `json:"files_found"`
	FilesMatched  int `json:"files_matched"`
}

var (
	reSpecial    = regexp.MustCompile(`(?i)\b(?:HS|Hors[- ]?S[eé]rie)\s*#?0*(\d+(?:\.\d+)?)?\b`)
	reOmnibus    = regexp.MustCompile(`(?i)\b(?:INT|Int[eé]grale|Omnibus)\s*#?0*(\d+(?:\.\d+)?)?\b`)
	reTomeNum    = regexp.MustCompile(`(?i)(?:\bT(?:ome)?\.?\s*|\bVol(?:ume)?\.?\s*|\bv|#)\s*0*(\d+(?:\.\d+)?)\b`)
	reBracketYr  = regexp.MustCompile(`[\(\[]\s*(?:19|20)\d{2}\s*[\)\]]`)
	reBareNum    = regexp.MustCompile(`\b0*(\d+(?:\.\d+)?)\b`)
)

// ScanSeries scans a single series directory on disk and matches archive files to issues.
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

	// Build lookup maps for issues: key = "type|normalizedNumber" and fallback "normalizedNumber".
	issueByTypeAndNum := make(map[string]string, len(detail.Issues))
	issueByNum := make(map[string]string, len(detail.Issues))
	for _, iss := range detail.Issues {
		normNum := normalizeIssueNumber(iss.Number)
		issueByTypeAndNum[iss.IssueType+"|"+normNum] = iss.ID
		if iss.IssueType == "volume" || iss.IssueType == "issue" {
			issueByNum[normNum] = iss.ID
		}
	}

	now := time.Now().UTC()
	err = filepath.WalkDir(seriesDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() || !d.Type().IsRegular() {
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
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}

		result.FilesFound++

		base := strings.TrimSuffix(d.Name(), filepath.Ext(d.Name()))
		matchedIssueID := matchFilenameToIssue(base, issueByTypeAndNum, issueByNum)

		var issueIDArg any
		if matchedIssueID != "" {
			issueIDArg = matchedIssueID
			result.FilesMatched++
		}

		detectedFormat := files.DetectArchiveFormat(path)

		_, err = s.db.ExecContext(ctx, `
			INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(series_id, relative_path) DO UPDATE SET
				issue_id = excluded.issue_id,
				format = excluded.format,
				size_bytes = excluded.size_bytes`,
			uuid.NewString(), seriesID, issueIDArg, filepath.ToSlash(relPath), detectedFormat, fi.Size(), now,
		)
		if err != nil {
			return err
		}

		if matchedIssueID != "" {
			_, _ = s.db.ExecContext(ctx, `
				UPDATE issues SET status = 'downloaded', updated_at = ?
				WHERE id = ?`, now, matchedIssueID)
		}

		return nil
	})
	if err != nil {
		return nil, err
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

func matchFilenameToIssue(filename string, byTypeAndNum, byNum map[string]string) string {
	if m := reSpecial.FindStringSubmatch(filename); len(m) >= 1 {
		num := m[1]
		if num == "" {
			num = "1"
		}
		if id, ok := byTypeAndNum["special|hs"+normalizeIssueNumber(num)]; ok {
			return id
		}
		if id, ok := byTypeAndNum["special|"+normalizeIssueNumber(num)]; ok {
			return id
		}
	}

	if m := reOmnibus.FindStringSubmatch(filename); len(m) >= 1 {
		num := m[1]
		if id, ok := byTypeAndNum["omnibus|int"+normalizeIssueNumber(num)]; ok {
			return id
		}
		if id, ok := byTypeAndNum["omnibus|"+normalizeIssueNumber(num)]; ok {
			return id
		}
		if id, ok := byTypeAndNum["omnibus|int"]; ok {
			return id
		}
	}

	if m := reTomeNum.FindStringSubmatch(filename); len(m) >= 2 {
		if id, ok := byNum[normalizeIssueNumber(m[1])]; ok {
			return id
		}
	}

	// Strip parenthesized/bracketed years like "(1994)" before extracting bare issue numbers
	// so "Aldebaran 001 (1994)" matches "1" rather than "1994".
	withoutYears := reBracketYr.ReplaceAllString(filename, " ")
	if matches := reBareNum.FindAllStringSubmatch(withoutYears, -1); len(matches) > 0 {
		for i := len(matches) - 1; i >= 0; i-- {
			if id, ok := byNum[normalizeIssueNumber(matches[i][1])]; ok {
				return id
			}
		}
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
