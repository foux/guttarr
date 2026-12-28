package metadata

import (
	"math"
	"strings"

	"golang.org/x/net/html"
)

// NormalizeLanguageISO maps common language names and tags to lowercase ISO 639-1 codes.
func NormalizeLanguageISO(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	// Strip region suffix such as "fr-FR" or "en_US".
	if idx := strings.IndexAny(s, "-_"); idx == 2 {
		s = s[:2]
	}
	switch s {
	case "fr", "français", "francais", "french":
		return "fr"
	case "en", "anglais", "english":
		return "en"
	case "ja", "jp", "japonais", "japanese":
		return "ja"
	case "de", "allemand", "german":
		return "de"
	case "es", "espagnol", "spanish":
		return "es"
	case "it", "italien", "italian":
		return "it"
	case "pt", "portugais", "portuguese":
		return "pt"
	case "nl", "néerlandais", "neerlandais", "dutch":
		return "nl"
	case "ko", "coréen", "coreen", "korean":
		return "ko"
	case "zh", "chinois", "chinese":
		return "zh"
	}
	if len(s) == 2 && s[0] >= 'a' && s[0] <= 'z' && s[1] >= 'a' && s[1] <= 'z' {
		return s
	}
	return ""
}

// NormalizeAgeRating maps provider audience strings into valid Anansi ComicInfo AgeRating enum values.
func NormalizeAgeRating(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Direct exact Anansi XSD AgeRating enum matches.
	switch s {
	case "Unknown", "Adults Only 18+", "Early Childhood", "Everyone", "Everyone 10+",
		"G", "Kids to Adults", "M", "MA15+", "Mature 17+", "PG", "R18+",
		"Rating Pending", "Teen", "X18+":
		return s
	}

	lower := strings.ToLower(s)
	switch {
	case strings.Contains(lower, "érotique") || strings.Contains(lower, "erotique") || strings.Contains(lower, "18+") || strings.Contains(lower, "adults only"):
		return "Adults Only 18+"
	case strings.Contains(lower, "ado") || strings.Contains(lower, "teen") || strings.Contains(lower, "12+") || strings.Contains(lower, "13+") || strings.Contains(lower, "shonen") || strings.Contains(lower, "shônen") || strings.Contains(lower, "shōnen"):
		return "Teen"
	case strings.Contains(lower, "adulte") || strings.Contains(lower, "averti") || strings.Contains(lower, "mature") || strings.Contains(lower, "17+") || strings.Contains(lower, "seinen") || strings.Contains(lower, "josei"):
		return "Mature 17+"
	case strings.Contains(lower, "10+"):
		return "Everyone 10+"
	case strings.Contains(lower, "jeunesse") || strings.Contains(lower, "enfant") || strings.Contains(lower, "early childhood") || strings.Contains(lower, "kids"):
		return "Early Childhood"
	case strings.Contains(lower, "tous publics") || strings.Contains(lower, "tout public") || strings.Contains(lower, "everyone") || strings.Contains(lower, "all ages"):
		return "Everyone"
	default:
		return ""
	}
}

// NormalizeCommunityRating rescales a score to the Anansi [0, 5] range rounded to 2 decimal places.
func NormalizeCommunityRating(score, maxScale float64) float64 {
	if score <= 0 || math.IsNaN(score) || math.IsInf(score, 0) {
		return 0
	}
	if maxScale <= 0 {
		maxScale = 5
	}
	normalized := score
	if maxScale != 5 {
		normalized = (score / maxScale) * 5
	}
	if normalized > 5 {
		normalized = 5
	}
	if normalized < 0 {
		normalized = 0
	}
	return math.Round(normalized*100) / 100
}

// AppendUniqueCSV appends comma-separated values to existing without case-insensitive duplicates.
func AppendUniqueCSV(existing, addition string) string {
	parts := make([]string, 0)
	seen := make(map[string]bool)
	addAll := func(raw string) {
		for _, tok := range strings.Split(raw, ",") {
			cleaned := cleanWhitespace(tok)
			if cleaned == "" {
				continue
			}
			key := strings.ToLower(cleaned)
			if seen[key] {
				continue
			}
			seen[key] = true
			parts = append(parts, cleaned)
		}
	}
	addAll(existing)
	addAll(addition)
	return strings.Join(parts, ", ")
}

// StripHTML removes HTML tags from provider descriptions and collapses whitespace.
func StripHTML(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "<") {
		return cleanWhitespace(raw)
	}
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return cleanWhitespace(raw)
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			b.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return cleanWhitespace(b.String())
}
