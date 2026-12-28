package downloader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/foux/guttarr/internal/redact"
)

// ClientConfig represents a configured download client.
type ClientConfig struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	ClientType string    `json:"client_type"` // qbittorrent | sabnzbd | nzbget
	URL        string    `json:"url"`
	Username   string    `json:"username"`
	Password   string    `json:"password,omitempty"`
	APIKey     string    `json:"api_key,omitempty"`
	HasSecret  bool      `json:"has_secret"`
	Category   string    `json:"category"`
	Priority   int       `json:"priority"`
	Enabled    bool      `json:"enabled"`
	CreatedAt  time.Time `json:"created_at"`
}

// QueueItem represents a single active or completed download across any client.
type QueueItem struct {
	ID          string  `json:"id"`
	ClientID    string  `json:"client_id"`
	ClientName  string  `json:"client_name"`
	ClientType  string  `json:"client_type"`
	Title       string  `json:"title"`
	Status      string  `json:"status"` // downloading | paused | completed | queued | error
	ProgressPct float64 `json:"progress_pct"`
	SizeBytes   int64   `json:"size_bytes"`
	SpeedBytes  int64   `json:"speed_bytes"`
	SavePath    string     `json:"save_path,omitempty"`
	Category    string     `json:"category"`
	AddedAt     *time.Time `json:"added_at,omitempty"`
}

// Protocol returns "torrent" or "usenet" for a download client type.
func ProtocolForType(clientType string) string {
	if clientType == "qbittorrent" {
		return "torrent"
	}
	return "usenet"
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
	body, _ := io.ReadAll(resp.Body)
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
	ver, _ := io.ReadAll(resp.Body)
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
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 || strings.Contains(strings.ToLower(string(respBody)), "fails") {
		return resp.StatusCode, fmt.Errorf("qbittorrent add failed: HTTP %d %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return resp.StatusCode, nil
}

func fetchTorrentOrMagnet(ctx context.Context, base *http.Client, rawURL string) (torrentBytes []byte, magnetURI string, err error) {
	noMagnetClient := *base
	noMagnetClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if strings.HasPrefix(strings.ToLower(req.URL.Scheme), "magnet") {
			return http.ErrUseLastResponse
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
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
	}
	if resp.StatusCode >= 400 {
		return nil, "", fmt.Errorf("indexer download returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", err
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
	respBody, _ := io.ReadAll(resp.Body)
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
	if err := json.NewDecoder(resp.Body).Decode(&torrents); err != nil {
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

// --- SABnzbd JSON API ---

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
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	if payload.Error != "" {
		return "", errors.New(payload.Error)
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
	var payload struct {
		Status bool   `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return err
	}
	if !payload.Status {
		return fmt.Errorf("sabnzbd add failed: %s", payload.Error)
	}
	return nil
}

func queueSABnzbd(ctx context.Context, client *http.Client, cfg ClientConfig) ([]QueueItem, error) {
	u := fmt.Sprintf("%s/api?mode=queue&output=json&apikey=%s&cat=%s", cfg.URL, url.QueryEscape(cfg.APIKey), url.QueryEscape(cfg.Category))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()

	var payload struct {
		Queue struct {
			Slots []struct {
				NzoID      string `json:"nzo_id"`
				Filename   string `json:"filename"`
				Status     string `json:"status"`
				Percentage string `json:"percentage"`
				MB         string `json:"mb"`
				Cat        string `json:"cat"`
			} `json:"slots"`
		} `json:"queue"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, err
	}

	out := make([]QueueItem, 0, len(payload.Queue.Slots))
	for _, s := range payload.Queue.Slots {
		if cfg.Category != "" && s.Cat != "" && !strings.EqualFold(s.Cat, cfg.Category) {
			continue
		}
		pct, _ := strconv.ParseFloat(s.Percentage, 64)
		mb, _ := strconv.ParseFloat(s.MB, 64)
		out = append(out, QueueItem{
			ID:          s.NzoID,
			ClientID:    cfg.ID,
			ClientName:  cfg.Name,
			ClientType:  cfg.ClientType,
			Title:       s.Filename,
			Status:      strings.ToLower(s.Status),
			ProgressPct: pct,
			SizeBytes:   int64(mb * 1024 * 1024),
			Category:    s.Cat,
		})
	}
	return out, nil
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
	if err := json.NewDecoder(resp.Body).Decode(&envelope); err != nil {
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

func queueNZBGet(ctx context.Context, client *http.Client, cfg ClientConfig) ([]QueueItem, error) {
	var groups []struct {
		NZBID          int    `json:"NZBID"`
		NZBName        string `json:"NZBName"`
		Category       string `json:"Category"`
		Status         string `json:"Status"`
		FileSizeMB     int64  `json:"FileSizeMB"`
		RemainingSize  int64  `json:"RemainingSizeMB"`
		DestDir        string `json:"DestDir"`
	}
	if err := callNZBGet(ctx, client, cfg, "listgroups", []any{}, &groups); err != nil {
		return nil, err
	}
	out := make([]QueueItem, 0, len(groups))
	for _, g := range groups {
		if cfg.Category != "" && !strings.EqualFold(g.Category, cfg.Category) {
			continue
		}
		var pct float64
		if g.FileSizeMB > 0 {
			pct = float64(g.FileSizeMB-g.RemainingSize) / float64(g.FileSizeMB) * 100
		}
		out = append(out, QueueItem{
			ID:          strconv.Itoa(g.NZBID),
			ClientID:    cfg.ID,
			ClientName:  cfg.Name,
			ClientType:  cfg.ClientType,
			Title:       g.NZBName,
			Status:      strings.ToLower(g.Status),
			ProgressPct: pct,
			SizeBytes:   g.FileSizeMB * 1024 * 1024,
			SavePath:    g.DestDir,
			Category:    g.Category,
		})
	}
	return out, nil
}
