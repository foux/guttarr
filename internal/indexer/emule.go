package indexer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/guttarr/guttarr/internal/amule"
)

const (
	defaultEMuleExtensions = "cbz,cbr,cb7,pdf,zip,rar,7z,epub"
	defaultEMuleTimeoutSec = 12
	defaultEMuleMinSources = 1
	defaultEMuleFileType   = "archive"
	maxEMuleConcurrent     = 1
)

// EMuleConfig stores settings for eMule / aMule search linked to a configured aMule download client.
type EMuleConfig struct {
	Enabled              bool      `json:"enabled"`
	ClientID             string    `json:"client_id"`
	SearchType           string    `json:"search_type"` // all | global | kad | local
	FileType             string    `json:"file_type"`   // "" | archive | text
	SearchTimeoutSeconds int       `json:"search_timeout_seconds"`
	MinCompleteSources   int       `json:"min_complete_sources"`
	AllowedExtensions    string    `json:"allowed_extensions"`
	IncludeInAutoSearch  bool      `json:"include_in_auto_search"`
	UpdatedAt            time.Time `json:"updated_at"`
}

type amuleClientRow struct {
	id       string
	name     string
	url      string
	password string
}

// SetEMulePollIntervalForTest overrides the search-results polling cadence in unit tests.
func (s *Service) SetEMulePollIntervalForTest(d time.Duration) {
	if d > 0 {
		s.emulePollInterval = d
	}
}

func normalizeAllowedExtensions(raw string) string {
	parts := strings.Split(raw, ",")
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		ext := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(p)), ".")
		if ext == "" || seen[ext] {
			continue
		}
		seen[ext] = true
		out = append(out, ext)
	}
	return strings.Join(out, ",")
}

func allowedExtensionsSet(raw string) map[string]bool {
	norm := normalizeAllowedExtensions(raw)
	if norm == "" {
		return nil
	}
	parts := strings.Split(norm, ",")
	set := make(map[string]bool, len(parts))
	for _, p := range parts {
		set[p] = true
	}
	return set
}

// GetEMuleConfig loads the singleton eMule search configuration.
func (s *Service) GetEMuleConfig(ctx context.Context) (*EMuleConfig, error) {
	var cfg EMuleConfig
	var enabled, includeAuto int
	err := s.db.QueryRowContext(ctx, `
		SELECT enabled, client_id, search_type, file_type, search_timeout_seconds, min_complete_sources, allowed_extensions, include_in_auto_search, updated_at
		FROM emule_config WHERE id = 1`,
	).Scan(&enabled, &cfg.ClientID, &cfg.SearchType, &cfg.FileType, &cfg.SearchTimeoutSeconds, &cfg.MinCompleteSources, &cfg.AllowedExtensions, &includeAuto, &cfg.UpdatedAt)
	if err != nil {
		return nil, err
	}
	cfg.Enabled = enabled == 1
	cfg.IncludeInAutoSearch = includeAuto == 1
	cfg.FileType = strings.ToLower(strings.TrimSpace(cfg.FileType))
	if cfg.SearchType == "" {
		cfg.SearchType = "all"
	}
	if cfg.SearchTimeoutSeconds < 5 {
		cfg.SearchTimeoutSeconds = defaultEMuleTimeoutSec
	}
	if cfg.MinCompleteSources < 0 {
		cfg.MinCompleteSources = defaultEMuleMinSources
	}
	return &cfg, nil
}

