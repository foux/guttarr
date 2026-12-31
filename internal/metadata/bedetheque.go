package metadata

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/guttarr/guttarr/internal/redact"
	"golang.org/x/net/html"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

var (
	bedethequeSerieURLRe = regexp.MustCompile(`serie-(\d+)-BD-([^./]+)\.html`)
	bedethequeAlbumIDRe  = regexp.MustCompile(`(?:bt-album-|album-|-)(\d+)(?:\.html)?$`)
	bedethequeISBNRe     = regexp.MustCompile(`\b(97[89][0-9\-]{10,15}|[0-9]{10})\b`)
	bedethequeYearRe     = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
	bedethequeDateRe     = regexp.MustCompile(`^(?:1[89]|20|21)\d{2}(?:-\d{2}(?:-\d{2})?)?$`)
	bedethequeNoteRe     = regexp.MustCompile(`(?i)note\s*:\s*([0-9]+(?:[.,][0-9]+)?)\s*/\s*([0-9]+)`)
	bedethequeCurrentRe  = regexp.MustCompile(`(?i)currently\s+([0-9]+(?:[.,][0-9]+)?)\s*/\s*10`)
)

type cachedLetterIndex struct {
	entries   []SeriesSearchResult
	fetchedAt time.Time
}

// BedethequeProvider scrapes Franco-Belgian BD and Manga metadata from bedetheque.com.
type BedethequeProvider struct {
	client *http.Client

	mu    sync.RWMutex
	cache map[string]cachedLetterIndex
}

// NewBedethequeProvider constructs a Bedetheque provider.
func NewBedethequeProvider(client *http.Client) *BedethequeProvider {
	return &BedethequeProvider{
		client: client,
		cache:  make(map[string]cachedLetterIndex),
	}
}

func (p *BedethequeProvider) ID() string          { return "bedetheque" }
func (p *BedethequeProvider) DisplayName() string { return "Bedetheque" }
func (p *BedethequeProvider) AuthType() string    { return AuthTypeNone }

const maxMetadataBodyBytes = 15 << 20 // 15 MiB max HTML/JSON response

func (p *BedethequeProvider) TestConnection(ctx context.Context, cfg ProviderConfig) (*TestResult, error) {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cfg.BaseURL, "/")+"/bandes_dessinees_A.html", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("bedetheque request failed: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return nil, &RateLimitError{
			Provider:   p.ID(),
			StatusCode: resp.StatusCode,
			RetryAfter: ParseRetryAfter(resp.Header.Get("Retry-After"), 30*time.Second),
		}
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("bedetheque returned HTTP %d", resp.StatusCode)
	}

	return &TestResult{
		OK:        true,
		LatencyMS: time.Since(start).Milliseconds(),
		Message:   fmt.Sprintf("HTTP %d OK", resp.StatusCode),
	}, nil
}

func (p *BedethequeProvider) SearchSeries(ctx context.Context, cfg ProviderConfig, query string) ([]SeriesSearchResult, error) {
	normQuery := foldAccents(strings.TrimSpace(query))
	if normQuery == "" {
		return []SeriesSearchResult{}, nil
	}

	letter := indexLetterFor(normQuery)
	entries, err := p.loadLetterIndex(ctx, cfg.BaseURL, letter)
	if err != nil {
		return nil, err
	}

	type scored struct {
		item  SeriesSearchResult
		score int
	}
	matches := make([]scored, 0)
	for _, entry := range entries {
		normTitle := foldAccents(entry.Title)
		if !strings.Contains(normTitle, normQuery) {
			continue
		}
		score := 2
		if normTitle == normQuery {
			score = 0
		} else if strings.HasPrefix(normTitle, normQuery) {
			score = 1
		}
		matches = append(matches, scored{item: entry, score: score})
	}

	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score < matches[j].score
		}
		return len(matches[i].item.Title) < len(matches[j].item.Title)
	})

	limit := min(25, len(matches))
	results := make([]SeriesSearchResult, 0, limit)
	for i := 0; i < limit; i++ {
		results = append(results, matches[i].item)
	}
	return results, nil
}

