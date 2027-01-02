package indexer

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ParsedRelease holds structured BD/Comics/Manga attributes extracted from a release title.
type ParsedRelease struct {
	IssueNumber         string `json:"issue_number"`
	IssueNumberInferred bool   `json:"-"`          // true when IssueNumber came from standalone zero-padded fallback rather than an explicit marker
	IssueType           string `json:"issue_type"` // volume | special | omnibus
	Format              string `json:"format"`     // cbz | cbr | pdf | epub | unknown
	Language            string `json:"language"`   // FR | EN | MULTI | ""
	Year                int    `json:"year"`
	Score               int    `json:"score"`
	IsPack              bool   `json:"is_pack,omitempty"`
	PackStart           int    `json:"pack_start,omitempty"`
	PackEnd             int    `json:"pack_end,omitempty"`
	PackLabel           string `json:"pack_label,omitempty"`
}

var (
	// Multi-volume packs / ranges: "T01-T05", "T01 - T05", "T1 à T5", "Tomes.1.a.16", "Vol.01-05", "#1-5", "T01-05".
	// Use Unicode-aware word boundaries instead of ASCII \b so accented letters (e.g. "è" in "intègres")
	// are never mistaken for word boundaries.
	reRelPackRange = regexp.MustCompile(`(?i)(?:(?:^|[^\p{L}\p{N}])(?:Tomes?|T|Vol(?:umes?)?|V|Pack|Int[eé]grale)|#)[.\s_]*0*(\d{1,3})[\s._]*(?:[-–]|à|a|to)[\s._]*(?:(?:Tomes?|T|Vol(?:umes?)?|V|#)[.\s_]*)?0*(\d{1,3})(?:[^\p{L}\p{N}]|$)`)
	reRelSpecial   = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])((?:(?-i:THS)|HS|Hors[- .]?S[eé]rie)(?:[\s._]*(?:T(?:ome)?\.?|Vol(?:ume)?\.?|#)?\s*0*(\d{1,3}(?:\.\d{1,2})?))?)(?:[^\p{L}\p{N}]|$)`)
	reRelOmnibus   = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])((?:(?-i:TINT)|INT|Int[eé]grale|Omnibus|Pack|Complet)(?:[\s._]*(?:T(?:ome)?\.?|Vol(?:ume)?\.?|#)?\s*0*(\d{1,3}(?:\.\d{1,2})?))?)(?:[^\p{L}\p{N}]|$)`)
	// Collected-edition format tags (US comics TPB/HC/Compendium) override Vol.N into omnibus
	// so e.g. "Hellboy in Hell Vol. 1 – The Descent (TPB)" is never mistaken for single issue #1.
	reRelCollectedTag = regexp.MustCompile(`(?i:(?:^|[^\p{L}\p{N}])(?:TPB|Trade[- .]?Paperback|Compendium|Hardcover)(?:[^\p{L}\p{N}]|$)|[\[(]\s*(?:HC|TPB)\s*[\])])|(?:^|[^A-Za-z])HC(?:[^A-Za-z]|$)`)
	reRelNumber    = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])((?:T(?:ome)?\.?\s*|Vol(?:ume)?\.?\s*|v|#)\s*0*(\d+(?:\.\d{1,2})?))(?:[^\p{L}\p{N}]|$)`)
	reRelHashNum   = regexp.MustCompile(`(#\s*0*(\d+(?:\.\d{1,2})?))(?:[^\p{L}\p{N}]|$)`)
	reRelYear      = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])(19\d{2}|20\d{2})(?:[^\p{L}\p{N}]|$)`)
	reRelLeadTag         = regexp.MustCompile(`^\s*(?:\[[^\]]{1,24}\]|\([^)]{1,24}\))\s*`)
	// Unbracketed leading category/language prefixes commonly found on eMule/aMule and scene/Usenet uploads:
	// e.g. "Comics.FR.-.", "BD.FR.-.", "Manga.FR.-.", "BD FR - ", "Comics.FR.", "FR - ", "BD - ".
	// Two-letter ISO codes require UPPERCASE when standalone or dot-separated so normal title words
	// ("It -", "En -", "De -", "BD.de.voyage") are never mistakenly stripped.
	reRelLeadCatLangDash = regexp.MustCompile(`^(?:(?i:BDs?|Comics?|Mangas?)[\s._]+(?:FR|EN|DE|ES|IT|JP|JA|PT|NL|KO|KR|ZH|CN|PL|RU|Fr|En|De|Es|It|Jp|Ja|Pt|Nl|Ko|Kr|Zh|Cn|Pl|Ru|(?i:MULTI|FRENCH|FRE|ENGLISH|ENG|GERMAN|GER|DEU|SPANISH|ESP|SPA|ITALIAN|ITA|JAPANESE|JPN|JAP|PORTUGUESE|POR|DUTCH|NLD|KOREAN|KOR|CHINESE|CHN|POLISH|POL|RUSSIAN|RUS|VFF|VFI|VOF|VF))|(?:FR|EN|DE|ES|IT|JP|JA|PT|NL|KO|KR|ZH|CN|PL|RU|(?i:MULTI|FRENCH|FRE|ENGLISH|ENG|GERMAN|GER|DEU|SPANISH|ESP|SPA|ITALIAN|ITA|JAPANESE|JPN|JAP|PORTUGUESE|POR|DUTCH|NLD|KOREAN|KOR|CHINESE|CHN|POLISH|POL|RUSSIAN|RUS|VFF|VFI|VOF|VF))[\s._]+(?i:BDs?|Comics?|Mangas?))[\s._]*[-–—:][\s._]*`)
	reRelLeadCatLangDot  = regexp.MustCompile(`^(?i:BDs?|Comics?|Mangas?)[\s._]+(?:FR|EN|DE|ES|IT|JP|JA|PT|NL|KO|KR|ZH|CN|PL|RU|(?i:MULTI|FRENCH|FRE|ENGLISH|ENG|GERMAN|GER|DEU|SPANISH|ESP|SPA|ITALIAN|ITA|JAPANESE|JPN|JAP|PORTUGUESE|POR|DUTCH|NLD|KOREAN|KOR|CHINESE|CHN|POLISH|POL|RUSSIAN|RUS|VFF|VFI|VOF|VF))[\s._]*[._][\s._]*`)
	reRelLeadLangDash    = regexp.MustCompile(`^(?:FR|EN|DE|ES|IT|JP|JA|PT|NL|KO|KR|ZH|CN|PL|RU|(?i:MULTI|FRENCH|FRE|ENGLISH|ENG|GERMAN|GER|DEU|SPANISH|ESP|SPA|ITALIAN|ITA|JAPANESE|JPN|JAP|PORTUGUESE|POR|DUTCH|NLD|KOREAN|KOR|CHINESE|CHN|POLISH|POL|RUSSIAN|RUS|VFF|VFI|VOF|VF))[\s._]*[-–—:][\s._]*`)
	reRelLeadCatDash     = regexp.MustCompile(`^(?i:BDs?|Comics?|Mangas?)[\s._]*[-–—:][\s._]*`)
	reRelStartsBareIssue = regexp.MustCompile(`^0*\d{1,3}(?:\.\d{1,2})?(?:$|[\s._]*[\[(]|[\s.]+[-–—])`)
	reRelDashLeftSep       = regexp.MustCompile(`[\s.]+[-–—][\s.]+$`)
	reRelDashRightSep      = regexp.MustCompile(`^[\s.]+[-–—](?:[\s.]|$)`)
	reRelDashRangeLeft     = regexp.MustCompile(`(?:[\s.]+[-–—][\s.]+(\d{1,3})[\s.]+[-–—][\s.]+|(?:^|[^\p{L}\p{N}])0(\d{1,3})\s*[-–—/]\s*|(?:^|[^\p{L}\p{N}])(\d{1,4})\s+(?i:à|a|to)\s+)$`)
	reRelRevisionOnlyGroup = regexp.MustCompile(`(?i)[\[(]\s*v\s*\d{1,2}(?:\.\d{1,2})?\s*[\])]`)
	reRelRevPostRange      = regexp.MustCompile(`^\s*[-–—]\s*(?i:v)?\d`)
	reRelRevPreRange       = regexp.MustCompile(`\d\s*[-–—]\s*$`)
	reRelTrailTag          = regexp.MustCompile(`(?i)[\s._\-]*(?:\[(?:CBZ|CBR|PDF|EPUB|MULTI|FR|EN|DE|ES|IT|JP|JA|PT|NL|KO|KR|ZH|CN|PL|RU|FRE|FRENCH|ENG|ENGLISH|VF|VFF|VFI|VOF|RAW|DIGITAL|HYBRID|WEB|SCAN|v\s*\d{1,2}(?:\.\d{1,2})?)\]|\((?:CBZ|CBR|PDF|EPUB|MULTI|FR|EN|DE|ES|IT|JP|JA|PT|NL|KO|KR|ZH|CN|PL|RU|FRE|FRENCH|ENG|ENGLISH|VF|VFF|VFI|VOF|RAW|DIGITAL|HYBRID|WEB|SCAN|v\s*\d{1,2}(?:\.\d{1,2})?)\)|(?:^|[\s._\-])(?:CBZ|CBR|PDF|EPUB|MULTI|FRE|FRENCH|ENG|ENGLISH|VF|VFF|VFI|VOF|DIGITAL|HYBRID)|(?:^|[\s._\-])(?-i:FR|EN|DE|ES|IT|JP|JA|PT|NL|KO|KR|ZH|CN|PL|RU))\s*$`)
	reRelExt       = regexp.MustCompile(`(?i)\.(?:cbz|cbr|pdf|epub)$`)
	reRelStandaloneIssue = regexp.MustCompile(`(?:[^\p{L}\p{N}])0*(\d{1,3}(?:\.\d{1,2})?)(?:[^\p{L}\p{N}]|$)`)
	reRelDateFull        = regexp.MustCompile(`\b(?:19|20)\d{2}[-./](?:0[1-9]|1[0-2])[-./](?:0[1-9]|[12]\d|3[01])\b`)
	reRelDateYM          = regexp.MustCompile(`\b(?:19\d{2}|20[0-3]\d)[-./](?:0[1-9]|1[0-2])\b`)
	reRelDateMY          = regexp.MustCompile(`\b(?:0[1-9]|1[0-2])[-/](?:19|20)\d{2}\b`)
	reRelLeadingZeroPad  = regexp.MustCompile(`^0\d{1,3}(?:[^\p{L}\p{N}]|$)`)
	reRelUnpadDecPrefix  = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])\d{1,3}\.$`)
	reRelPreRangeTight   = regexp.MustCompile(`\d[-–—/]$`)
	reRelPreRangeSpaced  = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])0\d{1,3}\s*[-–—/]\s*$`)
	reRelPreRangeWord    = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])\d{1,4}\s+(?i:à|a|to)\s+$`)
	reRelZeroPadPostRng  = regexp.MustCompile(`^\s*(?:[-–—/]|(?i:à|a|to)(?:[^\p{L}\p{N}]|$))\s*(\d+)(?:[^\p{L}\p{N}]|$)`)
	reRelPrevWord        = regexp.MustCompile(`([\p{L}]+)[^\p{L}\p{N}]*$`)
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

	// Year: when an explicit issue/pack/special/omnibus or standalone zero-padded issue marker
	// exists, prefer a year appearing at or after that marker so years embedded in the series
	// title (e.g. "Spider-Man 2099 #1 (2015)", "Spider-Man 2099 001 (2015)", "Gaston (2018) - T23 (2023)")
	// don't shadow the actual publication year.
	earliestMarker := earliestIssueMarkerIndex(title)
	if earliestMarker > 0 {
		if m := reRelYear.FindStringSubmatch(title[earliestMarker:]); len(m) >= 2 {
			p.Year, _ = strconv.Atoi(m[1])
		}
	}
	if p.Year == 0 {
		if m := reRelYear.FindStringSubmatch(title); len(m) >= 2 {
			p.Year, _ = strconv.Atoi(m[1])
		}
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

	// Issue type & number: pick the earliest explicit marker so a leading volume number
	// (e.g. "T32 - Les juges intègres", "T12 - L'Intégrale du chaos") takes precedence over
	// words in the album title, while "Intégrale T01" / "Hors-Série T01" start earlier and win.
	// Mask parenthetical/bracketed scan revision tags like "(v1)" / "[v2]" before matching so
	// scan revisions are never mistaken for Volume 1 / Volume 2.
	maskedTitle := maskScanRevisionTags(title)
	type relToken struct {
		kind  string
		start int
		prio  int
		num   string
	}
	findRelToken := func(re *regexp.Regexp, src, kind string, prio int) (relToken, bool) {
		loc := re.FindStringSubmatchIndex(src)
		if len(loc) < 4 || loc[2] < 0 {
			return relToken{}, false
		}
		num := ""
		if len(loc) >= 6 && loc[4] >= 0 {
			num = src[loc[4]:loc[5]]
		}
		return relToken{kind: kind, start: loc[2], prio: prio, num: num}, true
	}

	tokens := make([]relToken, 0, 4)
	if tok, ok := findRelToken(reRelSpecial, maskedTitle, "special", 0); ok {
		tokens = append(tokens, tok)
	}
	if tok, ok := findRelToken(reRelOmnibus, maskedTitle, "omnibus", 1); ok {
		tokens = append(tokens, tok)
	}
	if tok, ok := findRelToken(reRelNumber, maskedTitle, "volume", 2); ok {
		tokens = append(tokens, tok)
	}
	if tok, ok := findRelToken(reRelHashNum, maskedTitle, "volume", 2); ok {
		tokens = append(tokens, tok)
	}

	if len(tokens) > 0 {
		sort.Slice(tokens, func(i, j int) bool {
			if tokens[i].start != tokens[j].start {
				return tokens[i].start < tokens[j].start
			}
			return tokens[i].prio < tokens[j].prio
		})
		best := tokens[0]
		switch best.kind {
		case "special":
			p.IssueType = "special"
			if best.num != "" {
				p.IssueNumber = "HS" + strings.TrimLeft(best.num, "0")
			} else {
				p.IssueNumber = "HS"
			}
		case "omnibus":
			p.IssueType = "omnibus"
			if best.num != "" {
				p.IssueNumber = "INT" + strings.TrimLeft(best.num, "0")
			} else {
				p.IssueNumber = "INT"
			}
		case "volume":
			num := normalizeParsedZeroPaddedNum(best.num)
			p.IssueNumber = num
			p.Score += 15
		}
	} else if _, num, ok := findStandaloneZeroPaddedIssue(title); ok {
		// Fallback for US comic Usenet/scene releases that omit '#' and use standalone
		// zero-padded issue numbers (e.g. "Absolute.Batman.011.(2025)...cbz-xpost",
		// "Zatanna.-.Come.Together.001.(1993).cbz-xpost", "Saga 067 (2026) (CBZ)").
		p.IssueNumber = num
		p.IssueNumberInferred = true
		p.Score += 15
	} else if _, num, ok := findDashDelimitedIssue(title); ok {
		// Fallback for dash-delimited unpadded issue numbers common on BD/eMule releases
		// (e.g. "[BD Fr] Astérix - 32 - Astérix Et La Rentrée Gauloise (v1).cbr",
		// "Astérix - 32 (2003).cbr").
		p.IssueNumber = num
		p.IssueNumberInferred = true
		p.Score += 15
	}

	// Collected-edition tags (TPB, Trade Paperback, HC, Hardcover, Compendium) reclassify
	// a volume release (e.g. "Vol. 1 – The Descent (TPB)") as an omnibus so it never matches single issue #1.
	if p.IssueType == "volume" && reRelCollectedTag.MatchString(title) {
		p.IssueType = "omnibus"
		if p.IssueNumber != "" {
			p.IssueNumber = "INT" + p.IssueNumber
			p.Score -= 15
		} else {
			p.IssueNumber = "INT"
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

// ExtractSeriesPrefix returns the portion of a release title appearing before the earliest
// issue, pack, special/omnibus, or year marker (after stripping trailing file extensions and
// leading non-issue bracket tags such as [FR] or (BD)).
func ExtractSeriesPrefix(title string) (prefix string, hasMarker bool) {
	prefixes, hasExplicit, hasFallback := extractSeriesPrefixesInternal(title)
	if len(prefixes) == 0 {
		return "", false
	}
	return prefixes[0], hasExplicit || hasFallback
}

// ExtractSeriesPrefixes returns candidate series-prefix substrings extracted from a release title.
// When an explicit issue/pack/special/omnibus marker (T01, #1, Vol.1, HS, Intégrale, Pack) is present,
// only the prefix before that marker is returned. When no explicit marker exists and a standalone digit
// appears before a year or album title (e.g. "Terminus.1.L'Homme.du.desert.2026.FR.CBZ"), both the
// prefix before the standalone digit and the prefix before the year/end are returned so series titles
// containing digits (e.g. "Terminus 1") can still match cleanly.
func ExtractSeriesPrefixes(title string) []string {
	prefixes, _, _ := extractSeriesPrefixesInternal(title)
	return prefixes
}

func extractSeriesPrefixesInternal(title string) (prefixes []string, hasExplicit bool, hasFallback bool) {
	s := strings.TrimSpace(reRelExt.ReplaceAllString(strings.TrimSpace(title), ""))
	if s == "" {
		return nil, false, false
	}

	startsWithMarker := func(v string) bool {
		maskedV := maskScanRevisionTags(v)
		for _, re := range []*regexp.Regexp{reRelPackRange, reRelSpecial, reRelOmnibus, reRelCollectedTag, reRelNumber, reRelHashNum, reRelYear} {
			if loc := re.FindStringIndex(maskedV); loc != nil && loc[0] == 0 {
				return true
			}
		}
		return false
	}

	// Strip leading bracketed/parenthesized metadata tags (e.g. "[FR] ", "(BD) ") as well as
	// common unbracketed category/language prefixes (e.g. "Comics.FR.-.", "BD.FR.-.", "BD FR - ",
	// "FR - ", "BD - ") while preserving bracketed series titles (e.g. "[Saga] #001"), explicit
	// issue/pack markers (e.g. "[INTEGRALE]"), and series titles starting with "Comics"/"BD".
	var bareCategoryFallbacks []string
	for {
		if loc := reRelLeadTag.FindStringIndex(s); loc != nil && loc[0] == 0 && loc[1] > 0 {
			tag := s[:loc[1]]
			maskedTag := maskScanRevisionTags(tag)
			if reRelPackRange.MatchString(tag) || reRelSpecial.MatchString(maskedTag) || reRelOmnibus.MatchString(maskedTag) || reRelCollectedTag.MatchString(maskedTag) || reRelNumber.MatchString(maskedTag) || reRelHashNum.MatchString(maskedTag) {
				break
			}
			rest := strings.TrimLeft(s[loc[1]:], " .-_:")
			if rest == "" {
				break
			}
			if startsWithMarker(rest) {
				// The bracketed segment is immediately followed by an issue/year marker, so it is
				// the series title itself (e.g. "[Saga] #001"). Unwrap the brackets and stop stripping.
				inner := strings.TrimSpace(strings.Trim(strings.TrimSpace(tag), "[]()"))
				if inner != "" {
					s = inner + " " + rest
				}
				break
			}
			s = rest
			continue
		}

		stripped := false
		for _, spec := range []struct {
			re          *regexp.Regexp
			saveBareCat bool
		}{
			{reRelLeadCatLangDash, false},
			{reRelLeadCatLangDot, false},
			{reRelLeadLangDash, false},
			{reRelLeadCatDash, true},
		} {
			loc := spec.re.FindStringIndex(s)
			if loc == nil || loc[0] != 0 || loc[1] <= 0 {
				continue
			}
			rest := strings.TrimSpace(s[loc[1]:])
			if rest == "" || startsWithMarker(rest) || reRelStartsBareIssue.MatchString(rest) {
				continue
			}
			if spec.saveBareCat {
				bareCategoryFallbacks = append(bareCategoryFallbacks, s)
			}
			s = rest
			stripped = true
			break
		}
		if !stripped {
			break
		}
	}

	trimPrefix := func(raw string) string {
		return strings.TrimRight(strings.TrimSpace(raw), " .-_:[({–—/")
	}

	addUnique := func(raw string) {
		cleaned := reRelRevisionOnlyGroup.ReplaceAllString(raw, " ")
		cleaned = reMultiWS.ReplaceAllString(cleaned, " ")
		p := trimPrefix(cleaned)
		if p == "" {
			return
		}
		for _, existing := range prefixes {
			if existing == p {
				return
			}
		}
		prefixes = append(prefixes, p)
	}

	extractFrom := func(input string) (explicit bool, fallback bool) {
		// 1. Prefer explicit comic issue/pack/special/omnibus markers so digits inside series titles
		//    (e.g. "Terminus 1 - T01") or disambiguation years (e.g. "Gaston (2018) - T23") stay intact.
		//    When a collected-edition word (e.g. "Compendium", "HC") appears before an explicit volume
		//    marker ("Invincible Compendium Vol. 1", "Batman HC Vol. 1"), emit both prefixes so both
		//    "Batman" and "Invincible Compendium" series titles match cleanly.
		earliest := earliestExplicitMarkerIndex(input)
		if earliest > 0 {
			addUnique(input[:earliest])
			if nonCollected := earliestNonCollectedMarkerIndex(input); nonCollected > earliest {
				addUnique(input[:nonCollected])
			}
			return true, false
		}

		// 1b. Standalone zero-padded US comic issue number (e.g. "District 14 001 (of 04) (2007)",
		//     "Absolute.Batman.011.(2025)...cbz-xpost", "Zatanna.-.Come.Together.001.(1993).cbz-xpost").
		//     Prefer the prefix before the zero-padded token so series titles containing non-zero-padded
		//     digits ("District 14", "100 Bullets") remain intact.
		if zpIdx, zpEnd, _, ok := findStandaloneZeroPaddedIssueIn(input, false); ok && zpIdx > 0 {
			addUnique(input[:zpIdx])
			// When a series title itself contains a zero-padded token followed by a second
			// zero-padded or dash-delimited issue number (e.g. "James Bond 007 003.cbz",
			// "James Bond 007 - 3 - Title.cbz"), also emit the prefix up to that second boundary.
			if zpEnd < len(input) {
				if nextRel, _, _, ok2 := findStandaloneZeroPaddedIssueIn(input[zpEnd:], true); ok2 && zpEnd+nextRel > zpIdx {
					addUnique(input[:zpEnd+nextRel])
				} else if dashRel, _, _, ok2 := findDashDelimitedIssueIn(input[zpEnd:], true); ok2 && zpEnd+dashRel > zpIdx {
					addUnique(input[:zpEnd+dashRel])
				}
			}
			if loc := reRelYear.FindStringIndex(input); loc != nil && loc[0] > 0 {
				addUnique(input[:loc[0]])
			} else {
				if stripped := stripTrailingMetadataTags(input); stripped != "" && stripped != input {
					addUnique(stripped)
				}
				addUnique(input)
			}
			return false, true
		}

		// 1c. Dash-delimited standalone issue number (e.g. "Astérix - 32 - Astérix Et La Rentrée Gauloise (v1)",
		//     "District 14 - 3 - Subtitle"). Prefer the prefix before the dash-delimited number so
		//     digits inside series titles ("District 14") remain intact.
		if dashIdx, _, _, ok := findDashDelimitedIssueIn(input, false); ok && dashIdx > 0 {
			addUnique(input[:dashIdx])
			if loc := reRelYear.FindStringIndex(input); loc != nil && loc[0] > 0 {
				addUnique(input[:loc[0]])
			} else {
				if stripped := stripTrailingMetadataTags(input); stripped != "" && stripped != input {
					addUnique(stripped)
				}
				addUnique(input)
			}
			return false, true
		}

		// 2. Fallback when no explicit marker exists: earliest standalone 1-3 digit issue number
		//    (e.g. "Chronosquad-6-...", "Saga 067 (2026)") or 4-digit year (e.g. "...Bonhomme.2026...").
		standaloneIdx := -1
		if loc := reRelStandaloneIssue.FindStringIndex(input); loc != nil && loc[0] > 0 {
			standaloneIdx = loc[0]
		}
		yearIdx := -1
		if loc := reRelYear.FindStringIndex(input); loc != nil && loc[0] > 0 {
			yearIdx = loc[0]
		}

		if standaloneIdx > 0 && (yearIdx < 0 || standaloneIdx <= yearIdx) {
			addUnique(input[:standaloneIdx])
			if yearIdx > standaloneIdx {
				// Also include the pre-year prefix so series titles with digits (e.g. "Terminus 1")
				// can match "Terminus.1.L'Homme.du.desert.2026.FR.CBZ" without losing the digit.
				addUnique(input[:yearIdx])
			} else {
				addUnique(input)
			}
			return false, true
		}
		if yearIdx > 0 {
			addUnique(input[:yearIdx])
			return false, true
		}

		if stripped := stripTrailingMetadataTags(input); stripped != "" && stripped != input {
			addUnique(stripped)
		}
		addUnique(input)
		return false, false
	}

	hasExplicit, hasFallback = extractFrom(s)
	// Preserve unstripped prefix candidates when a bare category ("Comics - ", "BD - ") was stripped
	// so genuine series titles like "Comics - The Anthology" still match strict prefix checks.
	for _, rawFallback := range bareCategoryFallbacks {
		extractFrom(rawFallback)
	}
	if len(prefixes) > 0 {
		return prefixes, hasExplicit, hasFallback
	}
	return nil, hasExplicit, hasFallback
}

func earliestIssueMarkerIndex(s string) int {
	if idx := earliestExplicitMarkerIndex(s); idx > 0 {
		return idx
	}
	if idx, _, ok := findStandaloneZeroPaddedIssue(s); ok && idx > 0 {
		return idx
	}
	if idx, _, ok := findDashDelimitedIssue(s); ok && idx > 0 {
		return idx
	}
	return -1
}

func normalizeParsedZeroPaddedNum(raw string) string {
	num := strings.TrimLeft(raw, "0")
	if num == "" {
		return "0"
	}
	if strings.HasPrefix(num, ".") {
		return "0" + num
	}
	return num
}

func maskReleaseDates(s string) string {
	mask := func(in string, re *regexp.Regexp) string {
		return re.ReplaceAllStringFunc(in, func(m string) string {
			return strings.Repeat(" ", len(m))
		})
	}
	out := mask(s, reRelDateFull)
	out = mask(out, reRelDateYM)
	out = mask(out, reRelDateMY)
	return out
}

// maskScanRevisionTags replaces parenthetical/bracketed scan revision tokens (such as "v1" in
// "(v1)", "[v2]", "(V2.1)", "(Digital v2)", "(2003 v2)") with equal-length ASCII spaces so
// byte offsets remain unchanged and reRelNumber never mistakes scan revisions for volume numbers.
// Pack ranges inside brackets/parens (e.g. "[v01-v05]") are left intact.
func maskScanRevisionTags(s string) string {
	if !strings.ContainsAny(s, "([") {
		return s
	}
	buf := []byte(s)
	parenDepth := 0
	bracketDepth := 0
	changed := false

	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch r {
		case '(':
			parenDepth++
			i += size
			continue
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
			i += size
			continue
		case '[':
			bracketDepth++
			i += size
			continue
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
			i += size
			continue
		}

		if (parenDepth > 0 || bracketDepth > 0) && (r == 'v' || r == 'V') {
			prevOK := i == 0
			if !prevOK {
				prevR, _ := utf8.DecodeLastRuneInString(s[:i])
				prevOK = !unicode.IsLetter(prevR) && !unicode.IsDigit(prevR)
			}
			numStart := i + 1
			for numStart < len(s) && s[numStart] == ' ' {
				numStart++
			}
			if prevOK && numStart < len(s) && s[numStart] >= '0' && s[numStart] <= '9' {
				j := numStart
				for j < len(s) && s[j] >= '0' && s[j] <= '9' {
					j++
				}
				intLen := j - numStart
				if intLen >= 1 && intLen <= 2 {
					end := j
					if j+1 < len(s) && s[j] == '.' && s[j+1] >= '0' && s[j+1] <= '9' {
						k := j + 1
						for k < len(s) && s[k] >= '0' && s[k] <= '9' {
							k++
						}
						if decLen := k - (j + 1); decLen >= 1 && decLen <= 2 {
							end = k
						}
					}
					nextOK := end == len(s)
					if !nextOK {
						nextR, _ := utf8.DecodeRuneInString(s[end:])
						nextOK = !unicode.IsLetter(nextR) && !unicode.IsDigit(nextR)
					}
					if nextOK && !reRelRevPreRange.MatchString(s[:i]) && !reRelRevPostRange.MatchString(s[end:]) {
						for p := i; p < end; p++ {
							buf[p] = ' '
						}
						changed = true
						i = end
						continue
					}
				}
			}
		}
		i += size
	}
	if !changed {
		return s
	}
	return string(buf)
}

// findDashDelimitedIssue locates the leftmost standalone issue number delimited by an explicit
// spaced/dotted dash on the left (e.g. " - 32 - ", ".-.32.-.", " - 32 (2003)") and a clear
// non-title right boundary (dash separator, paren/bracket, end/extension, or trailing metadata tags).
func findDashDelimitedIssue(title string) (start int, num string, ok bool) {
	s, _, n, found := findDashDelimitedIssueIn(title, false)
	return s, n, found
}

func findDashDelimitedIssueIn(title string, allowLeading bool) (start int, end int, num string, ok bool) {
	if strings.TrimSpace(title) == "" {
		return -1, -1, "", false
	}
	masked := maskReleaseDates(title)

	parenDepth := 0
	bracketDepth := 0
	hasPrefixToken := allowLeading

	for i := 0; i < len(masked); {
		r, size := utf8.DecodeRuneInString(masked[i:])
		switch r {
		case '(':
			parenDepth++
			i += size
			continue
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
			i += size
			continue
		case '[':
			bracketDepth++
			i += size
			continue
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
			i += size
			continue
		}

		if parenDepth == 0 && bracketDepth == 0 && r >= '0' && r <= '9' && hasPrefixToken {
			j := i
			for j < len(masked) && masked[j] >= '0' && masked[j] <= '9' {
				j++
			}
			intLen := j - i
			if intLen >= 1 && intLen <= 3 {
				end := j
				if j+1 < len(masked) && masked[j] == '.' && masked[j+1] >= '0' && masked[j+1] <= '9' {
					k := j + 1
					for k < len(masked) && masked[k] >= '0' && masked[k] <= '9' {
						k++
					}
					if decLen := k - (j + 1); decLen >= 1 && decLen <= 2 {
						nextR, _ := utf8.DecodeRuneInString(masked[k:])
						if k == len(masked) || (!unicode.IsLetter(nextR) && !unicode.IsDigit(nextR)) {
							end = k
						}
					}
				}
				nextR, _ := utf8.DecodeRuneInString(masked[end:])
				if end == len(masked) || (!unicode.IsLetter(nextR) && !unicode.IsDigit(nextR)) {
					before := masked[:i]
					after := masked[end:]
					curInt, _ := strconv.Atoi(masked[i:j])
					if reRelDashLeftSep.MatchString(before) &&
						!isPrecededByDashRangeStart(before, curInt) &&
						!isFollowedByRangeEnd(after) {
						afterNoExt := strings.TrimSpace(reRelExt.ReplaceAllString(after, ""))
						validRight := afterNoExt == "" ||
							strings.HasPrefix(afterNoExt, "(") ||
							strings.HasPrefix(afterNoExt, "[") ||
							reRelDashRightSep.MatchString(after) ||
							isOnlyMetadataTags(afterNoExt)
						if validRight {
							return i, end, normalizeParsedZeroPaddedNum(masked[i:end]), true
						}
					}
				}
			}
			hasPrefixToken = true
			i = j
			continue
		}

		if unicode.IsLetter(r) || (unicode.IsDigit(r) && parenDepth == 0 && bracketDepth == 0) {
			hasPrefixToken = true
		}
		i += size
	}
	return -1, -1, "", false
}

func isNonIssueQualifierWord(w string) bool {
	switch strings.ToLower(w) {
	case "of", "sur", "part", "pt", "partie", "page", "pg", "pp":
		return true
	default:
		return false
	}
}

// findStandaloneZeroPaddedIssue locates the leftmost standalone zero-padded comic issue number
// (2–4 digits starting with '0', optionally with a 1–2 digit decimal like "0007.5" or "000.5")
// outside parentheses/brackets and outside numeric dates or ranges.
// Leading bare zero-padded titles (e.g. "007 - The Hounds of Pluto 01.cbr") are skipped so
// series-aware filename matching handles them without grabbing trailing part numbers.
func findStandaloneZeroPaddedIssue(title string) (start int, num string, ok bool) {
	s, _, n, found := findStandaloneZeroPaddedIssueIn(title, false)
	return s, n, found
}

func findStandaloneZeroPaddedIssueIn(title string, allowLeading bool) (start int, end int, num string, ok bool) {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" || (!allowLeading && reRelLeadingZeroPad.MatchString(trimmed)) {
		return -1, -1, "", false
	}
	masked := maskReleaseDates(title)

	parenDepth := 0
	bracketDepth := 0
	hasPrefixToken := allowLeading

	for i := 0; i < len(masked); {
		r, size := utf8.DecodeRuneInString(masked[i:])
		switch r {
		case '(':
			parenDepth++
			i += size
			continue
		case ')':
			if parenDepth > 0 {
				parenDepth--
			}
			i += size
			continue
		case '[':
			bracketDepth++
			i += size
			continue
		case ']':
			if bracketDepth > 0 {
				bracketDepth--
			}
			i += size
			continue
		}

		if parenDepth == 0 && bracketDepth == 0 && r == '0' && hasPrefixToken {
			// Verify left boundary is start-of-string (when allowLeading) or a non-letter, non-digit rune.
			prevR := rune(' ')
			if i > 0 {
				prevR, _ = utf8.DecodeLastRuneInString(masked[:i])
			}
			if !unicode.IsLetter(prevR) && !unicode.IsDigit(prevR) {
				// Scan 2..4 ASCII digits starting with '0'.
				j := i
				for j < len(masked) && masked[j] >= '0' && masked[j] <= '9' {
					j++
				}
				intLen := j - i
				if intLen >= 2 && intLen <= 4 {
					end := j
					// Optional 1-2 digit decimal suffix (e.g. "0007.5", "000.5") only when
					// bounded by a non-letter/non-digit so dot-separated years like ".2015"
					// are never consumed as decimals.
					if j+1 < len(masked) && masked[j] == '.' && masked[j+1] >= '0' && masked[j+1] <= '9' {
						k := j + 1
						for k < len(masked) && masked[k] >= '0' && masked[k] <= '9' {
							k++
						}
						decLen := k - (j + 1)
						if decLen >= 1 && decLen <= 2 {
							nextR, _ := utf8.DecodeRuneInString(masked[k:])
							if k == len(masked) || (!unicode.IsLetter(nextR) && !unicode.IsDigit(nextR)) {
								end = k
							}
						}
					}
					nextR, _ := utf8.DecodeRuneInString(masked[end:])
					if end == len(masked) || (!unicode.IsLetter(nextR) && !unicode.IsDigit(nextR)) {
						before := masked[:i]
						after := masked[end:]
						// Skip 2-digit decimal fractions of unpadded numbers (e.g. "12.05") while
						// preserving 3-digit zero-padded issue tokens after digit-ending titles
						// (e.g. "District.14.001.(2007).cbz") and 4-digit year prefixes ("Spider-Man.2099.01").
						isUnpadDecimalFrac := prevR == '.' && end == j && intLen <= 2 && reRelUnpadDecPrefix.MatchString(before)
						skip := isUnpadDecimalFrac ||
							isPrecededByRangeStart(before) ||
							isFollowedByRangeEnd(after)
						if !skip {
							if m := reRelPrevWord.FindStringSubmatch(before); len(m) >= 2 && isNonIssueQualifierWord(m[1]) {
								skip = true
							}
						}
						if !skip {
							return i, end, normalizeParsedZeroPaddedNum(masked[i:end]), true
						}
					}
				}
			}
		}

		if unicode.IsLetter(r) || (unicode.IsDigit(r) && parenDepth == 0 && bracketDepth == 0) {
			hasPrefixToken = true
		}
		i += size
	}
	return -1, -1, "", false
}

// findSeriesTitleEndByte locates the end byte offset in title of the longest matching
// candidate series title (using the same folding/normalization rules as strict series matching).
func findSeriesTitleEndByte(title string, seriesTitles []string) int {
	type wordSpan struct {
		word string
		end  int
	}
	var spans []wordSpan
	for i := 0; i < len(title); {
		r, size := utf8.DecodeRuneInString(title[i:])
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			i += size
			continue
		}
		start := i
		i += size
		for i < len(title) {
			nr, nsize := utf8.DecodeRuneInString(title[i:])
			if unicode.IsLetter(nr) || unicode.IsDigit(nr) || nr == '\'' || nr == '’' {
				i += nsize
				continue
			}
			break
		}
		folded := FoldForTitleMatch(title[start:i])
		for _, w := range strings.Fields(folded) {
			spans = append(spans, wordSpan{word: w, end: i})
		}
	}
	if len(spans) == 0 {
		return -1
	}

	type tokSeq struct{ toks []string }
	var seqs []tokSeq
	seen := make(map[string]bool, len(seriesTitles)*4)
	addCand := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" || seen[raw] {
			return
		}
		seen[raw] = true
		if f := strings.Fields(raw); len(f) > 0 {
			seqs = append(seqs, tokSeq{toks: f})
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
	sort.SliceStable(seqs, func(i, j int) bool {
		return len(seqs[i].toks) > len(seqs[j].toks)
	})

	for _, seq := range seqs {
		n := len(seq.toks)
		if n == 0 || n > len(spans) {
			continue
		}
		for start := 0; start <= len(spans)-n; start++ {
			match := true
			for k := 0; k < n; k++ {
				if spans[start+k].word != seq.toks[k] {
					match = false
					break
				}
			}
			if match {
				return spans[start+n-1].end
			}
		}
	}
	return -1
}

