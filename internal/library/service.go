package library

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/google/uuid"
)

var (
	ErrNotFound   = errors.New("not found")
	ErrConflict   = errors.New("series already exists in library")
	ErrValidation = errors.New("validation error")
)

// ExternalID links a series to a metadata provider.
type ExternalID struct {
	Provider    string `json:"provider"`
	ExternalID  string `json:"external_id"`
	ExternalURL string `json:"external_url"`
}

// BookFile represents a comic/BD/manga archive on disk.
type BookFile struct {
	ID           string    `json:"id"`
	SeriesID     string    `json:"series_id"`
	IssueID      string    `json:"issue_id,omitempty"`
	RelativePath string    `json:"relative_path"`
	Format       string    `json:"format"`
	SizeBytes    int64     `json:"size_bytes"`
	PageCount    int       `json:"page_count"`
	IsHardlinked bool      `json:"is_hardlinked"`
	CreatedAt    time.Time `json:"created_at"`
}

// Issue represents a single volume, issue, special, or omnibus in a series.
type Issue struct {
	ID              string    `json:"id"`
	SeriesID        string    `json:"series_id"`
	Number          string    `json:"number"`
	SortOrder       float64   `json:"sort_order"`
	IssueType       string    `json:"issue_type"`
	Title           string    `json:"title"`
	Summary         string    `json:"summary"`
	ExternalURL     string    `json:"external_url"`
	ReleaseDate     string    `json:"release_date"`
	ISBN            string    `json:"isbn"`
	Writers         string    `json:"writers"`
	Artists         string    `json:"artists"`
	Inkers          string    `json:"inkers"`
	Colorists       string    `json:"colorists"`
	Letterers       string    `json:"letterers"`
	CoverArtists    string    `json:"cover_artists"`
	Editors         string    `json:"editors"`
	Translators     string    `json:"translators"`
	Imprint         string    `json:"imprint"`
	Genres          string    `json:"genres"`
	Tags            string    `json:"tags"`
	AgeRating       string    `json:"age_rating"`
	Characters      string    `json:"characters"`
	Teams           string    `json:"teams"`
	Locations       string    `json:"locations"`
	StoryArc        string    `json:"story_arc"`
	StoryArcNumber  string    `json:"story_arc_number"`
	CommunityRating float64   `json:"community_rating"`
	CoverURL        string     `json:"cover_url"`
	Monitored       bool       `json:"monitored"`
	Status          string     `json:"status"`
	EnrichedAt      *time.Time `json:"enriched_at,omitempty"`
	File            *BookFile  `json:"file,omitempty"`
	Files           []BookFile `json:"files,omitempty"`
}

// Series represents a series stored in the library.
type Series struct {
	ID                         string       `json:"id"`
	RootFolderID               string       `json:"root_folder_id"`
	RootFolderName             string       `json:"root_folder_name"`
	RootFolderPath             string       `json:"root_folder_path"`
	FolderName                 string       `json:"folder_name"`
	Title                      string       `json:"title"`
	ProviderTitle              string       `json:"provider_title"`
	CustomTitle                string       `json:"custom_title"`
	SortTitle                  string       `json:"sort_title"`
	MediaType                  string       `json:"media_type"`
	PrimaryMetadataProvider    string       `json:"primary_metadata_provider"`
	Status                     string       `json:"status"`
	Publisher                  string       `json:"publisher"`
	Imprint                    string       `json:"imprint"`
	StartYear                  int          `json:"start_year"`
	Synopsis                   string       `json:"synopsis"`
	CoverURL                   string       `json:"cover_url"`
	LanguageISO                string       `json:"language_iso"`
	EffectiveLanguageISO       string       `json:"effective_language_iso"`
	ProviderDefaultLanguageISO string       `json:"provider_default_language_iso"`
	Genres                     string       `json:"genres"`
	Tags                       string       `json:"tags"`
	AgeRating                  string       `json:"age_rating"`
	SeriesGroup                string       `json:"series_group"`
	CommunityRating            float64      `json:"community_rating"`
	Monitored                  bool         `json:"monitored"`
	MonitorPolicy              string       `json:"monitor_policy"`
	MonitorSpecials            bool         `json:"monitor_specials"`
	MonitorOmnibuses           bool         `json:"monitor_omnibuses"`
	MonitorPolicyInherited     bool         `json:"monitor_policy_inherited"`
	HaveCount                  int          `json:"have_count"`
	TotalCount                 int          `json:"total_count"`
	UnmatchedFileCount         int          `json:"unmatched_file_count"`
	IsOneShot                  bool         `json:"is_one_shot"`
	SearchAliases              []string     `json:"search_aliases"`
	ExternalIDs                []ExternalID `json:"external_ids"`
	CreatedAt                  time.Time    `json:"created_at"`
	UpdatedAt                  time.Time    `json:"updated_at"`
}

// SeriesDetail includes the full ordered list of issues and attached files.
type SeriesDetail struct {
	Series
	RootFolderMonitorPolicy    string  `json:"root_folder_monitor_policy"`
	RootFolderMonitorSpecials  bool    `json:"root_folder_monitor_specials"`
	RootFolderMonitorOmnibuses bool    `json:"root_folder_monitor_omnibuses"`
	TrackedFileCount           int        `json:"tracked_file_count"`
	TrackedFileBytes           int64      `json:"tracked_file_bytes"`
	Issues                     []Issue    `json:"issues"`
	UnmatchedFiles             []BookFile `json:"unmatched_files"`
}

// AddSeriesInput defines parameters to add a series from a metadata provider.
type AddSeriesInput struct {
	RootFolderID     string
	FolderName       string
	CustomTitle      string
	Provider         string
	ExternalID       string
	MediaType        string
	MonitorStrategy  string // deprecated alias for MonitorPolicy
	MonitorPolicy    string // "", "inherit", "main_only", "all", "future", "none"
	MonitorSpecials  *bool
	MonitorOmnibuses *bool
}

// ListFilter filters series returned by ListSeries.
type ListFilter struct {
	RootFolderID string
	MediaType    string
	Query        string
}

// Service manages series, issues, metadata syncing, and disk scanning.
type Service struct {
	db       *sql.DB
	metadata *metadata.Manager
}

// NewService creates a new library service.
func NewService(db *sql.DB, meta *metadata.Manager) *Service {
	return &Service{db: db, metadata: meta}
}

