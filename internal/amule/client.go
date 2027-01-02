package amule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/guttarr/guttarr/internal/redact"
)

const (
	maxRespBytes        = 15 << 20 // 15 MiB max JSON API response
	tokenRefreshMargin  = 60 * time.Second
	categoryPollRetries = 4
	categoryPollDelay   = 150 * time.Millisecond
)

// APIError represents a structured error response from amuleapi v1.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Code != "" && e.Message != "" {
		return fmt.Sprintf("amuleapi HTTP %d (%s): %s", e.StatusCode, e.Code, e.Message)
	}
	if e.Message != "" {
		return fmt.Sprintf("amuleapi HTTP %d: %s", e.StatusCode, e.Message)
	}
	return fmt.Sprintf("amuleapi HTTP %d", e.StatusCode)
}

// IsNotFound reports whether err is an amuleapi 404 / not_found error.
func IsNotFound(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == http.StatusNotFound || apiErr.Code == "not_found"
	}
	return false
}

// IsRateLimited reports whether err is an amuleapi 429 / rate_limited error.
func IsRateLimited(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == http.StatusTooManyRequests || apiErr.Code == "rate_limited"
	}
	return false
}

// SessionManager caches per-client JWT sessions keyed by (clientID, baseURL, password).
type SessionManager struct {
	httpClient *http.Client
	mu         sync.Mutex
	sessions   map[string]*Session
}

// NewSessionManager creates a SessionManager using the provided HTTP client (or a default timeout client).
func NewSessionManager(httpClient *http.Client) *SessionManager {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	return &SessionManager{
		httpClient: httpClient,
		sessions:   make(map[string]*Session),
	}
}

// Get returns a cached Session for clientID if its baseURL and password match, or creates a new one.
func (m *SessionManager) Get(clientID, baseURL, password string) *Session {
	cleanURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	fp := cleanURL + "|" + password
	m.mu.Lock()
	defer m.mu.Unlock()
	if s, ok := m.sessions[clientID]; ok && s.fingerprint == fp {
		return s
	}
	s := &Session{
		fingerprint: fp,
		baseURL:     cleanURL,
		password:    password,
		httpClient:  m.httpClient,
	}
	m.sessions[clientID] = s
	return s
}

// Invalidate drops any cached JWT session for clientID.
func (m *SessionManager) Invalidate(clientID string) {
	m.mu.Lock()
	delete(m.sessions, clientID)
	m.mu.Unlock()
}

type loginFlight struct {
	done  chan struct{}
	token string
	role  string
	err   error
}

// Session manages authenticated requests against a single amuleapi v1 instance.
type Session struct {
	fingerprint string
	baseURL     string
	password    string
	httpClient  *http.Client

	mu        sync.Mutex
	token     string
	role      string
	expiresAt time.Time
	inFlight  *loginFlight
}

// VersionResponse models GET /api/v1/version.
type VersionResponse struct {
	Service         string `json:"service"`
	APIVersion      string `json:"api_version"`
	AMuleAPIVersion string `json:"amuleapi_version"`
	DaemonVersion   string `json:"daemon_version"`
}

// StatusResponse models GET /api/v1/status.
type StatusResponse struct {
	ECConnected        bool `json:"ec_connected"`
	SearchAllSupported bool `json:"search_all_supported"`
	ED2K               struct {
		State      string `json:"state"`
		HighID     bool   `json:"high_id"`
		ServerName string `json:"server_name"`
	} `json:"ed2k"`
	Kad struct {
		State         string `json:"state"`
		FirewalledTCP *bool  `json:"firewalled_tcp"`
	} `json:"kad"`
}

// Category models an entry from GET /api/v1/categories.
type Category struct {
	Index    uint32 `json:"index"`
	Name     string `json:"name"`
	SavePath string `json:"save_path"`
}

// Download models an item from GET /api/v1/downloads.
type Download struct {
	Hash                string `json:"hash"`
	Name                string `json:"name"`
	ED2KLink            string `json:"ed2k_link"`
	SizeBytes           int64  `json:"size_bytes"`
	CompletedBytes      int64  `json:"completed_bytes"`
	SpeedBytesPerSecond int64  `json:"speed_bytes_per_second"`
	Status              string `json:"status"`
	CategoryIndex       uint32 `json:"category_index"`
	LastReceivedAt      *int64 `json:"last_received_at"`
	Sources             struct {
		Total        int `json:"total"`
		Unavailable  int `json:"unavailable"`
		Transferring int `json:"transferring"`
	} `json:"sources"`
	Progress struct {
		Percent float64 `json:"percent"`
	} `json:"progress"`
}

