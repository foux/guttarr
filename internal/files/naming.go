package files

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// SeriesNamingInfo holds metadata tokens used in folder and file templates.
type SeriesNamingInfo struct {
	Title     string
	StartYear int
	Publisher string
}

// IssueNamingInfo holds issue-level metadata tokens.
type IssueNamingInfo struct {
	Number      string
	Title       string
	ReleaseDate string
	IssueType   string
}

var (
	reInvalidChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
	reMultiSpace   = regexp.MustCompile(`\s{2,}`)
	reEmptyParens  = regexp.MustCompile(`\(\s*\)|\[\s*\]`)
	reTrailingDash = regexp.MustCompile(`[\s\-_]+$`)
)

// FormatSeriesFolder renders a series folder name from a template such as "{Series Title} ({Year})".
func FormatSeriesFolder(template string, s SeriesNamingInfo) string {
	if strings.TrimSpace(template) == "" {
		template = "{Series Title} ({Year})"
	}
	yearStr := ""
	if s.StartYear > 0 {
		yearStr = strconv.Itoa(s.StartYear)
	}

	out := template
	out = strings.ReplaceAll(out, "{Series Title}", sanitizeSegment(s.Title))
	out = strings.ReplaceAll(out, "{Year}", yearStr)
	out = strings.ReplaceAll(out, "{Publisher}", sanitizeSegment(s.Publisher))
	return cleanRenderedName(out)
}

// FormatIssueFilename renders an issue filename from a template such as "{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}".
func FormatIssueFilename(template string, s SeriesNamingInfo, i IssueNamingInfo, ext string) string {
	if strings.TrimSpace(template) == "" {
		template = "{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}"
	}

	ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if ext == "" {
		ext = "cbz"
	}

	yearStr := extractYear(i.ReleaseDate)
	if yearStr == "" && s.StartYear > 0 {
		yearStr = strconv.Itoa(s.StartYear)
	}

	out := template
	out = strings.ReplaceAll(out, "{Series Title}", sanitizeSegment(s.Title))
	out = strings.ReplaceAll(out, "{Publisher}", sanitizeSegment(s.Publisher))
	out = strings.ReplaceAll(out, "{Issue:000}", padIssueNumber(i.Number, 3))
	out = strings.ReplaceAll(out, "{Issue:00}", padIssueNumber(i.Number, 2))
	out = strings.ReplaceAll(out, "{Issue}", sanitizeSegment(i.Number))
	out = strings.ReplaceAll(out, "{Issue Title}", sanitizeSegment(i.Title))
	out = strings.ReplaceAll(out, "{Year}", yearStr)
	out = strings.ReplaceAll(out, "{Ext}", ext)

	// Clean base separately from extension so trailing dashes before ".cbz" are stripped.
	if dotIdx := strings.LastIndex(out, "."); dotIdx > 0 {
		base := cleanRenderedName(out[:dotIdx])
		suffix := strings.TrimSpace(out[dotIdx:])
		return base + suffix
	}
	return cleanRenderedName(out) + "." + ext
}

func padIssueNumber(num string, width int) string {
	num = strings.TrimSpace(num)
	if n, err := strconv.Atoi(num); err == nil && n >= 0 {
		return fmt.Sprintf("%0*d", width, n)
	}
	return sanitizeSegment(num)
}

func extractYear(dateStr string) string {
	dateStr = strings.TrimSpace(dateStr)
	if len(dateStr) >= 4 {
		if y, err := strconv.Atoi(dateStr[:4]); err == nil && y >= 1800 && y <= 2200 {
			return dateStr[:4]
		}
	}
	return ""
}

func sanitizeSegment(s string) string {
	s = reInvalidChars.ReplaceAllString(s, " ")
	return strings.TrimSpace(reMultiSpace.ReplaceAllString(s, " "))
}

func cleanRenderedName(s string) string {
	s = reEmptyParens.ReplaceAllString(s, "")
	s = reMultiSpace.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, " - - ", " - ")
	s = reTrailingDash.ReplaceAllString(strings.TrimSpace(s), "")
	return strings.TrimSpace(s)
}