// ResolveParsedForSeries resolves an inferred standalone zero-padded issue number against known
// series titles so numbers embedded in a series title (e.g. "007" in "James Bond 007.cbz" or
// "James Bond 007 003.cbz") are never mistaken for the issue number. Explicit markers (#, T, Vol,
// HS, Intégrale, packs) are returned unchanged.
func ResolveParsedForSeries(title string, parsed ParsedRelease, seriesTitles ...string) ParsedRelease {
	if !parsed.IssueNumberInferred || len(seriesTitles) == 0 {
		return parsed
	}
	endByte := findSeriesTitleEndByte(title, seriesTitles)
	if endByte < 0 {
		return parsed
	}
	if _, _, num, ok := findStandaloneZeroPaddedIssueIn(title[endByte:], true); ok {
		if parsed.IssueType == "omnibus" {
			parsed.IssueNumber = "INT" + num
		} else {
			parsed.IssueNumber = num
		}
		return parsed
	}
	if _, _, num, ok := findDashDelimitedIssueIn(title[endByte:], true); ok {
		if parsed.IssueType == "omnibus" {
			parsed.IssueNumber = "INT" + num
		} else {
			parsed.IssueNumber = num
		}
		return parsed
	}
	parsed.IssueNumberInferred = false
	if parsed.IssueType == "omnibus" {
		parsed.IssueNumber = "INT"
	} else {
		if parsed.IssueNumber != "" {
			parsed.Score -= 15
		}
		parsed.IssueNumber = ""
	}
	return parsed
}

