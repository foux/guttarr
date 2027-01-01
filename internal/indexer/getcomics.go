package indexer

import (
	"context"
	"database/sql"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/guttarr/guttarr/internal/netutil"
	"github.com/guttarr/guttarr/internal/redact"
	"golang.org/x/net/html"
)

const (
	// DefaultGetComicsBaseURL is the default base URL for GetComics.
	DefaultGetComicsBaseURL = "https://getcomics.org"
	// GetComicsUserAgent is sent on outbound requests to GetComics.
	GetComicsUserAgent = "Guttarr/1.0 (+https://github.com/guttarr/guttarr)"
	maxGetComicsBytes  = 8 << 20 // 8 MiB max HTML page size
	maxGetComicsParts  = 30      // safety cap on parts resolved from a single GetComics post
)

var (
	// ErrChallengeBlocked indicates the remote site returned an anti-bot or Cloudflare challenge.
	ErrChallengeBlocked = errors.New("blocked by remote anti-bot/Cloudflare challenge")
	// ErrNoDirectLink indicates no supported direct GetComics download link was found on a post page.
	ErrNoDirectLink = errors.New("no direct GetComics download link found on this page")
	// ErrIncompleteMultiPart indicates a multi-part GetComics post has parts that cannot be downloaded
	// (unsupported third-party hosts only, or exceeding the maximum supported part limit).
	ErrIncompleteMultiPart = errors.New("incomplete multi-part GetComics post")
)

// GetComicsConfig holds settings for the optional GetComics direct download source.
type GetComicsConfig struct {
	Enabled           bool      `json:"enabled"`
	BaseURL           string    `json:"base_url"`
	DownloadDir       string    `json:"download_dir"`
	RemoveCompleted   bool      `json:"remove_completed"`
	PixeldrainEnabled bool      `json:"pixeldrain_enabled"`
	SpeedLimitKBps    int       `json:"speed_limit_kbps"`
	MaxConcurrent     int       `json:"max_concurrent"`
	MaxRetries        int       `json:"max_retries"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// GetComicsDownloadCandidate represents one resolved download link on a GetComics post page.
type GetComicsDownloadCandidate struct {
	URL  string
	Host string // "getcomics" | "pixeldrain"
}

// GetComicsDownloadPart represents one logical download section on a GetComics post page
// (e.g. an <hr />-separated block or an <li> part item) with its own ordered fallback candidates.
type GetComicsDownloadPart struct {
	Candidates []GetComicsDownloadCandidate
}

var (
	reGetComicsPostID   = regexp.MustCompile(`^post-(\d+)$`)
	reGetComicsGUIDID   = regexp.MustCompile(`[?&]p=(\d+)(?:&|$)`)
	reGetComicsSize     = regexp.MustCompile(`(?i)\bsize\s*:\s*(\d+(?:\.\d+)?)\s*(kb|mb|gb|tb|b)\b`)
	rePixeldrainID      = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)
	// Positive evidence that a heading or <li> introduces a distinct comic part/range
	// (e.g. "Part 1", "Part A", "Vol. 2", "Hellboy #1-9", "Series 1-16", "Book 2", "TPB 1"),
	// rather than mirror instructions ("If the server is slow use a mirror"), size notes ("Size: 50 MB"),
	// or annotated provider labels ("Mega (fast):").
	reGetComicsPartMarker = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}])(?:part|pt\.?|vol(?:ume)?\.?|book|tome|issues?|chapter|ch\.?|annual|special|tpb|hc|omnibus|compendium|bonus|prelude|epilogue|rebirth|pack)\s*#?\d+|#\s*\d+(?:\s*[-–]\s*\d+)?|(?:^|[^\p{L}\p{N}])(?:part|pt\.?)\s+(?:one|two|three|four|five|six|seven|eight|nine|ten|[ivx]+|[a-z])(?:[^\p{L}\p{N}]|$)|(?:^|[^\p{L}\p{N}])\d{1,3}\s*[-–]\s*\d{1,3}(?:[^\p{L}\p{N}]|$)`)
	getComicsLookupIP   = func(ctx context.Context, host string) ([]net.IPAddr, error) { return net.DefaultResolver.LookupIPAddr(ctx, host) }
	getComicsBaseDialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
	}
	getComicsProxyFunc = http.ProxyFromEnvironment
)

func resolvePublicGetComicsHost(ctx context.Context, host string) ([]netip.Addr, error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, errors.New("empty host")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		unmapped := addr.Unmap()
		if netutil.IsLinkLocalIP(unmapped) {
			return nil, errors.New("blocked connection to link-local address")
		}
		if netutil.IsNonPublicIP(unmapped) {
			return nil, errors.New("blocked request to private or local address")
		}
		return []netip.Addr{unmapped}, nil
	}
	addrs, err := getComicsLookupIP(ctx, host)
	if err != nil || len(addrs) == 0 {
		if err == nil {
			err = errors.New("host resolved to no IP addresses")
		}
		return nil, err
	}
	ips := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		ip, ok := netip.AddrFromSlice(a.IP)
		if !ok {
			return nil, errors.New("blocked request to invalid IP address")
		}
		unmapped := ip.Unmap()
		if netutil.IsLinkLocalIP(unmapped) {
			return nil, errors.New("blocked connection to link-local address")
		}
		if netutil.IsNonPublicIP(unmapped) {
			return nil, errors.New("blocked request to private or local address")
		}
		ips = append(ips, unmapped)
	}
	if len(ips) == 0 {
		return nil, errors.New("host resolved to no valid IP addresses")
	}
	return ips, nil
}