// AddSeries fetches metadata from the specified provider, persists the series and issues,
// and scans the target folder on disk if it already exists.
func (s *Service) AddSeries(ctx context.Context, in AddSeriesInput) (*SeriesDetail, error) {
	if strings.TrimSpace(in.RootFolderID) == "" || strings.TrimSpace(in.Provider) == "" || strings.TrimSpace(in.ExternalID) == "" {
		return nil, fmt.Errorf("%w: root_folder_id, provider, and external_id are required", ErrValidation)
	}

	var rfMediaType, rfPolicy string
	var rfSpec, rfOmni int
	err := s.db.QueryRowContext(ctx, `
		SELECT media_type, default_monitor_policy, default_monitor_specials, default_monitor_omnibuses
		FROM root_folders WHERE id = ?`, in.RootFolderID,
	).Scan(&rfMediaType, &rfPolicy, &rfSpec, &rfOmni)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: root folder not found", ErrValidation)
	}
	if err != nil {
		return nil, fmt.Errorf("lookup root folder: %w", err)
	}

	rfRule := MonitoringRule{
		Policy:           normalizePolicyName(rfPolicy),
		MonitorSpecials:  rfSpec == 1,
		MonitorOmnibuses: rfOmni == 1,
		Inherited:        true,
	}
	rawPolicy := strings.TrimSpace(in.MonitorPolicy)
	if rawPolicy == "" {
		rawPolicy = strings.TrimSpace(in.MonitorStrategy)
	}
	storedPolicy, storedSpec, storedOmni, effectiveRule, err := resolvePolicyInput(
		rfRule, rawPolicy, in.MonitorSpecials, in.MonitorOmnibuses, false,
	)
	if err != nil {
		return nil, err
	}

	details, err := s.metadata.GetSeries(ctx, in.Provider, in.ExternalID)
	if err != nil {
		return nil, fmt.Errorf("fetch series metadata: %w", err)
	}

	customTitle, err := normalizeCustomTitle(in.CustomTitle)
	if err != nil {
		return nil, err
	}
	effectiveTitle := effectiveSeriesTitle(details.Title, customTitle)

	rawFolderName := strings.TrimSpace(in.FolderName)
	if strings.Contains(rawFolderName, "{Series Title}") ||
		strings.Contains(rawFolderName, "{Publisher}") ||
		strings.Contains(rawFolderName, "{Year}") {
		rawFolderName = files.FormatSeriesFolder(rawFolderName, files.SeriesNamingInfo{
			Title:     effectiveTitle,
			StartYear: details.StartYear,
			Publisher: details.Publisher,
		})
	}
	folderName := sanitizeFolderName(rawFolderName)
	if folderName == "" {
		var folderTpl string
		_ = s.db.QueryRowContext(ctx, "SELECT series_folder_template FROM file_management_settings WHERE id = 1").Scan(&folderTpl)
		folderName = sanitizeFolderName(files.FormatSeriesFolder(folderTpl, files.SeriesNamingInfo{
			Title:     effectiveTitle,
			StartYear: details.StartYear,
			Publisher: details.Publisher,
		}))
	}
	if folderName == "" {
		folderName = sanitizeFolderName(effectiveTitle)
	}
	if folderName == "" {
		folderName = in.Provider + "-" + in.ExternalID
	}

	mediaType := strings.ToLower(strings.TrimSpace(in.MediaType))
	if mediaType == "" || mediaType == "mixed" {
		if rfMediaType != "mixed" {
			mediaType = rfMediaType
		} else if details.MediaType != "" {
			mediaType = details.MediaType
		} else {
			mediaType = "bd"
		}
	}

	seriesMonitored := effectiveRule.Policy != "none"
	now := time.Now().UTC()
	seriesID := uuid.NewString()

	provDefaultLang := s.lookupProviderDefaultLanguage(ctx, in.Provider)
	storedLang := ""
	if normLang := metadata.NormalizeLanguageISO(details.LanguageISO); normLang != "" && normLang != provDefaultLang {
		storedLang = normLang
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO series (
			id, root_folder_id, folder_name, title, custom_title, sort_title, media_type,
			primary_metadata_provider, status, publisher, imprint, start_year, synopsis, cover_url,
			language_iso, genres, tags, age_rating, series_group, community_rating,
			monitored, monitor_policy, monitor_specials, monitor_omnibuses, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		seriesID, in.RootFolderID, folderName, details.Title, customTitle, computeSortTitle(effectiveTitle), mediaType,
		in.Provider, normalizeStatus(details.Status), details.Publisher, details.Imprint, details.StartYear, details.Synopsis, details.CoverURL,
		storedLang, details.Genres, details.Tags, details.AgeRating, details.SeriesGroup, details.CommunityRating,
		boolToInt(seriesMonitored), storedPolicy, storedSpec, storedOmni, now, now,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("insert series: %w", err)
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO series_external_ids (series_id, provider, external_id, external_url)
		VALUES (?, ?, ?, ?)`,
		seriesID, in.Provider, details.ExternalID, details.ExternalURL,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil, ErrConflict
		}
		return nil, fmt.Errorf("insert external id: %w", err)
	}

	for _, iss := range details.Issues {
		issueID := uuid.NewString()
		issueType := normalizeIssueType(iss.IssueType)
		monIssue := shouldMonitorIssue(issueType, iss.ReleaseDate, effectiveRule, now)
		status := "unmonitored"
		if monIssue {
			status = "wanted"
		}
		_, err = tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO issues (
				id, series_id, number, sort_order, issue_type, title, summary, release_date,
				isbn, writers, artists, inkers, colorists, letterers, cover_artists, editors, translators,
				imprint, genres, tags, age_rating, characters, teams, locations, story_arc, story_arc_number,
				community_rating, cover_url, monitored, status, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			issueID, seriesID, iss.Number, iss.SortOrder, issueType,
			iss.Title, iss.Summary, iss.ReleaseDate, iss.ISBN,
			iss.Writers, iss.Artists, iss.Inkers, iss.Colorists, iss.Letterers, iss.CoverArtists, iss.Editors, iss.Translators,
			iss.Imprint, iss.Genres, iss.Tags, iss.AgeRating, iss.Characters, iss.Teams, iss.Locations,
			iss.StoryArc, iss.StoryArcNumber, iss.CommunityRating, iss.CoverURL,
			boolToInt(monIssue), status, now, now,
		)
		if err != nil {
			return nil, fmt.Errorf("insert issue %s: %w", iss.Number, err)
		}
		if iss.ExternalID != "" {
			_, _ = tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO issue_external_ids (issue_id, provider, external_id, external_url)
				VALUES (?, ?, ?, ?)`, issueID, in.Provider, iss.ExternalID, iss.ExternalURL)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit series: %w", err)
	}

	// Best-effort initial disk scan to match already-downloaded files.
	_, _ = s.ScanSeries(ctx, seriesID)

	return s.GetSeries(ctx, seriesID)
}

// ListSeries returns all series matching the optional filters.
func (s *Service) ListSeries(ctx context.Context, filter ListFilter) ([]Series, error) {
	query := `
		SELECT s.id, s.root_folder_id, rf.name, rf.path, s.folder_name,
		       COALESCE(NULLIF(s.custom_title, ''), s.title), s.title, COALESCE(s.custom_title, ''), s.sort_title,
		       s.media_type, s.primary_metadata_provider, s.status, s.publisher, s.imprint, s.start_year,
		       s.synopsis, s.cover_url, s.language_iso, COALESCE(mp.default_language_iso, ''),
		       s.genres, s.tags, s.age_rating, s.series_group, s.community_rating,
		       s.monitored, s.monitor_policy, s.monitor_specials, s.monitor_omnibuses,
		       COALESCE(s.search_aliases, '[]'),
		       rf.default_monitor_policy, rf.default_monitor_specials, rf.default_monitor_omnibuses,
		       s.created_at, s.updated_at,
		       (SELECT COUNT(*) FROM issues i WHERE i.series_id = s.id AND i.status = 'downloaded') AS have_count,
		       (SELECT COUNT(*) FROM issues i WHERE i.series_id = s.id AND (i.monitored = 1 OR i.status = 'downloaded')) AS total_count,
		       (SELECT COUNT(*) FROM book_files bf WHERE bf.series_id = s.id AND bf.issue_id IS NULL) AS unmatched_file_count,
		       (CASE WHEN EXISTS (SELECT 1 FROM issues i WHERE i.series_id = s.id AND i.issue_type = 'oneshot')
		              AND NOT EXISTS (SELECT 1 FROM issues i WHERE i.series_id = s.id AND i.issue_type IN ('volume', 'issue'))
		             THEN 1 ELSE 0 END) AS is_one_shot
		FROM series s
		JOIN root_folders rf ON rf.id = s.root_folder_id
		LEFT JOIN metadata_providers mp ON mp.id = s.primary_metadata_provider
		WHERE 1=1`
	args := make([]any, 0)

	if filter.RootFolderID != "" && filter.RootFolderID != "all" {
		query += " AND s.root_folder_id = ?"
		args = append(args, filter.RootFolderID)
	}
	if filter.MediaType != "" && filter.MediaType != "all" {
		query += " AND s.media_type = ?"
		args = append(args, filter.MediaType)
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		query += " AND (LOWER(s.title) LIKE ? OR LOWER(s.custom_title) LIKE ? OR LOWER(s.publisher) LIKE ?)"
		like := "%" + strings.ToLower(q) + "%"
		args = append(args, like, like, like)
	}
	query += " ORDER BY s.sort_title ASC"

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list series: %w", err)
	}
	defer func() { _ = rows.Close() }()

	list := make([]Series, 0)
	for rows.Next() {
		var sr Series
		var mon int
		var sPolicy, rfPolicy, aliasesRaw string
		var sSpec, sOmni sql.NullInt64
		var rfSpec, rfOmni, isOneShot int
		if err := rows.Scan(
			&sr.ID, &sr.RootFolderID, &sr.RootFolderName, &sr.RootFolderPath, &sr.FolderName,
			&sr.Title, &sr.ProviderTitle, &sr.CustomTitle, &sr.SortTitle, &sr.MediaType, &sr.PrimaryMetadataProvider, &sr.Status,
			&sr.Publisher, &sr.Imprint, &sr.StartYear, &sr.Synopsis, &sr.CoverURL,
			&sr.LanguageISO, &sr.ProviderDefaultLanguageISO,
			&sr.Genres, &sr.Tags, &sr.AgeRating, &sr.SeriesGroup, &sr.CommunityRating,
			&mon,
			&sPolicy, &sSpec, &sOmni, &aliasesRaw, &rfPolicy, &rfSpec, &rfOmni,
			&sr.CreatedAt, &sr.UpdatedAt,
			&sr.HaveCount, &sr.TotalCount, &sr.UnmatchedFileCount, &isOneShot,
		); err != nil {
			return nil, err
		}
		sr.IsOneShot = isOneShot == 1
		sr.SearchAliases = parseSearchAliases(aliasesRaw)
		sr.Monitored = mon == 1
		sr.ProviderDefaultLanguageISO = resolveProviderDefaultLanguage(sr.PrimaryMetadataProvider, sr.ProviderDefaultLanguageISO)
		sr.EffectiveLanguageISO = resolveEffectiveLanguage(sr.LanguageISO, sr.ProviderDefaultLanguageISO)
		eff := computeEffectiveRule(sPolicy, sSpec, sOmni, rfPolicy, rfSpec, rfOmni)
		sr.MonitorPolicy = eff.Policy
		sr.MonitorSpecials = eff.MonitorSpecials
		sr.MonitorOmnibuses = eff.MonitorOmnibuses
		sr.MonitorPolicyInherited = eff.Inherited
		sr.ExternalIDs = make([]ExternalID, 0)
		list = append(list, sr)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()

	for i := range list {
		extIDs, _ := s.loadExternalIDs(ctx, list[i].ID)
		list[i].ExternalIDs = extIDs
	}

	return list, nil
}