func isPrecededByRangeStart(before string) bool {
	return reRelPreRangeTight.MatchString(before) ||
		reRelPreRangeSpaced.MatchString(before) ||
		reRelPreRangeWord.MatchString(before)
}

func isPrecededByDashRangeStart(before string, curInt int) bool {
	if reRelPreRangeTight.MatchString(before) {
		return true
	}
	m := reRelDashRangeLeft.FindStringSubmatch(before)
	if len(m) == 0 {
		return false
	}
	for _, g := range m[1:] {
		if g == "" {
			continue
		}
		if prevInt, err := strconv.Atoi(g); err == nil {
			return prevInt < curInt
		}
	}
	return false
}

func isFollowedByRangeEnd(after string) bool {
	m := reRelZeroPadPostRng.FindStringSubmatch(after)
	if len(m) < 2 {
		return false
	}
	num := m[1]
	// A standalone 4-digit publication year after " - " (e.g. "Saga 067 - 2026.cbz") is not a pack range end.
	// Tight MM-YYYY / MM/YYYY dates are already masked by maskReleaseDates before scanning.
	if len(num) == 4 && (strings.HasPrefix(num, "19") || strings.HasPrefix(num, "20")) {
		return false
	}
	return true
}

func earliestExplicitMarkerIndex(s string) int {
	masked := maskScanRevisionTags(s)
	earliest := -1
	for _, re := range []*regexp.Regexp{reRelPackRange, reRelSpecial, reRelOmnibus, reRelCollectedTag, reRelNumber, reRelHashNum} {
		src := masked
		if re == reRelPackRange {
			src = s
		}
		if loc := re.FindStringIndex(src); loc != nil && loc[0] > 0 {
			if earliest < 0 || loc[0] < earliest {
				earliest = loc[0]
			}
		}
	}
	return earliest
}

