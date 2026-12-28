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
	reRelCBZ   = regexp.MustCompile(`(?i)\bCBZ\b`)
	reRelCBR   = regexp.MustCompile(`(?i)\bCBR\b`)
	reRelPDF   = regexp.MustCompile(`(?i)\bPDF\b`)
	reRelEPUB  = regexp.MustCompile(`(?i)\bEPUB\b`)
	reRelMULTI = regexp.MustCompile(`(?i)\bMULTI\b`)

	// Full / 3-letter language tags (safe case-insensitively).
	// Note: RAW is restricted to explicit bracketed/parenthesized tag forms so a series named "Raw" isn't tagged JA.
	reLangFRWord = regexp.MustCompile(`(?i)\b(?:FRE|FRENCH|VF|VFF|VFI|VOF)\b`)
	reLangENWord = regexp.MustCompile(`(?i)\b(?:ENG|ENGLISH)\b`)
	reLangDEWord = regexp.MustCompile(`(?i)\b(?:GER|DEU|GERMAN|DEUTSCH)\b`)
	reLangESWord = regexp.MustCompile(`(?i)\b(?:ESP|SPA|SPANISH|CASTELLANO)\b`)
	reLangITWord = regexp.MustCompile(`(?i)\b(?:ITA|ITALIAN|ITALIANO)\b`)
	reLangJAWord = regexp.MustCompile(`(?i)(?:\b(?:JPN|JAP|JAPANESE)\b|[\[(]RAW[\])])`)
	reLangPTWord = regexp.MustCompile(`(?i)\b(?:POR|PORTUGUESE|PT-?BR)\b`)
	reLangNLWord = regexp.MustCompile(`(?i)\b(?:NLD|DUTCH|NEDERLANDS)\b`)
	reLangKOWord = regexp.MustCompile(`(?i)\b(?:KOR|KOREAN)\b`)
	reLangZHWord = regexp.MustCompile(`(?i)\b(?:CHN|CHINESE)\b`)
	reLangPLWord = regexp.MustCompile(`(?i)\b(?:POL|POLISH)\b`)
	reLangRUWord = regexp.MustCompile(`(?i)\b(?:RUS|RUSSIAN)\b`)

	// 2-letter ISO tags: match either strictly UPPERCASE bounded by non-letters OR
	// case-insensitively inside explicit brackets/parentheses (e.g. "[en]", "(de)")
	// so ordinary title words like "de", "en", "It", or "Des" never false-match.
	reLangFRCode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])FR(?:[^A-Za-z]|$)|(?i:[\[(]fr[\])]))`)
	reLangENCode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])EN(?:[^A-Za-z]|$)|(?i:[\[(]en[\])]))`)
	reLangDECode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])DE(?:[^A-Za-z]|$)|(?i:[\[(]de[\])]))`)
	reLangESCode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])ES(?:[^A-Za-z]|$)|(?i:[\[(]es[\])]))`)
	reLangITCode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])IT(?:[^A-Za-z]|$)|(?i:[\[(]it[\])]))`)
	reLangJACode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])(?:JP|JA)(?:[^A-Za-z]|$)|(?i:[\[(](?:jp|ja)[\])]))`)
	reLangPTCode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])PT(?:[^A-Za-z]|$)|(?i:[\[(]pt[\])]))`)
	reLangNLCode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])NL(?:[^A-Za-z]|$)|(?i:[\[(]nl[\])]))`)
	reLangKOCode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])(?:KO|KR)(?:[^A-Za-z]|$)|(?i:[\[(](?:ko|kr)[\])]))`)
	reLangZHCode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])(?:ZH|CN)(?:[^A-Za-z]|$)|(?i:[\[(](?:zh|cn)[\])]))`)
	reLangPLCode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])PL(?:[^A-Za-z]|$)|(?i:[\[(]pl[\])]))`)
	reLangRUCode = regexp.MustCompile(`(?:(?:^|[^A-Za-z])RU(?:[^A-Za-z]|$)|(?i:[\[(]ru[\])]))`)
)

func detectReleaseLanguage(title string) string {
	switch {
	case reRelMULTI.MatchString(title):
		return "MULTI"
	case reLangFRWord.MatchString(title) || reLangFRCode.MatchString(title):
		return "FR"
	case reLangDEWord.MatchString(title) || reLangDECode.MatchString(title):
		return "DE"
	case reLangJAWord.MatchString(title) || reLangJACode.MatchString(title):
		return "JA"
	case reLangESWord.MatchString(title) || reLangESCode.MatchString(title):
		return "ES"
	case reLangITWord.MatchString(title) || reLangITCode.MatchString(title):
		return "IT"
	case reLangPTWord.MatchString(title) || reLangPTCode.MatchString(title):
		return "PT"
	case reLangNLWord.MatchString(title) || reLangNLCode.MatchString(title):
		return "NL"
	case reLangKOWord.MatchString(title) || reLangKOCode.MatchString(title):
		return "KO"
	case reLangZHWord.MatchString(title) || reLangZHCode.MatchString(title):
		return "ZH"
	case reLangPLWord.MatchString(title) || reLangPLCode.MatchString(title):
		return "PL"
	case reLangRUWord.MatchString(title) || reLangRUCode.MatchString(title):
		return "RU"
	case reLangENWord.MatchString(title) || reLangENCode.MatchString(title):
		return "EN"
	default:
		return ""
	}
}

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

	// Neutral language detection (no language bias in base score; RSS Sync filters strictly per series language).
	p.Language = detectReleaseLanguage(title)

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