func canonicalProxyAddr(u *url.URL) string {
	if u == nil {
		return ""
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if strings.EqualFold(u.Scheme, "https") {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port)
}

func (s *Service) getComicsHTTPClient() *http.Client {
	if s.allowPrivateGetComics {
		return s.client
	}
	var allowedProxies sync.Map
	tr := &http.Transport{
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		Proxy: func(req *http.Request) (*url.URL, error) {
			if _, err := resolvePublicGetComicsHost(req.Context(), req.URL.Hostname()); err != nil {
				return nil, err
			}
			proxyURL, err := getComicsProxyFunc(req)
			if err != nil {
				return nil, err
			}
			if proxyURL != nil {
				allowedProxies.Store(canonicalProxyAddr(proxyURL), struct{}{})
			}
			return proxyURL, nil
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if _, isConfiguredProxy := allowedProxies.Load(addr); isConfiguredProxy {
				return getComicsBaseDialer(ctx, network, addr)
			}
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := resolvePublicGetComicsHost(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, ip := range ips {
				conn, dialErr := getComicsBaseDialer(ctx, network, net.JoinHostPort(ip.String(), port))
				if dialErr == nil {
					return conn, nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		},
	}
	return &http.Client{
		Transport: tr,
		Timeout:   25 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("too many redirects")
			}
			if _, valErr := netutil.ValidateHTTPURL(req.URL.String()); valErr != nil {
				return fmt.Errorf("invalid redirect URL: %w", valErr)
			}
			if _, hostErr := resolvePublicGetComicsHost(req.Context(), req.URL.Hostname()); hostErr != nil {
				return hostErr
			}
			req.Header.Set("User-Agent", GetComicsUserAgent)
			return nil
		},
	}
}

// GetGetComicsConfig returns the persisted GetComics configuration.
func (s *Service) GetGetComicsConfig(ctx context.Context) (*GetComicsConfig, error) {
	var cfg GetComicsConfig
	var enabled, rem, pd int
	err := s.db.QueryRowContext(ctx, `
		SELECT enabled, base_url, download_dir, remove_completed, pixeldrain_enabled, speed_limit_kbps, max_concurrent, COALESCE(max_retries, 3), updated_at
		FROM getcomics_config WHERE id = 1`,
	).Scan(&enabled, &cfg.BaseURL, &cfg.DownloadDir, &rem, &pd, &cfg.SpeedLimitKBps, &cfg.MaxConcurrent, &cfg.MaxRetries, &cfg.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return &GetComicsConfig{
			Enabled:           false,
			BaseURL:           DefaultGetComicsBaseURL,
			RemoveCompleted:   true,
			PixeldrainEnabled: true,
			SpeedLimitKBps:    0,
			MaxConcurrent:     1,
			MaxRetries:        3,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	cfg.Enabled = enabled == 1
	cfg.RemoveCompleted = rem == 1
	cfg.PixeldrainEnabled = pd == 1
	if cfg.SpeedLimitKBps < 0 {
		cfg.SpeedLimitKBps = 0
	}
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = DefaultGetComicsBaseURL
	}
	if cfg.MaxConcurrent < 1 {
		cfg.MaxConcurrent = 1
	} else if cfg.MaxConcurrent > 4 {
		cfg.MaxConcurrent = 4
	}
	if cfg.MaxRetries < 0 {
		cfg.MaxRetries = 0
	} else if cfg.MaxRetries > 10 {
		cfg.MaxRetries = 10
	}
	return &cfg, nil
}

// UpdateGetComicsConfig validates and persists GetComics source settings.
func (s *Service) UpdateGetComicsConfig(ctx context.Context, cfg GetComicsConfig) (*GetComicsConfig, error) {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		baseURL = DefaultGetComicsBaseURL
	}
	validatedURL, valErr := netutil.ValidateHTTPURL(baseURL)
	if valErr != nil {
		return nil, fmt.Errorf("getcomics base_url: %w", valErr)
	}
	baseURL = strings.TrimRight(validatedURL, "/")

	dlDir := strings.TrimSpace(cfg.DownloadDir)
	if dlDir != "" {
		if !filepath.IsAbs(dlDir) {
			return nil, errors.New("download_dir must be an absolute path")
		}
		for _, seg := range strings.FieldsFunc(dlDir, func(r rune) bool { return r == '/' || r == '\\' }) {
			if seg == ".." {
				return nil, errors.New("download_dir must not contain traversal segments")
			}
		}
		dlDir = filepath.Clean(dlDir)
		var rbPath string
		if rbErr := s.db.QueryRowContext(ctx, "SELECT COALESCE(recycle_bin_path, '') FROM file_management_settings WHERE id = 1 AND COALESCE(recycle_bin_enabled, 0) = 1").Scan(&rbPath); rbErr == nil {
			rbPath = strings.TrimSpace(rbPath)
			if rbPath != "" && filepath.IsAbs(rbPath) {
				cleanRB := filepath.Clean(rbPath)
				if dlDir == cleanRB ||
					strings.HasPrefix(dlDir+string(filepath.Separator), cleanRB+string(filepath.Separator)) ||
					strings.HasPrefix(cleanRB+string(filepath.Separator), dlDir+string(filepath.Separator)) {
					return nil, errors.New("download_dir cannot overlap the configured Recycle Bin directory")
				}
			}
		}
	}

	if cfg.SpeedLimitKBps < 0 {
		return nil, errors.New("speed_limit_kbps must be 0 or greater")
	}
	if cfg.MaxRetries < 0 || cfg.MaxRetries > 10 {
		return nil, errors.New("max_retries must be between 0 and 10")
	}

	maxConc := cfg.MaxConcurrent
	if maxConc < 1 {
		maxConc = 1
	}
	if maxConc > 4 {
		maxConc = 4
	}

	enInt := 0
	if cfg.Enabled {
		enInt = 1
	}
	remInt := 0
	if cfg.RemoveCompleted {
		remInt = 1
	}
	pdInt := 0
	if cfg.PixeldrainEnabled {
		pdInt = 1
	}

	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO getcomics_config (id, enabled, base_url, download_dir, remove_completed, pixeldrain_enabled, speed_limit_kbps, max_concurrent, max_retries, updated_at)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			enabled = excluded.enabled,
			base_url = excluded.base_url,
			download_dir = excluded.download_dir,
			remove_completed = excluded.remove_completed,
			pixeldrain_enabled = excluded.pixeldrain_enabled,
			speed_limit_kbps = excluded.speed_limit_kbps,
			max_concurrent = excluded.max_concurrent,
			max_retries = excluded.max_retries,
			updated_at = excluded.updated_at`,
		enInt, baseURL, dlDir, remInt, pdInt, cfg.SpeedLimitKBps, maxConc, cfg.MaxRetries, now,
	)
	if err != nil {
		return nil, err
	}
	return s.GetGetComicsConfig(ctx)
}

// TestGetComics checks connectivity against the configured GetComics search endpoint.
func (s *Service) TestGetComics(ctx context.Context) (string, error) {
	cfg, err := s.GetGetComicsConfig(ctx)
	if err != nil {
		return "", err
	}
	rels, err := s.searchGetComics(ctx, cfg, "batman")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("GetComics reachable (%d sample result(s))", len(rels)), nil
}

// DetectChallengeResponse checks whether an HTTP response is a Cloudflare / anti-bot challenge.
func DetectChallengeResponse(resp *http.Response, bodySnippet string) bool {
	if resp == nil {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(resp.Header.Get("cf-mitigated")), "challenge") {
		return true
	}
	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusServiceUnavailable {
		lower := strings.ToLower(bodySnippet)
		if strings.Contains(lower, "just a moment") ||
			strings.Contains(lower, "cf-browser-verification") ||
			strings.Contains(lower, "challenge-platform") ||
			strings.Contains(lower, "checking your browser") {
			return true
		}
	}
	return false
}

// IsAllowedGetComicsURL reports whether rawURL uses http(s) and matches the configured GetComics host (or www. subdomain).
func IsAllowedGetComicsURL(rawURL, baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return false
	}
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	targetHost := strings.ToLower(u.Hostname())
	baseHost := strings.ToLower(base.Hostname())
	if targetHost == "" || baseHost == "" {
		return false
	}
	if targetHost == baseHost {
		return true
	}
	// Allow www.<baseHost> and apex if baseURL includes www.
	if strings.TrimPrefix(targetHost, "www.") == strings.TrimPrefix(baseHost, "www.") {
		return true
	}
	return false
}

func (s *Service) searchGetComics(ctx context.Context, cfg *GetComicsConfig, query string) ([]Release, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	u, err := url.Parse(cfg.BaseURL + "/")
	if err != nil {
		return nil, err
	}
	params := u.Query()
	params.Set("s", q)
	u.RawQuery = params.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", GetComicsUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")

	resp, err := s.getComicsHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("getcomics unreachable: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxGetComicsBytes))
	if err != nil {
		return nil, fmt.Errorf("read getcomics search response: %w", err)
	}
	bodyStr := string(bodyBytes)
	if DetectChallengeResponse(resp, bodyStr) {
		return nil, fmt.Errorf("getcomics: %w", ErrChallengeBlocked)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("getcomics search HTTP %d", resp.StatusCode)
	}

	return parseGetComicsSearchHTML(bodyStr, cfg.BaseURL)
}

type getComicsRSSDocument struct {
	Channel struct {
		Items []struct {
			Title       string `xml:"title"`
			Link        string `xml:"link"`
			GUID        string `xml:"guid"`
			PubDate     string `xml:"pubDate"`
			Description string `xml:"description"`
		} `xml:"item"`
	} `xml:"channel"`
}

func (s *Service) fetchGetComicsRSS(ctx context.Context, cfg *GetComicsConfig) ([]Release, error) {
	feedURL := strings.TrimRight(cfg.BaseURL, "/") + "/feed/"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", GetComicsUserAgent)
	req.Header.Set("Accept", "application/rss+xml, application/xml, text/xml")

	resp, err := s.getComicsHTTPClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("getcomics rss unreachable: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, maxGetComicsBytes))
	if err != nil {
		return nil, fmt.Errorf("read getcomics rss response: %w", err)
	}
	bodyStr := string(bodyBytes)
	if DetectChallengeResponse(resp, bodyStr) {
		return nil, fmt.Errorf("getcomics rss: %w", ErrChallengeBlocked)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("getcomics rss HTTP %d", resp.StatusCode)
	}

	return parseGetComicsRSSXML(bodyBytes, cfg.BaseURL)
}

func parseGetComicsRSSXML(rawXML []byte, baseURL string) ([]Release, error) {
	var doc getComicsRSSDocument
	if err := xml.Unmarshal(rawXML, &doc); err != nil {
		return nil, fmt.Errorf("parse getcomics rss XML: %w", err)
	}
	baseParsed, _ := url.Parse(strings.TrimSpace(baseURL))

	out := make([]Release, 0, len(doc.Channel.Items))
	for _, item := range doc.Channel.Items {
		title := strings.TrimSpace(item.Title)
		postURL := strings.TrimSpace(item.Link)
		if title == "" || postURL == "" {
			continue
		}
		if baseParsed != nil {
			if resolved, err := baseParsed.Parse(postURL); err == nil {
				postURL = resolved.String()
			}
		}
		if !IsAllowedGetComicsURL(postURL, baseURL) {
			continue
		}

		guid := normalizeGetComicsRSSGUID(item.GUID, postURL)

		var sizeBytes int64
		if desc := strings.TrimSpace(item.Description); desc != "" {
			if parsedDesc, err := html.Parse(strings.NewReader(desc)); err == nil {
				sizeBytes = parseGetComicsSizeBytes(nodeText(parsedDesc))
			} else {
				sizeBytes = parseGetComicsSizeBytes(desc)
			}
		}

		parsed := ParseReleaseTitle(title)
		if parsed.Language == "" {
			parsed.Language = "EN"
		}

		out = append(out, Release{
			GUID:        guid,
			Title:       title,
			Indexer:     "GetComics",
			Protocol:    "ddl",
			DownloadURL: postURL,
			InfoURL:     postURL,
			SizeBytes:   sizeBytes,
			PublishDate: normalizeGetComicsRSSDate(item.PubDate),
			Parsed:      parsed,
		})
	}
	return out, nil
}

func normalizeGetComicsRSSGUID(rawGUID, fallbackURL string) string {
	rawGUID = strings.TrimSpace(rawGUID)
	if m := reGetComicsGUIDID.FindStringSubmatch(rawGUID); len(m) == 2 {
		return "getcomics:" + m[1]
	}
	if rawGUID != "" {
		return rawGUID
	}
	return fallbackURL
}

func normalizeGetComicsRSSDate(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return raw
}

func parseGetComicsSearchHTML(rawHTML, baseURL string) ([]Release, error) {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return nil, err
	}
	baseParsed, _ := url.Parse(baseURL)

	var out []Release
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "article" {
			if rel, ok := extractGetComicsArticle(n, baseURL, baseParsed); ok {
				out = append(out, rel)
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out, nil
}

func extractGetComicsArticle(article *html.Node, baseURL string, baseParsed *url.URL) (Release, bool) {
	var postID, title, postURL, pubDate, excerpt string

	if idAttr := getAttr(article, "id"); idAttr != "" {
		if m := reGetComicsPostID.FindStringSubmatch(idAttr); len(m) == 2 {
			postID = m[1]
		}
	}

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "h1", "h2":
				if title == "" && hasClass(n, "post-title") {
					if a := findFirstChildTag(n, "a"); a != nil {
						postURL = strings.TrimSpace(getAttr(a, "href"))
						title = strings.TrimSpace(nodeText(a))
					}
				}
			case "time":
				if pubDate == "" {
					pubDate = strings.TrimSpace(getAttr(n, "datetime"))
				}
			case "p":
				if excerpt == "" && hasClass(n, "post-excerpt") {
					excerpt = strings.TrimSpace(nodeText(n))
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(article)

	if title == "" || postURL == "" {
		return Release{}, false
	}

	if baseParsed != nil {
		if resolved, err := baseParsed.Parse(postURL); err == nil {
			postURL = resolved.String()
		}
	}
	if !IsAllowedGetComicsURL(postURL, baseURL) {
		return Release{}, false
	}

	guid := postURL
	if postID != "" {
		guid = "getcomics:" + postID
	}

	parsed := ParseReleaseTitle(title)
	if parsed.Language == "" {
		// GetComics is overwhelmingly US/English; default to EN so non-EN series (e.g. FR)
		// don't auto-grab English releases while EN or unspecified-language series match normally.
		parsed.Language = "EN"
	}

	sizeBytes := parseGetComicsSizeBytes(excerpt)
	if sizeBytes == 0 {
		// GetComics nests <p style="..."> inside <p class="post-excerpt">, which HTML5 auto-closes
		// into sibling <p> nodes; fall back to the full <article> text to reliably extract Size.
		sizeBytes = parseGetComicsSizeBytes(nodeText(article))
	}

	return Release{
		GUID:        guid,
		Title:       title,
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: postURL,
		InfoURL:     postURL,
		SizeBytes:   sizeBytes,
		PublishDate: normalizeGetComicsDate(pubDate),
		Parsed:      parsed,
	}, true
}

func parseGetComicsSizeBytes(excerpt string) int64 {
	m := reGetComicsSize.FindStringSubmatch(excerpt)
	if len(m) != 3 {
		return 0
	}
	val, err := strconv.ParseFloat(m[1], 64)
	if err != nil || val <= 0 {
		return 0
	}
	switch strings.ToLower(m[2]) {
	case "b":
		return int64(val)
	case "kb":
		return int64(val * 1024)
	case "mb":
		return int64(val * 1024 * 1024)
	case "gb":
		return int64(val * 1024 * 1024 * 1024)
	case "tb":
		return int64(val * 1024 * 1024 * 1024 * 1024)
	default:
		return 0
	}
}

func normalizeGetComicsDate(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	if t, err := time.Parse("2006-01-02", raw); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return raw
}

var thirdPartyHostLabels = []string{
	"MEGA", "MEDIAFIRE", "PIXELDRAIN", "TERABOX", "1024TERABOX",
	"VIKINGFILE", "DATANODES", "USERSCLOUD", "ZIPPYSHARE",
	"READ ONLINE", "UFILE", "GOFILE", "SHAREMODS", "TORRENT",
}

var thirdPartyHostDomains = []string{
	"mega.nz", "mega.co.nz", "mediafire.com", "pixeldrain.com",
	"terabox.com", "1024terabox.com", "vikingfile.com", "datanodes.to",
	"userscloud.com", "zippyshare.com", "ufile.io", "gofile.io",
	"sharemods.com", "readcomiconline",
}

// ResolveGetComicsDownloadURL parses a GetComics article HTML page and extracts the primary
// GetComics direct download link (DOWNLOAD NOW / MAIN SERVER / DIRECT DOWNLOAD), ignoring
// third-party file hosts such as Mega, Pixeldrain, TeraBox, or MediaFire.
func ResolveGetComicsDownloadURL(rawHTML, baseURL string) (string, error) {
	cands, err := ResolveGetComicsDownloadCandidates(rawHTML, baseURL, false)
	if err != nil {
		return "", err
	}
	return cands[0].URL, nil
}

// ResolveGetComicsDownloadCandidates parses a GetComics article HTML page and returns ordered
// download candidates for the first resolved download section: primary GetComics direct link first,
// followed by Pixeldrain fallback when allowPixeldrain is true.
func ResolveGetComicsDownloadCandidates(rawHTML, baseURL string, allowPixeldrain bool) ([]GetComicsDownloadCandidate, error) {
	parts, err := ResolveGetComicsDownloadParts(rawHTML, baseURL, allowPixeldrain)
	if err != nil {
		return nil, err
	}
	return parts[0].Candidates, nil
}

// ResolveGetComicsDownloadParts parses a GetComics article HTML page and returns one entry per
// distinct download section (e.g. <hr />-separated blocks, <li> part lists with descriptive text,
// or repeated primary Download Now / Main Server buttons), keeping mirrors (Mirror Download,
// Main Server 2, Mega, MediaFire, Pixeldrain) grouped inside their own section rather than
// duplicating downloads. Returns ErrIncompleteMultiPart if a multi-part post has omitted
// unsupported-only sections or exceeds maxGetComicsParts.
func ResolveGetComicsDownloadParts(rawHTML, baseURL string, allowPixeldrain bool) ([]GetComicsDownloadPart, error) {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return nil, fmt.Errorf("parse getcomics post HTML: %w", err)
	}
	baseParsed, _ := url.Parse(strings.TrimSpace(baseURL))
	root := findGetComicsContentRoot(doc)

	type flatLink struct {
		kind         string // "primary" | "secondary" | "pixeldrain"
		prio         int
		url          string
		fromBareList bool
	}

	var (
		curLinks           []flatLink
		curUnsupported     []string
		curUnsupportedSeen = make(map[string]bool)
		inBareProviderList bool
		parts              = make([]GetComicsDownloadPart, 0, 2)
		seenPrimaryIdx     = make(map[string]int)
		omittedUnsupported int
		omittedHosts       []string
		seenOmittedHosts   = make(map[string]bool)
		truncatedParts     int
		skippedHosts       []string
		seenSkipped        = make(map[string]bool)
	)

	emitPart := func(primaryURL, pdURL string) {
		cands := make([]GetComicsDownloadCandidate, 0, 2)
		if primaryURL != "" {
			cands = append(cands, GetComicsDownloadCandidate{URL: primaryURL, Host: "getcomics"})
		}
		if allowPixeldrain && pdURL != "" {
			cands = append(cands, GetComicsDownloadCandidate{URL: pdURL, Host: "pixeldrain"})
		}
		if len(cands) == 0 {
			return
		}
		if idx, exists := seenPrimaryIdx[cands[0].URL]; exists {
			if idx >= 0 && idx < len(parts) && len(cands) > 1 && len(parts[idx].Candidates) == 1 {
				parts[idx].Candidates = append(parts[idx].Candidates, cands[1])
			}
			return
		}
		if len(parts) >= maxGetComicsParts {
			seenPrimaryIdx[cands[0].URL] = -1
			truncatedParts++
			return
		}
		seenPrimaryIdx[cands[0].URL] = len(parts)
		parts = append(parts, GetComicsDownloadPart{Candidates: cands})
	}

	flush := func() {
		links := curLinks
		unsupported := curUnsupported
		curLinks = nil
		curUnsupported = nil
		curUnsupportedSeen = make(map[string]bool)

		if len(links) == 0 {
			if len(unsupported) > 0 {
				omittedUnsupported++
				for _, h := range unsupported {
					if !seenOmittedHosts[h] {
						seenOmittedHosts[h] = true
						omittedHosts = append(omittedHosts, h)
					}
				}
			}
			return
		}

		// Count distinct priority-1 primary links in this flat block and check whether all
		// links originated inside a bare provider list (e.g. <ul><li>Main Server</li><li>Direct Download</li><li>Pixeldrain</li></ul>).
		distinctPrimaries := make(map[string]bool)
		firstPrimaryIdx := -1
		firstPDIdx := -1
		allFromBareList := true
		for idx, l := range links {
			if !l.fromBareList {
				allFromBareList = false
			}
			if l.kind == "primary" {
				distinctPrimaries[l.url] = true
				if firstPrimaryIdx < 0 {
					firstPrimaryIdx = idx
				}
			} else if l.kind == "pixeldrain" && firstPDIdx < 0 {
				firstPDIdx = idx
			}
		}

		if len(distinctPrimaries) <= 1 || allFromBareList {
			bestPrio := 99
			bestURL := ""
			pdURL := ""
			for _, l := range links {
				if (l.kind == "primary" || l.kind == "secondary") && l.prio < bestPrio {
					bestPrio = l.prio
					bestURL = l.url
				} else if l.kind == "pixeldrain" && pdURL == "" {
					pdURL = l.url
				}
			}
			emitPart(bestURL, pdURL)
			return
		}

		// Multiple distinct primary Download Now / Main Server buttons in a single flat block:
		// pair Pixeldrain links before their primary when Pixeldrain precedes the first primary,
		// otherwise pair each Pixeldrain link with the preceding primary.
		pdBeforePrimary := firstPDIdx >= 0 && firstPrimaryIdx >= 0 && firstPDIdx < firstPrimaryIdx
		if pdBeforePrimary {
			var pendingPD string
			for _, l := range links {
				switch l.kind {
				case "pixeldrain":
					if pendingPD == "" {
						pendingPD = l.url
					}
				case "primary":
					emitPart(l.url, pendingPD)
					pendingPD = ""
				}
			}
			return
		}

		var activePrimary, activePD string
		for _, l := range links {
			switch l.kind {
			case "primary":
				if activePrimary != "" && activePrimary != l.url {
					emitPart(activePrimary, activePD)
					activePrimary = l.url
					activePD = ""
				} else if activePrimary == "" {
					activePrimary = l.url
				}
			case "pixeldrain":
				if activePrimary != "" && activePD == "" {
					activePD = l.url
				}
			}
		}
		if activePrimary != "" {
			emitPart(activePrimary, activePD)
		}
	}

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "hr":
				flush()
				return
			case "ul", "ol":
				if listIsBareProviderList(n) {
					prev := inBareProviderList
					inBareProviderList = true
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						walk(c)
					}
					inBareProviderList = prev
					return
				}
			case "li":
				if liDescribesDistinctPart(n) {
					flush()
					prev := inBareProviderList
					inBareProviderList = false
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						walk(c)
					}
					inBareProviderList = prev
					flush()
					return
				}
			case "p", "h2", "h3", "h4", "h5", "h6", "strong", "b":
				// A confirmed part heading (e.g. "<p>Part 2</p>", "<strong>Part 2</strong>", "<p>Hellboy #10</p>")
				// flushes any preceding section (even Pixeldrain-only or Mega-only) so parts never merge.
				if (len(curLinks) > 0 || len(curUnsupported) > 0) && headingDescribesDistinctPart(n) {
					flush()
				}
			case "a":
				href := strings.TrimSpace(getAttr(n, "href"))
				if href != "" && !strings.HasPrefix(strings.ToLower(href), "javascript:") && !strings.HasPrefix(href, "#") {
					titleAttr := strings.ToUpper(strings.TrimSpace(getAttr(n, "title")))
					text := strings.ToUpper(strings.TrimSpace(collapseSpaces(nodeText(n))))
					label := titleAttr
					if label == "" {
						label = text
					}

					resolvedHref := href
					if baseParsed != nil {
						if u, parseErr := baseParsed.Parse(href); parseErr == nil {
							resolvedHref = u.String()
						}
					}

					if hostLabel := detectThirdPartyHost(label, text, resolvedHref); hostLabel != "" {
						if hostLabel == "PIXELDRAIN" && allowPixeldrain {
							if _, valErr := netutil.ValidateHTTPURL(resolvedHref); valErr == nil {
								curLinks = append(curLinks, flatLink{kind: "pixeldrain", url: resolvedHref, fromBareList: inBareProviderList})
							}
						} else {
							if !seenSkipped[hostLabel] {
								seenSkipped[hostLabel] = true
								skippedHosts = append(skippedHosts, hostLabel)
							}
							if hostLabel != "READ ONLINE" && !curUnsupportedSeen[hostLabel] {
								curUnsupportedSeen[hostLabel] = true
								curUnsupported = append(curUnsupported, hostLabel)
							}
						}
					} else if prio := directButtonPriority(label, text, resolvedHref, baseURL); prio < 99 {
						if _, valErr := netutil.ValidateHTTPURL(resolvedHref); valErr == nil {
							kind := "secondary"
							if prio == 1 {
								kind = "primary"
							}
							curLinks = append(curLinks, flatLink{kind: kind, prio: prio, url: resolvedHref, fromBareList: inBareProviderList})
						}
					}
				}
				// Never descend into <a> children so bold text inside a download button
				// (e.g. "<a><strong>Download Part 1</strong></a>") cannot trigger heading flushes.
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	flush()

	if len(parts) > 0 {
		if truncatedParts > 0 {
			return nil, fmt.Errorf("%w: post has %d download parts, exceeding maximum supported limit (%d)", ErrIncompleteMultiPart, len(parts)+truncatedParts, maxGetComicsParts)
		}
		if omittedUnsupported > 0 {
			return nil, fmt.Errorf("%w: %d part(s) only available on unsupported hosts (%s)", ErrIncompleteMultiPart, omittedUnsupported, strings.Join(omittedHosts, ", "))
		}
		return parts, nil
	}
	if len(skippedHosts) > 0 {
		return nil, fmt.Errorf("%w (only unsupported third-party hosts found: %s)", ErrNoDirectLink, strings.Join(skippedHosts, ", "))
	}
	return nil, ErrNoDirectLink
}

func findGetComicsContentRoot(doc *html.Node) *html.Node {
	var postContents, article *html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if postContents != nil {
			return
		}
		if n.Type == html.ElementNode {
			if hasClass(n, "post-contents") {
				postContents = n
				return
			}
			if article == nil && n.Data == "article" {
				article = n
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	if postContents != nil {
		return postContents
	}
	if article != nil {
		return article
	}
	return doc
}

var (
	reProviderParenAnnotation = regexp.MustCompile(`(?i)\((?:fast|slow|backup|mirror|recommended|optional|free|direct|new|primary|secondary|alt|alternative)\)`)
	providerLabelTokens       = map[string]bool{
		"main": true, "server": true, "direct": true, "download": true, "downloads": true,
		"now": true, "mirror": true, "mirrors": true, "backup": true, "alt": true,
		"alternative": true, "fallback": true, "link": true, "links": true,
		"pixeldrain": true, "mega": true, "mediafire": true, "terabox": true,
		"1024terabox": true, "vikingfile": true, "datanodes": true, "userscloud": true,
		"zippyshare": true, "read": true, "online": true, "ufile": true,
		"gofile": true, "sharemods": true,
		"fast": true, "slow": true, "primary": true, "secondary": true,
		"1": true, "2": true, "3": true, "4": true, "5": true, "6": true, "7": true, "8": true, "9": true,
	}
	reNonPartInstruction = regexp.MustCompile(`(?i)\b(?:if\s+the\s+server|use\s+a\s+mirror|how[\s-]to\s+download|refer\s+to\s+this|recommend\s+using|difficulties\s+to\s+download|comment\s+section|contact\s+form)\b`)
)

func nonLinkText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.ElementNode && cur.Data == "a" {
			return
		}
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return collapseSpaces(b.String())
}

// isProviderOrMirrorLabel reports whether raw non-link text consists solely of provider/mirror
// labels, size annotations, or numbered provider variants (e.g. "Main Server #1:", "Pixeldrain:",
// "Mega (fast):", "Size: 50 MB").
func isProviderOrMirrorLabel(raw string) bool {
	cleaned := reGetComicsSize.ReplaceAllString(raw, " ")
	cleaned = reProviderParenAnnotation.ReplaceAllString(cleaned, " ")
	folded := FoldForTitleMatch(cleaned)
	if len([]rune(folded)) < 2 {
		return true
	}
	fields := strings.Fields(folded)
	if len(fields) == 0 {
		return true
	}
	for _, tok := range fields {
		if !providerLabelTokens[tok] {
			return false
		}
	}
	return true
}

// listIsBareProviderList reports whether a <ul>/<ol> contains only bare/annotated provider items
// (no <li> describing a distinct comic part or titled download), so alternative direct mirrors like
// "Main Server" + "Direct Download" + "Pixeldrain" in the same list stay grouped as one part.
func listIsBareProviderList(list *html.Node) bool {
	hasLI := false
	for c := list.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "li" {
			hasLI = true
			if liDescribesDistinctPart(c) {
				return false
			}
		}
	}
	return hasLI
}

// headingDescribesDistinctPart reports whether a heading/bold/paragraph element (<p>, <h2>–<h6>,
// <strong>, <b>) carries positive evidence of a distinct comic part, volume, issue, or range
// (e.g. "Part 2", "Hellboy #10", "Vol. 2") while rejecting provider labels ("Main Server #1:")
// and prose instructions ("If the server is slow use a mirror").
func headingDescribesDistinctPart(n *html.Node) bool {
	raw := nonLinkText(n)
	if raw == "" || isProviderOrMirrorLabel(raw) || reNonPartInstruction.MatchString(raw) {
		return false
	}
	cleaned := reGetComicsSize.ReplaceAllString(raw, " ")
	return reGetComicsPartMarker.MatchString(cleaned)
}

// liDescribesDistinctPart reports whether an <li> element introduces a distinct download part —
// either via a positive part/issue/range marker ("Batman Beyond #1-16", "Part 2") or via a
// descriptive comic title ("Batman: Year One:", "Batman: The Long Halloween:") — while rejecting
// provider-only / numbered provider labels ("Main Server #1:", "Mega (fast):") and notes/instructions.
func liDescribesDistinctPart(li *html.Node) bool {
	raw := nonLinkText(li)
	if raw != "" && !isProviderOrMirrorLabel(raw) && !reNonPartInstruction.MatchString(raw) {
		cleaned := reGetComicsSize.ReplaceAllString(raw, " ")
		if reGetComicsPartMarker.MatchString(cleaned) {
			return true
		}
		// Accept titled download entries (e.g. "Batman: Year One: Main Server") when the <li>
		// also contains at least one link and at least two non-provider words.
		if findFirstChildTag(li, "a") != nil {
			nonProviderWords := 0
			for _, tok := range strings.Fields(FoldForTitleMatch(cleaned)) {
				if !providerLabelTokens[tok] {
					nonProviderWords++
				}
			}
			if nonProviderWords >= 2 {
				return true
			}
		}
	}
	// When non-link text is empty/provider-only, check whether a contained anchor's own text
	// carries a non-provider part/issue marker (e.g. "<li><a>Batman #1 Download Now</a></li>"),
	// while keeping numbered provider labels ("Main Server #1") grouped as mirrors.
	foundInAnchor := false
	var walkAnchors func(*html.Node)
	walkAnchors = func(cur *html.Node) {
		if foundInAnchor {
			return
		}
		if cur.Type == html.ElementNode && cur.Data == "a" {
			aText := collapseSpaces(nodeText(cur))
			if aText != "" && !isProviderOrMirrorLabel(aText) && !reNonPartInstruction.MatchString(aText) {
				cleaned := reGetComicsSize.ReplaceAllString(aText, " ")
				if reGetComicsPartMarker.MatchString(cleaned) {
					foundInAnchor = true
				}
			}
			return
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walkAnchors(c)
		}
	}
	walkAnchors(li)
	return foundInAnchor
}

// NormalizePixeldrainURL converts an official Pixeldrain file or list URL
// (pixeldrain.com/u/<id>, /d/<id>, /api/file/<id>, /l/<id>, /api/list/<id>/zip)
// into its official direct public API download URL.
func NormalizePixeldrainURL(rawURL string) (string, bool) {
	return NormalizePixeldrainURLWithHostPolicy(rawURL, false)
}

// NormalizePixeldrainURLWithHostPolicy converts a Pixeldrain file/list URL to its API download URL.
// When allowAnyHost is false (production default), only pixeldrain.com / www.pixeldrain.com is accepted
// and the result always uses https://pixeldrain.com. allowAnyHost is intended strictly for unit tests.
func NormalizePixeldrainURLWithHostPolicy(rawURL string, allowAnyHost bool) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	isOfficial := host == "pixeldrain.com" || host == "www.pixeldrain.com"
	if !isOfficial && !allowAnyHost {
		return "", false
	}
	if host == "" {
		return "", false
	}

	targetOrigin := "https://pixeldrain.com"
	if !isOfficial && allowAnyHost {
		targetOrigin = scheme + "://" + u.Host
	}

	cleanPath := strings.Trim(u.Path, "/")
	if cleanPath == "" || strings.Contains(u.Path, "..") {
		return "", false
	}
	segs := strings.Split(cleanPath, "/")
	switch {
	case len(segs) == 2 && (segs[0] == "u" || segs[0] == "d") && rePixeldrainID.MatchString(segs[1]):
		return targetOrigin + "/api/file/" + segs[1] + "?download", true
	case len(segs) == 3 && segs[0] == "api" && segs[1] == "file" && rePixeldrainID.MatchString(segs[2]):
		return targetOrigin + "/api/file/" + segs[2] + "?download", true
	case len(segs) == 2 && segs[0] == "l" && rePixeldrainID.MatchString(segs[1]):
		return targetOrigin + "/api/list/" + segs[1] + "/zip", true
	case len(segs) == 4 && segs[0] == "api" && segs[1] == "list" && segs[3] == "zip" && rePixeldrainID.MatchString(segs[2]):
		return targetOrigin + "/api/list/" + segs[2] + "/zip", true
	default:
		return "", false
	}
}

func detectThirdPartyHost(label, text, resolvedHref string) string {
	for _, h := range thirdPartyHostLabels {
		if label == h || text == h || strings.Contains(label, h) || strings.Contains(text, h) {
			return h
		}
	}
	lowerHref := strings.ToLower(resolvedHref)
	for _, dom := range thirdPartyHostDomains {
		if strings.Contains(lowerHref, dom) {
			return strings.ToUpper(strings.Split(dom, ".")[0])
		}
	}
	return ""
}

func directButtonPriority(label, text, resolvedHref, baseURL string) int {
	matchAny := func(targets ...string) bool {
		for _, t := range targets {
			if label == t || text == t {
				return true
			}
		}
		return false
	}
	switch {
	case matchAny("DOWNLOAD NOW", "MAIN SERVER", "DIRECT DOWNLOAD"):
		return 1
	case matchAny("MAIN SERVER 1", "MAIN SERVER 2", "DOWNLOAD"):
		if IsAllowedGetComicsURL(resolvedHref, baseURL) || hasDirectDownloadPath(resolvedHref) {
			return 2
		}
	case strings.Contains(label, "DOWNLOAD NOW") || strings.Contains(text, "DOWNLOAD NOW") ||
		strings.Contains(label, "MAIN SERVER") || strings.Contains(text, "MAIN SERVER"):
		if IsAllowedGetComicsURL(resolvedHref, baseURL) || hasDirectDownloadPath(resolvedHref) {
			return 3
		}
	}
	return 99
}

func hasDirectDownloadPath(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	p := strings.ToLower(u.Path)
	return strings.Contains(p, "/dls/") || strings.Contains(p, "/dlds/") ||
		strings.HasSuffix(p, ".cbz") || strings.HasSuffix(p, ".cbr") ||
		strings.HasSuffix(p, ".pdf") || strings.HasSuffix(p, ".zip")
}

func getAttr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val
		}
	}
	return ""
}

func hasClass(n *html.Node, className string) bool {
	for _, c := range strings.Fields(getAttr(n, "class")) {
		if c == className {
			return true
		}
	}
	return false
}

func findFirstChildTag(n *html.Node, tag string) *html.Node {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == tag {
			return c
		}
		if found := findFirstChildTag(c, tag); found != nil {
			return found
		}
	}
	return nil
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if cur.Type == html.ElementNode {
			switch cur.Data {
			case "p", "div", "br", "li", "h1", "h2", "h3", "h4", "h5", "h6", "header", "footer", "section", "tr", "td":
				b.WriteByte(' ')
			}
		}
	}
	walk(n)
	return b.String()
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
