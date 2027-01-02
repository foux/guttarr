package downloader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/guttarr/guttarr/internal/amule"
	"github.com/guttarr/guttarr/internal/netutil"
	"github.com/guttarr/guttarr/internal/redact"
)

const (
	maxTorrentBytes          = 10 << 20 // 10 MiB max .torrent payload
	maxSmallControlRespBytes = 1 << 20  // 1 MiB max plain control response
	maxJSONRespBytes         = 15 << 20 // 15 MiB max JSON API response
	maxBencodeDepth          = 64
	sabHistoryLimit          = 50
	nzbgetHistoryLimit       = 50
)

var lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

func readBoundedBody(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("response body exceeds maximum allowed size")
	}
	return data, nil
}

func resolveAndValidateHost(ctx context.Context, host string, requirePublic bool) (ips []netip.Addr, isPublic bool, err error) {
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, false, errors.New("empty host")
	}
	if addr, parseErr := netip.ParseAddr(host); parseErr == nil {
		unmapped := addr.Unmap()
		if netutil.IsLinkLocalIP(unmapped) {
			return nil, false, errors.New("blocked connection to link-local address")
		}
		nonPublic := netutil.IsNonPublicIP(unmapped)
		if requirePublic && nonPublic {
			return nil, false, errors.New("blocked redirect from external origin to private or local address")
		}
		return []netip.Addr{unmapped}, !nonPublic, nil
	}

	addrs, lookupErr := lookupIPAddr(ctx, host)
	if lookupErr != nil || len(addrs) == 0 {
		if lookupErr == nil {
			lookupErr = errors.New("host resolved to no IP addresses")
		}
		return nil, false, lookupErr
	}

	ips = make([]netip.Addr, 0, len(addrs))
	anyNonPublic := false
	for _, a := range addrs {
		ip, ok := netip.AddrFromSlice(a.IP)
		if !ok {
			anyNonPublic = true
			continue
		}
		unmapped := ip.Unmap()
		if netutil.IsLinkLocalIP(unmapped) {
			return nil, false, errors.New("blocked connection to link-local address")
		}
		if netutil.IsNonPublicIP(unmapped) {
			anyNonPublic = true
		}
		ips = append(ips, unmapped)
	}
	if len(ips) == 0 {
		return nil, false, errors.New("host resolved to no valid IP addresses")
	}
	if requirePublic && anyNonPublic {
		return nil, false, errors.New("blocked redirect from external origin to private or local address")
	}
	return ips, !anyNonPublic, nil
}

type dialContextFunc func(ctx context.Context, network, addr string) (net.Conn, error)

func safeTorrentDialContext(baseDial dialContextFunc, sawPublicHop *atomic.Bool) dialContextFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		ips, isPublic, err := resolveAndValidateHost(ctx, host, sawPublicHop.Load())
		if err != nil {
			return nil, err
		}
		if isPublic {
			sawPublicHop.Store(true)
		}
		var lastErr error
		for _, ip := range ips {
			conn, dialErr := baseDial(ctx, network, net.JoinHostPort(ip.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		return nil, lastErr
	}
}

// isValidBencodeTorrent validates that data is a complete bencode dictionary
// containing a top-level "info" key with bounded nesting depth and no trailing bytes.
func isValidBencodeTorrent(data []byte) bool {
	if len(data) < 2 || data[0] != 'd' {
		return false
	}
	pos, hasInfo, ok := parseBencodeDict(data, 0, 0, true)
	return ok && hasInfo && pos == len(data)
}

func parseBencodeValue(data []byte, pos, depth int) (int, bool) {
	if depth > maxBencodeDepth || pos >= len(data) {
		return 0, false
	}
	switch data[pos] {
	case 'i':
		return parseBencodeInt(data, pos)
	case 'l':
		pos++
		for pos < len(data) && data[pos] != 'e' {
			var ok bool
			pos, ok = parseBencodeValue(data, pos, depth+1)
			if !ok {
				return 0, false
			}
		}
		if pos >= len(data) || data[pos] != 'e' {
			return 0, false
		}
		return pos + 1, true
	case 'd':
		next, _, ok := parseBencodeDict(data, pos, depth+1, false)
		return next, ok
	default:
		if data[pos] >= '0' && data[pos] <= '9' {
			_, next, ok := parseBencodeString(data, pos)
			return next, ok
		}
		return 0, false
	}
}

func parseBencodeDict(data []byte, pos, depth int, checkInfo bool) (int, bool, bool) {
	if depth > maxBencodeDepth || pos >= len(data) || data[pos] != 'd' {
		return 0, false, false
	}
	pos++
	hasInfo := false
	for pos < len(data) && data[pos] != 'e' {
		key, next, ok := parseBencodeString(data, pos)
		if !ok {
			return 0, false, false
		}
		if checkInfo && string(key) == "info" {
			hasInfo = true
		}
		pos, ok = parseBencodeValue(data, next, depth+1)
		if !ok {
			return 0, false, false
		}
	}
	if pos >= len(data) || data[pos] != 'e' {
		return 0, false, false
	}
	return pos + 1, hasInfo, true
}

func parseBencodeInt(data []byte, pos int) (int, bool) {
	if pos >= len(data) || data[pos] != 'i' {
		return 0, false
	}
	pos++
	start := pos
	if pos < len(data) && data[pos] == '-' {
		pos++
		if pos >= len(data) || data[pos] == '0' {
			return 0, false
		}
	}
	digits := pos
	for pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
		pos++
	}
	if pos == digits || pos >= len(data) || data[pos] != 'e' {
		return 0, false
	}
	if data[start] == '0' && pos-start > 1 {
		return 0, false
	}
	return pos + 1, true
}