func (p *BedethequeProvider) loadLetterIndex(ctx context.Context, rawBaseURL, letter string) ([]SeriesSearchResult, error) {
	baseURL := strings.TrimRight(rawBaseURL, "/")
	cacheKey := baseURL + "|" + letter

	p.mu.RLock()
	if cached, ok := p.cache[cacheKey]; ok && time.Since(cached.fetchedAt) < 24*time.Hour {
		p.mu.RUnlock()
		return cached.entries, nil
	}
	p.mu.RUnlock()

	indexURL := fmt.Sprintf("%s/bandes_dessinees_%s.html", baseURL, letter)
	doc, err := p.fetchHTML(ctx, indexURL)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool)
	entries := make([]SeriesSearchResult, 0)

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			href := getAttr(n, "href")
			if m := bedethequeSerieURLRe.FindStringSubmatch(href); len(m) >= 2 {
				extID := m[1]
				title := cleanWhitespace(nodeText(n))
				if title != "" && !seen[extID] {
					seen[extID] = true
					fullURL := href
					if strings.HasPrefix(fullURL, "/") {
						fullURL = baseURL + fullURL
					}
					entries = append(entries, SeriesSearchResult{
						Provider:    p.ID(),
						ExternalID:  extID,
						ExternalURL: fullURL,
						Title:       title,
						MediaType:   "bd",
					})
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	p.mu.Lock()
	p.cache[cacheKey] = cachedLetterIndex{entries: entries, fetchedAt: time.Now()}
	p.mu.Unlock()

	return entries, nil
}

func (p *BedethequeProvider) GetSeries(ctx context.Context, cfg ProviderConfig, externalID string) (*SeriesDetails, error) {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	// "__10000" tells Bedetheque to return all albums on a single page instead of paginating at 10.
	seriesURL := fmt.Sprintf("%s/serie-%s-BD-___10000.html", baseURL, url.PathEscape(externalID))

	doc, err := p.fetchHTML(ctx, seriesURL)
	if err == nil {
		if details, found := p.parseSeriesHTML(doc, baseURL, externalID, seriesURL); found {
			return details, nil
		}
	} else {
		var rle *RateLimitError
		if errors.As(err, &rle) {
			return nil, err
		}
	}

	fallbackURL := fmt.Sprintf("%s/serie-%s-BD-_.html", baseURL, url.PathEscape(externalID))
	fallbackDoc, fallbackErr := p.fetchHTML(ctx, fallbackURL)
	if fallbackErr != nil {
		return nil, fallbackErr
	}
	details, found := p.parseSeriesHTML(fallbackDoc, baseURL, externalID, fallbackURL)
	if !found {
		return nil, fmt.Errorf("%w: bedetheque series #%s returned no title or albums", ErrSeriesNotFound, externalID)
	}
	return details, nil
}

func (p *BedethequeProvider) parseSeriesHTML(doc *html.Node, baseURL, externalID, seriesURL string) (*SeriesDetails, bool) {
	details := &SeriesDetails{
		Provider:    p.ID(),
		ExternalID:  externalID,
		ExternalURL: seriesURL,
		Status:      "continuing",
		MediaType:   "bd",
		LanguageISO: "fr",
		Issues:      make([]IssueMetadata, 0),
	}

	type parsedIssue struct {
		issue   IssueMetadata
		isEO    bool
		pending bool
	}
	parsedIssues := make([]parsedIssue, 0)
	seenAlbums := make(map[string]bool)
	idx := 0
	var currentIssue *IssueMetadata
	var currentParsed *parsedIssue
	var pageTitle string
	isOneShotSeries := false

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			class := getAttr(n, "class")
			itemprop := getAttr(n, "itemprop")
			if n.Data == "article" && hasClass(class, "is-attente") {
				// Skip unvalidated Bedetheque user submissions ("En attente de validation")
				// which frequently carry typos, wrong release dates, or duplicate issue numbers.
				return
			}
			switch {
			case n.Data == "title" && pageTitle == "":
				pageTitle = cleanWhitespace(nodeText(n))
			case n.Data == "h1" && details.Title == "":
				raw := cleanWhitespace(nodeText(n))
				cleanedTitle, detectedOneShot := stripBedethequeHeadingPrefix(raw)
				if detectedOneShot {
					isOneShotSeries = true
				}
				details.Title = cleanedTitle
			case hasClass(class, "bdt-sh-parution") || hasClass(class, "serie-info") || hasClass(class, "info-serie"):
				lower := strings.ToLower(cleanWhitespace(nodeText(n)))
				if strings.Contains(lower, "one shot") || strings.Contains(lower, "one-shot") {
					isOneShotSeries = true
				}
				if strings.Contains(lower, "finie") {
					details.Status = "ended"
				} else if strings.Contains(lower, "abandonn") {
					details.Status = "hiatus"
				}
				if strings.Contains(lower, "manga") {
					details.MediaType = "manga"
				}
			case hasClass(class, "bdt-ah-by") && details.StartYear == 0:
				if m := bedethequeYearRe.FindString(nodeText(n)); m != "" {
					if y, err := strconv.Atoi(m); err == nil {
						details.StartYear = y
					}
				}
			case currentIssue == nil && details.Synopsis == "" &&
				(hasClass(class, "bdt-sh-resume") || hasClass(class, "serie-synopsis") || hasClass(class, "synopsis") || hasClass(class, "bdt-synopsis") || itemprop == "description"):
				details.Synopsis = cleanWhitespace(nodeText(n))
			case currentIssue == nil && n.Data == "a" && hasClass(class, "bdt-sh-genre"):
				if g := cleanWhitespace(nodeText(n)); g != "" {
					details.Genres = AppendUniqueCSV(details.Genres, g)
				}
			case currentIssue == nil && n.Data == "li" && strings.Contains(strings.ToLower(getAttr(n, "title")), "origine"):
				if orig := cleanWhitespace(nodeText(n)); orig != "" {
					details.Tags = AppendUniqueCSV(details.Tags, orig)
					if strings.Contains(strings.ToLower(orig), "manga") {
						details.MediaType = "manga"
					}
				}
			case currentIssue == nil && n.Data == "li" && strings.Contains(strings.ToLower(getAttr(n, "title")), "langue"):
				if l := NormalizeLanguageISO(cleanWhitespace(nodeText(n))); l != "" {
					details.LanguageISO = l
				}
			case currentIssue == nil && n.Data == "div" && hasClass(class, "bdt-sh-meta"):
				parseBedethequeSeriesMetaTags(n, details)
			case currentParsed != nil && hasClass(class, "bdt-badge--attente"):
				currentParsed.pending = true
			case currentParsed != nil && hasClass(class, "bdt-badge") && strings.EqualFold(cleanWhitespace(nodeText(n)), "EO"):
				currentParsed.isEO = true
			case currentIssue != nil && currentIssue.Summary == "" &&
				(hasClass(class, "bdt-ah-resume") || hasClass(class, "bdt-album-synopsis") || hasClass(class, "album-synopsis") || itemprop == "description"):
				currentIssue.Summary = cleanWhitespace(nodeText(n))
			case itemprop == "ratingValue":
				if r := parseBedethequeRating(nodeText(n)); r > 0 {
					if currentIssue != nil && currentIssue.CommunityRating == 0 {
						currentIssue.CommunityRating = r
					} else if currentIssue == nil && details.CommunityRating == 0 {
						details.CommunityRating = r
					}
				}
			case n.Data == "dl":
				if parseBedethequeDL(n, details, currentIssue) {
					return
				}
			case n.Data == "a" && itemprop == "url":
				href := getAttr(n, "href")
				rawName := cleanWhitespace(nodeText(n))
				if rawName != "" && strings.Contains(href, "/BD-") {
					extAlbumID := extractAlbumID(href)
					if extAlbumID != "" && !seenAlbums[extAlbumID] {
						seenAlbums[extAlbumID] = true
						idx++
						num, title := splitBedethequeTitle(rawName)
						if num == "" {
							num = strconv.Itoa(idx)
						}
						fullAlbumURL := href
						if strings.HasPrefix(fullAlbumURL, "/") {
							fullAlbumURL = baseURL + fullAlbumURL
						}
						parsedIssues = append(parsedIssues, parsedIssue{
							issue: IssueMetadata{
								ExternalID:  extAlbumID,
								ExternalURL: fullAlbumURL,
								Number:      num,
								SortOrder:   parseSortOrder(num, idx),
								IssueType:   classifyBedethequeIssueType(num, title),
								Title:       title,
							},
						})
						currentParsed = &parsedIssues[len(parsedIssues)-1]
						currentIssue = &currentParsed.issue
					}
				}
			case n.Data == "meta" && itemprop == "datePublished" && currentIssue != nil && currentIssue.ReleaseDate == "":
				if content := cleanBedethequeReleaseDate(getAttr(n, "content")); content != "" {
					currentIssue.ReleaseDate = content
				}
			case itemprop == "publisher":
				if pub := cleanWhitespace(nodeText(n)); pub != "" && details.Publisher == "" {
					details.Publisher = pub
				}
			case itemprop == "isbn" && currentIssue != nil && currentIssue.ISBN == "":
				currentIssue.ISBN = cleanWhitespace(nodeText(n))
			case itemprop == "author" && currentIssue != nil:
				if w := normalizeBedethequeAuthor(nodeText(n)); w != "" {
					currentIssue.Writers = AppendUniqueCSV(currentIssue.Writers, w)
				}
			case itemprop == "illustrator" && currentIssue != nil:
				if a := normalizeBedethequeAuthor(nodeText(n)); a != "" {
					currentIssue.Artists = AppendUniqueCSV(currentIssue.Artists, a)
				}
			case itemprop == "colorist" && currentIssue != nil:
				if c := normalizeBedethequeAuthor(nodeText(n)); c != "" {
					currentIssue.Colorists = AppendUniqueCSV(currentIssue.Colorists, c)
				}
			case n.Data == "img" && itemprop == "image" && currentIssue != nil && currentIssue.CoverURL == "":
				src := getAttr(n, "src")
				if strings.HasPrefix(src, "/") {
					src = baseURL + src
				}
				currentIssue.CoverURL = src
			case n.Data == "ul" && hasClass(class, "liste-albums"):
				for _, iss := range parseLegacyBedethequeAlbums(n, baseURL) {
					if !seenAlbums[iss.ExternalID] {
						seenAlbums[iss.ExternalID] = true
						parsedIssues = append(parsedIssues, parsedIssue{issue: iss})
					}
				}
			case n.Data == "a" && hasClass(class, "bdt-ecov") && details.CoverURL == "":
				if img := findFirstImg(n); img != "" {
					if strings.HasPrefix(img, "/") {
						img = baseURL + img
					}
					details.CoverURL = img
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	// Deduplicate by (issue_type, number): discard pending entries and prefer EO (Édition Originale)
	// or the first canonical edition so reprints/duplicates never overwrite the original release.
	type issueKey struct {
		issueType string
		number    string
	}
	dedupIndex := make(map[issueKey]int, len(parsedIssues))
	dedupEO := make(map[issueKey]bool, len(parsedIssues))
	for _, pi := range parsedIssues {
		if pi.pending {
			continue
		}
		key := issueKey{issueType: pi.issue.IssueType, number: pi.issue.Number}
		if existingIdx, exists := dedupIndex[key]; exists {
			if pi.isEO && !dedupEO[key] {
				details.Issues[existingIdx] = pi.issue
				dedupEO[key] = true
			}
			continue
		}
		dedupIndex[key] = len(details.Issues)
		dedupEO[key] = pi.isEO
		details.Issues = append(details.Issues, pi.issue)
	}

	// Bedetheque serves HTTP 200 with a generic homepage shell (no <h1>, no albums)
	// when a series ID has been deleted or merged. Treat that as a soft-404.
	if details.Title == "" && len(parsedIssues) == 0 {
		return nil, false
	}

	if details.Title == "" {
		if idx := strings.Index(pageTitle, " - BD, informations, cotes"); idx > 0 {
			details.Title = strings.TrimSpace(pageTitle[:idx])
		}
	}
	if details.Title == "" {
		details.Title = "Bedetheque #" + externalID
	}

	if isOneShotSeries {
		if details.Status == "continuing" {
			details.Status = "ended"
		}
		for i := range details.Issues {
			if details.Issues[i].IssueType == "volume" {
				details.Issues[i].IssueType = "oneshot"
			}
		}
	}

	sortIssues(details.Issues)
	var ratingSum float64
	var ratingCount int
	for _, iss := range details.Issues {
		if details.CoverURL == "" && iss.CoverURL != "" {
			details.CoverURL = iss.CoverURL
		}
		if details.StartYear == 0 && iss.ReleaseDate != "" {
			if m := bedethequeYearRe.FindString(iss.ReleaseDate); m != "" {
				if y, err := strconv.Atoi(m); err == nil {
					details.StartYear = y
				}
			}
		}
		if iss.CommunityRating > 0 {
			ratingSum += iss.CommunityRating
			ratingCount++
		}
	}
	if details.CommunityRating == 0 && ratingCount > 0 {
		details.CommunityRating = NormalizeCommunityRating(ratingSum/float64(ratingCount), 5)
	}

	return details, true
}

// GetIssue fetches detailed per-album metadata (including the per-album summary in p.bdt-ah-resume)
// from Bedetheque's canonical album endpoint (/BD-_-<albumID>.html).
func (p *BedethequeProvider) GetIssue(ctx context.Context, cfg ProviderConfig, externalID string) (*IssueMetadata, error) {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	albumURL := fmt.Sprintf("%s/BD-_-%s.html", baseURL, url.PathEscape(externalID))
	doc, err := p.fetchHTML(ctx, albumURL)
	if err != nil {
		return nil, err
	}

	iss := &IssueMetadata{
		ExternalID: externalID,
	}
	dummySeries := &SeriesDetails{}
	parsedDL := false

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			class := getAttr(n, "class")
			itemprop := getAttr(n, "itemprop")
			switch {
			case n.Data == "link" && getAttr(n, "rel") == "canonical" && iss.ExternalURL == "":
				if href := strings.TrimSpace(getAttr(n, "href")); href != "" {
					iss.ExternalURL = href
				}
			case iss.Summary == "" && (hasClass(class, "bdt-ah-resume") || hasClass(class, "bdt-album-synopsis") || itemprop == "description"):
				iss.Summary = cleanWhitespace(nodeText(n))
			case itemprop == "ratingValue" && iss.CommunityRating == 0:
				if r := parseBedethequeRating(nodeText(n)); r > 0 {
					iss.CommunityRating = r
				}
			case n.Data == "dl":
				if parsedDL {
					return
				}
				if parseBedethequeDL(n, dummySeries, iss) {
					parsedDL = true
					return
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	return iss, nil
}

func parseBedethequeSeriesMetaTags(div *html.Node, details *SeriesDetails) {
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			class := getAttr(n, "class")
			if hasClass(class, "bdt-tag") && !hasClass(class, "bdt-tag--ajout") {
				tag := cleanWhitespace(nodeText(n))
				if tag != "" {
					details.Tags = AppendUniqueCSV(details.Tags, tag)
					if details.AgeRating == "" {
						if r := NormalizeAgeRating(tag); r != "" {
							details.AgeRating = r
						}
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(div)
}

// parseBedethequeDL parses a <dl> block. When <dt> labels are present it handles all fields
// including microdata (datePublished, publisher, isbn) and returns true so the outer walker
// does not re-process <dd> children (e.g. Couleurs spans also tagged itemprop="illustrator").
func parseBedethequeDL(dl *html.Node, details *SeriesDetails, currentIssue *IssueMetadata) bool {
	hasDT := false
	for c := dl.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "dt" {
			hasDT = true
			break
		}
	}
	if !hasDT {
		return false
	}

	var currentLabel string
	for c := dl.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode {
			continue
		}
		switch c.Data {
		case "dt":
			if lbl := foldAccents(strings.TrimRight(cleanWhitespace(nodeText(c)), " :")); lbl != "" {
				currentLabel = lbl
			}
		case "dd":
			extractBedethequeDDMicrodata(c, details, currentIssue)
			if hasClass(getAttr(c, "class"), "bdt-sh-eval") || strings.Contains(currentLabel, "evaluation") {
				if r := parseBedethequeEvalBlock(nodeText(c)); r > 0 {
					if currentIssue != nil && currentIssue.CommunityRating == 0 {
						currentIssue.CommunityRating = r
					} else if currentIssue == nil && details.CommunityRating == 0 {
						details.CommunityRating = r
					}
				}
				continue
			}
			if currentLabel == "" {
				continue
			}
			if currentIssue != nil && isBedethequeCreatorLabel(currentLabel) {
				for _, author := range extractBedethequeAuthors(c) {
					applyBedethequeIssueField(currentIssue, currentLabel, author)
				}
				continue
			}
			rawVal := cleanWhitespace(nodeText(c))
			cleanVal := cleanBedethequeValue(rawVal)
			if currentIssue == nil {
				applyBedethequeSeriesField(details, currentLabel, cleanVal)
			} else {
				applyBedethequeIssueField(currentIssue, currentLabel, cleanVal)
			}
		}
	}
	return true
}

func extractBedethequeDDMicrodata(dd *html.Node, details *SeriesDetails, currentIssue *IssueMetadata) {
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			itemprop := getAttr(n, "itemprop")
			switch {
			case n.Data == "meta" && itemprop == "datePublished" && currentIssue != nil && currentIssue.ReleaseDate == "":
				if content := cleanBedethequeReleaseDate(getAttr(n, "content")); content != "" {
					currentIssue.ReleaseDate = content
				}
			case itemprop == "publisher":
				if pub := cleanWhitespace(nodeText(n)); pub != "" && details.Publisher == "" {
					details.Publisher = pub
				}
			case itemprop == "isbn" && currentIssue != nil && currentIssue.ISBN == "":
				currentIssue.ISBN = cleanWhitespace(nodeText(n))
			case itemprop == "ratingValue":
				if r := parseBedethequeRating(nodeText(n)); r > 0 {
					if currentIssue != nil && currentIssue.CommunityRating == 0 {
						currentIssue.CommunityRating = r
					} else if currentIssue == nil && details.CommunityRating == 0 {
						details.CommunityRating = r
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(dd)
}

func parseBedethequeEvalBlock(txt string) float64 {
	if m := bedethequeNoteRe.FindStringSubmatch(txt); len(m) >= 3 {
		num, err1 := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
		den, err2 := strconv.ParseFloat(strings.ReplaceAll(m[2], ",", "."), 64)
		if err1 == nil && err2 == nil && den > 0 {
			return NormalizeCommunityRating(num, den)
		}
	}
	// Bedetheque's unit-rating writes "Currently 3.98/10" even though the underlying scale is 0..5.
	if m := bedethequeCurrentRe.FindStringSubmatch(txt); len(m) >= 2 {
		val, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
		if err == nil && val > 0 {
			scale := 5.0
			if val > 5 {
				scale = 10.0
			}
			return NormalizeCommunityRating(val, scale)
		}
	}
	return 0
}

func applyBedethequeSeriesField(details *SeriesDetails, label, val string) {
	if val == "" {
		return
	}
	switch {
	case strings.Contains(label, "genre"):
		details.Genres = AppendUniqueCSV(details.Genres, val)
	case strings.Contains(label, "collection"):
		if details.Imprint == "" {
			details.Imprint = val
		}
	case strings.Contains(label, "public"):
		if r := NormalizeAgeRating(val); r != "" && details.AgeRating == "" {
			details.AgeRating = r
		}
	case strings.Contains(label, "langue"):
		if l := NormalizeLanguageISO(val); l != "" {
			details.LanguageISO = l
		}
	case strings.Contains(label, "cycle") || strings.Contains(label, "univers"):
		if details.SeriesGroup == "" {
			details.SeriesGroup = val
		}
	case strings.Contains(label, "origine") || strings.Contains(label, "style") || strings.Contains(label, "mot"):
		details.Tags = AppendUniqueCSV(details.Tags, val)
	case strings.Contains(label, "editeur") && details.Publisher == "":
		details.Publisher = val
	}
}

func applyBedethequeIssueField(iss *IssueMetadata, label, val string) {
	if val == "" {
		return
	}
	switch {
	case strings.Contains(label, "scenario"):
		iss.Writers = AppendUniqueCSV(iss.Writers, val)
	case strings.Contains(label, "dessin"):
		iss.Artists = AppendUniqueCSV(iss.Artists, val)
	case strings.Contains(label, "encrage"):
		iss.Inkers = AppendUniqueCSV(iss.Inkers, val)
	case strings.Contains(label, "couleur") || strings.Contains(label, "coloriste"):
		iss.Colorists = AppendUniqueCSV(iss.Colorists, val)
	case strings.Contains(label, "lettrage"):
		iss.Letterers = AppendUniqueCSV(iss.Letterers, val)
	case strings.Contains(label, "couverture"):
		iss.CoverArtists = AppendUniqueCSV(iss.CoverArtists, val)
	case strings.Contains(label, "direction") || strings.Contains(label, "editorial") || strings.Contains(label, "directeur"):
		iss.Editors = AppendUniqueCSV(iss.Editors, val)
	case strings.Contains(label, "traduction") || strings.Contains(label, "traducteur"):
		iss.Translators = AppendUniqueCSV(iss.Translators, val)
	case strings.Contains(label, "collection"):
		if iss.Imprint == "" {
			iss.Imprint = val
		}
	case strings.Contains(label, "genre"):
		iss.Genres = AppendUniqueCSV(iss.Genres, val)
	case strings.Contains(label, "public"):
		if r := NormalizeAgeRating(val); r != "" && iss.AgeRating == "" {
			iss.AgeRating = r
		}
	case strings.Contains(label, "cycle") || strings.Contains(label, "arc") || strings.Contains(label, "histoire"):
		if iss.StoryArc == "" {
			iss.StoryArc = val
		}
	case strings.Contains(label, "origine") || strings.Contains(label, "style") || strings.Contains(label, "mot"):
		iss.Tags = AppendUniqueCSV(iss.Tags, val)
	case strings.Contains(label, "resume"):
		if iss.Summary == "" {
			iss.Summary = val
		}
	}
}

// cleanBedethequeReleaseDate filters Bedetheque placeholders like "NULL" or "0000-00-00"
// and only accepts ISO date prefixes (YYYY, YYYY-MM, or YYYY-MM-DD).
func cleanBedethequeReleaseDate(raw string) string {
	s := strings.TrimSpace(raw)
	if !bedethequeDateRe.MatchString(s) {
		return ""
	}
	return s
}

// isBedethequeCreatorLabel reports whether a folded <dt> label maps to a person/creator role.
func isBedethequeCreatorLabel(label string) bool {
	return strings.Contains(label, "scenario") ||
		strings.Contains(label, "dessin") ||
		strings.Contains(label, "encrage") ||
		strings.Contains(label, "couleur") || strings.Contains(label, "coloriste") ||
		strings.Contains(label, "lettrage") ||
		strings.Contains(label, "couverture") ||
		strings.Contains(label, "direction") || strings.Contains(label, "editorial") || strings.Contains(label, "directeur") ||
		strings.Contains(label, "traduction") || strings.Contains(label, "traducteur")
}

// extractBedethequeAuthors extracts and normalizes individual creator names from a <dd> node.
// When <a> links are present, each link is normalized independently so multiple creators inside
// a single <dd> do not collide on their internal "Last, First" commas.
func extractBedethequeAuthors(dd *html.Node) []string {
	var authors []string
	foundLink := false
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			foundLink = true
			if name := normalizeBedethequeAuthor(nodeText(n)); name != "" {
				authors = append(authors, name)
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(dd)
	if foundLink {
		return authors
	}
	if name := normalizeBedethequeAuthor(nodeText(dd)); name != "" {
		return []string{name}
	}
	return nil
}

// normalizeBedethequeAuthor converts Bedetheque's "Last, First" author strings into "First Last"
// so ComicInfo.xml comma-separated creator lists are not split mid-name, and strips Bedetheque
// placeholders like "<Quadrichromie>" or "<N&B>".
func normalizeBedethequeAuthor(raw string) string {
	cleaned := cleanWhitespace(raw)
	if cleaned == "" {
		return ""
	}
	if strings.HasPrefix(cleaned, "<") && strings.HasSuffix(cleaned, ">") {
		return ""
	}
	parts := strings.Split(cleaned, ",")
	if len(parts) == 1 {
		return cleaned
	}
	nonEmpty := make([]string, 0, len(parts))
	for _, p := range parts {
		if tok := cleanWhitespace(p); tok != "" {
			nonEmpty = append(nonEmpty, tok)
		}
	}
	if len(nonEmpty) == 0 {
		return ""
	}
	if len(nonEmpty) == 1 {
		return nonEmpty[0]
	}
	reordered := make([]string, 0, len(nonEmpty))
	reordered = append(reordered, nonEmpty[1], nonEmpty[0])
	reordered = append(reordered, nonEmpty[2:]...)
	return strings.Join(reordered, " ")
}

// cleanBedethequeValue strips Bedetheque placeholders like "<Quadrichromie>", "<N&B>", "<Indéterminé>".
func cleanBedethequeValue(raw string) string {
	cleaned := cleanWhitespace(raw)
	if cleaned == "" {
		return ""
	}
	parts := strings.Split(cleaned, ",")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.TrimSpace(p)
		if tok == "" {
			continue
		}
		if strings.HasPrefix(tok, "<") && strings.HasSuffix(tok, ">") {
			continue
		}
		kept = append(kept, tok)
	}
	return strings.Join(kept, ", ")
}

func parseBedethequeRating(raw string) float64 {
	s := strings.TrimSpace(raw)
	s = strings.ReplaceAll(s, ",", ".")
	if idx := strings.Index(s, "/"); idx > 0 {
		num, err1 := strconv.ParseFloat(strings.TrimSpace(s[:idx]), 64)
		den, err2 := strconv.ParseFloat(strings.TrimSpace(s[idx+1:]), 64)
		if err1 == nil && err2 == nil && den > 0 {
			return NormalizeCommunityRating(num, den)
		}
	}
	val, err := strconv.ParseFloat(s, 64)
	if err != nil || val <= 0 {
		return 0
	}
	scale := 5.0
	if val > 5 {
		scale = 10.0
	}
	return NormalizeCommunityRating(val, scale)
}

func parseLegacyBedethequeAlbums(ul *html.Node, baseURL string) []IssueMetadata {
	issues := make([]IssueMetadata, 0)
	idx := 0

	for li := ul.FirstChild; li != nil; li = li.NextSibling {
		if li.Type != html.ElementNode || li.Data != "li" {
			continue
		}
		idx++

		var title, num, releaseDate, isbn, coverURL, extID string
		var walkLI func(*html.Node)
		walkLI = func(n *html.Node) {
			if n.Type == html.ElementNode {
				class := getAttr(n, "class")
				switch {
				case n.Data == "a" && hasClass(class, "titre"):
					raw := cleanWhitespace(nodeText(n))
					num, title = splitBedethequeTitle(raw)
					extID = extractAlbumID(getAttr(n, "href"))
				case n.Data == "img" && coverURL == "":
					src := getAttr(n, "data-original")
					if src == "" {
						src = getAttr(n, "src")
					}
					if strings.HasPrefix(src, "/") {
						src = baseURL + src
					}
					coverURL = src
				case n.Data == "li" || n.Data == "span" || n.Data == "div":
					txt := cleanWhitespace(nodeText(n))
					if isbn == "" && strings.Contains(strings.ToLower(txt), "isbn") {
						if m := bedethequeISBNRe.FindString(txt); m != "" {
							isbn = m
						}
					}
					if releaseDate == "" && (strings.Contains(strings.ToLower(txt), "dépot légal") || strings.Contains(strings.ToLower(txt), "dépôt légal")) {
						if m := bedethequeYearRe.FindString(txt); m != "" {
							releaseDate = m
						}
					}
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walkLI(c)
			}
		}
		walkLI(li)

		if title == "" && num == "" {
			continue
		}
		if num == "" {
			num = strconv.Itoa(idx)
		}
		if extID == "" {
			extID = fmt.Sprintf("item-%d", idx)
		}

		issues = append(issues, IssueMetadata{
			ExternalID:  extID,
			Number:      num,
			SortOrder:   parseSortOrder(num, idx),
			IssueType:   classifyBedethequeIssueType(num, title),
			Title:       title,
			ReleaseDate: releaseDate,
			ISBN:        isbn,
			CoverURL:    coverURL,
		})
	}

	return issues
}

func extractAlbumID(href string) string {
	if m := bedethequeAlbumIDRe.FindStringSubmatch(href); len(m) >= 2 {
		return m[1]
	}
	return ""
}

func findFirstImg(n *html.Node) string {
	if n.Type == html.ElementNode && n.Data == "img" {
		if s := getAttr(n, "data-original"); s != "" {
			return s
		}
		return getAttr(n, "src")
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if s := findFirstImg(c); s != "" {
			return s
		}
	}
	return ""
}

func indexLetterFor(normQuery string) string {
	for _, r := range normQuery {
		if r >= 'a' && r <= 'z' {
			return strings.ToUpper(string(r))
		}
		if r >= '0' && r <= '9' {
			return "0"
		}
	}
	return "A"
}

func foldAccents(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	res, _, err := transform.String(t, strings.ToLower(s))
	if err != nil {
		return strings.ToLower(s)
	}
	return res
}

var (
	rePureNumericIssue       = regexp.MustCompile(`^\d+(?:\.\d+)?$`)
	reBedethequeOneShotPref  = regexp.MustCompile(`(?i)^one[\s-]*shot\s*:\s*`)
	reBedethequeSeriePref    = regexp.MustCompile(`(?i)^s[eé]rie\s*:\s*`)
)

func stripBedethequeHeadingPrefix(raw string) (title string, isOneShot bool) {
	trimmed := strings.TrimSpace(raw)
	if reBedethequeOneShotPref.MatchString(trimmed) {
		return strings.TrimSpace(reBedethequeOneShotPref.ReplaceAllString(trimmed, "")), true
	}
	if reBedethequeSeriePref.MatchString(trimmed) {
		return strings.TrimSpace(reBedethequeSeriePref.ReplaceAllString(trimmed, "")), false
	}
	return trimmed, false
}

func splitBedethequeTitle(raw string) (num, title string) {
	if idx := strings.Index(raw, "."); idx > 0 && idx <= 18 {
		num = strings.TrimRight(strings.TrimSpace(raw[:idx]), " '\u2019\"")
		title = strings.TrimSpace(raw[idx+1:])
		return num, title
	}
	return "", raw
}

func classifyBedethequeIssueType(num, title string) string {
	upperNum := strings.ToUpper(strings.TrimSpace(num))
	lowerTitle := strings.ToLower(title)
	switch {
	case strings.HasPrefix(upperNum, "INT") || strings.Contains(lowerTitle, "intégrale") || strings.Contains(lowerTitle, "integrale") || strings.Contains(lowerTitle, "coffret"):
		return "omnibus"
	case strings.HasPrefix(upperNum, "HS") || strings.Contains(lowerTitle, "hors-série") || strings.Contains(lowerTitle, "hors série"):
		return "special"
	case upperNum != "" && !rePureNumericIssue.MatchString(upperNum):
		// Non-numeric Bedetheque prefixes like Rom01, CC2002, TL, TT, PUB are specials/extras.
		return "special"
	default:
		return "volume"
	}
}

func (p *BedethequeProvider) fetchHTML(ctx context.Context, targetURL string) (*html.Node, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	req.Header.Set("Accept-Language", "fr-FR,fr;q=0.9,en;q=0.5")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch bedetheque page: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		return nil, &RateLimitError{
			Provider:   p.ID(),
			StatusCode: resp.StatusCode,
			RetryAfter: ParseRetryAfter(resp.Header.Get("Retry-After"), 30*time.Second),
		}
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("bedetheque returned HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadataBodyBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read bedetheque HTML: %w", err)
	}
	if len(body) > maxMetadataBodyBytes {
		return nil, fmt.Errorf("bedetheque response exceeds %d bytes", maxMetadataBodyBytes)
	}
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("parse bedetheque HTML: %w", err)
	}
	return doc, nil
}

func getAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func hasClass(classAttr, target string) bool {
	for _, c := range strings.Fields(classAttr) {
		if c == target {
			return true
		}
	}
	return false
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
			b.WriteByte(' ')
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func cleanWhitespace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