// GetSeries loads a single series with its external IDs, issues, and matched files.
func (s *Service) GetSeries(ctx context.Context, id string) (*SeriesDetail, error) {
	var detail SeriesDetail
	var mon int
	var sPolicy, rfPolicy, aliasesRaw string
	var sSpec, sOmni sql.NullInt64
	var rfSpec, rfOmni int
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.root_folder_id, rf.name, rf.path, s.folder_name,
		       COALESCE(NULLIF(s.custom_title, ''), s.title), s.title, COALESCE(s.custom_title, ''), s.sort_title,
		       s.media_type, s.primary_metadata_provider, s.status, s.publisher, s.imprint, s.start_year,
		       s.synopsis, s.cover_url, s.language_iso, COALESCE(mp.default_language_iso, ''),
		       s.genres, s.tags, s.age_rating, s.series_group, s.community_rating,
		       s.monitored, s.monitor_policy, s.monitor_specials, s.monitor_omnibuses,
		       COALESCE(s.search_aliases, '[]'),
		       rf.default_monitor_policy, rf.default_monitor_specials, rf.default_monitor_omnibuses,
		       s.created_at, s.updated_at
		FROM series s
		JOIN root_folders rf ON rf.id = s.root_folder_id
		LEFT JOIN metadata_providers mp ON mp.id = s.primary_metadata_provider
		WHERE s.id = ?`, id,
	).Scan(
		&detail.ID, &detail.RootFolderID, &detail.RootFolderName, &detail.RootFolderPath, &detail.FolderName,
		&detail.Title, &detail.ProviderTitle, &detail.CustomTitle, &detail.SortTitle, &detail.MediaType, &detail.PrimaryMetadataProvider, &detail.Status,
		&detail.Publisher, &detail.Imprint, &detail.StartYear, &detail.Synopsis, &detail.CoverURL,
		&detail.LanguageISO, &detail.ProviderDefaultLanguageISO,
		&detail.Genres, &detail.Tags, &detail.AgeRating, &detail.SeriesGroup, &detail.CommunityRating,
		&mon,
		&sPolicy, &sSpec, &sOmni, &aliasesRaw, &rfPolicy, &rfSpec, &rfOmni,
		&detail.CreatedAt, &detail.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get series: %w", err)
	}
	detail.SearchAliases = parseSearchAliases(aliasesRaw)
	detail.Monitored = mon == 1
	detail.ProviderDefaultLanguageISO = resolveProviderDefaultLanguage(detail.PrimaryMetadataProvider, detail.ProviderDefaultLanguageISO)
	detail.EffectiveLanguageISO = resolveEffectiveLanguage(detail.LanguageISO, detail.ProviderDefaultLanguageISO)
	eff := computeEffectiveRule(sPolicy, sSpec, sOmni, rfPolicy, rfSpec, rfOmni)
	detail.MonitorPolicy = eff.Policy
	detail.MonitorSpecials = eff.MonitorSpecials
	detail.MonitorOmnibuses = eff.MonitorOmnibuses
	detail.MonitorPolicyInherited = eff.Inherited
	detail.RootFolderMonitorPolicy = normalizePolicyName(rfPolicy)
	detail.RootFolderMonitorSpecials = rfSpec == 1
	detail.RootFolderMonitorOmnibuses = rfOmni == 1

	extIDs, err := s.loadExternalIDs(ctx, id)
	if err != nil {
		return nil, err
	}
	detail.ExternalIDs = extIDs

	// Load all book files for the series (ordered deterministically) and group by issue_id.
	filesByIssue := make(map[string][]BookFile)
	detail.UnmatchedFiles = make([]BookFile, 0)
	fRows, err := s.db.QueryContext(ctx, `
		SELECT id, series_id, COALESCE(issue_id, ''), relative_path, format, size_bytes, page_count, is_hardlinked, created_at
		FROM book_files WHERE series_id = ?
		ORDER BY relative_path ASC`, id)
	if err != nil {
		return nil, fmt.Errorf("load book files: %w", err)
	}
	for fRows.Next() {
		var bf BookFile
		var hl int
		if err := fRows.Scan(&bf.ID, &bf.SeriesID, &bf.IssueID, &bf.RelativePath, &bf.Format, &bf.SizeBytes, &bf.PageCount, &hl, &bf.CreatedAt); err != nil {
			_ = fRows.Close()
			return nil, err
		}
		bf.IsHardlinked = hl == 1
		detail.TrackedFileCount++
		detail.TrackedFileBytes += bf.SizeBytes
		if bf.IssueID != "" {
			filesByIssue[bf.IssueID] = append(filesByIssue[bf.IssueID], bf)
		} else {
			detail.UnmatchedFiles = append(detail.UnmatchedFiles, bf)
		}
	}
	detail.UnmatchedFileCount = len(detail.UnmatchedFiles)
	if err := fRows.Err(); err != nil {
		_ = fRows.Close()
		return nil, err
	}
	_ = fRows.Close()

	// Load issues with primary external URL.
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.id, i.series_id, i.number, i.sort_order, i.issue_type, i.title, i.summary,
		       COALESCE(ie.external_url, ''),
		       i.release_date, i.isbn, i.writers, i.artists, i.inkers, i.colorists, i.letterers,
		       i.cover_artists, i.editors, i.translators, i.imprint, i.genres, i.tags, i.age_rating,
		       i.characters, i.teams, i.locations, i.story_arc, i.story_arc_number, i.community_rating,
		       i.cover_url, i.monitored, i.status, i.enriched_at
		FROM issues i
		LEFT JOIN issue_external_ids ie ON ie.issue_id = i.id AND ie.provider = ?
		WHERE i.series_id = ?
		ORDER BY CASE i.issue_type WHEN 'volume' THEN 0 WHEN 'issue' THEN 0 WHEN 'oneshot' THEN 1 WHEN 'special' THEN 2 WHEN 'omnibus' THEN 3 ELSE 4 END, i.sort_order ASC`,
		detail.PrimaryMetadataProvider, id)
	if err != nil {
		return nil, fmt.Errorf("load issues: %w", err)
	}
	defer func() { _ = rows.Close() }()

	detail.Issues = make([]Issue, 0)
	hasOneShot := false
	hasRegularSeriesIssue := false
	for rows.Next() {
		var iss Issue
		var imon int
		var enrichedAt sql.NullTime
		if err := rows.Scan(
			&iss.ID, &iss.SeriesID, &iss.Number, &iss.SortOrder, &iss.IssueType, &iss.Title, &iss.Summary,
			&iss.ExternalURL,
			&iss.ReleaseDate, &iss.ISBN, &iss.Writers, &iss.Artists, &iss.Inkers, &iss.Colorists, &iss.Letterers,
			&iss.CoverArtists, &iss.Editors, &iss.Translators, &iss.Imprint, &iss.Genres, &iss.Tags, &iss.AgeRating,
			&iss.Characters, &iss.Teams, &iss.Locations, &iss.StoryArc, &iss.StoryArcNumber, &iss.CommunityRating,
			&iss.CoverURL, &imon, &iss.Status, &enrichedAt,
		); err != nil {
			return nil, err
		}
		iss.Monitored = imon == 1
		if enrichedAt.Valid {
			t := enrichedAt.Time
			iss.EnrichedAt = &t
		}
		if list := filesByIssue[iss.ID]; len(list) > 0 {
			bfCopy := list[0]
			iss.File = &bfCopy
			iss.Files = list
		}
		if iss.Status == "downloaded" {
			detail.HaveCount++
		}
		if iss.Monitored || iss.Status == "downloaded" {
			detail.TotalCount++
		}
		switch iss.IssueType {
		case "oneshot":
			hasOneShot = true
		case "volume", "issue":
			hasRegularSeriesIssue = true
		}
		detail.Issues = append(detail.Issues, iss)
	}
	detail.IsOneShot = hasOneShot && !hasRegularSeriesIssue

	return &detail, rows.Err()
}