func parseBencodeString(data []byte, pos int) ([]byte, int, bool) {
	start := pos
	for pos < len(data) && data[pos] >= '0' && data[pos] <= '9' {
		pos++
	}
	if pos == start || pos >= len(data) || data[pos] != ':' {
		return nil, 0, false
	}
	if data[start] == '0' && pos-start > 1 {
		return nil, 0, false
	}
	length, err := strconv.Atoi(string(data[start:pos]))
	if err != nil || length < 0 {
		return nil, 0, false
	}
	pos++
	if length > len(data)-pos {
		return nil, 0, false
	}
	return data[pos : pos+length], pos + length, true
}

// ClientConfig represents a configured download client.
type ClientConfig struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	ClientType         string    `json:"client_type"` // qbittorrent | sabnzbd | nzbget | amule
	URL                string    `json:"url"`
	Username           string    `json:"username"`
	Password           string    `json:"password,omitempty"`
	APIKey             string    `json:"api_key,omitempty"`
	HasSecret          bool      `json:"has_secret"`
	Category           string    `json:"category"`
	PostImportCategory string    `json:"post_import_category"`
	RemoveCompleted    bool      `json:"remove_completed"`
	PostImportAction   string    `json:"post_import_action"` // amule: clear_completed | delete | keep
	Priority           int       `json:"priority"`
	Enabled            bool      `json:"enabled"`
	CreatedAt          time.Time `json:"created_at"`
}

// QueueItem represents a single active or completed download across any client.
type QueueItem struct {
	ID           string     `json:"id"`
	ClientID     string     `json:"client_id"`
	ClientName   string     `json:"client_name"`
	ClientType   string     `json:"client_type"`
	Title        string     `json:"title"`
	Status       string     `json:"status"` // downloading | paused | completed | queued | retrying | error
	ProgressPct  float64    `json:"progress_pct"`
	SizeBytes    int64      `json:"size_bytes"`
	SpeedBytes   int64      `json:"speed_bytes"`
	ETASeconds   int64      `json:"eta_seconds,omitempty"`
	SavePath     string     `json:"save_path,omitempty"`
	Category     string     `json:"category"`
	ErrorMessage string     `json:"error_message,omitempty"`
	RetryCount   int        `json:"retry_count,omitempty"`
	MaxRetries   int        `json:"max_retries,omitempty"`
	NextRetryAt  *time.Time `json:"next_retry_at,omitempty"`
	AddedAt      *time.Time `json:"added_at,omitempty"`
}

// ProtocolForType returns "torrent", "ed2k", or "usenet" for a download client type.
func ProtocolForType(clientType string) string {
	switch clientType {
	case "qbittorrent":
		return "torrent"
	case "amule":
		return "ed2k"
	default:
		return "usenet"
	}
}

// --- qBittorrent WebUI API v2 ---

func qbitClient(base *http.Client) *http.Client {
	jar, _ := cookiejar.New(nil)
	c := *base
	c.Jar = jar
	return &c
}