// DownloadDetail models GET /api/v1/downloads/{hash}.
type DownloadDetail struct {
	ECID      uint32 `json:"ecid"`
	Hash      string `json:"hash"`
	Name      string `json:"name"`
	Directory string `json:"directory"`
	Status    string `json:"status"`
}

// SharedDetail models GET /api/v1/shared/{hash}.
type SharedDetail struct {
	ECID       uint32 `json:"ecid"`
	Hash       string `json:"hash"`
	Name       string `json:"name"`
	Directory  string `json:"directory"`
	Incomplete bool   `json:"incomplete"`
}

// SearchRequest models the body of POST /api/v1/search.
type SearchRequest struct {
	Query          string `json:"query"`
	Type           string `json:"type"`
	FileType       string `json:"file_type,omitempty"`
	MinSourceCount int    `json:"min_source_count,omitempty"`
}

// SearchInfo models the response of POST /api/v1/search.
type SearchInfo struct {
	SearchID uint64 `json:"search_id"`
	State    string `json:"state"`
	Type     string `json:"type"`
}

// SearchResult models a hit in GET /api/v1/search/{id}/results.
type SearchResult struct {
	Hash      string `json:"hash"`
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	Sources   struct {
		Total    int `json:"total"`
		Complete int `json:"complete"`
	} `json:"sources"`
	Status            string `json:"status"`
	AlreadyDownloaded bool   `json:"already_downloaded"`
}

// SearchResultsResponse models GET /api/v1/search/{id}/results.
type SearchResultsResponse struct {
	SearchID uint64         `json:"search_id"`
	Query    string         `json:"query"`
	Results  []SearchResult `json:"results"`
	Progress struct {
		State   string `json:"state"`
		Type    string `json:"type"`
		Percent int    `json:"percent"`
	} `json:"progress"`
}

func readBounded(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxRespBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxRespBytes {
		return nil, errors.New("amuleapi response body exceeds maximum allowed size")
	}
	return data, nil
}

func parseAPIError(statusCode int, body []byte) *APIError {
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &env)
	return &APIError{
		StatusCode: statusCode,
		Code:       env.Error.Code,
		Message:    env.Error.Message,
	}
}

func (s *Session) clearToken(stale string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if stale == "" || s.token == stale {
		s.token = ""
		s.expiresAt = time.Time{}
	}
}

