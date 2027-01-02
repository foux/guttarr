package indexer

import (
	"context"
	"database/sql"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/guttarr/guttarr/internal/amule"
	"github.com/guttarr/guttarr/internal/netutil"
	"github.com/guttarr/guttarr/internal/redact"
	"github.com/guttarr/guttarr/internal/secretbox"
	"github.com/google/uuid"
)

const maxIndexerBodyBytes = 15 << 20 // 15 MiB max indexer response body

// ErrNotFound indicates an indexer record does not exist.
var ErrNotFound = errors.New("indexer not found")

// ProwlarrConfig holds connection settings for a Prowlarr instance.
type ProwlarrConfig struct {
	Enabled    bool      `json:"enabled"`
	URL        string    `json:"url"`
	APIKey     string    `json:"api_key,omitempty"`
	HasAPIKey  bool      `json:"has_api_key"`
	Categories string    `json:"categories"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// Indexer represents a Torznab or Newznab indexer (manual or synced from Prowlarr).
type Indexer struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Protocol   string    `json:"protocol"` // torznab | newznab
	URL        string    `json:"url"`
	APIKey     string    `json:"api_key,omitempty"`
	HasAPIKey  bool      `json:"has_api_key"`
	Categories string    `json:"categories"`
	Enabled    bool      `json:"enabled"`
	ProwlarrID int       `json:"prowlarr_id"`
	CreatedAt  time.Time `json:"created_at"`
}

// Release represents a downloadable candidate returned by Prowlarr or a Torznab/Newznab indexer.
type Release struct {
	GUID          string        `json:"guid"`
	Title         string        `json:"title"`
	Indexer       string        `json:"indexer"`
	Protocol      string        `json:"protocol"` // torrent | usenet
	DownloadURL   string        `json:"download_url"`
	InfoURL       string        `json:"info_url,omitempty"`
	SizeBytes     int64         `json:"size_bytes"`
	Seeders       int           `json:"seeders"`
	Peers         int           `json:"peers"`
	Grabs         int           `json:"grabs,omitempty"`
	IndexerFlags  []string      `json:"indexer_flags,omitempty"`
	PublishDate   string        `json:"publish_date"`
	MatchesTarget bool          `json:"matches_target"`
	MatchKind     string        `json:"match_kind,omitempty"` // exact | title | pack | ""
	MatchedQuery  string        `json:"matched_query,omitempty"`
	Parsed        ParsedRelease `json:"parsed"`
}

// SearchOptions configures single-query or smart parallel multi-query release search.
type SearchOptions struct {
	Query       string
	SeriesID    string
	IssueID     string
	IssueNumber string
	Smart       bool
	AutoSearch  bool
}

// SearchResult contains deduplicated ranked releases and the list of executed queries.
type SearchResult struct {
	Releases []Release     `json:"releases"`
	Queries  []SearchQuery `json:"queries"`
}

// Service manages Prowlarr integration, manual indexers, and release searches.
type Service struct {
	db                    *sql.DB
	client                *http.Client
	secrets               *secretbox.Box
	allowPrivateGetComics bool
	emuleSessions         *amule.SessionManager
	emuleSem              chan struct{}
	emulePollInterval     time.Duration
}

// SetAllowPrivateGetComicsForTest disables public-IP enforcement on GetComics requests in unit tests.
// Never call this in production code.
func (s *Service) SetAllowPrivateGetComicsForTest(allow bool) {
	s.allowPrivateGetComics = allow
}

// SetSecretBox configures AES-256-GCM encryption at rest for Prowlarr and indexer API keys.
func (s *Service) SetSecretBox(box *secretbox.Box) {
	s.secrets = box
}

// NewService constructs an indexer service.
func NewService(db *sql.DB, httpClient *http.Client) *Service {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 25 * time.Second}
	}
	return &Service{
		db:                db,
		client:            httpClient,
		emuleSessions:     amule.NewSessionManager(httpClient),
		emuleSem:          make(chan struct{}, maxEMuleConcurrent),
		emulePollInterval: time.Second,
	}
}

// GetProwlarrConfig returns the Prowlarr config (internal includes APIKey).
func (s *Service) GetProwlarrConfig(ctx context.Context, stripSecret bool) (*ProwlarrConfig, error) {
	var cfg ProwlarrConfig
	var enabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT enabled, url, api_key, categories, updated_at FROM prowlarr_config WHERE id = 1`,
	).Scan(&enabled, &cfg.URL, &cfg.APIKey, &cfg.Categories, &cfg.UpdatedAt)
	if err != nil {
		return nil, err
	}
	cfg.Enabled = enabled == 1
	if cfg.APIKey != "" {
		dec, decErr := s.secrets.Decrypt(cfg.APIKey)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt prowlarr api key: %w", decErr)
		}
		cfg.APIKey = dec
	}
	cfg.HasAPIKey = cfg.APIKey != ""
	if stripSecret {
		cfg.APIKey = ""
	}
	return &cfg, nil
}