// UpdateEMuleConfig validates and persists the singleton eMule search configuration.
func (s *Service) UpdateEMuleConfig(ctx context.Context, cfg EMuleConfig) (*EMuleConfig, error) {
	cfg.ClientID = strings.TrimSpace(cfg.ClientID)
	cfg.SearchType = strings.ToLower(strings.TrimSpace(cfg.SearchType))
	if cfg.SearchType == "" {
		cfg.SearchType = "all"
	}
	switch cfg.SearchType {
	case "all", "global", "kad", "local":
	default:
		return nil, errors.New("search_type must be all, global, kad, or local")
	}
	cfg.FileType = strings.ToLower(strings.TrimSpace(cfg.FileType))
	switch cfg.FileType {
	case "", "archive", "text":
	default:
		return nil, errors.New("file_type must be empty, archive, or text")
	}
	if cfg.SearchTimeoutSeconds == 0 {
		cfg.SearchTimeoutSeconds = defaultEMuleTimeoutSec
	}
	if cfg.SearchTimeoutSeconds < 5 || cfg.SearchTimeoutSeconds > 45 {
		return nil, errors.New("search_timeout_seconds must be between 5 and 45")
	}
	if cfg.MinCompleteSources < 0 || cfg.MinCompleteSources > 50 {
		return nil, errors.New("min_complete_sources must be between 0 and 50")
	}
	cfg.AllowedExtensions = normalizeAllowedExtensions(cfg.AllowedExtensions)
	if cfg.AllowedExtensions == "" {
		cfg.AllowedExtensions = defaultEMuleExtensions
	}

	enInt := 0
	if cfg.Enabled {
		enInt = 1
	}
	autoInt := 0
	if cfg.IncludeInAutoSearch {
		autoInt = 1
	}

	_, err := s.db.ExecContext(ctx, `
		UPDATE emule_config
		SET enabled = ?, client_id = ?, search_type = ?, file_type = ?, search_timeout_seconds = ?,
		    min_complete_sources = ?, allowed_extensions = ?, include_in_auto_search = ?, updated_at = ?
		WHERE id = 1`,
		enInt, cfg.ClientID, cfg.SearchType, cfg.FileType, cfg.SearchTimeoutSeconds,
		cfg.MinCompleteSources, cfg.AllowedExtensions, autoInt, time.Now().UTC(),
	)
	if err != nil {
		return nil, err
	}
	return s.GetEMuleConfig(ctx)
}