func (s *Session) doLogin(ctx context.Context) (token, role string, err error) {
	payload, err := json.Marshal(map[string]string{"password": s.password})
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.baseURL+"/api/v1/auth/login?include_token=true", bytes.NewReader(payload))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("amuleapi login unreachable: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := readBounded(resp.Body)
	if err != nil {
		return "", "", err
	}
	if resp.StatusCode >= 400 {
		return "", "", parseAPIError(resp.StatusCode, body)
	}

	var out struct {
		Token     string `json:"token"`
		Role      string `json:"role"`
		ExpiresAt int64  `json:"expires_at"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", "", fmt.Errorf("decode amuleapi login response: %w", err)
	}
	if strings.TrimSpace(out.Token) == "" {
		return "", "", errors.New("amuleapi login returned empty token")
	}

	var exp time.Time
	if out.ExpiresAt > 0 {
		exp = time.Unix(out.ExpiresAt, 0)
	}
	roleNorm := strings.ToLower(strings.TrimSpace(out.Role))
	s.mu.Lock()
	s.token = out.Token
	s.role = roleNorm
	s.expiresAt = exp
	s.mu.Unlock()

	return out.Token, roleNorm, nil
}

func (s *Session) loginCoalesced(ctx context.Context, useCached bool) (string, string, error) {
	s.mu.Lock()
	if useCached && s.token != "" && (s.expiresAt.IsZero() || !time.Now().After(s.expiresAt.Add(-tokenRefreshMargin))) {
		tok, role := s.token, s.role
		s.mu.Unlock()
		return tok, role, nil
	}
	if f := s.inFlight; f != nil {
		s.mu.Unlock()
		select {
		case <-f.done:
			return f.token, f.role, f.err
		case <-ctx.Done():
			return "", "", ctx.Err()
		}
	}
	if err := ctx.Err(); err != nil {
		s.mu.Unlock()
		return "", "", err
	}
	f := &loginFlight{done: make(chan struct{})}
	s.inFlight = f
	s.mu.Unlock()

	go func() {
		timeout := 20 * time.Second
		if s.httpClient != nil && s.httpClient.Timeout > 0 {
			timeout = s.httpClient.Timeout
		}
		loginCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()

		tok, role, err := s.doLogin(loginCtx)
		s.mu.Lock()
		f.token, f.role, f.err = tok, role, err
		if s.inFlight == f {
			s.inFlight = nil
		}
		s.mu.Unlock()
		close(f.done)
	}()

	select {
	case <-f.done:
		return f.token, f.role, f.err
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
}

func (s *Session) login(ctx context.Context) (token, role string, err error) {
	return s.loginCoalesced(ctx, false)
}

func (s *Session) ensureToken(ctx context.Context) (string, string, error) {
	return s.loginCoalesced(ctx, true)
}

func (s *Session) doJSON(ctx context.Context, method, path string, reqBody, out any) (int, []byte, error) {
	var bodyBytes []byte
	if reqBody != nil {
		var err error
		bodyBytes, err = json.Marshal(reqBody)
		if err != nil {
			return 0, nil, err
		}
	}

	for attempt := 0; attempt < 2; attempt++ {
		tok, _, err := s.ensureToken(ctx)
		if err != nil {
			return 0, nil, err
		}

		var reader io.Reader
		if bodyBytes != nil {
			reader = bytes.NewReader(bodyBytes)
		}
		req, err := http.NewRequestWithContext(ctx, method, s.baseURL+path, reader)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		if bodyBytes != nil {
			req.Header.Set("Content-Type", "application/json")
		}

		resp, err := s.httpClient.Do(req)
		if err != nil {
			return 0, nil, fmt.Errorf("amuleapi request failed: %w", redact.Error(err))
		}
		respBody, readErr := readBounded(resp.Body)
		_ = resp.Body.Close()
		if readErr != nil {
			return 0, nil, readErr
		}

		// Re-authenticate at most once on 401 to protect against login rate-limit lockouts.
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			s.clearToken(tok)
			continue
		}
		if resp.StatusCode >= 400 {
			return resp.StatusCode, respBody, parseAPIError(resp.StatusCode, respBody)
		}
		if out != nil && len(respBody) > 0 {
			if err := json.Unmarshal(respBody, out); err != nil {
				return resp.StatusCode, respBody, fmt.Errorf("decode amuleapi response: %w", err)
			}
		}
		return resp.StatusCode, respBody, nil
	}
	return 0, nil, errors.New("amuleapi authentication failed")
}

// Version fetches GET /api/v1/version.
func (s *Session) Version(ctx context.Context) (*VersionResponse, error) {
	var out VersionResponse
	if _, _, err := s.doJSON(ctx, http.MethodGet, "/api/v1/version", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Status fetches GET /api/v1/status.
func (s *Session) Status(ctx context.Context) (*StatusResponse, error) {
	var out StatusResponse
	if _, _, err := s.doJSON(ctx, http.MethodGet, "/api/v1/status", nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Test verifies admin authentication, version, and eD2k/Kad connection status.
func (s *Session) Test(ctx context.Context) (string, error) {
	_, role, err := s.login(ctx)
	if err != nil {
		return "", err
	}
	if role != "admin" {
		return "", fmt.Errorf("amuleapi requires an admin password (got role %q)", role)
	}
	ver, err := s.Version(ctx)
	if err != nil {
		return "", err
	}
	st, err := s.Status(ctx)
	if err != nil {
		return "", err
	}

	versionLabel := strings.TrimSpace(ver.DaemonVersion)
	if versionLabel == "" {
		versionLabel = strings.TrimSpace(ver.AMuleAPIVersion)
	}
	if versionLabel == "" {
		versionLabel = "unknown"
	}

	ed2kState := st.ED2K.State
	if ed2kState == "" {
		ed2kState = "unknown"
	}
	if ed2kState == "connected" {
		if st.ED2K.HighID {
			ed2kState = "connected (HighID)"
		} else {
			ed2kState = "connected (LowID)"
		}
	}
	kadState := st.Kad.State
	if kadState == "" {
		kadState = "unknown"
	}
	if !st.ECConnected {
		return fmt.Sprintf("aMule %s (EC disconnected)", versionLabel), nil
	}
	return fmt.Sprintf("aMule %s · eD2k: %s · Kad: %s", versionLabel, ed2kState, kadState), nil
}

// ListCategories fetches GET /api/v1/categories.
func (s *Session) ListCategories(ctx context.Context) ([]Category, error) {
	var out struct {
		Categories []Category `json:"categories"`
	}
	if _, _, err := s.doJSON(ctx, http.MethodGet, "/api/v1/categories?limit=2000", nil, &out); err != nil {
		return nil, err
	}
	return out.Categories, nil
}

// FindCategory looks up a category by name (case-insensitive). Empty or "default" returns category 0.
func (s *Session) FindCategory(ctx context.Context, name string) (*Category, error) {
	cats, err := s.ListCategories(ctx)
	if err != nil {
		return nil, err
	}
	target := strings.TrimSpace(name)
	if target == "" || strings.EqualFold(target, "default") {
		for i := range cats {
			if cats[i].Index == 0 {
				return &cats[i], nil
			}
		}
		return &Category{Index: 0, Name: "Default"}, nil
	}
	for i := range cats {
		if strings.EqualFold(strings.TrimSpace(cats[i].Name), target) {
			return &cats[i], nil
		}
	}
	return nil, nil
}

// EnsureCategory returns the named category, creating it (without save_path so aMule defaults to IncomingDir) if absent.
func (s *Session) EnsureCategory(ctx context.Context, name string) (*Category, error) {
	target := strings.TrimSpace(name)
	existing, err := s.FindCategory(ctx, target)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return existing, nil
	}

	if _, _, err := s.doJSON(ctx, http.MethodPost, "/api/v1/categories", map[string]string{"name": target}, nil); err != nil {
		return nil, err
	}
	for i := 0; i < categoryPollRetries; i++ {
		cat, findErr := s.FindCategory(ctx, target)
		if findErr != nil {
			return nil, findErr
		}
		if cat != nil {
			return cat, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(categoryPollDelay):
		}
	}
	return nil, fmt.Errorf("amule category %q was created but did not appear in /categories", target)
}

// AddLinks submits one or more ed2k:// or magnet: links to the given category index.
func (s *Session) AddLinks(ctx context.Context, links []string, categoryIndex uint32) error {
	if len(links) == 0 {
		return errors.New("at least one ed2k link is required")
	}
	var out struct {
		Results []struct {
			ID    string `json:"id"`
			OK    bool   `json:"ok"`
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		} `json:"results"`
	}
	reqBody := map[string]any{
		"links":          links,
		"category_index": categoryIndex,
	}
	if _, _, err := s.doJSON(ctx, http.MethodPost, "/api/v1/downloads", reqBody, &out); err != nil {
		return err
	}
	for _, res := range out.Results {
		if !res.OK {
			if res.Error != nil {
				return fmt.Errorf("amule rejected link (%s): %s", res.Error.Code, res.Error.Message)
			}
			return errors.New("amule rejected link")
		}
	}
	return nil
}

// ListDownloads fetches GET /api/v1/downloads with optional status and category_index filters.
// Requests up to 10000 entries and returns an error if amuleapi reports more total items than returned.
func (s *Session) ListDownloads(ctx context.Context, status string, categoryIndex *uint32) ([]Download, error) {
	q := url.Values{}
	q.Set("limit", "10000")
	if strings.TrimSpace(status) != "" {
		q.Set("status", strings.TrimSpace(status))
	}
	if categoryIndex != nil {
		q.Set("category_index", strconv.FormatUint(uint64(*categoryIndex), 10))
	}
	path := "/api/v1/downloads?" + q.Encode()
	var out struct {
		Downloads []Download `json:"downloads"`
		Total     int        `json:"total"`
	}
	if _, _, err := s.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Total > len(out.Downloads) {
		return nil, fmt.Errorf("amuleapi downloads response truncated: got %d of %d", len(out.Downloads), out.Total)
	}
	if out.Downloads == nil {
		return []Download{}, nil
	}
	return out.Downloads, nil
}

// GetDownload fetches GET /api/v1/downloads/{hash}.
func (s *Session) GetDownload(ctx context.Context, hash string) (*DownloadDetail, error) {
	var out DownloadDetail
	if _, _, err := s.doJSON(ctx, http.MethodGet, "/api/v1/downloads/"+url.PathEscape(strings.ToLower(strings.TrimSpace(hash))), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetShared fetches GET /api/v1/shared/{hash}.
func (s *Session) GetShared(ctx context.Context, hash string) (*SharedDetail, error) {
	var out SharedDetail
	if _, _, err := s.doJSON(ctx, http.MethodGet, "/api/v1/shared/"+url.PathEscape(strings.ToLower(strings.TrimSpace(hash))), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ClearCompleted acknowledges a completed download so it leaves the transfer queue while staying shared in Incoming.
// Treats 404 (already cleared) as success.
func (s *Session) ClearCompleted(ctx context.Context, hash string) error {
	cleanHash := strings.ToLower(strings.TrimSpace(hash))
	_, _, err := s.doJSON(ctx, http.MethodPost, "/api/v1/downloads_clear_completed", map[string]string{"hash": cleanHash}, nil)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// DeleteCompleted stops sharing and deletes a completed file from Incoming using confirmed_target preconditions.
// Treats 404 (already removed) as success.
func (s *Session) DeleteCompleted(ctx context.Context, hash string) error {
	cleanHash := strings.ToLower(strings.TrimSpace(hash))
	detail, err := s.GetDownload(ctx, cleanHash)
	if IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if detail.Status != "completed" {
		return fmt.Errorf("amule download %s is not completed (status=%s)", cleanHash, detail.Status)
	}
	ecid := detail.ECID
	name := detail.Name
	dir := detail.Directory
	if ecid == 0 || dir == "" {
		shared, sErr := s.GetShared(ctx, cleanHash)
		if sErr == nil && shared != nil {
			if ecid == 0 {
				ecid = shared.ECID
			}
			if name == "" {
				name = shared.Name
			}
			if dir == "" {
				dir = shared.Directory
			}
		}
	}
	if ecid == 0 {
		return fmt.Errorf("amule did not return an ecid for completed download %s", cleanHash)
	}
	body := map[string]any{
		"confirmed_target": map[string]any{
			"ecid":      ecid,
			"name":      name,
			"directory": dir,
			"status":    "completed",
		},
	}
	_, _, err = s.doJSON(ctx, http.MethodDelete, "/api/v1/downloads/"+url.PathEscape(cleanHash), body, nil)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// StartSearch launches a new eD2k/Kad search via POST /api/v1/search.
func (s *Session) StartSearch(ctx context.Context, req SearchRequest) (*SearchInfo, error) {
	var out SearchInfo
	if _, _, err := s.doJSON(ctx, http.MethodPost, "/api/v1/search", req, &out); err != nil {
		return nil, err
	}
	if out.SearchID == 0 {
		return nil, errors.New("amuleapi search returned invalid search_id 0")
	}
	return &out, nil
}

// GetSearchResults fetches GET /api/v1/search/{id}/results?limit=300.
func (s *Session) GetSearchResults(ctx context.Context, searchID uint64) (*SearchResultsResponse, error) {
	var out SearchResultsResponse
	path := fmt.Sprintf("/api/v1/search/%d/results?limit=300", searchID)
	if _, _, err := s.doJSON(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	if out.Results == nil {
		out.Results = []SearchResult{}
	}
	return &out, nil
}

// DeleteSearch frees a search slot in amuled's bounded search ring. Treats 404 as a no-op.
func (s *Session) DeleteSearch(ctx context.Context, searchID uint64) error {
	path := fmt.Sprintf("/api/v1/search/%d", searchID)
	_, _, err := s.doJSON(ctx, http.MethodDelete, path, nil, nil)
	if IsNotFound(err) {
		return nil
	}
	return err
}

// BuildED2KLink constructs a canonical ed2k://|file|...|/ link from search result metadata.
func BuildED2KLink(name string, sizeBytes int64, hash string) string {
	escaped := url.PathEscape(strings.TrimSpace(name))
	escaped = strings.ReplaceAll(escaped, "|", "%7C")
	return fmt.Sprintf("ed2k://|file|%s|%d|%s|/", escaped, sizeBytes, strings.ToUpper(strings.TrimSpace(hash)))
}
