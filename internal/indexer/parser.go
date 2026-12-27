package indexer

import (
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
}

var (
	reRelSpecial = regexp.MustCompile(`(?i)\b(?:HS|Hors[- .]?S[eé]rie)\s*#?0*(\d+(?:\.\d{1,2})?)?\b`)
	reRelOmnibus = regexp.MustCompile(`(?i)\b(?:INT|Int[eé]grale|Omnibus|Pack|Complet)\s*#?0*(\d+(?:\.\d{1,2})?)?\b`)
	reRelNumber  = regexp.MustCompile(`(?i)(?:\bT(?:ome)?\.?\s*|\bVol(?:ume)?\.?\s*|\bv|#)\s*0*(\d+(?:\.\d{1,2})?)(?:[^\d]|$)`)
	reRelYear    = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	reRelCBZ     = regexp.MustCompile(`(?i)\bCBZ\b`)
	reRelCBR     = regexp.MustCompile(`(?i)\bCBR\b`)
	reRelPDF     = regexp.MustCompile(`(?i)\bPDF\b`)
	reRelEPUB    = regexp.MustCompile(`(?i)\bEPUB\b`)
	reRelFR      = regexp.MustCompile(`(?i)\b(?:FR|FRE|FRENCH|VF|VFF)\b`)
	reRelEN      = regexp.MustCompile(`(?i)\b(?:EN|ENG|ENGLISH|VO)\b`)
	reRelMULTI   = regexp.MustCompile(`(?i)\bMULTI\b`)
)

// ParseReleaseTitle extracts issue number, type, format, language, year, and quality score.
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