// UpdateProwlarrConfig updates Prowlarr settings, keeping existing API key if blank.
func (s *Service) UpdateProwlarrConfig(ctx context.Context, enabled bool, rawURL, apiKey, categories string) (*ProwlarrConfig, error) {
	existing, err := s.GetProwlarrConfig(ctx, false)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(rawURL) == "" {
		rawURL = existing.URL
	}
	if strings.TrimSpace(rawURL) != "" {
		validatedURL, valErr := netutil.ValidateHTTPURL(rawURL)
		if valErr != nil {
			return nil, fmt.Errorf("prowlarr URL: %w", valErr)
		}
		rawURL = validatedURL
	}
	if apiKey == "" {
		apiKey = existing.APIKey
	}
	if strings.TrimSpace(categories) == "" {
		categories = "7030,7020"
	}

	encAPIKey, encErr := s.secrets.Encrypt(strings.TrimSpace(apiKey))
	if encErr != nil {
		return nil, fmt.Errorf("encrypt prowlarr api key: %w", encErr)
	}
	enInt := 0
	if enabled {
		enInt = 1
	}
	_, err = s.db.ExecContext(ctx, `
		UPDATE prowlarr_config
		SET enabled = ?, url = ?, api_key = ?, categories = ?, updated_at = ?
		WHERE id = 1`,
		enInt, strings.TrimRight(strings.TrimSpace(rawURL), "/"), encAPIKey,
		strings.TrimSpace(categories), time.Now().UTC(),
	)
	if err != nil {
		return nil, err
	}
	return s.GetProwlarrConfig(ctx, true)
}

// TestProwlarr verifies connectivity and API key against /api/v1/system/status.
func (s *Service) TestProwlarr(ctx context.Context) (string, error) {
	cfg, err := s.GetProwlarrConfig(ctx, false)
	if err != nil {
		return "", err
	}
	if cfg.URL == "" || cfg.APIKey == "" {
		return "", errors.New("prowlarr URL and API key are required")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.URL+"/api/v1/system/status", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-Api-Key", cfg.APIKey)

	resp, err := s.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("prowlarr unreachable: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("prowlarr returned HTTP %d", resp.StatusCode)
	}

	var status struct {
		Version string `json:"version"`
	}
	_ = json.NewDecoder(io.LimitReader(resp.Body, maxIndexerBodyBytes)).Decode(&status)
	if status.Version == "" {
		return "Connected", nil
	}
	return "Prowlarr v" + status.Version, nil
}

// SyncProwlarrIndexers pulls enabled indexers from Prowlarr into the local indexers table.
func (s *Service) SyncProwlarrIndexers(ctx context.Context) (int, error) {
	cfg, err := s.GetProwlarrConfig(ctx, false)
	if err != nil {
		return 0, err
	}
	if cfg.URL == "" || cfg.APIKey == "" {
		return 0, errors.New("prowlarr URL and API key are required")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, cfg.URL+"/api/v1/indexer", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("X-Api-Key", cfg.APIKey)

	resp, err := s.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("fetch prowlarr indexers: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return 0, fmt.Errorf("prowlarr returned HTTP %d", resp.StatusCode)
	}

	var remote []struct {
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Enable   bool   `json:"enable"`
		Protocol string `json:"protocol"` // torrent | usenet
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxIndexerBodyBytes)).Decode(&remote); err != nil {
		return 0, fmt.Errorf("decode prowlarr indexers: %w", err)
	}

	encCfgKey, encErr := s.secrets.Encrypt(cfg.APIKey)
	if encErr != nil {
		return 0, fmt.Errorf("encrypt synced indexer api key: %w", encErr)
	}

	now := time.Now().UTC()
	_, _ = s.db.ExecContext(ctx, "DELETE FROM indexers WHERE prowlarr_id > 0")

	synced := 0
	for _, r := range remote {
		if !r.Enable {
			continue
		}
		proto := "torznab"
		if strings.EqualFold(r.Protocol, "usenet") {
			proto = "newznab"
		}
		proxyURL := fmt.Sprintf("%s/%d/api", cfg.URL, r.ID)
		_, err := s.db.ExecContext(ctx, `
			INSERT INTO indexers (id, name, protocol, url, api_key, categories, enabled, prowlarr_id, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?)`,
			uuid.NewString(), r.Name, proto, proxyURL, encCfgKey, cfg.Categories, r.ID, now, now,
		)
		if err == nil {
			synced++
		}
	}
	return synced, nil
}

// ListIndexers returns all configured indexers with secrets stripped.
func (s *Service) ListIndexers(ctx context.Context) ([]Indexer, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, protocol, url, api_key, categories, enabled, prowlarr_id, created_at
		FROM indexers ORDER BY name ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]Indexer, 0)
	for rows.Next() {
		var ix Indexer
		var en int
		if err := rows.Scan(&ix.ID, &ix.Name, &ix.Protocol, &ix.URL, &ix.APIKey, &ix.Categories, &en, &ix.ProwlarrID, &ix.CreatedAt); err != nil {
			return nil, err
		}
		ix.Enabled = en == 1
		ix.HasAPIKey = ix.APIKey != ""
		ix.APIKey = ""
		out = append(out, ix)
	}
	return out, rows.Err()
}