func earliestNonCollectedMarkerIndex(s string) int {
	masked := maskScanRevisionTags(s)
	earliest := -1
	for _, re := range []*regexp.Regexp{reRelPackRange, reRelSpecial, reRelOmnibus, reRelNumber, reRelHashNum} {
		src := masked
		if re == reRelPackRange {
			src = s
		}
		if loc := re.FindStringIndex(src); loc != nil && loc[0] > 0 {
			if earliest < 0 || loc[0] < earliest {
				earliest = loc[0]
			}
		}
	}
	return earliest
}

// stripTrailingMetadataTags removes recognized trailing language/format tags (e.g. "[FR] [CBZ]",
// ".FR.CBZ") from numberless titles while preserving the series name itself.
func stripTrailingMetadataTags(s string) string {
	cur := strings.TrimSpace(s)
	for cur != "" {
		next := strings.TrimSpace(reRelTrailTag.ReplaceAllString(cur, ""))
		if next == "" || next == cur {
			break
		}
		cur = next
	}
	return cur
}

// isOnlyMetadataTags reports whether s consists exclusively of recognized trailing metadata tags
// (such as "FR", "FR CBZ", "FRENCH (v1)", "[CBZ]").
func isOnlyMetadataTags(s string) bool {
	cur := strings.TrimSpace(s)
	if cur == "" {
		return false
	}
	for cur != "" {
		next := strings.TrimSpace(reRelTrailTag.ReplaceAllString(cur, ""))
		if next == cur {
			return false
		}
		cur = next
	}
	return true
}

