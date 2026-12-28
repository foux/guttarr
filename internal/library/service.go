package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/foux/guttarr/internal/metadata"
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
	IsHardlinked bool      `json:"is_hardlinked"`
	CreatedAt    time.Time `json:"created_at"`
}

// Issue represents a single volume, issue, special, or omnibus in a series.
type Issue struct {
	ID          string    `json:"id"`
	SeriesID    string    `json:"series_id"`
	Number      string    `json:"number"`
	SortOrder   float64   `json:"sort_order"`
	IssueType   string    `json:"issue_type"`
	Title       string    `json:"title"`
	ReleaseDate string    `json:"release_date"`
	ISBN        string    `json:"isbn"`
	Writers     string    `json:"writers"`
	Artists     string    `json:"artists"`
	CoverURL    string    `json:"cover_url"`
	Monitored   bool      `json:"monitored"`
	Status      string    `json:"status"`
	File        *BookFile `json:"file,omitempty"`
}

// Series represents a series stored in the library.
type Series struct {
	ID                      string       `json:"id"`
	RootFolderID            string       `json:"root_folder_id"`
	RootFolderName          string       `json:"root_folder_name"`
	RootFolderPath          string       `json:"root_folder_path"`
	FolderName              string       `json:"folder_name"`
	Title                   string       `json:"title"`
	SortTitle               string       `json:"sort_title"`
	MediaType               string       `json:"media_type"`
	PrimaryMetadataProvider string       `json:"primary_metadata_provider"`
	Status                  string       `json:"status"`
	Publisher               string       `json:"publisher"`
	StartYear               int          `json:"start_year"`
	Synopsis                string       `json:"synopsis"`
	CoverURL                string       `json:"cover_url"`
	Monitored               bool         `json:"monitored"`
	MonitorPolicy           string       `json:"monitor_policy"`
	MonitorSpecials         bool         `json:"monitor_specials"`
	MonitorOmnibuses        bool         `json:"monitor_omnibuses"`
	MonitorPolicyInherited  bool         `json:"monitor_policy_inherited"`
	HaveCount               int          `json:"have_count"`
	TotalCount              int          `json:"total_count"`
	ExternalIDs             []ExternalID `json:"external_ids"`
	CreatedAt               time.Time    `json:"created_at"`
	UpdatedAt               time.Time    `json:"updated_at"`
}

// SeriesDetail includes the full ordered list of issues and attached files.
type SeriesDetail struct {
	Series
	RootFolderMonitorPolicy    string  `json:"root_folder_monitor_policy"`
	RootFolderMonitorSpecials  bool    `json:"root_folder_monitor_specials"`
	RootFolderMonitorOmnibuses bool    `json:"root_folder_monitor_omnibuses"`
	Issues                     []Issue `json:"issues"`
}