// CreateIndexer adds a manual Torznab or Newznab indexer.
func (s *Service) CreateIndexer(ctx context.Context, name, protocol, rawURL, apiKey, categories string) (*Indexer, error) {
	name = strings.TrimSpace(name)
	rawURL = strings.TrimRight(strings.TrimSpace(rawURL), "/")
	if name == "" || rawURL == "" {
		return nil, errors.New("name and URL are required")
	}
	validatedURL, valErr := netutil.ValidateHTTPURL(rawURL)
	if valErr != nil {
		return nil, fmt.Errorf("indexer URL: %w", valErr)
	}
	rawURL = strings.TrimRight(validatedURL, "/")
	if protocol != "torznab" && protocol != "newznab" {
		return nil, errors.New("protocol must be torznab or newznab")
	}
	if strings.TrimSpace(categories) == "" {
		categories = "7030,7020"
	}

	now := time.Now().UTC()
	ix := &Indexer{
		ID:         uuid.NewString(),
		Name:       name,
		Protocol:   protocol,
		URL:        rawURL,
		HasAPIKey:  strings.TrimSpace(apiKey) != "",
		Categories: strings.TrimSpace(categories),
		Enabled:    true,
		CreatedAt:  now,
	}

	encAPIKey, encErr := s.secrets.Encrypt(strings.TrimSpace(apiKey))
	if encErr != nil {
		return nil, fmt.Errorf("encrypt indexer api key: %w", encErr)
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO indexers (id, name, protocol, url, api_key, categories, enabled, prowlarr_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, 1, 0, ?, ?)`,
		ix.ID, ix.Name, ix.Protocol, ix.URL, encAPIKey, ix.Categories, now, now,
	)
	if err != nil {
		return nil, err
	}
	return ix, nil
}

// DeleteIndexer removes an indexer by ID.
func (s *Service) DeleteIndexer(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM indexers WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SearchReleases searches Prowlarr (if enabled) and all manual enabled Torznab/Newznab indexers.
// If targetIssue is non-empty, releases matching that issue number receive a strong ranking boost.
func (s *Service) SearchReleases(ctx context.Context, query string, targetIssue ...string) ([]Release, error) {
	issNum := ""
	if len(targetIssue) > 0 {
		issNum = targetIssue[0]
	}
	res, err := s.SearchSmart(ctx, SearchOptions{
		Query:       query,
		IssueNumber: issNum,
		Smart:       false,
	})
	if err != nil {
		return nil, err
	}
	return res.Releases, nil
}

type manualIndexerRow struct {
	name, proto, rawURL, apiKey, cats string
}

// SearchSmart executes either an explicit manual query or up to 3 parallel normalized queries
// (by issue number, by album title, and series-wide for packs), deduplicates results, and ranks matches.
func (s *Service) SearchSmart(ctx context.Context, opts SearchOptions) (*SearchResult, error) {
	var seriesTitle, providerTitle, aliasesRaw, publisher, seriesEffectiveLang, issueTitle, issueType, issueReleaseDate string
	var seriesStartYear int
	targetNum := strings.TrimSpace(opts.IssueNumber)
	effectiveSeriesID := strings.TrimSpace(opts.SeriesID)

	loadSeriesMeta := func(sid string) {
		_ = s.db.QueryRowContext(ctx, `
			SELECT COALESCE(NULLIF(s.custom_title, ''), s.title), s.title, COALESCE(s.search_aliases, '[]'),
			       COALESCE(s.publisher, ''), s.start_year,
			       COALESCE(NULLIF(s.language_iso, ''), mp.default_language_iso, '')
			FROM series s
			LEFT JOIN metadata_providers mp ON mp.id = s.primary_metadata_provider
			WHERE s.id = ?`, sid).
			Scan(&seriesTitle, &providerTitle, &aliasesRaw, &publisher, &seriesStartYear, &seriesEffectiveLang)
	}

	if effectiveSeriesID != "" {
		loadSeriesMeta(effectiveSeriesID)
	}
	hasTargetType := false
	if strings.TrimSpace(opts.IssueID) != "" {
		var dbNum, dbTitle, dbSeriesID, dbIssueType, dbReleaseDate string
		if err := s.db.QueryRowContext(ctx,
			"SELECT series_id, number, title, issue_type, COALESCE(release_date, '') FROM issues WHERE id = ?", opts.IssueID,
		).Scan(&dbSeriesID, &dbNum, &dbTitle, &dbIssueType, &dbReleaseDate); err == nil {
			if targetNum == "" {
				targetNum = dbNum
			}
			issueTitle = dbTitle
			issueType = dbIssueType
			hasTargetType = true
			issueReleaseDate = dbReleaseDate
			if effectiveSeriesID == "" && dbSeriesID != "" {
				effectiveSeriesID = dbSeriesID
			}
			if seriesTitle == "" && dbSeriesID != "" {
				loadSeriesMeta(dbSeriesID)
			}
		}
	}
	seriesEffectiveLang = strings.ToUpper(strings.TrimSpace(seriesEffectiveLang))

	isOneShot := strings.EqualFold(strings.TrimSpace(issueType), "oneshot")
	isSoleIssue := false
	var knownIssueTitles []string
	authorTokens := make(map[string]bool)
	type regularIssueYear struct {
		number      string
		releaseYear int
	}
	var regularIssues []regularIssueYear
	if effectiveSeriesID != "" {
		if iRows, qErr := s.db.QueryContext(ctx, `
			SELECT number, issue_type, title, COALESCE(release_date, ''), COALESCE(writers, ''), COALESCE(artists, '')
			FROM issues WHERE series_id = ?`, effectiveSeriesID); qErr == nil {
			for iRows.Next() {
				var num, iType, iTitle, relDate, writers, artists string
				if scanErr := iRows.Scan(&num, &iType, &iTitle, &relDate, &writers, &artists); scanErr == nil {
					if IsRegularIssueType(iType) {
						regularIssues = append(regularIssues, regularIssueYear{
							number:      num,
							releaseYear: ExtractYearFromDate(relDate),
						})
					}
					if !IsGenericIssueTitle(iTitle, num) {
						if folded := FoldForTitleMatch(iTitle); folded != "" {
							knownIssueTitles = append(knownIssueTitles, folded)
						}
					}
					for _, tok := range strings.Fields(FoldForTitleMatch(writers + " " + artists)) {
						if len([]rune(tok)) >= 3 {
							authorTokens[tok] = true
						}
					}
				}
			}
			_ = iRows.Close()
		}
		if len(regularIssues) == 1 && IssueTypeMatchesRelease(issueType, "volume") &&
			(isOneShot || normalizeIssueNumKey(targetNum) == "1") {
			isSoleIssue = true
		}
	}

	var seriesAliases []string
	if trimmed := strings.TrimSpace(aliasesRaw); trimmed != "" && trimmed != "[]" {
		_ = json.Unmarshal([]byte(trimmed), &seriesAliases)
	}

	var queries []SearchQuery
	if opts.Smart && seriesTitle != "" {
		queryNum := targetNum
		if isOneShot {
			// Trackers rarely append "1" or "T01" to standalone one-shots.
			queryNum = ""
		}
		queries = BuildSearchQueries(seriesTitle, queryNum, issueTitle, seriesAliases...)
	} else {
		q := strings.TrimSpace(opts.Query)
		if q != "" {
			queries = append(queries, SearchQuery{Query: q, Reason: "manual"})
			if opts.Smart {
				if norm := NormalizeSearchTitle(q); norm != "" && !strings.EqualFold(norm, q) {
					queries = append(queries, SearchQuery{Query: norm, Reason: "normalized"})
				}
			}
		}
	}

	if len(queries) == 0 {
		return &SearchResult{Releases: []Release{}, Queries: []SearchQuery{}}, nil
	}

	// Load Prowlarr config, GetComics config, and manual indexers upfront so no *sql.Rows stays open during network I/O.
	var pCfg *ProwlarrConfig
	cfg, err := s.GetProwlarrConfig(ctx, false)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("load prowlarr config: %w", err)
	}
	if err == nil && cfg.Enabled && cfg.URL != "" && cfg.APIKey != "" {
		pCfg = cfg
	}

	var gcCfg *GetComicsConfig
	if loadedGC, gcErr := s.GetGetComicsConfig(ctx); gcErr == nil && loadedGC.Enabled && loadedGC.BaseURL != "" {
		gcCfg = loadedGC
	}

	var emuleCfg *EMuleConfig
	var emuleClient *amuleClientRow
	if loadedEM, emErr := s.GetEMuleConfig(ctx); emErr == nil && loadedEM.Enabled {
		if !opts.AutoSearch || loadedEM.IncludeInAutoSearch {
			if cl, clErr := s.resolveAMuleClient(ctx, loadedEM.ClientID); clErr == nil && cl != nil {
				emuleCfg = loadedEM
				emuleClient = cl
			}
		}
	}

	manualIndexers := make([]manualIndexerRow, 0)
	rows, err := s.db.QueryContext(ctx, `
		SELECT name, protocol, url, api_key, categories
		FROM indexers WHERE enabled = 1 AND prowlarr_id = 0`)
	if err != nil {
		return nil, fmt.Errorf("load manual indexers: %w", err)
	}
	for rows.Next() {
		var r manualIndexerRow
		if scanErr := rows.Scan(&r.name, &r.proto, &r.rawURL, &r.apiKey, &r.cats); scanErr != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan manual indexer: %w", scanErr)
		}
		if r.apiKey != "" {
			dec, decErr := s.secrets.Decrypt(r.apiKey)
			if decErr != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("decrypt manual indexer api key: %w", decErr)
			}
			r.apiKey = dec
		}
		manualIndexers = append(manualIndexers, r)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("iterate manual indexers: %w", rowsErr)
	}
	_ = rows.Close()

	// Pick a single query for eMule so concurrent queries do not trigger Kad keyword collisions
	// or eD2k server flood timeouts. Prefer the series-level query when running smart issue search.
	emuleQueryIdx := 0
	if opts.Smart && seriesTitle != "" {
		for qi, sq := range queries {
			if sq.Reason == "series" {
				emuleQueryIdx = qi
				break
			}
		}
	}

	// Execute all planned queries concurrently.
	perQueryResults := make([][]Release, len(queries))
	var wg sync.WaitGroup
	for qi, sq := range queries {
		wg.Add(1)
		go func(idx int, qStr string) {
			defer wg.Done()
			var batch []Release
			if pCfg != nil {
				if pRels, err := s.searchProwlarr(ctx, pCfg, qStr); err == nil {
					batch = append(batch, pRels...)
				}
			}
			for _, mi := range manualIndexers {
				if mRels, err := s.searchTorznab(ctx, mi.name, mi.proto, mi.rawURL, mi.apiKey, mi.cats, qStr); err == nil {
					batch = append(batch, mRels...)
				}
			}
			if gcCfg != nil {
				if gcRels, err := s.searchGetComics(ctx, gcCfg, qStr); err == nil {
					batch = append(batch, gcRels...)
				}
			}
			if emuleCfg != nil && emuleClient != nil && idx == emuleQueryIdx {
				emRels, err := s.searchEMule(ctx, emuleCfg, emuleClient, qStr)
				if err != nil {
					slog.Warn("emule query returned error", "query", qStr, "error", err)
				} else {
					batch = append(batch, emRels...)
				}
			}
			for i := range batch {
				batch[i].MatchedQuery = qStr
			}
			perQueryResults[idx] = batch
		}(qi, sq.Query)
	}
	wg.Wait()

	// Merge and deduplicate while preserving highest-priority query attribution.
	releases := make([]Release, 0)
	seen := make(map[string]bool)
	for _, batch := range perQueryResults {
		for _, r := range batch {
			key := strings.TrimSpace(r.GUID)
			if key == "" {
				key = strings.ToLower(strings.TrimSpace(r.Title)) + "|" + strings.ToLower(strings.TrimSpace(r.Indexer))
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			releases = append(releases, r)
		}
	}

	// Rank matches (exact number > album title match > covering pack > others).
	// When searching in the context of a known series, require strict series prefix matching
	// plus issue type & publication year compatibility so spin-offs, crossovers, TPBs, and
	// different-year reboots are never boosted or badged as exact target matches.
	wantNum := normalizeIssueNumKey(targetNum)
	wantTitleFold := ""
	if !IsGenericIssueTitle(issueTitle, targetNum) {
		wantTitleFold = FoldForTitleMatch(issueTitle)
	}
	targetIssueYear := ExtractYearFromDate(issueReleaseDate)

	knownTitles := make([]string, 0, 2+len(seriesAliases))
	if strings.TrimSpace(seriesTitle) != "" {
		knownTitles = append(knownTitles, seriesTitle)
	}
	if strings.TrimSpace(providerTitle) != "" && providerTitle != seriesTitle {
		knownTitles = append(knownTitles, providerTitle)
	}
	knownTitles = append(knownTitles, seriesAliases...)

	for i := range releases {
		r := &releases[i]
		r.Parsed.Score += seriesLanguageScoreAdjustment(r.Parsed.Language, seriesEffectiveLang)
		if len(knownTitles) > 0 && !MatchesSeriesPrefixStrict(r.Title, knownTitles, publisher, knownIssueTitles, authorTokens) {
			continue
		}
		if len(knownTitles) > 0 {
			r.Parsed = ResolveParsedForSeries(r.Title, r.Parsed, knownTitles...)
		}
		parsedNum := normalizeIssueNumKey(r.Parsed.IssueNumber)
		relYears := ExtractReleaseYears(r.Title, knownTitles...)
		issueYearOK, _ := ReleaseYearsMatchIssue(relYears, targetIssueYear, seriesStartYear)
		typeCompatible := !hasTargetType || IssueTypeMatchesRelease(issueType, r.Parsed.IssueType)
		numMatches := IssueNumbersMatch(issueType, wantNum, parsedNum)

		var packMinYear, packMaxYear int
		if r.Parsed.IsPack && len(regularIssues) > 0 {
			for _, iss := range regularIssues {
				if iss.releaseYear > 0 && r.Parsed.CoversIssue(iss.number) {
					if packMinYear == 0 || iss.releaseYear < packMinYear {
						packMinYear = iss.releaseYear
					}
					if iss.releaseYear > packMaxYear {
						packMaxYear = iss.releaseYear
					}
				}
			}
		}
		packYearOK, _ := ReleaseYearsMatchPack(relYears, packMinYear, packMaxYear, seriesStartYear)

		switch {
		case isSoleIssue && !r.Parsed.IsPack && r.Parsed.IssueType == "volume" &&
			issueYearOK &&
			((parsedNum == "" && !HasStandaloneIssueNumber(r.Title, knownTitles...)) || (wantNum != "" && numMatches)):
			r.MatchesTarget = true
			r.MatchKind = "exact"
			r.Parsed.Score += 200
		case wantNum != "" && !r.Parsed.IsPack && numMatches &&
			typeCompatible &&
			issueYearOK:
			r.MatchesTarget = true
			r.MatchKind = "exact"
			r.Parsed.Score += 200
		case wantTitleFold != "" && !r.Parsed.IsPack &&
			typeCompatible &&
			issueYearOK &&
			(parsedNum == "" || wantNum == "" || numMatches) &&
			strings.Contains(FoldForTitleMatch(r.Title), wantTitleFold):
			r.MatchesTarget = true
			r.MatchKind = "title"
			r.Parsed.Score += 180
		case wantNum != "" && r.Parsed.CoversIssue(targetNum) &&
			(!hasTargetType || IsRegularIssueType(issueType)) &&
			packYearOK:
			r.MatchesTarget = true
			r.MatchKind = "pack"
			r.Parsed.Score += 160
		}
	}

	sort.SliceStable(releases, func(i, j int) bool {
		if releases[i].Parsed.Score != releases[j].Parsed.Score {
			return releases[i].Parsed.Score > releases[j].Parsed.Score
		}
		if releases[i].Seeders != releases[j].Seeders {
			return releases[i].Seeders > releases[j].Seeders
		}
		return releases[i].Peers > releases[j].Peers
	})

	return &SearchResult{
		Releases: releases,
		Queries:  queries,
	}, nil
}

func seriesLanguageScoreAdjustment(relLang, seriesLang string) int {
	seriesLang = strings.ToUpper(strings.TrimSpace(seriesLang))
	if seriesLang == "" {
		return 0
	}
	relLang = strings.ToUpper(strings.TrimSpace(relLang))
	switch {
	case relLang == "":
		return 0
	case relLang == seriesLang:
		return 50
	case relLang == "MULTI":
		return 25
	default:
		return -50
	}
}

func normalizeIssueNumKey(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	k := strings.ToLower(strings.TrimLeft(trimmed, "#0"))
	if k == "" {
		return "0"
	}
	return k
}

// FetchRSSFeed polls recent RSS releases across Prowlarr (empty query), all enabled manual
// Torznab/Newznab indexers, and GetComics (when enabled), returning deduplicated releases.
func (s *Service) FetchRSSFeed(ctx context.Context) ([]Release, error) {
	// Load Prowlarr config, GetComics config, and manual indexers upfront so no *sql.Rows stays open during network I/O.
	var pCfg *ProwlarrConfig
	cfg, err := s.GetProwlarrConfig(ctx, false)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("load prowlarr config: %w", err)
	}
	if err == nil && cfg.Enabled && cfg.URL != "" && cfg.APIKey != "" {
		pCfg = cfg
	}

	var gcCfg *GetComicsConfig
	if loadedGC, gcErr := s.GetGetComicsConfig(ctx); gcErr == nil && loadedGC.Enabled && loadedGC.BaseURL != "" {
		gcCfg = loadedGC
	}

	manualIndexers := make([]manualIndexerRow, 0)
	rows, err := s.db.QueryContext(ctx, `
		SELECT name, protocol, url, api_key, categories
		FROM indexers WHERE enabled = 1 AND prowlarr_id = 0`)
	if err != nil {
		return nil, fmt.Errorf("load manual indexers: %w", err)
	}
	for rows.Next() {
		var r manualIndexerRow
		if scanErr := rows.Scan(&r.name, &r.proto, &r.rawURL, &r.apiKey, &r.cats); scanErr != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("scan manual indexer: %w", scanErr)
		}
		if r.apiKey != "" {
			dec, decErr := s.secrets.Decrypt(r.apiKey)
			if decErr != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("decrypt manual indexer api key: %w", decErr)
			}
			r.apiKey = dec
		}
		manualIndexers = append(manualIndexers, r)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		_ = rows.Close()
		return nil, fmt.Errorf("iterate manual indexers: %w", rowsErr)
	}
	_ = rows.Close()

	if pCfg == nil && len(manualIndexers) == 0 && gcCfg == nil {
		return []Release{}, nil
	}

	var (
		mu      sync.Mutex
		wg      sync.WaitGroup
		all     []Release
		lastErr error
		anyOK   bool
	)

	if pCfg != nil {
		wg.Add(1)
		go func(cfg ProwlarrConfig) {
			defer wg.Done()
			rels, err := s.searchProwlarr(ctx, &cfg, "")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				lastErr = err
				return
			}
			anyOK = true
			all = append(all, rels...)
		}(*pCfg)
	}

	for _, mi := range manualIndexers {
		wg.Add(1)
		go func(row manualIndexerRow) {
			defer wg.Done()
			rels, err := s.searchTorznab(ctx, row.name, row.proto, row.rawURL, row.apiKey, row.cats, "")
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				lastErr = err
				return
			}
			anyOK = true
			all = append(all, rels...)
		}(mi)
	}

	if gcCfg != nil {
		wg.Add(1)
		go func(cfg GetComicsConfig) {
			defer wg.Done()
			rels, err := s.fetchGetComicsRSS(ctx, &cfg)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				lastErr = err
				return
			}
			anyOK = true
			all = append(all, rels...)
		}(*gcCfg)
	}
	wg.Wait()

	if !anyOK && lastErr != nil {
		return nil, lastErr
	}

	releases := make([]Release, 0, len(all))
	seen := make(map[string]bool, len(all))
	for _, r := range all {
		key := strings.TrimSpace(r.GUID)
		if key == "" {
			key = strings.ToLower(strings.TrimSpace(r.Title)) + "|" + strings.ToLower(strings.TrimSpace(r.Indexer))
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		releases = append(releases, r)
	}

	return releases, nil
}

func (s *Service) searchProwlarr(ctx context.Context, cfg *ProwlarrConfig, query string) ([]Release, error) {
	u, err := url.Parse(cfg.URL + "/api/v1/search")
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("query", query)
	q.Set("type", "search")
	if query == "" {
		q.Set("limit", "100")
	}
	for _, c := range strings.Split(cfg.Categories, ",") {
		if trimmed := strings.TrimSpace(c); trimmed != "" {
			q.Add("categories", trimmed)
		}
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Api-Key", cfg.APIKey)

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("prowlarr search HTTP %d", resp.StatusCode)
	}

	var items []struct {
		GUID         string   `json:"guid"`
		Title        string   `json:"title"`
		Indexer      string   `json:"indexer"`
		Protocol     string   `json:"protocol"`
		DownloadURL  string   `json:"downloadUrl"`
		MagnetURL    string   `json:"magnetUrl"`
		InfoURL      string   `json:"infoUrl"`
		Size         int64    `json:"size"`
		Seeders      int      `json:"seeders"`
		Leechers     int      `json:"leechers"`
		Grabs        int      `json:"grabs"`
		IndexerFlags []string `json:"indexerFlags"`
		PublishDate  string   `json:"publishDate"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxIndexerBodyBytes)).Decode(&items); err != nil {
		return nil, err
	}

	out := make([]Release, 0, len(items))
	for _, it := range items {
		dlURL := it.DownloadURL
		if dlURL == "" {
			dlURL = it.MagnetURL
		}
		proto := "torrent"
		if strings.EqualFold(it.Protocol, "usenet") {
			proto = "usenet"
		}
		grabs := it.Grabs
		if grabs < 0 {
			grabs = 0
		}
		out = append(out, Release{
			GUID:         it.GUID,
			Title:        it.Title,
			Indexer:      it.Indexer,
			Protocol:     proto,
			DownloadURL:  dlURL,
			InfoURL:      sanitizeInfoURL(it.InfoURL),
			SizeBytes:    it.Size,
			Seeders:      it.Seeders,
			Peers:        it.Leechers,
			Grabs:        grabs,
			IndexerFlags: normalizeFlags(it.IndexerFlags),
			PublishDate:  normalizePublishDate(it.PublishDate),
			Parsed:       ParseReleaseTitle(it.Title),
		})
	}
	return out, nil
}