// RefreshSeries re-fetches metadata from the series' primary metadata provider and upserts new issues.
func (s *Service) RefreshSeries(ctx context.Context, id string) (*SeriesDetail, error) {
	current, err := s.GetSeries(ctx, id)
	if err != nil {
		return nil, err
	}

	var extID string
	for _, e := range current.ExternalIDs {
		if e.Provider == current.PrimaryMetadataProvider {
			extID = e.ExternalID
			break
		}
	}
	if extID == "" {
		return nil, fmt.Errorf("%w: no external ID linked for provider %s", ErrValidation, current.PrimaryMetadataProvider)
	}

	details, err := s.metadata.GetSeries(ctx, current.PrimaryMetadataProvider, extID)
	if err != nil {
		return nil, fmt.Errorf("refresh series metadata: %w", err)
	}

	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var latestTitle, latestCustomTitle string
	if err := tx.QueryRowContext(ctx, "SELECT title, COALESCE(custom_title, '') FROM series WHERE id = ?", id).Scan(&latestTitle, &latestCustomTitle); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("reload series title during refresh: %w", err)
	}

	nextTitle := strings.TrimSpace(details.Title)
	if nextTitle == "" {
		nextTitle = latestTitle
	}
	nextStatus := ""
	if strings.TrimSpace(details.Status) != "" {
		nextStatus = normalizeStatus(details.Status)
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE series
		SET title = ?, sort_title = ?,
		    status = COALESCE(NULLIF(?, ''), status),
		    publisher = COALESCE(NULLIF(?, ''), publisher),
		    imprint = COALESCE(NULLIF(?, ''), imprint),
		    start_year = CASE WHEN ? > 0 THEN ? ELSE start_year END,
		    synopsis = COALESCE(NULLIF(?, ''), synopsis),
		    cover_url = COALESCE(NULLIF(?, ''), cover_url),
		    genres = COALESCE(NULLIF(?, ''), genres),
		    tags = COALESCE(NULLIF(?, ''), tags),
		    age_rating = COALESCE(NULLIF(?, ''), age_rating),
		    series_group = COALESCE(NULLIF(?, ''), series_group),
		    community_rating = CASE WHEN ? > 0 THEN ? ELSE community_rating END,
		    updated_at = ?
		WHERE id = ?`,
		nextTitle, computeSortTitle(effectiveSeriesTitle(nextTitle, latestCustomTitle)), nextStatus,
		details.Publisher, details.Imprint, details.StartYear, details.StartYear, details.Synopsis, details.CoverURL,
		details.Genres, details.Tags, details.AgeRating, details.SeriesGroup,
		details.CommunityRating, details.CommunityRating,
		now, id,
	)
	if err != nil {
		return nil, fmt.Errorf("update series metadata: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit series metadata refresh: %w", err)
	}

	if details.ExternalURL != "" {
		_, _ = s.db.ExecContext(ctx, `
			UPDATE series_external_ids SET external_url = ?
			WHERE series_id = ? AND provider = ?`,
			details.ExternalURL, id, current.PrimaryMetadataProvider,
		)
	}

	// Reload latest monitoring flags after upstream network I/O to avoid stale rules if the user
	// changed monitoring settings while the provider request was in flight.
	if fresh, reloadErr := s.GetSeries(ctx, id); reloadErr == nil {
		current = fresh
	}
	effectiveRule := MonitoringRule{
		Policy:           current.MonitorPolicy,
		MonitorSpecials:  current.MonitorSpecials,
		MonitorOmnibuses: current.MonitorOmnibuses,
		Inherited:        current.MonitorPolicyInherited,
	}

	regularUpstreamCount := 0
	for _, iss := range details.Issues {
		switch normalizeIssueType(iss.IssueType) {
		case "volume", "issue", "oneshot":
			regularUpstreamCount++
		}
	}

	for _, iss := range details.Issues {
		issueType := normalizeIssueType(iss.IssueType)
		effectiveIssueType := issueType
		replaceCreators := boolToInt(hasIssueCreators(iss))
		updateArgs := func(nextType, matchClauseType string) []any {
			return []any{
				nextType,
				iss.Title, iss.Summary, iss.ReleaseDate, iss.ISBN,
				replaceCreators, iss.Writers,
				replaceCreators, iss.Artists,
				replaceCreators, iss.Inkers,
				replaceCreators, iss.Colorists,
				replaceCreators, iss.Letterers,
				replaceCreators, iss.CoverArtists,
				replaceCreators, iss.Editors,
				replaceCreators, iss.Translators,
				iss.Imprint,
				iss.Genres, iss.Tags, iss.AgeRating, iss.Characters, iss.Teams, iss.Locations,
				iss.StoryArc, iss.StoryArcNumber, iss.CommunityRating, iss.CommunityRating,
				iss.CoverURL, iss.SortOrder, now,
				id, matchClauseType, iss.Number,
			}
		}
		const updateIssueSQL = `
			UPDATE issues
			SET issue_type = ?,
			    title = COALESCE(NULLIF(?, ''), title),
			    summary = COALESCE(NULLIF(?, ''), summary),
			    release_date = COALESCE(NULLIF(?, ''), release_date),
			    isbn = COALESCE(NULLIF(?, ''), isbn),
			    writers = CASE WHEN ? = 1 THEN ? ELSE writers END,
			    artists = CASE WHEN ? = 1 THEN ? ELSE artists END,
			    inkers = CASE WHEN ? = 1 THEN ? ELSE inkers END,
			    colorists = CASE WHEN ? = 1 THEN ? ELSE colorists END,
			    letterers = CASE WHEN ? = 1 THEN ? ELSE letterers END,
			    cover_artists = CASE WHEN ? = 1 THEN ? ELSE cover_artists END,
			    editors = CASE WHEN ? = 1 THEN ? ELSE editors END,
			    translators = CASE WHEN ? = 1 THEN ? ELSE translators END,
			    imprint = COALESCE(NULLIF(?, ''), imprint),
			    genres = COALESCE(NULLIF(?, ''), genres),
			    tags = COALESCE(NULLIF(?, ''), tags),
			    age_rating = COALESCE(NULLIF(?, ''), age_rating),
			    characters = COALESCE(NULLIF(?, ''), characters),
			    teams = COALESCE(NULLIF(?, ''), teams),
			    locations = COALESCE(NULLIF(?, ''), locations),
			    story_arc = COALESCE(NULLIF(?, ''), story_arc),
			    story_arc_number = COALESCE(NULLIF(?, ''), story_arc_number),
			    community_rating = CASE WHEN ? > 0 THEN ? ELSE community_rating END,
			    cover_url = COALESCE(NULLIF(?, ''), cover_url),
			    sort_order = ?, updated_at = ?
			WHERE series_id = ? AND issue_type = ? AND number = ?`

		res, err := s.db.ExecContext(ctx, updateIssueSQL, updateArgs(issueType, issueType)...)
		if err != nil {
			return nil, err
		}
		rowsUpdated, _ := res.RowsAffected()

		// Upgrade existing volume/issue rows in-place when the provider now identifies a One-Shot,
		// so attached book_files and external IDs are preserved instead of duplicating the row.
		if rowsUpdated == 0 && issueType == "oneshot" {
			for _, legacyType := range []string{"volume", "issue"} {
				res, err = s.db.ExecContext(ctx, updateIssueSQL, updateArgs("oneshot", legacyType)...)
				if err != nil {
					return nil, err
				}
				if n, _ := res.RowsAffected(); n > 0 {
					rowsUpdated = n
					effectiveIssueType = "oneshot"
					break
				}
			}
		}

		// When a provider returns a regular volume/issue but the DB holds a oneshot row for that number:
		// - if only 1 regular issue exists upstream, preserve a manual oneshot override in-place;
		// - if >1 regular issues now exist (e.g. a sequel released), migrate the row to volume/issue.
		if rowsUpdated == 0 && (issueType == "volume" || issueType == "issue") {
			targetType := issueType
			if regularUpstreamCount == 1 {
				targetType = "oneshot"
			}
			res, err = s.db.ExecContext(ctx, updateIssueSQL, updateArgs(targetType, "oneshot")...)
			if err != nil {
				return nil, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				rowsUpdated = n
				effectiveIssueType = targetType
			}
		}

		// Fallback by provider external_id: if an administrator manually retyped an existing issue
		// (e.g. volume -> special, omnibus, or issue), update that row in-place while preserving its
		// corrected issue_type instead of inserting a duplicate row with the same external_id.
		if rowsUpdated == 0 && iss.ExternalID != "" {
			var extMatchedID, extMatchedType string
			if err := s.db.QueryRowContext(ctx, `
				SELECT i.id, i.issue_type
				FROM issues i
				JOIN issue_external_ids ie ON ie.issue_id = i.id
				WHERE i.series_id = ? AND ie.provider = ? AND ie.external_id = ? AND i.number = ?
				LIMIT 1`,
				id, current.PrimaryMetadataProvider, iss.ExternalID, iss.Number,
			).Scan(&extMatchedID, &extMatchedType); err == nil && extMatchedID != "" {
				if _, err := s.db.ExecContext(ctx, `
					UPDATE issues
					SET title = COALESCE(NULLIF(?, ''), title),
					    summary = COALESCE(NULLIF(?, ''), summary),
					    release_date = COALESCE(NULLIF(?, ''), release_date),
					    isbn = COALESCE(NULLIF(?, ''), isbn),
					    writers = CASE WHEN ? = 1 THEN ? ELSE writers END,
					    artists = CASE WHEN ? = 1 THEN ? ELSE artists END,
					    inkers = CASE WHEN ? = 1 THEN ? ELSE inkers END,
					    colorists = CASE WHEN ? = 1 THEN ? ELSE colorists END,
					    letterers = CASE WHEN ? = 1 THEN ? ELSE letterers END,
					    cover_artists = CASE WHEN ? = 1 THEN ? ELSE cover_artists END,
					    editors = CASE WHEN ? = 1 THEN ? ELSE editors END,
					    translators = CASE WHEN ? = 1 THEN ? ELSE translators END,
					    imprint = COALESCE(NULLIF(?, ''), imprint),
					    genres = COALESCE(NULLIF(?, ''), genres),
					    tags = COALESCE(NULLIF(?, ''), tags),
					    age_rating = COALESCE(NULLIF(?, ''), age_rating),
					    characters = COALESCE(NULLIF(?, ''), characters),
					    teams = COALESCE(NULLIF(?, ''), teams),
					    locations = COALESCE(NULLIF(?, ''), locations),
					    story_arc = COALESCE(NULLIF(?, ''), story_arc),
					    story_arc_number = COALESCE(NULLIF(?, ''), story_arc_number),
					    community_rating = CASE WHEN ? > 0 THEN ? ELSE community_rating END,
					    cover_url = COALESCE(NULLIF(?, ''), cover_url),
					    sort_order = ?, updated_at = ?
					WHERE id = ?`,
					iss.Title, iss.Summary, iss.ReleaseDate, iss.ISBN,
					replaceCreators, iss.Writers,
					replaceCreators, iss.Artists,
					replaceCreators, iss.Inkers,
					replaceCreators, iss.Colorists,
					replaceCreators, iss.Letterers,
					replaceCreators, iss.CoverArtists,
					replaceCreators, iss.Editors,
					replaceCreators, iss.Translators,
					iss.Imprint,
					iss.Genres, iss.Tags, iss.AgeRating, iss.Characters, iss.Teams, iss.Locations,
					iss.StoryArc, iss.StoryArcNumber, iss.CommunityRating, iss.CommunityRating,
					iss.CoverURL, iss.SortOrder, now,
					extMatchedID,
				); err != nil {
					return nil, err
				}
				rowsUpdated = 1
				effectiveIssueType = extMatchedType
			}
		}

		if rowsUpdated == 0 {
			issueID := uuid.NewString()
			monIssue := current.Monitored && shouldMonitorNewIssueOnRefresh(effectiveIssueType, iss.ReleaseDate, effectiveRule, current.CreatedAt)
			status := "unmonitored"
			if monIssue {
				status = "wanted"
			}
			_, err = s.db.ExecContext(ctx, `
				INSERT INTO issues (
					id, series_id, number, sort_order, issue_type, title, summary, release_date,
					isbn, writers, artists, inkers, colorists, letterers, cover_artists, editors, translators,
					imprint, genres, tags, age_rating, characters, teams, locations, story_arc, story_arc_number,
					community_rating, cover_url, monitored, status, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				issueID, id, iss.Number, iss.SortOrder, effectiveIssueType, iss.Title, iss.Summary, iss.ReleaseDate,
				iss.ISBN, iss.Writers, iss.Artists, iss.Inkers, iss.Colorists, iss.Letterers, iss.CoverArtists, iss.Editors, iss.Translators,
				iss.Imprint, iss.Genres, iss.Tags, iss.AgeRating, iss.Characters, iss.Teams, iss.Locations,
				iss.StoryArc, iss.StoryArcNumber, iss.CommunityRating, iss.CoverURL,
				boolToInt(monIssue), status, now, now,
			)
			if err != nil {
				return nil, err
			}
			if iss.ExternalID != "" {
				_, _ = s.db.ExecContext(ctx, `
					INSERT OR IGNORE INTO issue_external_ids (issue_id, provider, external_id, external_url)
					VALUES (?, ?, ?, ?)`, issueID, current.PrimaryMetadataProvider, iss.ExternalID, iss.ExternalURL)
			}
		} else if iss.ExternalID != "" {
			var existingIssueID string
			if err := s.db.QueryRowContext(ctx,
				"SELECT id FROM issues WHERE series_id = ? AND issue_type = ? AND number = ?",
				id, effectiveIssueType, iss.Number,
			).Scan(&existingIssueID); err == nil {
				var prevExtID string
				_ = s.db.QueryRowContext(ctx,
					"SELECT external_id FROM issue_external_ids WHERE issue_id = ? AND provider = ?",
					existingIssueID, current.PrimaryMetadataProvider,
				).Scan(&prevExtID)
				_, _ = s.db.ExecContext(ctx, `
					INSERT INTO issue_external_ids (issue_id, provider, external_id, external_url)
					VALUES (?, ?, ?, ?)
					ON CONFLICT(issue_id, provider) DO UPDATE SET
						external_id = excluded.external_id,
						external_url = COALESCE(NULLIF(excluded.external_url, ''), issue_external_ids.external_url)`,
					existingIssueID, current.PrimaryMetadataProvider, iss.ExternalID, iss.ExternalURL,
				)
				if prevExtID != "" && prevExtID != iss.ExternalID {
					_, _ = s.db.ExecContext(ctx,
						"UPDATE issues SET enriched_at = NULL WHERE id = ?",
						existingIssueID,
					)
				}
			}
		}
	}

	return s.GetSeries(ctx, id)
}

