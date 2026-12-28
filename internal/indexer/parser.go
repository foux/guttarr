package indexer

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// ParsedRelease holds structured BD/Comics/Manga attributes extracted from a release title.
type ParsedRelease struct {
	IssueNumber string `json:"issue_number"`
	IssueType   string `json:"issue_type"` // volume | special | omnibus
	Format      string `json:"format"`     // cbz | cbr | pdf | epub | unknown
	Language    string `json:"language"`   // FR | EN | MULTI | ""
	Year        int    `json:"year"`
	Score       int    `json:"score"`
	IsPack      bool   `json:"is_pack,omitempty"`
	PackStart   int    `json:"pack_start,omitempty"`
	PackEnd     int    `json:"pack_end,omitempty"`
	PackLabel   string `json:"pack_label,omitempty"`
}

var (
	// Multi-volume packs / ranges: "T01-T05", "T01 - T05", "T1 à T5", "Tomes.1.a.16", "Vol.01-05", "#1-5", "T01-05".
	reRelPackRange = regexp.MustCompile(`(?i)(?:\b(?:Tomes?|T|Vol(?:umes?)?|V|Pack|Int[eé]grale|#)[.\s_]*)0*(\d{1,3})[\s._]*(?:[-–]|à|a|to)[\s._]*(?:(?:Tomes?|T|Vol(?:umes?)?|V|#)[.\s_]*)?0*(\d{1,3})\b`)
	reRelSpecial   = regexp.MustCompile(`(?i)\b(?:HS|Hors[- .]?S[eé]rie)\s*#?0*(\d+(?:\.\d{1,2})?)?\b`)
	reRelOmnibus   = regexp.MustCompile(`(?i)\b(?:INT|Int[eé]grale|Omnibus|Pack|Complet)\s*#?0*(\d+(?:\.\d{1,2})?)?\b`)
	reRelNumber    = regexp.MustCompile(`(?i)(?:\bT(?:ome)?\.?\s*|\bVol(?:ume)?\.?\s*|\bv|#)\s*0*(\d+(?:\.\d{1,2})?)(?:[^\d]|$)`)
	reRelYear      = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	reRelCBZ       = regexp.MustCompile(`(?i)\bCBZ\b`)
	reRelCBR       = regexp.MustCompile(`(?i)\bCBR\b`)
	reRelPDF       = regexp.MustCompile(`(?i)\bPDF\b`)
	reRelEPUB      = regexp.MustCompile(`(?i)\bEPUB\b`)
	reRelFR        = regexp.MustCompile(`(?i)\b(?:FR|FRE|FRENCH|VF|VFF)\b`)
	reRelEN        = regexp.MustCompile(`(?i)\b(?:EN|ENG|ENGLISH|VO)\b`)
	reRelMULTI     = regexp.MustCompile(`(?i)\bMULTI\b`)
)

// ParseReleaseTitle extracts issue number, pack range, type, format, language, year, and quality score.
func ParseReleaseTitle(title string) ParsedRelease {
	p := ParsedRelease{
		IssueType: "volume",
		Format:    "unknown",
	}

	// Format detection & base quality score.
	switch {
	case reRelCBZ.MatchString(title):
		p.Format = "cbz"
		p.Score += 40
	case reRelCBR.MatchString(title):
		p.Format = "cbr"
		p.Score += 30
	case reRelPDF.MatchString(title):
		p.Format = "pdf"
		p.Score += 20
	case reRelEPUB.MatchString(title):
		p.Format = "epub"
		p.Score += 15
	}

	// Language detection.
	switch {
	case reRelMULTI.MatchString(title):
		p.Language = "MULTI"
		p.Score += 10
	case reRelFR.MatchString(title):
		p.Language = "FR"
		p.Score += 10
	case reRelEN.MatchString(title):
		p.Language = "EN"
		p.Score += 5
	}

	// Year.
	if m := reRelYear.FindString(title); m != "" {
		p.Year, _ = strconv.Atoi(m)
	}

	// Pack range detection takes precedence over single-volume number extraction.
	if m := reRelPackRange.FindStringSubmatch(title); len(m) >= 3 {
		start, err1 := strconv.Atoi(m[1])
		end, err2 := strconv.Atoi(m[2])
		if err1 == nil && err2 == nil && start >= 0 && end > start && end <= 500 {
			p.IsPack = true
			p.PackStart = start
			p.PackEnd = end
			p.PackLabel = fmt.Sprintf("T%02d–T%02d", start, end)
			p.IssueType = "omnibus"
			p.IssueNumber = p.PackLabel
			return p
		}
	}

	// Issue type & number.
	switch {
	case reRelSpecial.MatchString(title):
		p.IssueType = "special"
		if m := reRelSpecial.FindStringSubmatch(title); len(m) >= 2 && m[1] != "" {
			p.IssueNumber = "HS" + strings.TrimLeft(m[1], "0")
		} else {
			p.IssueNumber = "HS"
		}
	case reRelOmnibus.MatchString(title):
		p.IssueType = "omnibus"
		if m := reRelOmnibus.FindStringSubmatch(title); len(m) >= 2 && m[1] != "" {
			p.IssueNumber = "INT" + strings.TrimLeft(m[1], "0")
		} else {
			p.IssueNumber = "INT"
		}
	case reRelNumber.MatchString(title):
		if m := reRelNumber.FindStringSubmatch(title); len(m) >= 2 {
			num := strings.TrimLeft(m[1], "0")
			if num == "" {
				num = "0"
			}
			p.IssueNumber = num
			p.Score += 15
		}
	}

	return p
}

// CoversIssue reports whether a parsed pack range covers the given numeric issue number.
func (p ParsedRelease) CoversIssue(targetNum string) bool {
	if !p.IsPack || p.PackEnd <= p.PackStart {
		return false
	}
	cleaned := strings.TrimLeft(strings.TrimSpace(targetNum), "#TtVv0")
	if cleaned == "" && strings.TrimSpace(targetNum) != "" {
		cleaned = "0"
	}
	n, err := strconv.Atoi(cleaned)
	if err != nil {
		return false
	}
	return n >= p.PackStart && n <= p.PackEnd
}
