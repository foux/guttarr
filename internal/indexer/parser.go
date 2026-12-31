package indexer

import (
	"fmt"
	"regexp"
	"sort"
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
	reRelTrailTag        = regexp.MustCompile(`(?i)[\s._\-]*(?:\[(?:CBZ|CBR|PDF|EPUB|MULTI|FR|EN|DE|ES|IT|JP|JA|PT|NL|KO|KR|ZH|CN|PL|RU|FRE|FRENCH|ENG|ENGLISH|VF|VFF|VFI|VOF|RAW|DIGITAL|HYBRID|WEB|SCAN)\]|\((?:CBZ|CBR|PDF|EPUB|MULTI|FR|EN|DE|ES|IT|JP|JA|PT|NL|KO|KR|ZH|CN|PL|RU|FRE|FRENCH|ENG|ENGLISH|VF|VFF|VFI|VOF|RAW|DIGITAL|HYBRID|WEB|SCAN)\)|(?:^|[\s._\-])(?:CBZ|CBR|PDF|EPUB|MULTI|FRE|FRENCH|ENG|ENGLISH|VF|VFF|VFI|VOF|DIGITAL|HYBRID)|(?:^|[\s._\-])(?-i:FR|EN|DE|ES|IT|JP|JA|PT|NL|KO|KR|ZH|CN|PL|RU))\s*$`)
	reRelExt       = regexp.MustCompile(`(?i)\.(?:cbz|cbr|pdf|epub)$`)
	reRelStandaloneIssue = regexp.MustCompile(`(?:[^\p{L}\p{N}])0*(\d{1,3}(?:\.\d{1,2})?)(?:[^\p{L}\p{N}]|$)`)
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

	// Year: when an explicit issue/pack/special/omnibus marker exists, prefer a year appearing
	// at or after that marker so years embedded in the series title (e.g. "Spider-Man 2099 #1 (2015)",
	// "Gaston (2018) - T23 (2023)") don't shadow the actual publication year.
	earliestMarker := earliestExplicitMarkerIndex(title)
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
	type relToken struct {
		kind  string
		start int
		prio  int
		num   string
	}
	findRelToken := func(re *regexp.Regexp, kind string, prio int) (relToken, bool) {
		loc := re.FindStringSubmatchIndex(title)
		if len(loc) < 4 || loc[2] < 0 {
			return relToken{}, false
		}
		num := ""
		if len(loc) >= 6 && loc[4] >= 0 {
			num = title[loc[4]:loc[5]]
		}
		return relToken{kind: kind, start: loc[2], prio: prio, num: num}, true
	}

	tokens := make([]relToken, 0, 3)
	if tok, ok := findRelToken(reRelSpecial, "special", 0); ok {
		tokens = append(tokens, tok)
	}
	if tok, ok := findRelToken(reRelOmnibus, "omnibus", 1); ok {
		tokens = append(tokens, tok)
	}
	if tok, ok := findRelToken(reRelNumber, "volume", 2); ok {
		tokens = append(tokens, tok)
	}
	if tok, ok := findRelToken(reRelHashNum, "volume", 2); ok {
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
			num := strings.TrimLeft(best.num, "0")
			if num == "" {
				num = "0"
			}
			p.IssueNumber = num
			p.Score += 15
		}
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
		for _, re := range []*regexp.Regexp{reRelPackRange, reRelSpecial, reRelOmnibus, reRelCollectedTag, reRelNumber, reRelHashNum, reRelYear} {
			if loc := re.FindStringIndex(v); loc != nil && loc[0] == 0 {
				return true
			}
		}
		return false
	}

	// Strip leading bracketed/parenthesized metadata tags one by one (e.g. "[FR] ", "(BD) ")
	// while preserving bracketed series titles (e.g. "[Saga] #001 (2012) [EN] [CBZ]") and
	// explicit issue/pack markers (e.g. "[INTEGRALE]").
	for {
		loc := reRelLeadTag.FindStringIndex(s)
		if loc == nil || loc[0] != 0 || loc[1] <= 0 {
			break
		}
		tag := s[:loc[1]]
		if reRelPackRange.MatchString(tag) || reRelSpecial.MatchString(tag) || reRelOmnibus.MatchString(tag) || reRelCollectedTag.MatchString(tag) || reRelNumber.MatchString(tag) || reRelHashNum.MatchString(tag) {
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
	}

	trimPrefix := func(raw string) string {
		return strings.TrimRight(strings.TrimSpace(raw), " .-_:[({–—/")
	}

	addUnique := func(raw string) {
		p := trimPrefix(raw)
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

	// 1. Prefer explicit comic issue/pack/special/omnibus markers so digits inside series titles
	//    (e.g. "Terminus 1 - T01") or disambiguation years (e.g. "Gaston (2018) - T23") stay intact.
	//    When a collected-edition word (e.g. "Compendium", "HC") appears before an explicit volume
	//    marker ("Invincible Compendium Vol. 1", "Batman HC Vol. 1"), emit both prefixes so both
	//    "Batman" and "Invincible Compendium" series titles match cleanly.
	earliest := earliestExplicitMarkerIndex(s)
	if earliest > 0 {
		addUnique(s[:earliest])
		if nonCollected := earliestNonCollectedMarkerIndex(s); nonCollected > earliest {
			addUnique(s[:nonCollected])
		}
		if len(prefixes) > 0 {
			return prefixes, true, false
		}
		return nil, true, false
	}

	// 2. Fallback when no explicit marker exists: earliest standalone 1-3 digit issue number
	//    (e.g. "Chronosquad-6-...", "Saga 067 (2026)") or 4-digit year (e.g. "...Bonhomme.2026...").
	standaloneIdx := -1
	if loc := reRelStandaloneIssue.FindStringIndex(s); loc != nil && loc[0] > 0 {
		standaloneIdx = loc[0]
	}
	yearIdx := -1
	if loc := reRelYear.FindStringIndex(s); loc != nil && loc[0] > 0 {
		yearIdx = loc[0]
	}

	if standaloneIdx > 0 && (yearIdx < 0 || standaloneIdx <= yearIdx) {
		addUnique(s[:standaloneIdx])
		if yearIdx > standaloneIdx {
			// Also include the pre-year prefix so series titles with digits (e.g. "Terminus 1")
			// can match "Terminus.1.L'Homme.du.desert.2026.FR.CBZ" without losing the digit.
			addUnique(s[:yearIdx])
		} else {
			addUnique(s)
		}
		return prefixes, false, true
	}
	if yearIdx > 0 {
		addUnique(s[:yearIdx])
		return prefixes, false, true
	}

	if stripped := stripTrailingMetadataTags(s); stripped != "" && stripped != s {
		addUnique(stripped)
	}
	addUnique(s)
	if len(prefixes) > 0 {
		return prefixes, false, false
	}
	return nil, false, false
}

func earliestExplicitMarkerIndex(s string) int {
	earliest := -1
	for _, re := range []*regexp.Regexp{reRelPackRange, reRelSpecial, reRelOmnibus, reRelCollectedTag, reRelNumber, reRelHashNum} {
		if loc := re.FindStringIndex(s); loc != nil && loc[0] > 0 {
			if earliest < 0 || loc[0] < earliest {
				earliest = loc[0]
			}
		}
	}
	return earliest
}

func earliestNonCollectedMarkerIndex(s string) int {
	earliest := -1
	for _, re := range []*regexp.Regexp{reRelPackRange, reRelSpecial, reRelOmnibus, reRelNumber, reRelHashNum} {
		if loc := re.FindStringIndex(s); loc != nil && loc[0] > 0 {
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
	if earliest := earliestExplicitMarkerIndex(cleaned); earliest > 0 {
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