// RefreshIssue fetches rich per-issue metadata from the series' primary provider when supported (e.g. Comic Vine /issue/4000-<id>/).
func (s *Service) RefreshIssue(ctx context.Context, issueID string) (*Issue, error) {
	var seriesID, provider, extID string
	err := s.db.QueryRowContext(ctx, `
		SELECT i.series_id, s.primary_metadata_provider, COALESCE(ie.external_id, '')
		FROM issues i
		JOIN series s ON s.id = i.series_id
		LEFT JOIN issue_external_ids ie ON ie.issue_id = i.id AND ie.provider = s.primary_metadata_provider
		WHERE i.id = ?`, issueID,
	).Scan(&seriesID, &provider, &extID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lookup issue provider: %w", err)
	}
	if extID == "" {
		return nil, fmt.Errorf("%w: no external ID linked for issue on provider %s", ErrValidation, provider)
	}

	issMeta, err := s.metadata.GetIssue(ctx, provider, extID)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	replaceCreators := boolToInt(hasIssueCreators(*issMeta))
	_, err = s.db.ExecContext(ctx, `
		UPDATE issues
		SET title = COALESCE(NULLIF(?, ''), title),
		    summary = COALESCE(NULLIF(?, ''), summary),
		    release_date = COALESCE(NULLIF(?, ''), release_date),
		    isbn = COALESCE(NULLIF(?, ''), isbn),
		    writers = CASE WHEN ? = 1 THEN ? ELSE writers END,
		    artists = CASE WHEN ? = 1 THEN ? ELSE artists END,
		    inkers = CASE WHEN ? = 1 THEN ? ELSE inkers END,
		    colorists = CASE WHEN ? = 1 THEN ? ELSE colorists END,
		    letterers = CASE WHEN ? = 1 THEN ? ELSE letterers END,
		    cover_artists = CASE WHEN ? = 1 THEN ? ELSE cover_artists END,
		    editors = CASE WHEN ? = 1 THEN ? ELSE editors END,
		    translators = CASE WHEN ? = 1 THEN ? ELSE translators END,
		    imprint = COALESCE(NULLIF(?, ''), imprint),
		    genres = COALESCE(NULLIF(?, ''), genres),
		    tags = COALESCE(NULLIF(?, ''), tags),
		    age_rating = COALESCE(NULLIF(?, ''), age_rating),
		    characters = COALESCE(NULLIF(?, ''), characters),
		    teams = COALESCE(NULLIF(?, ''), teams),
		    locations = COALESCE(NULLIF(?, ''), locations),
		    story_arc = COALESCE(NULLIF(?, ''), story_arc),
		    story_arc_number = COALESCE(NULLIF(?, ''), story_arc_number),
		    community_rating = CASE WHEN ? > 0 THEN ? ELSE community_rating END,
		    cover_url = COALESCE(NULLIF(?, ''), cover_url),
		    enriched_at = ?,
		    updated_at = ?
		WHERE id = ?`,
		issMeta.Title, issMeta.Summary, issMeta.ReleaseDate, issMeta.ISBN,
		replaceCreators, issMeta.Writers,
		replaceCreators, issMeta.Artists,
		replaceCreators, issMeta.Inkers,
		replaceCreators, issMeta.Colorists,
		replaceCreators, issMeta.Letterers,
		replaceCreators, issMeta.CoverArtists,
		replaceCreators, issMeta.Editors,
		replaceCreators, issMeta.Translators,
		issMeta.Imprint,
		issMeta.Genres, issMeta.Tags, issMeta.AgeRating, issMeta.Characters, issMeta.Teams, issMeta.Locations,
		issMeta.StoryArc, issMeta.StoryArcNumber, issMeta.CommunityRating, issMeta.CommunityRating,
		issMeta.CoverURL, now, now, issueID,
	)
	if err != nil {
		return nil, fmt.Errorf("update enriched issue: %w", err)
	}
	if issMeta.ExternalURL != "" {
		_, _ = s.db.ExecContext(ctx, `
			UPDATE issue_external_ids SET external_url = ?
			WHERE issue_id = ? AND provider = ?`,
			issMeta.ExternalURL, issueID, provider,
		)
	}

	return s.getSingleIssue(ctx, issueID, provider)
}