// AddSeriesInput defines parameters to add a series from a metadata provider.
type AddSeriesInput struct {
	RootFolderID     string
	FolderName       string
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

	folderName := sanitizeFolderName(in.FolderName)
	if folderName == "" {
		folderName = sanitizeFolderName(details.Title)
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

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO series (
			id, root_folder_id, folder_name, title, sort_title, media_type,
			primary_metadata_provider, status, publisher, start_year, synopsis, cover_url,
			monitored, monitor_policy, monitor_specials, monitor_omnibuses, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		seriesID, in.RootFolderID, folderName, details.Title, computeSortTitle(details.Title), mediaType,
		in.Provider, normalizeStatus(details.Status), details.Publisher, details.StartYear, details.Synopsis, details.CoverURL,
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
				id, series_id, number, sort_order, issue_type, title, release_date,
				isbn, writers, artists, cover_url, monitored, status, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			issueID, seriesID, iss.Number, iss.SortOrder, issueType,
			iss.Title, iss.ReleaseDate, iss.ISBN, iss.Writers, iss.Artists, iss.CoverURL,
			boolToInt(monIssue), status, now, now,
		)
		if err != nil {
			return nil, fmt.Errorf("insert issue %s: %w", iss.Number, err)
		}
		if iss.ExternalID != "" {
			_, _ = tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO issue_external_ids (issue_id, provider, external_id)
				VALUES (?, ?, ?)`, issueID, in.Provider, iss.ExternalID)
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
		SELECT s.id, s.root_folder_id, rf.name, rf.path, s.folder_name, s.title, s.sort_title,
		       s.media_type, s.primary_metadata_provider, s.status, s.publisher, s.start_year,
		       s.synopsis, s.cover_url, s.monitored, s.monitor_policy, s.monitor_specials, s.monitor_omnibuses,
		       rf.default_monitor_policy, rf.default_monitor_specials, rf.default_monitor_omnibuses,
		       s.created_at, s.updated_at,
		       (SELECT COUNT(*) FROM issues i WHERE i.series_id = s.id AND i.status = 'downloaded') AS have_count,
		       (SELECT COUNT(*) FROM issues i WHERE i.series_id = s.id AND (i.monitored = 1 OR i.status = 'downloaded')) AS total_count
		FROM series s
		JOIN root_folders rf ON rf.id = s.root_folder_id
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
		query += " AND (LOWER(s.title) LIKE ? OR LOWER(s.publisher) LIKE ?)"
		like := "%" + strings.ToLower(q) + "%"
		args = append(args, like, like)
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
		var sPolicy, rfPolicy string
		var sSpec, sOmni sql.NullInt64
		var rfSpec, rfOmni int
		if err := rows.Scan(
			&sr.ID, &sr.RootFolderID, &sr.RootFolderName, &sr.RootFolderPath, &sr.FolderName,
			&sr.Title, &sr.SortTitle, &sr.MediaType, &sr.PrimaryMetadataProvider, &sr.Status,
			&sr.Publisher, &sr.StartYear, &sr.Synopsis, &sr.CoverURL, &mon,
			&sPolicy, &sSpec, &sOmni, &rfPolicy, &rfSpec, &rfOmni,
			&sr.CreatedAt, &sr.UpdatedAt,
			&sr.HaveCount, &sr.TotalCount,
		); err != nil {
			return nil, err
		}
		sr.Monitored = mon == 1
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
	var sPolicy, rfPolicy string
	var sSpec, sOmni sql.NullInt64
	var rfSpec, rfOmni int
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.root_folder_id, rf.name, rf.path, s.folder_name, s.title, s.sort_title,
		       s.media_type, s.primary_metadata_provider, s.status, s.publisher, s.start_year,
		       s.synopsis, s.cover_url, s.monitored, s.monitor_policy, s.monitor_specials, s.monitor_omnibuses,
		       rf.default_monitor_policy, rf.default_monitor_specials, rf.default_monitor_omnibuses,
		       s.created_at, s.updated_at
		FROM series s
		JOIN root_folders rf ON rf.id = s.root_folder_id
		WHERE s.id = ?`, id,
	).Scan(
		&detail.ID, &detail.RootFolderID, &detail.RootFolderName, &detail.RootFolderPath, &detail.FolderName,
		&detail.Title, &detail.SortTitle, &detail.MediaType, &detail.PrimaryMetadataProvider, &detail.Status,
		&detail.Publisher, &detail.StartYear, &detail.Synopsis, &detail.CoverURL, &mon,
		&sPolicy, &sSpec, &sOmni, &rfPolicy, &rfSpec, &rfOmni,
		&detail.CreatedAt, &detail.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get series: %w", err)
	}
	detail.Monitored = mon == 1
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

	// Load book files keyed by issue_id.
	filesByIssue := make(map[string]BookFile)
	fRows, err := s.db.QueryContext(ctx, `
		SELECT id, series_id, COALESCE(issue_id, ''), relative_path, format, size_bytes, is_hardlinked, created_at
		FROM book_files WHERE series_id = ?`, id)
	if err != nil {
		return nil, fmt.Errorf("load book files: %w", err)
	}
	for fRows.Next() {
		var bf BookFile
		var hl int
		if err := fRows.Scan(&bf.ID, &bf.SeriesID, &bf.IssueID, &bf.RelativePath, &bf.Format, &bf.SizeBytes, &hl, &bf.CreatedAt); err != nil {
			_ = fRows.Close()
			return nil, err
		}
		bf.IsHardlinked = hl == 1
		if bf.IssueID != "" {
			filesByIssue[bf.IssueID] = bf
		}
	}
	_ = fRows.Close()

	// Load issues.
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, series_id, number, sort_order, issue_type, title, release_date,
		       isbn, writers, artists, cover_url, monitored, status
		FROM issues
		WHERE series_id = ?
		ORDER BY CASE issue_type WHEN 'volume' THEN 0 WHEN 'issue' THEN 0 WHEN 'oneshot' THEN 1 WHEN 'special' THEN 2 WHEN 'omnibus' THEN 3 ELSE 4 END, sort_order ASC`, id)
	if err != nil {
		return nil, fmt.Errorf("load issues: %w", err)
	}
	defer func() { _ = rows.Close() }()

	detail.Issues = make([]Issue, 0)
	for rows.Next() {
		var iss Issue
		var imon int
		if err := rows.Scan(
			&iss.ID, &iss.SeriesID, &iss.Number, &iss.SortOrder, &iss.IssueType, &iss.Title,
			&iss.ReleaseDate, &iss.ISBN, &iss.Writers, &iss.Artists, &iss.CoverURL, &imon, &iss.Status,
		); err != nil {
			return nil, err
		}
		iss.Monitored = imon == 1
		if bf, ok := filesByIssue[iss.ID]; ok {
			bfCopy := bf
			iss.File = &bfCopy
		}
		if iss.Status == "downloaded" {
			detail.HaveCount++
		}
		if iss.Monitored || iss.Status == "downloaded" {
			detail.TotalCount++
		}
		detail.Issues = append(detail.Issues, iss)
	}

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
	_, err = s.db.ExecContext(ctx, `
		UPDATE series
		SET title = ?, sort_title = ?, status = ?, publisher = ?, start_year = ?, synopsis = ?, cover_url = ?, updated_at = ?
		WHERE id = ?`,
		details.Title, computeSortTitle(details.Title), normalizeStatus(details.Status),
		details.Publisher, details.StartYear, details.Synopsis, details.CoverURL, now, id,
	)
	if err != nil {
		return nil, fmt.Errorf("update series metadata: %w", err)
	}

	effectiveRule := MonitoringRule{
		Policy:           current.MonitorPolicy,
		MonitorSpecials:  current.MonitorSpecials,
		MonitorOmnibuses: current.MonitorOmnibuses,
		Inherited:        current.MonitorPolicyInherited,
	}

	for _, iss := range details.Issues {
		issueType := normalizeIssueType(iss.IssueType)
		res, err := s.db.ExecContext(ctx, `
			UPDATE issues
			SET title = ?, release_date = ?, isbn = ?, writers = ?, artists = ?, cover_url = ?, sort_order = ?, updated_at = ?
			WHERE series_id = ? AND issue_type = ? AND number = ?`,
			iss.Title, iss.ReleaseDate, iss.ISBN, iss.Writers, iss.Artists, iss.CoverURL, iss.SortOrder, now,
			id, issueType, iss.Number,
		)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			issueID := uuid.NewString()
			monIssue := current.Monitored && shouldMonitorIssue(issueType, iss.ReleaseDate, effectiveRule, current.CreatedAt)
			status := "unmonitored"
			if monIssue {
				status = "wanted"
			}
			_, err = s.db.ExecContext(ctx, `
				INSERT INTO issues (
					id, series_id, number, sort_order, issue_type, title, release_date,
					isbn, writers, artists, cover_url, monitored, status, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				issueID, id, iss.Number, iss.SortOrder, issueType, iss.Title, iss.ReleaseDate,
				iss.ISBN, iss.Writers, iss.Artists, iss.CoverURL, boolToInt(monIssue), status, now, now,
			)
			if err != nil {
				return nil, err
			}
		}
	}

	return s.GetSeries(ctx, id)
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

