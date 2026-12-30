package metadata

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/guttarr/guttarr/internal/secretbox"
)

var (
	ErrProviderNotFound    = errors.New("metadata provider not found")
	ErrProviderDisabled    = errors.New("metadata provider is disabled")
	ErrSeriesNotFound      = errors.New("series not found on metadata provider")
	ErrIssueDetailNotFound = errors.New("issue metadata detail not supported by provider")
)

const userAgent = "Guttarr/0.2 (+https://github.com/guttarr/guttarr)"

// ProviderConfig holds persisted settings for a metadata provider.
type ProviderConfig struct {
	ID                 string    `json:"id"`
	DisplayName        string    `json:"display_name"`
	Enabled            bool      `json:"enabled"`
	BaseURL            string    `json:"base_url"`
	APIKey             string    `json:"api_key,omitempty"`
	HasAPIKey          bool      `json:"has_api_key"`
	RateLimitRPM       int       `json:"rate_limit_rpm"`
	DefaultLanguageISO string    `json:"default_language_iso"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// SeriesSearchResult represents a single search match returned by a provider.
type SeriesSearchResult struct {
	Provider    string `json:"provider"`
	ExternalID  string `json:"external_id"`
	ExternalURL string `json:"external_url"`
	Title       string `json:"title"`
	Publisher   string `json:"publisher"`
	StartYear   int    `json:"start_year"`
	IssueCount  int    `json:"issue_count"`
	Synopsis    string `json:"synopsis"`
	CoverURL    string `json:"cover_url"`
	MediaType   string `json:"media_type"`
}

// IssueMetadata represents a single volume/issue/special returned by a provider.
type IssueMetadata struct {
	ExternalID      string  `json:"external_id"`
	ExternalURL     string  `json:"external_url"`
	Number          string  `json:"number"`
	SortOrder       float64 `json:"sort_order"`
	IssueType       string  `json:"issue_type"`
	Title           string  `json:"title"`
	Summary         string  `json:"summary"`
	ReleaseDate     string  `json:"release_date"`
	ISBN            string  `json:"isbn"`
	Writers         string  `json:"writers"`
	Artists         string  `json:"artists"`
	Inkers          string  `json:"inkers"`
	Colorists       string  `json:"colorists"`
	Letterers       string  `json:"letterers"`
	CoverArtists    string  `json:"cover_artists"`
	Editors         string  `json:"editors"`
	Translators     string  `json:"translators"`
	Imprint         string  `json:"imprint"`
	Genres          string  `json:"genres"`
	Tags            string  `json:"tags"`
	AgeRating       string  `json:"age_rating"`
	Characters      string  `json:"characters"`
	Teams           string  `json:"teams"`
	Locations       string  `json:"locations"`
	StoryArc        string  `json:"story_arc"`
	StoryArcNumber  string  `json:"story_arc_number"`
	CommunityRating float64 `json:"community_rating"`
	CoverURL        string  `json:"cover_url"`
}

// SeriesDetails contains full series metadata and its list of issues.
type SeriesDetails struct {
	Provider        string          `json:"provider"`
	ExternalID      string          `json:"external_id"`
	ExternalURL     string          `json:"external_url"`
	Title           string          `json:"title"`
	Publisher       string          `json:"publisher"`
	Imprint         string          `json:"imprint"`
	Status          string          `json:"status"`
	StartYear       int             `json:"start_year"`
	Synopsis        string          `json:"synopsis"`
	CoverURL        string          `json:"cover_url"`
	MediaType       string          `json:"media_type"`
	LanguageISO     string          `json:"language_iso"`
	Genres          string          `json:"genres"`
	Tags            string          `json:"tags"`
	AgeRating       string          `json:"age_rating"`
	SeriesGroup     string          `json:"series_group"`
	CommunityRating float64         `json:"community_rating"`
	Issues          []IssueMetadata `json:"issues"`
}

// TestResult reports provider connectivity test results.
type TestResult struct {
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms"`
	Message   string `json:"message"`
}