// ReleaseYears separates an issue/pack publication year (appearing after an explicit issue/pack
// marker, or outside the series title on numberless releases) from a pre-marker series/run
// disambiguation year (e.g. "Batman (2016) #100" -> SeriesYear=2016, IssueYear=0).
type ReleaseYears struct {
	IssueYear  int
	SeriesYear int
}

func stripFoldedSeriesTitles(text string, seriesTitles []string) string {
	folded := FoldForTitleMatch(text)
	if folded == "" {
		return ""
	}
	seen := make(map[string]bool, len(seriesTitles)*2)
	cands := make([]string, 0, len(seriesTitles)*2)
	for _, st := range seriesTitles {
		for _, cand := range []string{FoldForTitleMatch(st), FoldForTitleMatch(NormalizeSearchTitle(st))} {
			if cand == "" || seen[cand] {
				continue
			}
			seen[cand] = true
			cands = append(cands, cand)
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		return len(cands[i]) > len(cands[j])
	})
	padded := " " + folded + " "
	for _, cand := range cands {
		padded = strings.ReplaceAll(padded, " "+cand+" ", " ")
	}
	return padded
}

// ExtractReleaseYears extracts both the issue/pack publication year and any pre-marker series/run
// disambiguation year outside the matched series title.
//   - "Batman (2016) #100 [CBZ]" (series "Batman") -> SeriesYear=2016, IssueYear=0
//   - "Batman (2016) #100 (2020)" (series "Batman") -> SeriesYear=2016, IssueYear=2020
//   - "Spider-Man 2099 #1 (2015)" (series "Spider-Man 2099") -> SeriesYear=0, IssueYear=2015
//   - "Spider-Man 2099 #1" (series "Spider-Man 2099") -> SeriesYear=0, IssueYear=0
//   - "Zatanna (2026) #1" (series "Zatanna") -> SeriesYear=2026, IssueYear=0
//   - "1984 (2020) FR CBZ" (series "1984") -> SeriesYear=0, IssueYear=2020
func ExtractReleaseYears(title string, seriesTitles ...string) ReleaseYears {
	cleaned := strings.TrimSpace(reRelExt.ReplaceAllString(strings.TrimSpace(title), ""))
	if cleaned == "" {
		return ReleaseYears{}
	}
	var ry ReleaseYears
	earliest := earliestExplicitMarkerIndex(cleaned)
	if earliest <= 0 {
		if len(seriesTitles) > 0 {
			if endByte := findSeriesTitleEndByte(cleaned, seriesTitles); endByte >= 0 {
				if relIdx, _, _, ok := findStandaloneZeroPaddedIssueIn(cleaned[endByte:], true); ok {
					earliest = endByte + relIdx
				} else if relIdx, _, _, ok := findDashDelimitedIssueIn(cleaned[endByte:], true); ok {
					earliest = endByte + relIdx
				}
			} else if idx, _, ok := findStandaloneZeroPaddedIssue(cleaned); ok && idx > 0 {
				earliest = idx
			} else if idx, _, ok := findDashDelimitedIssue(cleaned); ok && idx > 0 {
				earliest = idx
			}
		} else if idx, _, ok := findStandaloneZeroPaddedIssue(cleaned); ok && idx > 0 {
			earliest = idx
		} else if idx, _, ok := findDashDelimitedIssue(cleaned); ok && idx > 0 {
			earliest = idx
		}
	}
	if earliest > 0 {
		if m := reRelYear.FindStringSubmatch(cleaned[earliest:]); len(m) >= 2 {
			ry.IssueYear, _ = strconv.Atoi(m[1])
		}
		beforeStripped := stripFoldedSeriesTitles(cleaned[:earliest], seriesTitles)
		if m := reRelYear.FindStringSubmatch(beforeStripped); len(m) >= 2 {
			ry.SeriesYear, _ = strconv.Atoi(m[1])
		}
		return ry
	}
	stripped := stripFoldedSeriesTitles(cleaned, seriesTitles)
	if m := reRelYear.FindStringSubmatch(stripped); len(m) >= 2 {
		ry.IssueYear, _ = strconv.Atoi(m[1])
	}
	return ry
}

// ExtractPublicationYear returns the issue/pack publication year extracted outside the series title.
func ExtractPublicationYear(title string, seriesTitles ...string) int {
	return ExtractReleaseYears(title, seriesTitles...).IssueYear
}