func (s *Service) searchTorznab(ctx context.Context, name, proto, rawURL, apiKey, cats, query string) ([]Release, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("t", "search")
	if strings.TrimSpace(query) != "" {
		q.Set("q", query)
	}
	if cats != "" {
		q.Set("cat", cats)
	}
	if apiKey != "" {
		q.Set("apikey", apiKey)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, redact.Error(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("indexer %s HTTP %d", name, resp.StatusCode)
	}

	var rss struct {
		Channel struct {
			Items []struct {
				Title     string `xml:"title"`
				GUID      string `xml:"guid"`
				Link      string `xml:"link"`
				Comments  string `xml:"comments"`
				PubDate   string `xml:"pubDate"`
				Size      int64  `xml:"size"`
				Enclosure struct {
					URL    string `xml:"url,attr"`
					Length int64  `xml:"length,attr"`
				} `xml:"enclosure"`
				Attrs []struct {
					Name  string `xml:"name,attr"`
					Value string `xml:"value,attr"`
				} `xml:"attr"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, maxIndexerBodyBytes)).Decode(&rss); err != nil {
		return nil, err
	}

	relProto := "torrent"
	if proto == "newznab" {
		relProto = "usenet"
	}

	out := make([]Release, 0, len(rss.Channel.Items))
	for _, it := range rss.Channel.Items {
		dlURL := it.Enclosure.URL
		if dlURL == "" {
			dlURL = it.Link
		}
		size := it.Size
		if size == 0 {
			size = it.Enclosure.Length
		}
		var seeders, peers, grabs int
		var flags []string
		for _, a := range it.Attrs {
			switch strings.ToLower(a.Name) {
			case "seeders":
				seeders, _ = strconv.Atoi(a.Value)
			case "peers":
				peers, _ = strconv.Atoi(a.Value)
			case "grabs":
				grabs, _ = strconv.Atoi(a.Value)
			case "downloadvolumefactor":
				if f, err := strconv.ParseFloat(strings.TrimSpace(a.Value), 64); err == nil {
					if f == 0 {
						flags = append(flags, "freeleech")
					} else if f == 0.5 {
						flags = append(flags, "halfleech")
					}
				}
			case "size":
				if size == 0 {
					size, _ = strconv.ParseInt(a.Value, 10, 64)
				}
			}
		}
		if grabs < 0 {
			grabs = 0
		}
		infoURL := sanitizeInfoURL(it.Comments)
		if infoURL == "" && it.GUID != dlURL {
			infoURL = sanitizeInfoURL(it.GUID)
		}
		out = append(out, Release{
			GUID:         it.GUID,
			Title:        it.Title,
			Indexer:      name,
			Protocol:     relProto,
			DownloadURL:  dlURL,
			InfoURL:      infoURL,
			SizeBytes:    size,
			Seeders:      seeders,
			Peers:        peers,
			Grabs:        grabs,
			IndexerFlags: normalizeFlags(flags),
			PublishDate:  normalizePublishDate(it.PubDate),
			Parsed:       ParseReleaseTitle(it.Title),
		})
	}
	return out, nil
}

var publishDateLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	time.RFC1123Z,
	time.RFC822Z,
	"Mon, 2 Jan 2006 15:04:05 -0700",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
}

var namedRSSZoneOffsets = map[string]string{
	"UTC":  "+0000",
	"GMT":  "+0000",
	"UT":   "+0000",
	"WET":  "+0000",
	"WEST": "+0100",
	"BST":  "+0100",
	"CET":  "+0100",
	"CEST": "+0200",
	"EET":  "+0200",
	"EEST": "+0300",
	"EST":  "-0500",
	"EDT":  "-0400",
	"CST":  "-0600",
	"CDT":  "-0500",
	"MST":  "-0700",
	"MDT":  "-0600",
	"PST":  "-0800",
	"PDT":  "-0700",
}

func resolveNamedRSSZone(s string) string {
	idx := strings.LastIndexByte(s, ' ')
	if idx < 0 {
		return s
	}
	zone := strings.ToUpper(strings.TrimSpace(s[idx+1:]))
	if offset, ok := namedRSSZoneOffsets[zone]; ok {
		return s[:idx+1] + offset
	}
	return s
}

func normalizePublishDate(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = resolveNamedRSSZone(s)
	for _, layout := range publishDateLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			if t.Year() < 1971 {
				return ""
			}
			return t.UTC().Truncate(time.Second).Format(time.RFC3339)
		}
	}
	return ""
}

func sanitizeInfoURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return u.String()
}

func normalizeFlags(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw))
	out := make([]string, 0, len(raw))
	for _, f := range raw {
		norm := strings.ToLower(strings.TrimSpace(f))
		if norm == "" || seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