// Provider is the extensible interface implemented by each metadata source.
type Provider interface {
	ID() string
	DisplayName() string
	SearchSeries(ctx context.Context, cfg ProviderConfig, query string) ([]SeriesSearchResult, error)
	GetSeries(ctx context.Context, cfg ProviderConfig, externalID string) (*SeriesDetails, error)
	TestConnection(ctx context.Context, cfg ProviderConfig) (*TestResult, error)
}

// IssueDetailProvider is an optional interface implemented by providers that expose
// richer per-issue metadata on a dedicated endpoint (e.g., Comic Vine /issue/4000-<id>/).
type IssueDetailProvider interface {
	GetIssue(ctx context.Context, cfg ProviderConfig, externalID string) (*IssueMetadata, error)
}

// Manager coordinates registered metadata providers and their SQLite configurations.
type Manager struct {
	db        *sql.DB
	providers map[string]Provider
	limiter   *RateLimiter
	secrets   *secretbox.Box
}

// SetSecretBox configures AES-256-GCM encryption at rest for provider API keys.
func (m *Manager) SetSecretBox(box *secretbox.Box) {
	m.secrets = box
}

// NewManager creates a Manager pre-populated with Bedetheque and Comic Vine providers.
func NewManager(db *sql.DB, httpClient *http.Client) *Manager {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	m := &Manager{
		db:        db,
		providers: make(map[string]Provider),
		limiter:   NewRateLimiter(3),
	}
	m.Register(NewBedethequeProvider(httpClient))
	m.Register(NewComicVineProvider(httpClient))
	return m
}

// SetRateLimiter overrides the rate limiter (pass nil to disable pacing in tests).
func (m *Manager) SetRateLimiter(rl *RateLimiter) {
	m.limiter = rl
}

func (m *Manager) waitForProvider(ctx context.Context, cfg ProviderConfig) error {
	if m.limiter == nil {
		return nil
	}
	return m.limiter.Wait(ctx, cfg.ID, cfg.RateLimitRPM)
}

func (m *Manager) handleProviderError(providerID string, err error) {
	if err == nil || m.limiter == nil {
		return
	}
	var rle *RateLimitError
	if errors.As(err, &rle) {
		wait := rle.RetryAfter
		if wait <= 0 {
			wait = 60 * time.Second
		}
		m.limiter.SetCooldown(providerID, wait)
	}
}

// Register adds or replaces a provider implementation in the registry.
func (m *Manager) Register(p Provider) {
	m.providers[p.ID()] = p
}

// ListConfigs returns all persisted provider configurations with secrets stripped.
func (m *Manager) ListConfigs(ctx context.Context) ([]ProviderConfig, error) {
	rows, err := m.db.QueryContext(ctx, `
		SELECT id, display_name, enabled, base_url, api_key, rate_limit_rpm, default_language_iso, updated_at
		FROM metadata_providers
		ORDER BY id ASC`)
	if err != nil {
		return nil, fmt.Errorf("list metadata providers: %w", err)
	}
	defer func() { _ = rows.Close() }()

	configs := make([]ProviderConfig, 0)
	for rows.Next() {
		var cfg ProviderConfig
		var enabled int
		if err := rows.Scan(&cfg.ID, &cfg.DisplayName, &enabled, &cfg.BaseURL, &cfg.APIKey, &cfg.RateLimitRPM, &cfg.DefaultLanguageISO, &cfg.UpdatedAt); err != nil {
			return nil, err
		}
		cfg.Enabled = enabled == 1
		cfg.HasAPIKey = cfg.APIKey != ""
		cfg.APIKey = ""
		configs = append(configs, cfg)
	}
	return configs, rows.Err()
}