// SetIssueMonitored toggles monitoring on a single issue, updating status between wanted/unmonitored unless downloaded.
func (s *Service) SetIssueMonitored(ctx context.Context, id string, monitored bool) (*Issue, error) {
	var currentStatus string
	err := s.db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = ?", id).Scan(&currentStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	nextStatus := currentStatus
	if currentStatus != "downloaded" && currentStatus != "downloading" {
		if monitored {
			nextStatus = "wanted"
		} else {
			nextStatus = "unmonitored"
		}
	}

	monInt := 0
	if monitored {
		monInt = 1
	}
	_, err = s.db.ExecContext(ctx, "UPDATE issues SET monitored = ?, status = ?, updated_at = ? WHERE id = ?",
		monInt, nextStatus, time.Now().UTC(), id)
	if err != nil {
		return nil, err
	}

	var iss Issue
	var imon int
	err = s.db.QueryRowContext(ctx, `
		SELECT id, series_id, number, sort_order, issue_type, title, release_date,
		       isbn, writers, artists, cover_url, monitored, status
		FROM issues WHERE id = ?`, id,
	).Scan(
		&iss.ID, &iss.SeriesID, &iss.Number, &iss.SortOrder, &iss.IssueType, &iss.Title,
		&iss.ReleaseDate, &iss.ISBN, &iss.Writers, &iss.Artists, &iss.CoverURL, &imon, &iss.Status,
	)
	if err != nil {
		return nil, err
	}
	iss.Monitored = imon == 1
	return &iss, nil
}

// DeleteSeries removes a series from the database (without deleting files on disk).
func (s *Service) DeleteSeries(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM series WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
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