// SetSeriesMonitored toggles the monitored flag on a series.
func (s *Service) SetSeriesMonitored(ctx context.Context, id string, monitored bool) (*SeriesDetail, error) {
	monInt := 0
	if monitored {
		monInt = 1
	}
	res, err := s.db.ExecContext(ctx, "UPDATE series SET monitored = ?, updated_at = ? WHERE id = ?", monInt, time.Now().UTC(), id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetSeries(ctx, id)
}

// nextStatusForMonitorToggle computes the next issue status when toggling monitoring.
// Downloaded issues stay downloaded; unmonitoring clears downloading -> unmonitored;
// re-monitoring preserves an active downloading status.
func nextStatusForMonitorToggle(currentStatus string, monitored bool) string {
	if currentStatus == "downloaded" {
		return "downloaded"
	}
	if !monitored {
		return "unmonitored"
	}
	if currentStatus == "downloading" {
		return "downloading"
	}
	return "wanted"
}

// UpdateIssueInput carries mutable fields for PATCH /api/v1/issues/{id}.
type UpdateIssueInput struct {
	Monitored *bool
	IssueType *string
}

// UpdateIssue updates monitoring state and/or issue_type on a single issue.
func (s *Service) UpdateIssue(ctx context.Context, id string, in UpdateIssueInput) (*Issue, error) {
	var seriesID, number, currentType, currentStatus string
	var currentMon int
	err := s.db.QueryRowContext(ctx,
		"SELECT series_id, number, issue_type, status, monitored FROM issues WHERE id = ?", id,
	).Scan(&seriesID, &number, &currentType, &currentStatus, &currentMon)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	nextMon := currentMon == 1
	nextStatus := currentStatus
	if in.Monitored != nil {
		nextMon = *in.Monitored
		nextStatus = nextStatusForMonitorToggle(currentStatus, nextMon)
	}

	nextType := currentType
	if in.IssueType != nil {
		raw := strings.ToLower(strings.TrimSpace(*in.IssueType))
		switch raw {
		case "volume", "issue", "special", "omnibus", "oneshot":
			nextType = raw
		default:
			return nil, fmt.Errorf("%w: invalid issue_type %q", ErrValidation, *in.IssueType)
		}
		if nextType != currentType {
			var conflict int
			if err := s.db.QueryRowContext(ctx,
				"SELECT COUNT(*) FROM issues WHERE series_id = ? AND issue_type = ? AND number = ? AND id != ?",
				seriesID, nextType, number, id,
			).Scan(&conflict); err != nil {
				return nil, err
			}
			if conflict > 0 {
				return nil, fmt.Errorf("%w: another %s issue with number %s already exists in this series", ErrConflict, nextType, number)
			}
		}
	}

	if in.Monitored != nil {
		_, err = s.db.ExecContext(ctx,
			"UPDATE issues SET monitored = ?, status = ?, issue_type = ?, updated_at = ? WHERE id = ?",
			boolToInt(nextMon), nextStatus, nextType, time.Now().UTC(), id,
		)
	} else {
		_, err = s.db.ExecContext(ctx,
			"UPDATE issues SET issue_type = ?, updated_at = ? WHERE id = ?",
			nextType, time.Now().UTC(), id,
		)
	}
	if err != nil {
		return nil, err
	}

	var provider string
	_ = s.db.QueryRowContext(ctx, "SELECT primary_metadata_provider FROM series WHERE id = ?", seriesID).Scan(&provider)
	return s.getSingleIssue(ctx, id, provider)
}

// SetIssueMonitored toggles monitoring on a single issue, updating status between wanted/unmonitored
// (and clearing downloading -> unmonitored when unmonitoring), while preserving downloaded.
func (s *Service) SetIssueMonitored(ctx context.Context, id string, monitored bool) (*Issue, error) {
	return s.UpdateIssue(ctx, id, UpdateIssueInput{Monitored: &monitored})
}

// BulkSetIssuesMonitored updates the monitored flag on multiple issues in a single transaction.
func (s *Service) BulkSetIssuesMonitored(ctx context.Context, issueIDs []string, monitored bool) (int, error) {
	if len(issueIDs) == 0 {
		return 0, nil
	}
	monInt := 0
	if monitored {
		monInt = 1
	}
	now := time.Now().UTC()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()

	updated := 0
	for _, id := range issueIDs {
		var currentStatus string
		err := tx.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = ?", id).Scan(&currentStatus)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, err
		}
		nextStatus := nextStatusForMonitorToggle(currentStatus, monitored)
		res, err := tx.ExecContext(ctx, "UPDATE issues SET monitored = ?, status = ?, updated_at = ? WHERE id = ?",
			monInt, nextStatus, now, id)
		if err != nil {
			return 0, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			updated++
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return updated, nil
}

func (s *Service) getSingleIssue(ctx context.Context, id, provider string) (*Issue, error) {
	var iss Issue
	var imon int
	var enrichedAt sql.NullTime
	err := s.db.QueryRowContext(ctx, `
		SELECT i.id, i.series_id, i.number, i.sort_order, i.issue_type, i.title, i.summary,
		       COALESCE(ie.external_url, ''),
		       i.release_date, i.isbn, i.writers, i.artists, i.inkers, i.colorists, i.letterers,
		       i.cover_artists, i.editors, i.translators, i.imprint, i.genres, i.tags, i.age_rating,
		       i.characters, i.teams, i.locations, i.story_arc, i.story_arc_number, i.community_rating,
		       i.cover_url, i.monitored, i.status, i.enriched_at
		FROM issues i
		LEFT JOIN issue_external_ids ie ON ie.issue_id = i.id AND ie.provider = ?
		WHERE i.id = ?`, provider, id,
	).Scan(
		&iss.ID, &iss.SeriesID, &iss.Number, &iss.SortOrder, &iss.IssueType, &iss.Title, &iss.Summary,
		&iss.ExternalURL,
		&iss.ReleaseDate, &iss.ISBN, &iss.Writers, &iss.Artists, &iss.Inkers, &iss.Colorists, &iss.Letterers,
		&iss.CoverArtists, &iss.Editors, &iss.Translators, &iss.Imprint, &iss.Genres, &iss.Tags, &iss.AgeRating,
		&iss.Characters, &iss.Teams, &iss.Locations, &iss.StoryArc, &iss.StoryArcNumber, &iss.CommunityRating,
		&iss.CoverURL, &imon, &iss.Status, &enrichedAt,
	)
	if err != nil {
		return nil, err
	}
	iss.Monitored = imon == 1
	if enrichedAt.Valid {
		t := enrichedAt.Time
		iss.EnrichedAt = &t
	}
	return &iss, nil
}

func (s *Service) lookupProviderDefaultLanguage(ctx context.Context, provider string) string {
	var lang string
	_ = s.db.QueryRowContext(ctx, "SELECT default_language_iso FROM metadata_providers WHERE id = ?", provider).Scan(&lang)
	return resolveProviderDefaultLanguage(provider, lang)
}

func resolveProviderDefaultLanguage(provider, stored string) string {
	if norm := metadata.NormalizeLanguageISO(stored); norm != "" {
		return norm
	}
	switch provider {
	case "bedetheque":
		return "fr"
	case "comicvine":
		return "en"
	default:
		return ""
	}
}

func resolveEffectiveLanguage(seriesLang, providerDefaultLang string) string {
	if norm := metadata.NormalizeLanguageISO(seriesLang); norm != "" {
		return norm
	}
	return providerDefaultLang
}

// BulkDeleteFilesResult summarizes a batch deletion of issue files on disk.
type BulkDeleteFilesResult struct {
	Deleted int      `json:"deleted"`
	Skipped int      `json:"skipped"`
	Errors  []string `json:"errors,omitempty"`
}

func resolvePathForCompare(p string) string {
	cleaned := filepath.Clean(p)
	if eval, err := filepath.EvalSymlinks(cleaned); err == nil {
		return filepath.Clean(eval)
	}
	return cleaned
}

func (s *Service) ensureSeriesDirHasNoNestedOwnership(ctx context.Context, seriesID, seriesDir string) error {
	targetClean := resolvePathForCompare(seriesDir)

	// 1. Ensure no configured root folder equals or lives inside the deletion target.
	rfRows, err := s.db.QueryContext(ctx, "SELECT path FROM root_folders")
	if err != nil {
		return fmt.Errorf("check root folder overlap: %w", err)
	}
	var rootPaths []string
	for rfRows.Next() {
		var p string
		if scanErr := rfRows.Scan(&p); scanErr != nil {
			_ = rfRows.Close()
			return scanErr
		}
		rootPaths = append(rootPaths, p)
	}
	if err := rfRows.Err(); err != nil {
		_ = rfRows.Close()
		return err
	}
	_ = rfRows.Close()

	for _, rp := range rootPaths {
		rpClean := resolvePathForCompare(rp)
		if rpClean == targetClean || files.IsPathWithinDir(targetClean, rpClean) {
			return fmt.Errorf("%w: refusing to delete directory overlapping configured root folder", ErrValidation)
		}
	}

	// 2. Ensure no other series shares or is nested inside the deletion target.
	serRows, err := s.db.QueryContext(ctx, `
		SELECT rf.path, s.folder_name
		FROM series s
		JOIN root_folders rf ON rf.id = s.root_folder_id
		WHERE s.id != ?`, seriesID)
	if err != nil {
		return fmt.Errorf("check series directory overlap: %w", err)
	}
	type otherSeriesPath struct{ rfPath, folderName string }
	var others []otherSeriesPath
	for serRows.Next() {
		var o otherSeriesPath
		if scanErr := serRows.Scan(&o.rfPath, &o.folderName); scanErr != nil {
			_ = serRows.Close()
			return scanErr
		}
		others = append(others, o)
	}
	if err := serRows.Err(); err != nil {
		_ = serRows.Close()
		return err
	}
	_ = serRows.Close()

	for _, o := range others {
		otherClean := resolvePathForCompare(filepath.Join(o.rfPath, o.folderName))
		if otherClean == targetClean || files.IsPathWithinDir(targetClean, otherClean) {
			return fmt.Errorf("%w: refusing to delete directory shared with or containing another series", ErrValidation)
		}
	}
	return nil
}

// DeleteSeries removes a series from the database and, when deleteFiles is true,
// safely removes its confined directory from disk without following symlinks, deleting the root folder,
// or deleting any overlapping/nested library or series directory.
func (s *Service) DeleteSeries(ctx context.Context, id string, deleteFiles bool) error {
	var rfPath, folderName string
	err := s.db.QueryRowContext(ctx, `
		SELECT rf.path, s.folder_name
		FROM series s
		JOIN root_folders rf ON rf.id = s.root_folder_id
		WHERE s.id = ?`, id,
	).Scan(&rfPath, &folderName)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lookup series for delete: %w", err)
	}

	if deleteFiles {
		trimmedFolder := strings.TrimSpace(folderName)
		if trimmedFolder == "" || trimmedFolder == "." || trimmedFolder == ".." {
			return fmt.Errorf("%w: invalid series folder name", ErrValidation)
		}
		seriesDir := filepath.Join(rfPath, trimmedFolder)
		if err := files.EnsurePathConfined(rfPath, seriesDir, false); err != nil {
			return fmt.Errorf("%w: %v", ErrValidation, err)
		}
		if err := s.ensureSeriesDirHasNoNestedOwnership(ctx, id, seriesDir); err != nil {
			return err
		}
		fi, statErr := os.Lstat(seriesDir)
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("stat series directory: %w", statErr)
		}
		if statErr == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: refusing to delete symlinked series directory", ErrValidation)
			}
			if !fi.IsDir() {
				return fmt.Errorf("%w: series path is not a directory", ErrValidation)
			}
			recycled, _, rbErr := files.MoveDirToRecycleBin(ctx, s.db, seriesDir, trimmedFolder)
			if rbErr != nil {
				return fmt.Errorf("move series directory to recycle bin: %w", rbErr)
			}
			if !recycled {
				if err := os.RemoveAll(seriesDir); err != nil {
					return fmt.Errorf("remove series directory: %w", err)
				}
			}
		}
	}

	res, err := s.db.ExecContext(ctx, "DELETE FROM series WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteIssueFiles deletes all book_files attached to an issue on disk (with strict path confinement
// and symlink checks), removes their database rows, and resets the issue status to wanted/unmonitored
// atomically in a single transaction. Fileless issues are left unchanged with deleted=0.
func (s *Service) DeleteIssueFiles(ctx context.Context, issueID string) (*Issue, int, error) {
	var seriesID, provider, rfPath, folderName string
	var monitored int
	err := s.db.QueryRowContext(ctx, `
		SELECT i.series_id, i.monitored, s.primary_metadata_provider, rf.path, s.folder_name
		FROM issues i
		JOIN series s ON s.id = i.series_id
		JOIN root_folders rf ON rf.id = s.root_folder_id
		WHERE i.id = ?`, issueID,
	).Scan(&seriesID, &monitored, &provider, &rfPath, &folderName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, fmt.Errorf("lookup issue for file deletion: %w", err)
	}

	seriesDir := filepath.Join(rfPath, folderName)
	if err := files.EnsurePathConfined(rfPath, seriesDir, false); err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrValidation, err)
	}

	type fileRow struct {
		id           string
		relativePath string
		absPath      string
		existsOnDisk bool
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, relative_path
		FROM book_files
		WHERE issue_id = ? AND series_id = ?`, issueID, seriesID)
	if err != nil {
		return nil, 0, fmt.Errorf("load issue files: %w", err)
	}
	fileRows := make([]fileRow, 0)
	for rows.Next() {
		var r fileRow
		if scanErr := rows.Scan(&r.id, &r.relativePath); scanErr != nil {
			_ = rows.Close()
			return nil, 0, scanErr
		}
		fileRows = append(fileRows, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, 0, err
	}
	_ = rows.Close()

	// Leave fileless issues (e.g. actively downloading or wanted) completely untouched.
	if len(fileRows) == 0 {
		current, err := s.getSingleIssue(ctx, issueID, provider)
		if err != nil {
			return nil, 0, err
		}
		return current, 0, nil
	}

	// Validate all file paths before deleting anything on disk or in DB.
	for i := range fileRows {
		absPath := filepath.Join(seriesDir, filepath.FromSlash(fileRows[i].relativePath))
		if err := files.EnsurePathConfined(seriesDir, absPath, false); err != nil {
			return nil, 0, fmt.Errorf("%w: %v", ErrValidation, err)
		}
		fi, statErr := os.Lstat(absPath)
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return nil, 0, fmt.Errorf("stat issue file %s: %w", fileRows[i].relativePath, statErr)
		}
		if statErr == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				return nil, 0, fmt.Errorf("%w: refusing to delete symlinked file %s", ErrValidation, fileRows[i].relativePath)
			}
			if fi.IsDir() {
				return nil, 0, fmt.Errorf("%w: refusing to delete directory %s as issue file", ErrValidation, fileRows[i].relativePath)
			}
			fileRows[i].existsOnDisk = true
		}
		fileRows[i].absPath = absPath
	}

	for _, fr := range fileRows {
		if fr.existsOnDisk {
			recycled, _, rbErr := files.MoveFileToRecycleBin(ctx, s.db, fr.absPath, folderName, filepath.Base(fr.absPath))
			if rbErr != nil {
				return nil, 0, fmt.Errorf("move issue file %s to recycle bin: %w", fr.relativePath, rbErr)
			}
			if !recycled {
				if err := os.Remove(fr.absPath); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, 0, fmt.Errorf("remove issue file %s: %w", fr.relativePath, err)
				}
			}
		}
	}

	// Commit all book_files record deletions and the issue status reset atomically.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("begin file delete tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	for _, fr := range fileRows {
		if _, err := tx.ExecContext(ctx, "DELETE FROM book_files WHERE id = ?", fr.id); err != nil {
			return nil, 0, fmt.Errorf("delete book_file record %s: %w", fr.id, err)
		}
	}

	nextStatus := "unmonitored"
	if monitored == 1 {
		nextStatus = "wanted"
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE issues SET status = ?, updated_at = ?
		WHERE id = ?`, nextStatus, time.Now().UTC(), issueID); err != nil {
		return nil, 0, fmt.Errorf("reset issue status: %w", err)
	}

	// Mark previously imported download_history rows for this issue as 'deleted' so
	// auto-import never re-imports the same seeding torrent after the user deletes the file.
	if _, err := tx.ExecContext(ctx, `
		UPDATE download_history SET status = 'deleted'
		WHERE issue_id = ? AND status = 'imported'`, issueID); err != nil {
		return nil, 0, fmt.Errorf("mark download history deleted: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return nil, 0, fmt.Errorf("commit file delete tx: %w", err)
	}

	updated, err := s.getSingleIssue(ctx, issueID, provider)
	if err != nil {
		return nil, len(fileRows), err
	}
	return updated, len(fileRows), nil
}