// GetConfig returns a single provider config including its stored API key for internal use.
func (m *Manager) GetConfig(ctx context.Context, id string) (*ProviderConfig, error) {
	var cfg ProviderConfig
	var enabled int
	err := m.db.QueryRowContext(ctx, `
		SELECT id, display_name, enabled, base_url, api_key, rate_limit_rpm, default_language_iso, updated_at
		FROM metadata_providers WHERE id = ?`, id,
	).Scan(&cfg.ID, &cfg.DisplayName, &enabled, &cfg.BaseURL, &cfg.APIKey, &cfg.RateLimitRPM, &cfg.DefaultLanguageISO, &cfg.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrProviderNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get provider config: %w", err)
	}
	cfg.Enabled = enabled == 1
	if cfg.APIKey != "" {
		dec, decErr := m.secrets.Decrypt(cfg.APIKey)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt provider api key: %w", decErr)
		}
		cfg.APIKey = dec
	}
	cfg.HasAPIKey = cfg.APIKey != ""
	return &cfg, nil
}

// UpdateConfig updates settings for a provider, preserving the existing API key if blank.
func (m *Manager) UpdateConfig(ctx context.Context, id string, enabled bool, baseURL, apiKey string, rateLimitRPM int, defaultLanguageISO ...string) (*ProviderConfig, error) {
	existing, err := m.GetConfig(ctx, id)
	if err != nil {
		return nil, err
	}

	if strings.TrimSpace(baseURL) == "" {
		baseURL = existing.BaseURL
	}
	if apiKey == "" {
		apiKey = existing.APIKey
	}
	if rateLimitRPM <= 0 {
		rateLimitRPM = existing.RateLimitRPM
	}
	langISO := existing.DefaultLanguageISO
	if len(defaultLanguageISO) > 0 {
		if trimmed := NormalizeLanguageISO(defaultLanguageISO[0]); trimmed != "" {
			langISO = trimmed
		} else if strings.TrimSpace(defaultLanguageISO[0]) == "" {
			// Preserve existing unless explicitly cleared via another mechanism; allow setting valid ISO.
			langISO = existing.DefaultLanguageISO
		}
	}

	enabledInt := 0
	if enabled {
		enabledInt = 1
	}

	encAPIKey, encErr := m.secrets.Encrypt(strings.TrimSpace(apiKey))
	if encErr != nil {
		return nil, fmt.Errorf("encrypt provider api key: %w", encErr)
	}

	now := time.Now().UTC()
	_, err = m.db.ExecContext(ctx, `
		UPDATE metadata_providers
		SET enabled = ?, base_url = ?, api_key = ?, rate_limit_rpm = ?, default_language_iso = ?, updated_at = ?
		WHERE id = ?`,
		enabledInt, strings.TrimRight(strings.TrimSpace(baseURL), "/"), encAPIKey, rateLimitRPM, langISO, now, id,
	)
	if err != nil {
		return nil, fmt.Errorf("update provider config: %w", err)
	}

	updated, err := m.GetConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	updated.APIKey = ""
	return updated, nil
}

// TestProvider tests connectivity for a single provider ID.
func (m *Manager) TestProvider(ctx context.Context, id string) (*TestResult, error) {
	p, ok := m.providers[id]
	if !ok {
		return nil, ErrProviderNotFound
	}
	cfg, err := m.GetConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	return p.TestConnection(ctx, *cfg)
}