func (s *Service) resolveAMuleClient(ctx context.Context, clientID string) (*amuleClientRow, error) {
	var row amuleClientRow
	var err error
	if strings.TrimSpace(clientID) != "" {
		err = s.db.QueryRowContext(ctx, `
			SELECT id, name, url, password
			FROM download_clients
			WHERE id = ? AND client_type = 'amule' AND enabled = 1`,
			strings.TrimSpace(clientID),
		).Scan(&row.id, &row.name, &row.url, &row.password)
	} else {
		err = s.db.QueryRowContext(ctx, `
			SELECT id, name, url, password
			FROM download_clients
			WHERE client_type = 'amule' AND enabled = 1
			ORDER BY priority ASC, name ASC
			LIMIT 1`,
		).Scan(&row.id, &row.name, &row.url, &row.password)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if row.password != "" {
		dec, decErr := s.secrets.Decrypt(row.password)
		if decErr != nil {
			return nil, fmt.Errorf("decrypt amule password: %w", decErr)
		}
		row.password = dec
	}
	return &row, nil
}

// TestEMule verifies connectivity and search capabilities against the linked aMule download client.
func (s *Service) TestEMule(ctx context.Context) (string, error) {
	cfg, err := s.GetEMuleConfig(ctx)
	if err != nil {
		return "", err
	}
	client, err := s.resolveAMuleClient(ctx, cfg.ClientID)
	if err != nil {
		return "", err
	}
	if client == nil {
		return "", errors.New("no enabled aMule download client configured")
	}

	sess := s.emuleSessions.Get(client.id, client.url, client.password)
	msg, err := sess.Test(ctx)
	if err != nil {
		return "", err
	}
	st, stErr := sess.Status(ctx)
	if stErr == nil && st != nil {
		if st.SearchAllSupported {
			msg += ` · Combined "All" search supported`
		} else {
			msg += ` · Combined "All" unavailable (fallback to Global)`
		}
	}
	return msg, nil
}

func (s *Service) searchEMule(ctx context.Context, cfg *EMuleConfig, client *amuleClientRow, query string) ([]Release, error) {
	query = strings.TrimSpace(query)
	if query == "" || cfg == nil || client == nil {
		return nil, nil
	}

	timeout := time.Duration(cfg.SearchTimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = defaultEMuleTimeoutSec * time.Second
	}
	pollInterval := s.emulePollInterval
	if pollInterval <= 0 {
		pollInterval = time.Second
	}

	// Start the configured deadline before semaphore wait and setup so a queued or slow aMule
	// instance cannot stall SearchSmart past SearchTimeoutSeconds.
	searchCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	select {
	case s.emuleSem <- struct{}{}:
		defer func() { <-s.emuleSem }()
	case <-searchCtx.Done():
		return nil, searchCtx.Err()
	}

	sess := s.emuleSessions.Get(client.id, client.url, client.password)

	effectiveType := cfg.SearchType
	if effectiveType == "all" {
		st, err := sess.Status(searchCtx)
		if amule.IsRateLimited(err) {
			slog.Warn("emule status check rate-limited; aborting search", "query", query, "error", err)
			return nil, err
		}
		if searchCtx.Err() != nil {
			return nil, searchCtx.Err()
		}
		if err == nil && st != nil && !st.SearchAllSupported {
			effectiveType = "global"
		}
	}

	if searchCtx.Err() != nil {
		return nil, searchCtx.Err()
	}

	// Avoid sending min_source_count=1 to Lugdunum/eD2k servers that may drop searches carrying it.
	minSrcReq := 0
	if cfg.MinCompleteSources >= 2 {
		minSrcReq = cfg.MinCompleteSources
	}
	// Give StartSearch its own short detached limit so searchCtx expiring mid-request cannot lose
	// an accepted search ID and leak a slot in amuled's bounded 20-search ring buffer.
	startTimeout := 5 * time.Second
	if timeout < startTimeout {
		startTimeout = timeout
	}
	if startTimeout < time.Second {
		startTimeout = time.Second
	}
	startCtx, startCancel := context.WithTimeout(context.WithoutCancel(ctx), startTimeout)
	info, err := sess.StartSearch(startCtx, amule.SearchRequest{
		Query:          query,
		Type:           effectiveType,
		FileType:       cfg.FileType,
		MinSourceCount: minSrcReq,
	})
	startCancel()
	if err != nil {
		slog.Warn("emule search failed", "query", query, "type", effectiveType, "file_type", cfg.FileType, "error", err)
		return nil, err
	}

	// Always free the search slot in amuled's bounded 20-search ring buffer.
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cleanupCancel()
		_ = sess.DeleteSearch(cleanupCtx, info.SearchID)
	}()

	var latest *amule.SearchResultsResponse
	for {
		if searchCtx.Err() != nil {
			break
		}
		res, resErr := sess.GetSearchResults(searchCtx, info.SearchID)
		if resErr == nil && res != nil {
			latest = res
			if strings.EqualFold(res.Progress.State, "finished") {
				break
			}
		} else if amule.IsRateLimited(resErr) {
			slog.Warn("emule search polling rate-limited; returning partial results", "query", query, "error", resErr)
			break
		} else if searchCtx.Err() != nil {
			break
		}

		select {
		case <-searchCtx.Done():
			goto done
		case <-time.After(pollInterval):
		}
	}
done:
	if latest == nil || len(latest.Results) == 0 {
		return nil, nil
	}

	allowedExts := allowedExtensionsSet(cfg.AllowedExtensions)
	indexerLabel := fmt.Sprintf("eMule (%s)", client.name)
	out := make([]Release, 0, len(latest.Results))
	for _, r := range latest.Results {
		hash := strings.ToLower(strings.TrimSpace(r.Hash))
		name := strings.TrimSpace(r.Name)
		if hash == "" || name == "" || r.SizeBytes <= 0 {
			continue
		}
		// Kad hits always report sources.complete=0 with sources.total>=1, so compare against
		// max(complete, total) to avoid discarding live Kad results.
		effectiveSources := r.Sources.Complete
		if r.Sources.Total > effectiveSources {
			effectiveSources = r.Sources.Total
		}
		if effectiveSources < cfg.MinCompleteSources {
			continue
		}
		if allowedExts != nil {
			ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(name)), ".")
			if !allowedExts[ext] {
				continue
			}
		}
		out = append(out, Release{
			GUID:        "ed2k:" + hash,
			Title:       name,
			Indexer:     indexerLabel,
			Protocol:    "ed2k",
			DownloadURL: amule.BuildED2KLink(name, r.SizeBytes, hash),
			SizeBytes:   r.SizeBytes,
			Seeders:     r.Sources.Complete,
			Peers:       r.Sources.Total,
			Parsed:      ParseReleaseTitle(name),
		})
	}
	return out, nil
}