// DeleteIssuesFiles deletes on-disk files for a batch of issues, skipping issues without files.
func (s *Service) DeleteIssuesFiles(ctx context.Context, issueIDs []string) (*BulkDeleteFilesResult, error) {
	res := &BulkDeleteFilesResult{}
	seen := make(map[string]bool, len(issueIDs))
	for _, raw := range issueIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		_, deleted, err := s.DeleteIssueFiles(ctx, id)
		res.Deleted += deleted
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", id, err))
			continue
		}
		if deleted == 0 {
			res.Skipped++
		}
	}
	return res, nil
}

func (s *Service) loadExternalIDs(ctx context.Context, seriesID string) ([]ExternalID, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT provider, external_id, external_url
		FROM series_external_ids WHERE series_id = ?
		ORDER BY provider ASC`, seriesID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]ExternalID, 0)
	for rows.Next() {
		var e ExternalID
		if err := rows.Scan(&e.Provider, &e.ExternalID, &e.ExternalURL); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

const (
	maxSeriesSearchAliases  = 10
	maxSeriesSearchAliasLen = 120
	maxSeriesCustomTitleLen = 200
)

func effectiveSeriesTitle(providerTitle, customTitle string) string {
	if c := strings.TrimSpace(customTitle); c != "" {
		return c
	}
	return strings.TrimSpace(providerTitle)
}

func normalizeCustomTitle(raw string) (string, error) {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
	if utf8.RuneCountInString(cleaned) > maxSeriesCustomTitleLen {
		return "", fmt.Errorf("%w: custom_title must be at most %d characters", ErrValidation, maxSeriesCustomTitleLen)
	}
	return cleaned, nil
}

func parseSearchAliases(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "[]" {
		return []string{}
	}
	var parsed []string
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return []string{}
	}
	out := make([]string, 0, len(parsed))
	for _, a := range parsed {
		if s := strings.TrimSpace(a); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func normalizeSearchAliases(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		cleaned := strings.Join(strings.Fields(strings.TrimSpace(item)), " ")
		if cleaned == "" {
			continue
		}
		if utf8.RuneCountInString(cleaned) > maxSeriesSearchAliasLen {
			return nil, fmt.Errorf("%w: search alias must be at most %d characters", ErrValidation, maxSeriesSearchAliasLen)
		}
		key := strings.ToLower(cleaned)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, cleaned)
		if len(out) > maxSeriesSearchAliases {
			return nil, fmt.Errorf("%w: at most %d search aliases are allowed per series", ErrValidation, maxSeriesSearchAliases)
		}
	}
	return out, nil
}

func marshalSearchAliases(aliases []string) string {
	if len(aliases) == 0 {
		return "[]"
	}
	b, err := json.Marshal(aliases)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func computeSortTitle(title string) string {
	lower := strings.ToLower(strings.TrimSpace(title))
	for _, prefix := range []string{"the ", "le ", "la ", "les ", "l'", "un ", "une "} {
		if strings.HasPrefix(lower, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(lower, prefix))
		}
	}
	return lower
}

func sanitizeFolderName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "/", "-")
	name = strings.ReplaceAll(name, "\\", "-")
	name = filepath.Base(name)
	if name == "." || name == ".." {
		return ""
	}
	return name
}

func normalizeStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "ended", "hiatus":
		return strings.ToLower(strings.TrimSpace(status))
	default:
		return "continuing"
	}
}

func normalizeIssueType(t string) string {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "volume", "issue", "special", "omnibus", "oneshot":
		return strings.ToLower(strings.TrimSpace(t))
	default:
		return "volume"
	}
}

// hasIssueCreators reports whether a provider payload carries any creator credits for an issue.
// When true, all creator columns are replaced atomically so stale/polluted roles (e.g. old
// placeholder or reprint credits) are cleared; when false (e.g. Comic Vine's volume listing),
// previously enriched per-issue credits are preserved.
func hasIssueCreators(iss metadata.IssueMetadata) bool {
	return iss.Writers != "" || iss.Artists != "" || iss.Inkers != "" || iss.Colorists != "" ||
		iss.Letterers != "" || iss.CoverArtists != "" || iss.Editors != "" || iss.Translators != ""
}