func qbitLogin(ctx context.Context, client *http.Client, cfg ClientConfig) error {
	if cfg.Username == "" && cfg.Password == "" {
		return nil
	}
	form := url.Values{}
	form.Set("username", cfg.Username)
	form.Set("password", cfg.Password)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("qbittorrent login failed: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()
	body, readErr := readBoundedBody(resp.Body, maxSmallControlRespBytes)
	if readErr != nil {
		return fmt.Errorf("qbittorrent login response invalid: %w", readErr)
	}
	if resp.StatusCode >= 400 || strings.Contains(strings.ToLower(string(body)), "fails") {
		return errors.New("qbittorrent authentication failed")
	}
	return nil
}

func testQBittorrent(ctx context.Context, base *http.Client, cfg ClientConfig) (string, error) {
	c := qbitClient(base)
	if err := qbitLogin(ctx, c, cfg); err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.URL+"/api/v2/app/version", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("qbittorrent unreachable: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("qbittorrent returned HTTP %d", resp.StatusCode)
	}
	ver, readErr := readBoundedBody(resp.Body, maxSmallControlRespBytes)
	if readErr != nil {
		return "", fmt.Errorf("qbittorrent version response invalid: %w", readErr)
	}
	return "qBittorrent " + strings.TrimSpace(string(ver)), nil
}

func (s *Service) ensureQBitLoggedIn(ctx context.Context, sess *qbitSession, cfg ClientConfig) error {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if sess.loggedIn {
		return nil
	}
	if err := qbitLogin(ctx, sess.client, cfg); err != nil {
		return err
	}
	sess.loggedIn = true
	return nil
}

func (s *Service) addQBittorrentWithSession(ctx context.Context, cfg ClientConfig, downloadURL string) error {
	// Fetch .torrent bytes or follow magnet redirect outside the qBit session first.
	var torrentBytes []byte
	if !strings.HasPrefix(strings.ToLower(downloadURL), "magnet:") {
		tb, magnetURI, err := fetchTorrentOrMagnet(ctx, s.client, downloadURL)
		if err != nil {
			return fmt.Errorf("fetch torrent from indexer: %w", err)
		}
		if magnetURI != "" {
			downloadURL = magnetURI
		} else {
			torrentBytes = tb
		}
	}

	attempt := func(sess *qbitSession) (int, error) {
		if err := s.ensureQBitLoggedIn(ctx, sess, cfg); err != nil {
			return 0, err
		}
		if len(torrentBytes) > 0 {
			return uploadTorrentBytesToQBit(ctx, sess.client, cfg, torrentBytes)
		}
		return addQBittorrentURL(ctx, sess.client, cfg, downloadURL)
	}

	sess := s.getQBitSession(cfg)
	statusCode, err := attempt(sess)
	if err != nil && statusCode == http.StatusForbidden {
		sess = s.resetQBitSession(cfg, sess)
		_, err = attempt(sess)
	}
	return err
}

func addQBittorrentURL(ctx context.Context, c *http.Client, cfg ClientConfig, downloadURL string) (int, error) {
	form := url.Values{}
	form.Set("urls", downloadURL)
	if cfg.Category != "" {
		form.Set("category", cfg.Category)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL+"/api/v2/torrents/add", strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.Do(req)
	if err != nil {
		return 0, redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, readErr := readBoundedBody(resp.Body, maxSmallControlRespBytes)
	if readErr != nil {
		return resp.StatusCode, fmt.Errorf("qbittorrent add response invalid: %w", readErr)
	}
	if resp.StatusCode >= 400 || strings.Contains(strings.ToLower(string(respBody)), "fails") {
		return resp.StatusCode, fmt.Errorf("qbittorrent add failed: HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return resp.StatusCode, nil
}

func fetchTorrentOrMagnet(ctx context.Context, base *http.Client, rawURL string) (torrentBytes []byte, magnetURI string, err error) {
	validatedURL, err := netutil.ValidateHTTPURL(rawURL)
	if err != nil {
		return nil, "", err
	}
	parsedStart, err := url.Parse(validatedURL)
	if err != nil {
		return nil, "", err
	}

	// Bound initial DNS lookups and the entire fetch with base.Timeout when configured.
	fetchCtx := ctx
	if base.Timeout > 0 {
		var cancel context.CancelFunc
		fetchCtx, cancel = context.WithTimeout(ctx, base.Timeout)
		defer cancel()
	}

	var sawPublicHop atomic.Bool
	noMagnetClient := *base

	useDialGuard := false
	var baseTr *http.Transport
	switch t := base.Transport.(type) {
	case nil:
		if dt, ok := http.DefaultTransport.(*http.Transport); ok {
			baseTr = dt
		}
	case *http.Transport:
		baseTr = t
	}
	if baseTr != nil {
		tr := baseTr.Clone()
		origDial := tr.DialContext
		if origDial == nil {
			origDial = (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext
		}
		tr.DialContext = safeTorrentDialContext(origDial, &sawPublicHop)
		noMagnetClient.Transport = tr
		useDialGuard = true
	}

	if !useDialGuard {
		_, isPublic, clsErr := resolveAndValidateHost(fetchCtx, parsedStart.Hostname(), false)
		if clsErr != nil {
			return nil, "", redact.Error(clsErr)
		}
		if isPublic {
			sawPublicHop.Store(true)
		}
	}

	noMagnetClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		scheme := strings.ToLower(req.URL.Scheme)
		if scheme == "magnet" {
			return http.ErrUseLastResponse
		}
		if scheme != "http" && scheme != "https" {
			return errors.New("blocked redirect to unsupported scheme")
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if !useDialGuard {
			_, isPublic, clsErr := resolveAndValidateHost(req.Context(), req.URL.Hostname(), sawPublicHop.Load())
			if clsErr != nil {
				return clsErr
			}
			if isPublic {
				sawPublicHop.Store(true)
			}
		}
		return nil
	}

	req, err := http.NewRequestWithContext(fetchCtx, http.MethodGet, validatedURL, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := noMagnetClient.Do(req)
	if err != nil {
		return nil, "", redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc := resp.Header.Get("Location")
		if strings.HasPrefix(strings.ToLower(loc), "magnet:") {
			return nil, loc, nil
		}
		return nil, "", fmt.Errorf("indexer download returned unexpected redirect HTTP %d", resp.StatusCode)
	}
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("indexer download returned HTTP %d", resp.StatusCode)
	}
	data, err := readBoundedBody(resp.Body, maxTorrentBytes)
	if err != nil {
		if strings.Contains(err.Error(), "maximum allowed size") {
			return nil, "", errors.New("torrent payload exceeds maximum allowed size")
		}
		return nil, "", err
	}
	if !isValidBencodeTorrent(data) {
		return nil, "", errors.New("downloaded payload is not a valid torrent file")
	}
	return data, "", nil
}

func uploadTorrentBytesToQBit(ctx context.Context, client *http.Client, cfg ClientConfig, torrentBytes []byte) (int, error) {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)

	part, err := mw.CreateFormFile("torrents", "release.torrent")
	if err != nil {
		return 0, err
	}
	if _, err := part.Write(torrentBytes); err != nil {
		return 0, err
	}
	if cfg.Category != "" {
		_ = mw.WriteField("category", cfg.Category)
	}
	if err := mw.Close(); err != nil {
		return 0, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL+"/api/v2/torrents/add", &body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := client.Do(req)
	if err != nil {
		return 0, redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, readErr := readBoundedBody(resp.Body, maxSmallControlRespBytes)
	if readErr != nil {
		return resp.StatusCode, fmt.Errorf("qbittorrent multipart add response invalid: %w", readErr)
	}
	if resp.StatusCode >= 400 || strings.Contains(strings.ToLower(string(respBody)), "fails") {
		return resp.StatusCode, fmt.Errorf("qbittorrent multipart add failed: HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return resp.StatusCode, nil
}

func (s *Service) queueQBittorrentWithSession(ctx context.Context, cfg ClientConfig) ([]QueueItem, error) {
	attempt := func(sess *qbitSession) ([]QueueItem, int, error) {
		if err := s.ensureQBitLoggedIn(ctx, sess, cfg); err != nil {
			return nil, 0, err
		}
		return fetchQBittorrentQueue(ctx, sess.client, cfg)
	}

	sess := s.getQBitSession(cfg)
	items, statusCode, err := attempt(sess)
	if err != nil && statusCode == http.StatusForbidden {
		sess = s.resetQBitSession(cfg, sess)
		items, _, err = attempt(sess)
	}
	return items, err
}

func mapQBittorrentState(state string, progress float64) string {
	st := strings.ToLower(strings.TrimSpace(state))
	switch {
	case progress >= 1.0 || strings.Contains(st, "up"):
		return "completed"
	case strings.Contains(st, "stalleddl"):
		return "stalled"
	case strings.Contains(st, "queueddl"):
		return "queued"
	case strings.Contains(st, "paused") || strings.Contains(st, "stopped"):
		return "paused"
	case strings.Contains(st, "error") || strings.Contains(st, "missingfiles"):
		return "error"
	default:
		return "downloading"
	}
}

func fetchQBittorrentQueue(ctx context.Context, c *http.Client, cfg ClientConfig) ([]QueueItem, int, error) {
	endpoint := cfg.URL + "/api/v2/torrents/info"
	if cfg.Category != "" {
		endpoint += "?category=" + url.QueryEscape(cfg.Category)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, 0, redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return nil, resp.StatusCode, fmt.Errorf("qbittorrent queue HTTP %d", resp.StatusCode)
	}

	var torrents []struct {
		Hash        string  `json:"hash"`
		Name        string  `json:"name"`
		State       string  `json:"state"`
		Progress    float64 `json:"progress"`
		Size        int64   `json:"size"`
		DlSpeed     int64   `json:"dlspeed"`
		ContentPath string  `json:"content_path"`
		Category    string  `json:"category"`
		AddedOn     int64   `json:"added_on"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONRespBytes)).Decode(&torrents); err != nil {
		return nil, resp.StatusCode, err
	}

	out := make([]QueueItem, 0, len(torrents))
	for _, t := range torrents {
		status := mapQBittorrentState(t.State, t.Progress)
		var addedAt *time.Time
		if t.AddedOn > 0 {
			tm := time.Unix(t.AddedOn, 0).UTC()
			addedAt = &tm
		}
		out = append(out, QueueItem{
			ID:          t.Hash,
			ClientID:    cfg.ID,
			ClientName:  cfg.Name,
			ClientType:  cfg.ClientType,
			Title:       t.Name,
			Status:      status,
			ProgressPct: t.Progress * 100,
			SizeBytes:   t.Size,
			SpeedBytes:  t.DlSpeed,
			SavePath:    t.ContentPath,
			Category:    t.Category,
			AddedAt:     addedAt,
		})
	}
	return out, resp.StatusCode, nil
}

func (s *Service) setQBittorrentCategoryWithSession(ctx context.Context, cfg ClientConfig, hash, targetCategory string) error {
	attempt := func(sess *qbitSession) (int, error) {
		if err := s.ensureQBitLoggedIn(ctx, sess, cfg); err != nil {
			return 0, err
		}
		code, err := qbitSetCategory(ctx, sess.client, cfg, hash, targetCategory)
		if err != nil && code == http.StatusConflict {
			// qBittorrent returns 409 Conflict when the target category does not exist yet.
			if createCode, createErr := qbitCreateCategory(ctx, sess.client, cfg, targetCategory); createErr != nil {
				return createCode, createErr
			}
			return qbitSetCategory(ctx, sess.client, cfg, hash, targetCategory)
		}
		return code, err
	}

	sess := s.getQBitSession(cfg)
	code, err := attempt(sess)
	if err != nil && code == http.StatusForbidden {
		sess = s.resetQBitSession(cfg, sess)
		_, err = attempt(sess)
	}
	return err
}

func qbitSetCategory(ctx context.Context, client *http.Client, cfg ClientConfig, hash, targetCategory string) (int, error) {
	form := url.Values{}
	form.Set("hashes", strings.TrimSpace(hash))
	form.Set("category", strings.TrimSpace(targetCategory))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL+"/api/v2/torrents/setCategory", strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return 0, redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := readBoundedBody(resp.Body, maxSmallControlRespBytes)
	if resp.StatusCode >= 400 {
		return resp.StatusCode, fmt.Errorf("qbittorrent setCategory HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return resp.StatusCode, nil
}

func qbitCreateCategory(ctx context.Context, client *http.Client, cfg ClientConfig, category string) (int, error) {
	form := url.Values{}
	form.Set("category", strings.TrimSpace(category))
	form.Set("savePath", "")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL+"/api/v2/torrents/createCategory", strings.NewReader(form.Encode()))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := client.Do(req)
	if err != nil {
		return 0, redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := readBoundedBody(resp.Body, maxSmallControlRespBytes)
	// Ignore 409 Conflict if another concurrent call created the category first.
	if resp.StatusCode >= 400 && resp.StatusCode != http.StatusConflict {
		return resp.StatusCode, fmt.Errorf("qbittorrent createCategory HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return resp.StatusCode, nil
}

// --- SABnzbd JSON API ---

func categoryMatches(want, got string) bool {
	want = strings.TrimSpace(want)
	if want == "" || want == "*" {
		return true
	}
	return strings.EqualFold(want, strings.TrimSpace(got))
}

func testSABnzbd(ctx context.Context, client *http.Client, cfg ClientConfig) (string, error) {
	endpoint := fmt.Sprintf("%s/api?mode=version&output=json&apikey=%s", cfg.URL, url.QueryEscape(cfg.APIKey))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("sabnzbd unreachable: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("sabnzbd HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Version string `json:"version"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONRespBytes)).Decode(&payload); err != nil {
		return "", err
	}
	if payload.Error != "" {
		return "", errors.New(payload.Error)
	}

	// Validate API key and verify that the configured category exists in SABnzbd
	// (mode=version does not authenticate API keys, and unknown categories silently fall back to '*').
	catsEndpoint := fmt.Sprintf("%s/api?mode=get_cats&output=json&apikey=%s", cfg.URL, url.QueryEscape(cfg.APIKey))
	catsReq, err := http.NewRequestWithContext(ctx, http.MethodGet, catsEndpoint, nil)
	if err != nil {
		return "", err
	}
	catsResp, err := client.Do(catsReq)
	if err != nil {
		return "", fmt.Errorf("sabnzbd get_cats failed: %w", redact.Error(err))
	}
	defer func() { _ = catsResp.Body.Close() }()
	if catsResp.StatusCode >= 400 {
		return "", fmt.Errorf("sabnzbd get_cats HTTP %d", catsResp.StatusCode)
	}
	var catsPayload struct {
		Categories []string `json:"categories"`
		Error      string   `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(catsResp.Body, maxJSONRespBytes)).Decode(&catsPayload); err != nil {
		return "", err
	}
	if catsPayload.Error != "" {
		return "", errors.New(catsPayload.Error)
	}
	wantCat := strings.TrimSpace(cfg.Category)
	if wantCat != "" && wantCat != "*" {
		found := false
		for _, c := range catsPayload.Categories {
			if strings.EqualFold(strings.TrimSpace(c), wantCat) {
				found = true
				break
			}
		}
		if !found {
			return "", fmt.Errorf("SABnzbd v%s reachable, but category %q does not exist in SABnzbd (create it under Config -> Categories or SABnzbd will fall back to default '*')", payload.Version, wantCat)
		}
	}

	return "SABnzbd v" + payload.Version, nil
}

func addSABnzbd(ctx context.Context, client *http.Client, cfg ClientConfig, downloadURL, title string) error {
	u := fmt.Sprintf("%s/api?mode=addurl&output=json&apikey=%s&name=%s&nzbname=%s&cat=%s",
		cfg.URL, url.QueryEscape(cfg.APIKey), url.QueryEscape(downloadURL), url.QueryEscape(title), url.QueryEscape(cfg.Category))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("sabnzbd add HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Status bool   `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONRespBytes)).Decode(&payload); err != nil {
		return err
	}
	if !payload.Status {
		return fmt.Errorf("sabnzbd add failed: %s", payload.Error)
	}
	return nil
}

func mapSABnzbdQueueState(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "paused":
		return "paused"
	case "queued":
		return "queued"
	case "failed", "error":
		return "error"
	case "completed":
		return "completed"
	default:
		return "downloading"
	}
}

func mapSABnzbdHistoryState(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed":
		return "completed"
	case "failed", "error":
		return "error"
	case "paused":
		return "paused"
	default:
		// Post-processing stages (Verifying, Repairing, Extracting, Moving, Running, etc.)
		return "downloading"
	}
}

func queueSABnzbd(ctx context.Context, client *http.Client, cfg ClientConfig) ([]QueueItem, error) {
	catParam := ""
	if wantCat := strings.TrimSpace(cfg.Category); wantCat != "" && wantCat != "*" {
		catParam = "&cat=" + url.QueryEscape(wantCat)
	}

	// 1. Fetch active queue slots.
	queueURL := fmt.Sprintf("%s/api?mode=queue&output=json&apikey=%s%s", cfg.URL, url.QueryEscape(cfg.APIKey), catParam)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, queueURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("sabnzbd queue HTTP %d", resp.StatusCode)
	}

	var queuePayload struct {
		Error string `json:"error"`
		Queue struct {
			KBPerSec string `json:"kbpersec"`
			Slots    []struct {
				NzoID      string `json:"nzo_id"`
				Filename   string `json:"filename"`
				Status     string `json:"status"`
				Percentage string `json:"percentage"`
				MB         string `json:"mb"`
				Cat        string `json:"cat"`
			} `json:"slots"`
		} `json:"queue"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONRespBytes)).Decode(&queuePayload); err != nil {
		return nil, err
	}
	if queuePayload.Error != "" {
		return nil, errors.New(queuePayload.Error)
	}

	kbPerSec, _ := strconv.ParseFloat(strings.TrimSpace(queuePayload.Queue.KBPerSec), 64)
	out := make([]QueueItem, 0, len(queuePayload.Queue.Slots))
	seen := make(map[string]bool, len(queuePayload.Queue.Slots))

	for _, s := range queuePayload.Queue.Slots {
		if !categoryMatches(cfg.Category, s.Cat) {
			continue
		}
		if s.NzoID != "" {
			seen[s.NzoID] = true
		}
		pct, _ := strconv.ParseFloat(strings.TrimSpace(s.Percentage), 64)
		mb, _ := strconv.ParseFloat(strings.TrimSpace(s.MB), 64)
		status := mapSABnzbdQueueState(s.Status)
		var speedBytes int64
		if status == "downloading" && kbPerSec > 0 {
			speedBytes = int64(kbPerSec * 1024)
		}
		out = append(out, QueueItem{
			ID:          s.NzoID,
			ClientID:    cfg.ID,
			ClientName:  cfg.Name,
			ClientType:  cfg.ClientType,
			Title:       s.Filename,
			Status:      status,
			ProgressPct: pct,
			SizeBytes:   int64(mb * 1024 * 1024),
			SpeedBytes:  speedBytes,
			Category:    s.Cat,
		})
	}

	// 2. Fetch recent history slots (SABnzbd moves finished downloads out of mode=queue immediately).
	historyURL := fmt.Sprintf("%s/api?mode=history&output=json&apikey=%s&limit=%d%s",
		cfg.URL, url.QueryEscape(cfg.APIKey), sabHistoryLimit, catParam)
	histReq, err := http.NewRequestWithContext(ctx, http.MethodGet, historyURL, nil)
	if err != nil {
		return nil, err
	}
	histResp, err := client.Do(histReq)
	if err != nil {
		return nil, redact.Error(err)
	}
	defer func() { _ = histResp.Body.Close() }()
	if histResp.StatusCode >= 400 {
		return nil, fmt.Errorf("sabnzbd history HTTP %d", histResp.StatusCode)
	}

	var histPayload struct {
		Error   string `json:"error"`
		History struct {
			Slots []struct {
				NzoID     string `json:"nzo_id"`
				Name      string `json:"name"`
				NZBName   string `json:"nzb_name"`
				Category  string `json:"category"`
				Status    string `json:"status"`
				Bytes     int64  `json:"bytes"`
				Storage   string `json:"storage"`
				Path      string `json:"path"`
				Completed int64  `json:"completed"`
			} `json:"slots"`
		} `json:"history"`
	}
	if err := json.NewDecoder(io.LimitReader(histResp.Body, maxJSONRespBytes)).Decode(&histPayload); err != nil {
		return nil, err
	}
	if histPayload.Error != "" {
		return nil, errors.New(histPayload.Error)
	}

	for _, s := range histPayload.History.Slots {
		if s.NzoID != "" && seen[s.NzoID] {
			continue
		}
		if !categoryMatches(cfg.Category, s.Category) {
			continue
		}
		if s.NzoID != "" {
			seen[s.NzoID] = true
		}
		status := mapSABnzbdHistoryState(s.Status)
		title := strings.TrimSpace(s.Name)
		if title == "" {
			title = strings.TrimSuffix(strings.TrimSpace(s.NZBName), ".nzb")
		}
		savePath := strings.TrimSpace(s.Storage)
		if savePath == "" {
			savePath = strings.TrimSpace(s.Path)
		}
		var pct float64
		switch status {
		case "completed":
			pct = 100
		case "downloading":
			pct = 99
		}
		var addedAt *time.Time
		if s.Completed > 0 {
			tm := time.Unix(s.Completed, 0).UTC()
			addedAt = &tm
		}
		out = append(out, QueueItem{
			ID:          s.NzoID,
			ClientID:    cfg.ID,
			ClientName:  cfg.Name,
			ClientType:  cfg.ClientType,
			Title:       title,
			Status:      status,
			ProgressPct: pct,
			SizeBytes:   s.Bytes,
			SavePath:    savePath,
			Category:    s.Category,
			AddedAt:     addedAt,
		})
	}

	return out, nil
}

func deleteSABnzbdHistory(ctx context.Context, client *http.Client, cfg ClientConfig, nzoID string) error {
	u := fmt.Sprintf("%s/api?mode=history&name=delete&del_files=1&value=%s&output=json&apikey=%s",
		cfg.URL, url.QueryEscape(strings.TrimSpace(nzoID)), url.QueryEscape(cfg.APIKey))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("sabnzbd history delete HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Status bool   `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONRespBytes)).Decode(&payload); err != nil {
		return err
	}
	if !payload.Status {
		if payload.Error != "" {
			return fmt.Errorf("sabnzbd history delete failed: %s", payload.Error)
		}
		return errors.New("sabnzbd history delete returned status=false")
	}
	return nil
}

// --- NZBGet JSON-RPC API ---

func callNZBGet(ctx context.Context, client *http.Client, cfg ClientConfig, method string, params []any, result any) error {
	rpcBody, _ := json.Marshal(map[string]any{
		"version": "1.1",
		"method":  method,
		"params":  params,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL+"/jsonrpc", bytes.NewReader(rpcBody))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.Username != "" {
		req.SetBasicAuth(cfg.Username, cfg.Password)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("nzbget unreachable: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return fmt.Errorf("nzbget HTTP %d", resp.StatusCode)
	}
	var envelope struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONRespBytes)).Decode(&envelope); err != nil {
		return err
	}
	if envelope.Error != nil {
		return errors.New(envelope.Error.Message)
	}
	if result != nil {
		return json.Unmarshal(envelope.Result, result)
	}
	return nil
}

func testNZBGet(ctx context.Context, client *http.Client, cfg ClientConfig) (string, error) {
	var ver string
	if err := callNZBGet(ctx, client, cfg, "version", []any{}, &ver); err != nil {
		return "", err
	}
	return "NZBGet v" + ver, nil
}

func addNZBGet(ctx context.Context, client *http.Client, cfg ClientConfig, downloadURL, title string) error {
	// append(NZBFilename, Content/URL, Category, Priority, AddToTop, AddPaused, DupeKey, DupeScore, DupeMode)
	return callNZBGet(ctx, client, cfg, "append", []any{title + ".nzb", downloadURL, cfg.Category, 0, false, false, "", 0, "SCORE"}, nil)
}

func mapNZBGetQueueState(status string) string {
	switch strings.ToUpper(strings.TrimSpace(status)) {
	case "PAUSED":
		return "paused"
	case "QUEUED":
		return "queued"
	default:
		return "downloading"
	}
}

func mapNZBGetHistoryState(status string) (mapped string, skip bool) {
	up := strings.ToUpper(strings.TrimSpace(status))
	switch {
	case strings.HasPrefix(up, "DELETED"):
		return "", true
	case strings.HasPrefix(up, "SUCCESS"):
		return "completed", false
	case strings.HasPrefix(up, "FAILURE"), strings.HasPrefix(up, "WARNING"):
		return "error", false
	default:
		return "downloading", false
	}
}

func nzbgetSizeBytes(sizeHi, sizeLo uint32, sizeMB int64) int64 {
	if sizeHi > 0 || sizeLo > 0 {
		return (int64(sizeHi) << 32) | int64(sizeLo)
	}
	return sizeMB * 1024 * 1024
}

func queueNZBGet(ctx context.Context, client *http.Client, cfg ClientConfig) ([]QueueItem, error) {
	var groups []struct {
		NZBID         int    `json:"NZBID"`
		NZBName       string `json:"NZBName"`
		Category      string `json:"Category"`
		Status        string `json:"Status"`
		FileSizeMB    int64  `json:"FileSizeMB"`
		FileSizeLo    uint32 `json:"FileSizeLo"`
		FileSizeHi    uint32 `json:"FileSizeHi"`
		RemainingSize int64  `json:"RemainingSizeMB"`
		DestDir       string `json:"DestDir"`
		FinalDir      string `json:"FinalDir"`
	}
	if err := callNZBGet(ctx, client, cfg, "listgroups", []any{}, &groups); err != nil {
		return nil, err
	}

	out := make([]QueueItem, 0, len(groups))
	seen := make(map[string]bool, len(groups))
	for _, g := range groups {
		if !categoryMatches(cfg.Category, g.Category) {
			continue
		}
		id := strconv.Itoa(g.NZBID)
		seen[id] = true
		var pct float64
		if g.FileSizeMB > 0 {
			pct = float64(g.FileSizeMB-g.RemainingSize) / float64(g.FileSizeMB) * 100
		}
		savePath := strings.TrimSpace(g.FinalDir)
		if savePath == "" {
			savePath = strings.TrimSpace(g.DestDir)
		}
		out = append(out, QueueItem{
			ID:          id,
			ClientID:    cfg.ID,
			ClientName:  cfg.Name,
			ClientType:  cfg.ClientType,
			Title:       g.NZBName,
			Status:      mapNZBGetQueueState(g.Status),
			ProgressPct: pct,
			SizeBytes:   nzbgetSizeBytes(g.FileSizeHi, g.FileSizeLo, g.FileSizeMB),
			SavePath:    savePath,
			Category:    g.Category,
		})
	}

	var hist []struct {
		NZBID       int    `json:"NZBID"`
		Name        string `json:"Name"`
		Category    string `json:"Category"`
		Kind        string `json:"Kind"`
		Status      string `json:"Status"`
		FileSizeMB  int64  `json:"FileSizeMB"`
		FileSizeLo  uint32 `json:"FileSizeLo"`
		FileSizeHi  uint32 `json:"FileSizeHi"`
		DestDir     string `json:"DestDir"`
		FinalDir    string `json:"FinalDir"`
		HistoryTime int64  `json:"HistoryTime"`
	}
	if err := callNZBGet(ctx, client, cfg, "history", []any{false}, &hist); err != nil {
		return nil, err
	}

	addedHist := 0
	for _, h := range hist {
		if addedHist >= nzbgetHistoryLimit {
			break
		}
		if h.Kind != "" && !strings.EqualFold(h.Kind, "NZB") {
			continue
		}
		id := strconv.Itoa(h.NZBID)
		if seen[id] {
			continue
		}
		if !categoryMatches(cfg.Category, h.Category) {
			continue
		}
		status, skip := mapNZBGetHistoryState(h.Status)
		if skip {
			continue
		}
		seen[id] = true
		addedHist++

		savePath := strings.TrimSpace(h.FinalDir)
		if savePath == "" {
			savePath = strings.TrimSpace(h.DestDir)
		}
		var pct float64
		switch status {
		case "completed":
			pct = 100
		case "downloading":
			pct = 99
		}
		var addedAt *time.Time
		if h.HistoryTime > 0 {
			tm := time.Unix(h.HistoryTime, 0).UTC()
			addedAt = &tm
		}
		out = append(out, QueueItem{
			ID:          id,
			ClientID:    cfg.ID,
			ClientName:  cfg.Name,
			ClientType:  cfg.ClientType,
			Title:       h.Name,
			Status:      status,
			ProgressPct: pct,
			SizeBytes:   nzbgetSizeBytes(h.FileSizeHi, h.FileSizeLo, h.FileSizeMB),
			SavePath:    savePath,
			Category:    h.Category,
			AddedAt:     addedAt,
		})
	}

	return out, nil
}

func deleteNZBGetHistory(ctx context.Context, client *http.Client, cfg ClientConfig, nzbID int) error {
	var ok bool
	if err := callNZBGet(ctx, client, cfg, "editqueue", []any{"HistoryFinalDelete", 0, "", []int{nzbID}}, &ok); err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("nzbget HistoryFinalDelete returned false for NZBID %d", nzbID)
	}
	return nil
}

// --- aMule (amuleapi v1) ---

func queueAMule(ctx context.Context, sess *amule.Session, cfg ClientConfig) ([]QueueItem, error) {
	cats, err := sess.ListCategories(ctx)
	if err != nil {
		return nil, err
	}
	catByIndex := make(map[uint32]amule.Category, len(cats))
	for _, c := range cats {
		catByIndex[c.Index] = c
	}

	var catIdxPtr *uint32
	targetCat := strings.TrimSpace(cfg.Category)
	if strings.EqualFold(targetCat, "default") {
		idx := uint32(0)
		catIdxPtr = &idx
	} else if targetCat != "" {
		found := false
		for _, c := range cats {
			if strings.EqualFold(strings.TrimSpace(c.Name), targetCat) {
				idx := c.Index
				catIdxPtr = &idx
				found = true
				break
			}
		}
		if !found {
			// Never create categories during read-only queue polling.
			return []QueueItem{}, nil
		}
	}

	dls, err := sess.ListDownloads(ctx, "all", catIdxPtr)
	if err != nil {
		return nil, err
	}

	out := make([]QueueItem, 0, len(dls))
	for _, d := range dls {
		hash := strings.ToLower(strings.TrimSpace(d.Hash))
		cat := catByIndex[d.CategoryIndex]

		var status, errMsg string
		switch strings.ToLower(strings.TrimSpace(d.Status)) {
		case "completed":
			status = "completed"
		case "paused", "stopped":
			status = "paused"
		case "erroneous", "insufficient_disk":
			status = "error"
			errMsg = fmt.Sprintf("aMule reported status %s", d.Status)
		default:
			// Active and waiting transfers map to "downloading" so QueueWatcher
			// naturally tracks progress and flags 0-speed waiting items as stalled.
			status = "downloading"
		}

		savePath := strings.TrimSpace(cat.SavePath)
		if status == "completed" {
			detail, dErr := sess.GetDownload(ctx, hash)
			if dErr != nil {
				// Do not guess the completed file path when detail lookup fails: leave this
				// item unresolved until the next poll so import, protected-library validation,
				// and deletion cannot act on a wrong file, without failing the rest of the queue.
				status = "downloading"
				savePath = ""
			} else {
				dir := savePath
				if detail != nil && strings.TrimSpace(detail.Directory) != "" {
					dir = strings.TrimSpace(detail.Directory)
				}
				if dir != "" && strings.TrimSpace(d.Name) != "" {
					savePath = filepath.Join(dir, d.Name)
				}
			}
		}

		var addedAt *time.Time
		if d.LastReceivedAt != nil && *d.LastReceivedAt > 0 {
			tm := time.Unix(*d.LastReceivedAt, 0).UTC()
			addedAt = &tm
		}

		out = append(out, QueueItem{
			ID:           hash,
			ClientID:     cfg.ID,
			ClientName:   cfg.Name,
			ClientType:   cfg.ClientType,
			Title:        d.Name,
			Status:       status,
			ProgressPct:  d.Progress.Percent,
			SizeBytes:    d.SizeBytes,
			SpeedBytes:   d.SpeedBytesPerSecond,
			SavePath:     savePath,
			Category:     cat.Name,
			ErrorMessage: errMsg,
			AddedAt:      addedAt,
		})
	}
	return out, nil
}