// Search searches either a specific provider or all enabled providers.
func (m *Manager) Search(ctx context.Context, query, providerID string) ([]SeriesSearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return []SeriesSearchResult{}, nil
	}

	if providerID != "" && providerID != "all" {
		p, ok := m.providers[providerID]
		if !ok {
			return nil, ErrProviderNotFound
		}
		cfg, err := m.GetConfig(ctx, providerID)
		if err != nil {
			return nil, err
		}
		if !cfg.Enabled {
			return nil, ErrProviderDisabled
		}
		if err := m.waitForProvider(ctx, *cfg); err != nil {
			return nil, err
		}
		res, err := p.SearchSeries(ctx, *cfg, query)
		m.handleProviderError(providerID, err)
		return res, err
	}

	configs, err := m.ListConfigs(ctx)
	if err != nil {
		return nil, err
	}

	results := make([]SeriesSearchResult, 0)
	var firstErr error
	for _, c := range configs {
		if !c.Enabled {
			continue
		}
		p, ok := m.providers[c.ID]
		if !ok {
			continue
		}
		fullCfg, err := m.GetConfig(ctx, c.ID)
		if err != nil {
			continue
		}
		if err := m.waitForProvider(ctx, *fullCfg); err != nil {
			return nil, err
		}
		res, err := p.SearchSeries(ctx, *fullCfg, query)
		if err != nil {
			m.handleProviderError(c.ID, err)
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		results = append(results, res...)
	}

	if len(results) == 0 && firstErr != nil {
		return nil, firstErr
	}
	return results, nil
}

// GetSeries fetches full series details and issues from a specific provider.
func (m *Manager) GetSeries(ctx context.Context, providerID, externalID string) (*SeriesDetails, error) {
	p, ok := m.providers[providerID]
	if !ok {
		return nil, ErrProviderNotFound
	}
	cfg, err := m.GetConfig(ctx, providerID)
	if err != nil {
		return nil, err
	}
	if err := m.waitForProvider(ctx, *cfg); err != nil {
		return nil, err
	}
	res, err := p.GetSeries(ctx, *cfg, externalID)
	m.handleProviderError(providerID, err)
	return res, err
}

// GetIssue fetches detailed per-issue metadata when the provider supports IssueDetailProvider.
func (m *Manager) GetIssue(ctx context.Context, providerID, externalID string) (*IssueMetadata, error) {
	p, ok := m.providers[providerID]
	if !ok {
		return nil, ErrProviderNotFound
	}
	idp, ok := p.(IssueDetailProvider)
	if !ok {
		return nil, ErrIssueDetailNotFound
	}
	cfg, err := m.GetConfig(ctx, providerID)
	if err != nil {
		return nil, err
	}
	if err := m.waitForProvider(ctx, *cfg); err != nil {
		return nil, err
	}
	res, err := idp.GetIssue(ctx, *cfg, externalID)
	m.handleProviderError(providerID, err)
	return res, err
}

// SupportsIssueDetail reports whether the given provider implements per-issue enrichment.
func (m *Manager) SupportsIssueDetail(providerID string) bool {
	p, ok := m.providers[providerID]
	if !ok {
		return false
	}
	_, ok = p.(IssueDetailProvider)
	return ok
}

func parseSortOrder(numStr string, fallback int) float64 {
	cleaned := strings.TrimSpace(numStr)
	cleaned = strings.TrimLeft(cleaned, "#TtVv")
	if v, err := strconv.ParseFloat(cleaned, 64); err == nil {
		return v
	}
	// Extract leading digits if mixed (e.g. "1a", "HS2").
	var digits strings.Builder
	for _, r := range cleaned {
		if (r >= '0' && r <= '9') || r == '.' {
			digits.WriteRune(r)
		} else if digits.Len() > 0 {
			break
		}
	}
	if digits.Len() > 0 {
		if v, err := strconv.ParseFloat(digits.String(), 64); err == nil {
			return v
		}
	}
	return float64(fallback)
}

func sortIssues(issues []IssueMetadata) {
	sort.SliceStable(issues, func(i, j int) bool {
		if issues[i].IssueType != issues[j].IssueType {
			return issueTypeRank(issues[i].IssueType) < issueTypeRank(issues[j].IssueType)
		}
		return issues[i].SortOrder < issues[j].SortOrder
	})
}

func issueTypeRank(t string) int {
	switch t {
	case "volume", "issue":
		return 0
	case "oneshot":
		return 1
	case "special":
		return 2
	case "omnibus":
		return 3
	default:
		return 4
	}
}
