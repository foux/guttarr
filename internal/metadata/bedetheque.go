package metadata

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

var (
	bedethequeSerieURLRe = regexp.MustCompile(`serie-(\d+)-BD-([^./]+)\.html`)
	bedethequeAlbumIDRe  = regexp.MustCompile(`album-(\d+)`)
	bedethequeISBNRe     = regexp.MustCompile(`\b(97[89][0-9\-]{10,15}|[0-9]{10})\b`)
	bedethequeYearRe     = regexp.MustCompile(`\b(19\d{2}|20\d{2})\b`)
)

// BedethequeProvider scrapes Franco-Belgian BD and Manga metadata from bedetheque.com.
type BedethequeProvider struct {
	client *http.Client
}

// NewBedethequeProvider constructs a Bedetheque provider.
func NewBedethequeProvider(client *http.Client) *BedethequeProvider {
	return &BedethequeProvider{client: client}
}

func (p *BedethequeProvider) ID() string          { return "bedetheque" }
func (p *BedethequeProvider) DisplayName() string { return "Bedetheque" }

func (p *BedethequeProvider) TestConnection(ctx context.Context, cfg ProviderConfig) (*TestResult, error) {
	start := time.Now()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(cfg.BaseURL, "/")+"/", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("bedetheque request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)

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
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	searchURL := fmt.Sprintf("%s/search/tout?RechSerie=%s", baseURL, url.QueryEscape(query))

	doc, err := p.fetchHTML(ctx, searchURL)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]bool)
	results := make([]SeriesSearchResult, 0)

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "a" {
			href := getAttr(n, "href")
			if matches := bedethequeSerieURLRe.FindStringSubmatch(href); len(matches) >= 2 {
				extID := matches[1]
				title := cleanWhitespace(nodeText(n))
				if title != "" && !seen[extID] {
					seen[extID] = true
					fullURL := href
					if strings.HasPrefix(fullURL, "/") {
						fullURL = baseURL + fullURL
					}
					results = append(results, SeriesSearchResult{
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

	return results, nil
}

func (p *BedethequeProvider) GetSeries(ctx context.Context, cfg ProviderConfig, externalID string) (*SeriesDetails, error) {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	seriesURL := fmt.Sprintf("%s/serie-%s-BD-_.html", baseURL, url.PathEscape(externalID))

	doc, err := p.fetchHTML(ctx, seriesURL)
	if err != nil {
		return nil, err
	}

	details := &SeriesDetails{
		Provider:    p.ID(),
		ExternalID:  externalID,
		ExternalURL: seriesURL,
		Status:      "continuing",
		MediaType:   "bd",
		Issues:      make([]IssueMetadata, 0),
	}

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			class := getAttr(n, "class")
			switch {
			case n.Data == "h1" && details.Title == "":
				details.Title = cleanWhitespace(nodeText(n))
			case hasClass(class, "serie-info") || hasClass(class, "info-serie"):
				text := cleanWhitespace(nodeText(n))
				lower := strings.ToLower(text)
				if strings.Contains(lower, "série finie") || strings.Contains(lower, "serie finie") {
					details.Status = "ended"
				} else if strings.Contains(lower, "abandonn") {
					details.Status = "hiatus"
				}
				if strings.Contains(lower, "manga") {
					details.MediaType = "manga"
				}
			case n.Data == "p" && details.Synopsis == "" && (hasClass(class, "serie-synopsis") || hasClass(class, "synopsis")):
				details.Synopsis = cleanWhitespace(nodeText(n))
			case n.Data == "ul" && hasClass(class, "liste-albums"):
				details.Issues = append(details.Issues, parseBedethequeAlbums(n, baseURL)...)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	if details.Title == "" {
		details.Title = "Bedetheque #" + externalID
	}

	// Derive start year & publisher/cover from first issue if not set at series level.
	sortIssues(details.Issues)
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
	}

	return details, nil
}

func parseBedethequeAlbums(ul *html.Node, baseURL string) []IssueMetadata {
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
					if href := getAttr(n, "href"); href != "" {
						if m := bedethequeAlbumIDRe.FindStringSubmatch(href); len(m) >= 2 {
							extID = m[1]
						}
					}
				case hasClass(class, "numa") && num == "":
					num = cleanWhitespace(nodeText(n))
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

		issueType := classifyBedethequeIssueType(num, title)
		issues = append(issues, IssueMetadata{
			ExternalID:  extID,
			Number:      num,
			SortOrder:   parseSortOrder(num, idx),
			IssueType:   issueType,
			Title:       title,
			ReleaseDate: releaseDate,
			ISBN:        isbn,
			CoverURL:    coverURL,
		})
	}

	return issues
}

func splitBedethequeTitle(raw string) (num, title string) {
	if idx := strings.Index(raw, "."); idx > 0 && idx <= 8 {
		num = strings.TrimSpace(raw[:idx])
		title = strings.TrimSpace(raw[idx+1:])
		return num, title
	}
	return "", raw
}

func classifyBedethequeIssueType(num, title string) string {
	upperNum := strings.ToUpper(strings.TrimSpace(num))
	lowerTitle := strings.ToLower(title)
	switch {
	case strings.HasPrefix(upperNum, "INT") || strings.Contains(lowerTitle, "intégrale") || strings.Contains(lowerTitle, "integrale"):
		return "omnibus"
	case strings.HasPrefix(upperNum, "HS") || strings.Contains(lowerTitle, "hors-série") || strings.Contains(lowerTitle, "hors série"):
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
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept-Language", "fr-FR,fr;q=0.9,en;q=0.5")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch bedetheque page: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("bedetheque returned HTTP %d", resp.StatusCode)
	}

	doc, err := html.Parse(resp.Body)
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
