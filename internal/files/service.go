package files

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/guttarr/guttarr/internal/jobs"
)

var (
	ErrNotFound   = errors.New("not found")
	ErrValidation = errors.New("validation error")
	ErrConflict   = errors.New("conflict")
)

// FileManagementSettings holds global naming, hardlink, conversion, tagging, and recycle bin preferences.
type FileManagementSettings struct {
	SeriesFolderTemplate  string    `json:"series_folder_template"`
	FileNamingTemplate    string    `json:"file_naming_template"`
	OneShotNamingTemplate string    `json:"oneshot_naming_template"`
	UseHardlinks          bool      `json:"use_hardlinks"`
	AutoConvertMode       string    `json:"auto_convert_mode"` // none | cbr_to_cbz | cbr_pdf_to_cbz
	EmbedComicInfo        bool      `json:"embed_comicinfo"`
	AutoSyncComicInfo     bool      `json:"auto_sync_comicinfo"`
	EmbedComicInfoPages   bool      `json:"embed_comicinfo_pages"`
	RecycleBinEnabled     bool      `json:"recycle_bin_enabled"`
	RecycleBinPath        string    `json:"recycle_bin_path"`
	RecycleBinCleanupDays int       `json:"recycle_bin_cleanup_days"`
	UpdatedAt             time.Time `json:"updated_at"`
}

// IssueComicInfoPreview returns the computed ComicInfo v2.0/v2.1 metadata and XML for an issue.
type IssueComicInfoPreview struct {
	ComicInfo              ComicInfo `json:"comicinfo"`
	XML                    string    `json:"xml"`
	UsingSeriesSynopsis    bool      `json:"using_series_synopsis"`
	IncludePages           bool      `json:"include_pages"`
	HasCBZFile             bool      `json:"has_cbz_file"`
	Synced                 bool      `json:"synced"`
}

// RenamePreviewItem describes a proposed rename and metadata/conversion status for one file.
type RenamePreviewItem struct {
	BookFileID      string `json:"book_file_id"`
	IssueID         string `json:"issue_id"`
	IssueNumber     string `json:"issue_number"`
	CurrentPath     string `json:"current_path"`
	NewPath         string `json:"new_path"`
	Format          string `json:"format"`
	NeedsRename     bool   `json:"needs_rename"`
	NeedsConversion bool   `json:"needs_conversion"`
	ComicInfoSynced bool   `json:"comicinfo_synced"`
}

// BatchOpResult summarizes a rename, conversion, or metadata sync operation.
type BatchOpResult struct {
	Processed int      `json:"processed"`
	Skipped   int      `json:"skipped"`
	Errors    []string `json:"errors,omitempty"`
}

// Service manages file operations, settings, ComicInfo.xml syncing, conversion, and CBL lists.
type Service struct {
	db      *sql.DB
	tracker *jobs.Tracker
	dataDir string
}

// NewService creates a new file management service.
func NewService(db *sql.DB, tracker ...*jobs.Tracker) *Service {
	var t *jobs.Tracker
	if len(tracker) > 0 {
		t = tracker[0]
	}
	return &Service{db: db, tracker: t}
}

// SetDataDir configures the application data directory so destructive Recycle Bin
// operations and validation can reject any overlap with app data (DB, keys, etc.).
func (s *Service) SetDataDir(dir string) {
	s.dataDir = strings.TrimSpace(dir)
}

// GetSettings returns the global file management configuration.
func (s *Service) GetSettings(ctx context.Context) (*FileManagementSettings, error) {
	var cfg FileManagementSettings
	var hl, embed, autoSync, embedPages, rbEnabled int
	err := s.db.QueryRowContext(ctx, `
		SELECT series_folder_template, file_naming_template, oneshot_naming_template, use_hardlinks, auto_convert_mode,
		       embed_comicinfo, auto_sync_comicinfo, embed_comicinfo_pages,
		       COALESCE(recycle_bin_enabled, 0), COALESCE(recycle_bin_path, ''), COALESCE(recycle_bin_cleanup_days, 7), updated_at
		FROM file_management_settings WHERE id = 1`,
	).Scan(&cfg.SeriesFolderTemplate, &cfg.FileNamingTemplate, &cfg.OneShotNamingTemplate, &hl, &cfg.AutoConvertMode, &embed, &autoSync, &embedPages, &rbEnabled, &cfg.RecycleBinPath, &cfg.RecycleBinCleanupDays, &cfg.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("load file management settings: %w", err)
	}
	cfg.UseHardlinks = hl == 1
	cfg.EmbedComicInfo = embed == 1
	cfg.AutoSyncComicInfo = autoSync == 1
	cfg.EmbedComicInfoPages = embedPages == 1
	cfg.RecycleBinPath = strings.TrimSpace(cfg.RecycleBinPath)
	cfg.RecycleBinEnabled = rbEnabled == 1 && cfg.RecycleBinPath != ""
	if cfg.RecycleBinCleanupDays < 0 {
		cfg.RecycleBinCleanupDays = 0
	}
	return &cfg, nil
}

// UpdateSettings persists global file management configuration.
func (s *Service) UpdateSettings(ctx context.Context, cfg FileManagementSettings) (*FileManagementSettings, error) {
	if strings.TrimSpace(cfg.SeriesFolderTemplate) == "" {
		cfg.SeriesFolderTemplate = DefaultSeriesFolderTemplate
	}
	if strings.TrimSpace(cfg.FileNamingTemplate) == "" {
		cfg.FileNamingTemplate = DefaultFileNamingTemplate
	}
	if strings.TrimSpace(cfg.OneShotNamingTemplate) == "" {
		cfg.OneShotNamingTemplate = DefaultOneShotNamingTemplate
	}
	if err := ValidateFolderTemplate(cfg.SeriesFolderTemplate); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if err := ValidateFileTemplate(cfg.FileNamingTemplate); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if err := ValidateFileTemplate(cfg.OneShotNamingTemplate); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	switch cfg.AutoConvertMode {
	case "none", "cbr_to_cbz", "cbr_pdf_to_cbz":
	default:
		cfg.AutoConvertMode = "cbr_to_cbz"
	}

	rbPath := strings.TrimSpace(cfg.RecycleBinPath)
	if cfg.RecycleBinEnabled {
		if rbPath == "" {
			return nil, fmt.Errorf("%w: recycle_bin_path is required when recycle_bin_enabled is true", ErrValidation)
		}
		validatedPath, err := ValidateRecycleBinPathWithDataDir(ctx, s.db, rbPath, s.dataDir)
		if err != nil {
			return nil, err
		}
		rbPath = validatedPath
		if err := EnsureRecycleBinInitialized(rbPath); err != nil {
			return nil, err
		}
	} else if rbPath != "" {
		rbPath = filepath.Clean(rbPath)
	}
	if cfg.RecycleBinCleanupDays < 0 || cfg.RecycleBinCleanupDays > MaxRecycleBinCleanupDays {
		return nil, fmt.Errorf("%w: recycle_bin_cleanup_days must be between 0 and %d", ErrValidation, MaxRecycleBinCleanupDays)
	}

	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		UPDATE file_management_settings
		SET series_folder_template = ?, file_naming_template = ?, oneshot_naming_template = ?, use_hardlinks = ?,
		    auto_convert_mode = ?, embed_comicinfo = ?, auto_sync_comicinfo = ?, embed_comicinfo_pages = ?,
		    recycle_bin_enabled = ?, recycle_bin_path = ?, recycle_bin_cleanup_days = ?, updated_at = ?
		WHERE id = 1`,
		strings.TrimSpace(cfg.SeriesFolderTemplate), strings.TrimSpace(cfg.FileNamingTemplate),
		strings.TrimSpace(cfg.OneShotNamingTemplate),
		boolToInt(cfg.UseHardlinks), cfg.AutoConvertMode,
		boolToInt(cfg.EmbedComicInfo), boolToInt(cfg.AutoSyncComicInfo), boolToInt(cfg.EmbedComicInfoPages),
		boolToInt(cfg.RecycleBinEnabled && rbPath != ""), rbPath, cfg.RecycleBinCleanupDays, now,
	)
	if err != nil {
		return nil, fmt.Errorf("update file management settings: %w", err)
	}
	return s.GetSettings(ctx)
}

type seriesFileRow struct {
	bookFileID      string
	issueID         string
	relativePath    string
	format          string
	metadataHash    string
	issueNumber     string
	issueTitle      string
	issueSummary    string
	issueExtURL     string
	releaseDate     string
	issueType       string
	writers         string
	artists         string
	inkers          string
	colorists       string
	letterers       string
	coverArtists    string
	editors         string
	translators     string
	imprint         string
	genres          string
	tags            string
	ageRating       string
	characters      string
	teams           string
	locations       string
	storyArc        string
	storyArcNumber  string
	communityRating float64
	isbn            string
}

type seriesContext struct {
	id                  string
	title               string
	publisher           string
	imprint             string
	startYear           int
	synopsis            string
	mediaType           string
	primaryProvider     string
	languageISO         string
	providerDefaultLang string
	seriesExtURL        string
	genres              string
	tags                string
	ageRating           string
	seriesGroup         string
	communityRating     float64
	regularIssueCount   int
	rootFolderPath      string
	folderName          string
	namingTemplate      string
}

func (s *Service) loadSeriesHeader(ctx context.Context, seriesID string) (*seriesContext, error) {
	var sc seriesContext
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, COALESCE(NULLIF(s.custom_title, ''), s.title), s.publisher, s.imprint, s.start_year, s.synopsis,
		       s.media_type, s.primary_metadata_provider, s.language_iso,
		       COALESCE(mp.default_language_iso, ''),
		       COALESCE(se.external_url, ''),
		       s.genres, s.tags, s.age_rating, s.series_group, s.community_rating,
		       (SELECT COUNT(*) FROM issues i WHERE i.series_id = s.id AND i.issue_type NOT IN ('special', 'omnibus')),
		       rf.path, s.folder_name, rf.default_naming_template
		FROM series s
		JOIN root_folders rf ON rf.id = s.root_folder_id
		LEFT JOIN metadata_providers mp ON mp.id = s.primary_metadata_provider
		LEFT JOIN series_external_ids se ON se.series_id = s.id AND se.provider = s.primary_metadata_provider
		WHERE s.id = ?`, seriesID,
	).Scan(
		&sc.id, &sc.title, &sc.publisher, &sc.imprint, &sc.startYear, &sc.synopsis,
		&sc.mediaType, &sc.primaryProvider, &sc.languageISO,
		&sc.providerDefaultLang, &sc.seriesExtURL,
		&sc.genres, &sc.tags, &sc.ageRating, &sc.seriesGroup, &sc.communityRating,
		&sc.regularIssueCount,
		&sc.rootFolderPath, &sc.folderName, &sc.namingTemplate,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sc, nil
}

func (s *Service) loadSeriesContext(ctx context.Context, seriesID string) (*seriesContext, []seriesFileRow, error) {
	sc, err := s.loadSeriesHeader(ctx, seriesID)
	if err != nil {
		return nil, nil, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT bf.id, i.id, bf.relative_path, bf.format, bf.metadata_hash,
		       i.number, i.title, i.summary, COALESCE(ie.external_url, ''),
		       i.release_date, i.issue_type, i.writers, i.artists, i.inkers, i.colorists,
		       i.letterers, i.cover_artists, i.editors, i.translators, i.imprint, i.genres,
		       i.tags, i.age_rating, i.characters, i.teams, i.locations, i.story_arc,
		       i.story_arc_number, i.community_rating, i.isbn
		FROM book_files bf
		JOIN issues i ON i.id = bf.issue_id
		LEFT JOIN issue_external_ids ie ON ie.issue_id = i.id AND ie.provider = ?
		WHERE bf.series_id = ?
		ORDER BY i.sort_order ASC`, sc.primaryProvider, seriesID)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]seriesFileRow, 0)
	for rows.Next() {
		var r seriesFileRow
		if err := rows.Scan(
			&r.bookFileID, &r.issueID, &r.relativePath, &r.format, &r.metadataHash,
			&r.issueNumber, &r.issueTitle, &r.issueSummary, &r.issueExtURL,
			&r.releaseDate, &r.issueType, &r.writers, &r.artists, &r.inkers, &r.colorists,
			&r.letterers, &r.coverArtists, &r.editors, &r.translators, &r.imprint, &r.genres,
			&r.tags, &r.ageRating, &r.characters, &r.teams, &r.locations, &r.storyArc,
			&r.storyArcNumber, &r.communityRating, &r.isbn,
		); err != nil {
			return nil, nil, err
		}
		items = append(items, r)
	}
	return sc, items, rows.Err()
}

// PreviewRename computes target filenames, conversion needs, and ComicInfo.xml sync state for a series.
func (s *Service) PreviewRename(ctx context.Context, seriesID string) ([]RenamePreviewItem, error) {
	sc, items, err := s.loadSeriesContext(ctx, seriesID)
	if err != nil {
		return nil, err
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]RenamePreviewItem, 0, len(items))
	for _, r := range items {
		fileExt := strings.TrimPrefix(strings.ToLower(filepath.Ext(r.relativePath)), ".")
		if fileExt == "" {
			fileExt = r.format
		}
		tpl := SelectIssueNamingTemplate(r.issueType, sc.namingTemplate, settings.FileNamingTemplate, settings.OneShotNamingTemplate)
		newName := FormatIssueFilename(tpl,
			SeriesNamingInfo{Title: sc.title, StartYear: sc.startYear, Publisher: sc.publisher},
			IssueNamingInfo{Number: r.issueNumber, Title: r.issueTitle, ReleaseDate: r.releaseDate, IssueType: r.issueType},
			fileExt,
		)
		info := buildComicInfoFromRow(sc, r)
		expectedHash := ComputeMetadataHash(info, settings.EmbedComicInfoPages)

		needsConv := (r.format == "cbr" && settings.AutoConvertMode != "none") ||
			(r.format == "pdf" && settings.AutoConvertMode == "cbr_pdf_to_cbz")

		out = append(out, RenamePreviewItem{
			BookFileID:      r.bookFileID,
			IssueID:         r.issueID,
			IssueNumber:     r.issueNumber,
			CurrentPath:     r.relativePath,
			NewPath:         newName,
			Format:          r.format,
			NeedsRename:     r.relativePath != newName,
			NeedsConversion: needsConv,
			ComicInfoSynced: r.format == "cbz" && r.metadataHash == expectedHash,
		})
	}
	return out, nil
}

// ApplyRename renames matched files in a series folder according to the naming template.
func (s *Service) ApplyRename(ctx context.Context, seriesID string) (*BatchOpResult, error) {
	sc, _, err := s.loadSeriesContext(ctx, seriesID)
	if err != nil {
		return nil, err
	}
	preview, err := s.PreviewRename(ctx, seriesID)
	if err != nil {
		return nil, err
	}

	seriesDir := filepath.Join(sc.rootFolderPath, sc.folderName)
	res := &BatchOpResult{}
	for _, p := range preview {
		if !p.NeedsRename {
			res.Skipped++
			continue
		}
		oldAbs := filepath.Join(seriesDir, filepath.FromSlash(p.CurrentPath))
		newAbs := filepath.Join(seriesDir, filepath.FromSlash(p.NewPath))
		if err := EnsurePathConfined(seriesDir, oldAbs, false); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", p.CurrentPath, err))
			continue
		}
		if err := EnsurePathConfined(seriesDir, newAbs, false); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", p.CurrentPath, err))
			continue
		}
		if filepath.Clean(oldAbs) != filepath.Clean(newAbs) {
			if newInfo, statErr := os.Lstat(newAbs); statErr == nil {
				oldInfo, oldErr := os.Lstat(oldAbs)
				if oldErr != nil || !os.SameFile(oldInfo, newInfo) {
					res.Errors = append(res.Errors, fmt.Sprintf("%s: target file already exists (%s)", p.CurrentPath, p.NewPath))
					continue
				}
			}
		}
		if err := os.MkdirAll(filepath.Dir(newAbs), 0o750); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", p.CurrentPath, err))
			continue
		}
		if err := os.Rename(oldAbs, newAbs); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", p.CurrentPath, err))
			continue
		}
		if _, err := s.db.ExecContext(ctx, "UPDATE book_files SET relative_path = ? WHERE id = ?", p.NewPath, p.BookFileID); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("db update %s: %v", p.NewPath, err))
			continue
		}
		res.Processed++
	}
	return res, nil
}

// SyncSeriesMetadata embeds updated ComicInfo.xml into all outdated CBZ archives in a series.
func (s *Service) SyncSeriesMetadata(ctx context.Context, seriesID string) (*BatchOpResult, error) {
	sc, items, err := s.loadSeriesContext(ctx, seriesID)
	if err != nil {
		return nil, err
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}

	seriesDir := filepath.Join(sc.rootFolderPath, sc.folderName)
	res := &BatchOpResult{}
	now := time.Now().UTC()

	var jobID string
	if s.tracker != nil {
		jobID = s.tracker.Start("sync-metadata", "Sync ComicInfo.xml — "+sc.title, len(items))
		defer func() {
			s.tracker.Finish(jobID, fmt.Sprintf("%d synced, %d skipped", res.Processed, res.Skipped), len(res.Errors) > 0 && res.Processed == 0)
		}()
	}

	for idx, r := range items {
		if s.tracker != nil {
			s.tracker.Advance(jobID, idx, r.relativePath)
		}
		if r.format != "cbz" {
			res.Skipped++
			continue
		}
		info := buildComicInfoFromRow(sc, r)
		hash := ComputeMetadataHash(info, settings.EmbedComicInfoPages)
		if r.metadataHash == hash {
			res.Skipped++
			continue
		}

		absPath := filepath.Join(seriesDir, filepath.FromSlash(r.relativePath))
		pageCount, pages, err := InspectCBZPages(absPath, settings.EmbedComicInfoPages)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", r.relativePath, err))
			continue
		}
		info.PageCount = pageCount
		if settings.EmbedComicInfoPages && len(pages) > 0 {
			info.Pages = &ComicPages{Pages: pages}
		}

		if err := EmbedComicInfoInCBZ(absPath, info); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", r.relativePath, err))
			continue
		}
		if _, err := s.db.ExecContext(ctx,
			"UPDATE book_files SET metadata_hash = ?, comicinfo_synced_at = ?, page_count = ?, is_hardlinked = 0 WHERE id = ?",
			hash, now, pageCount, r.bookFileID,
		); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("db update %s: %v", r.relativePath, err))
			continue
		}
		res.Processed++
		if s.tracker != nil {
			s.tracker.Advance(jobID, idx+1, r.relativePath)
		}
	}
	return res, nil
}

// BuildAndEmbedIssueComicInfo constructs the full Anansi v2.0/v2.1 ComicInfo for an issue,
// inspects the target CBZ for PageCount and optional <Pages>, atomically embeds ComicInfo.xml,
// and returns the metadata hash and page count for persistence in book_files.
func (s *Service) BuildAndEmbedIssueComicInfo(ctx context.Context, seriesID, issueID, cbzPath string) (string, int, error) {
	sc, err := s.loadSeriesHeader(ctx, seriesID)
	if err != nil {
		return "", 0, err
	}
	r, err := s.loadSingleIssueRow(ctx, sc.primaryProvider, issueID)
	if err != nil {
		return "", 0, err
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return "", 0, err
	}

	info := buildComicInfoFromRow(sc, *r)
	pageCount, pages, err := InspectCBZPages(cbzPath, settings.EmbedComicInfoPages)
	if err != nil {
		return "", 0, err
	}
	info.PageCount = pageCount
	if settings.EmbedComicInfoPages && len(pages) > 0 {
		info.Pages = &ComicPages{Pages: pages}
	}

	if err := EmbedComicInfoInCBZ(cbzPath, info); err != nil {
		return "", 0, err
	}
	return ComputeMetadataHash(info, settings.EmbedComicInfoPages), pageCount, nil
}

// RenameAndSyncBookFileResult summarizes a single-file rename and ComicInfo.xml sync operation.
type RenameAndSyncBookFileResult struct {
	Renamed         bool
	ComicInfoSynced bool
	RelativePath    string
	PageCount       int
	Warnings        []string
}

// RenameAndSyncBookFile renames a single matched book_file according to the series/global naming
// template and embeds updated ComicInfo.xml (hardlink-safe) if the file is a CBZ archive.
func (s *Service) RenameAndSyncBookFile(ctx context.Context, bookFileID string) (*RenameAndSyncBookFileResult, error) {
	var seriesID, issueID string
	err := s.db.QueryRowContext(ctx, `
		SELECT series_id, COALESCE(issue_id, '')
		FROM book_files
		WHERE id = ?`, bookFileID,
	).Scan(&seriesID, &issueID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if issueID == "" {
		return nil, fmt.Errorf("%w: book file is not matched to an issue", ErrValidation)
	}

	sc, err := s.loadSeriesHeader(ctx, seriesID)
	if err != nil {
		return nil, err
	}

	var r seriesFileRow
	err = s.db.QueryRowContext(ctx, `
		SELECT bf.id, i.id, bf.relative_path, bf.format, bf.metadata_hash,
		       i.number, i.title, i.summary, COALESCE(ie.external_url, ''),
		       i.release_date, i.issue_type, i.writers, i.artists, i.inkers, i.colorists,
		       i.letterers, i.cover_artists, i.editors, i.translators, i.imprint, i.genres,
		       i.tags, i.age_rating, i.characters, i.teams, i.locations, i.story_arc,
		       i.story_arc_number, i.community_rating, i.isbn
		FROM book_files bf
		JOIN issues i ON i.id = bf.issue_id
		LEFT JOIN issue_external_ids ie ON ie.issue_id = i.id AND ie.provider = ?
		WHERE bf.id = ?`, sc.primaryProvider, bookFileID,
	).Scan(
		&r.bookFileID, &r.issueID, &r.relativePath, &r.format, &r.metadataHash,
		&r.issueNumber, &r.issueTitle, &r.issueSummary, &r.issueExtURL,
		&r.releaseDate, &r.issueType, &r.writers, &r.artists, &r.inkers, &r.colorists,
		&r.letterers, &r.coverArtists, &r.editors, &r.translators, &r.imprint, &r.genres,
		&r.tags, &r.ageRating, &r.characters, &r.teams, &r.locations, &r.storyArc,
		&r.storyArcNumber, &r.communityRating, &r.isbn,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}

	seriesDir := filepath.Join(sc.rootFolderPath, sc.folderName)
	currentRel := r.relativePath
	res := &RenameAndSyncBookFileResult{RelativePath: currentRel}

	// 1. Rename according to template if needed.
	fileExt := strings.TrimPrefix(strings.ToLower(filepath.Ext(currentRel)), ".")
	if fileExt == "" {
		fileExt = r.format
	}
	tpl := SelectIssueNamingTemplate(r.issueType, sc.namingTemplate, settings.FileNamingTemplate, settings.OneShotNamingTemplate)
	newName := FormatIssueFilename(tpl,
		SeriesNamingInfo{Title: sc.title, StartYear: sc.startYear, Publisher: sc.publisher},
		IssueNamingInfo{Number: r.issueNumber, Title: r.issueTitle, ReleaseDate: r.releaseDate, IssueType: r.issueType},
		fileExt,
	)
	skipComicInfoSync := false
	if currentRel != newName {
		oldAbs := filepath.Join(seriesDir, filepath.FromSlash(currentRel))
		newAbs := filepath.Join(seriesDir, filepath.FromSlash(newName))
		if confErr := EnsurePathConfined(seriesDir, oldAbs, false); confErr != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("rename skipped: %v", confErr))
		} else if confErr := EnsurePathConfined(seriesDir, newAbs, false); confErr != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("rename skipped: %v", confErr))
		} else {
			collision := false
			// Check whether another book_files row in this series already owns the target path.
			var dbConflict int
			if qErr := s.db.QueryRowContext(ctx, `
				SELECT COUNT(*) FROM book_files
				WHERE series_id = ? AND relative_path = ? AND id != ?`,
				seriesID, newName, r.bookFileID,
			).Scan(&dbConflict); qErr != nil {
				collision = true
				res.Warnings = append(res.Warnings, fmt.Sprintf("rename skipped: %v", qErr))
			} else if dbConflict > 0 {
				collision = true
				res.Warnings = append(res.Warnings, fmt.Sprintf("rename skipped: target path already tracked in database (%s)", newName))
			}

			if !collision && filepath.Clean(oldAbs) != filepath.Clean(newAbs) {
				if newInfo, statErr := os.Lstat(newAbs); statErr == nil {
					oldInfo, oldErr := os.Lstat(oldAbs)
					// Allow case-only renames on case-insensitive filesystems, but treat distinct
					// hardlink directory entries to the same inode as an occupied destination.
					isCaseOnlySameEntry := oldErr == nil &&
						os.SameFile(oldInfo, newInfo) &&
						strings.EqualFold(filepath.Clean(oldAbs), filepath.Clean(newAbs))
					if !isCaseOnlySameEntry {
						collision = true
						res.Warnings = append(res.Warnings, fmt.Sprintf("rename skipped: target file already exists (%s)", newName))
					}
				}
			}
			if !collision {
				if mkErr := os.MkdirAll(filepath.Dir(newAbs), 0o750); mkErr != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("rename failed: %v", mkErr))
				} else if renErr := os.Rename(oldAbs, newAbs); renErr != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("rename failed: %v", renErr))
				} else if _, dbErr := s.db.ExecContext(ctx, "UPDATE book_files SET relative_path = ? WHERE id = ?", newName, r.bookFileID); dbErr != nil {
					if rbErr := os.Rename(newAbs, oldAbs); rbErr != nil {
						skipComicInfoSync = true
						res.Warnings = append(res.Warnings, fmt.Sprintf("rename db update failed (%v) and rollback failed (%v); file is currently at %s", dbErr, rbErr, newName))
					} else {
						res.Warnings = append(res.Warnings, fmt.Sprintf("rename db update failed: %v (reverted to %s)", dbErr, currentRel))
					}
				} else {
					currentRel = newName
					res.RelativePath = currentRel
					res.Renamed = true
				}
			}
		}
	}

	if skipComicInfoSync {
		return res, nil
	}

	// 2. Hardlink-safe ComicInfo.xml sync for CBZ archives.
	if r.format != "cbz" {
		res.Warnings = append(res.Warnings, fmt.Sprintf("ComicInfo.xml sync skipped: format is %s (convert to CBZ first)", strings.ToUpper(r.format)))
		return res, nil
	}

	absPath := filepath.Join(seriesDir, filepath.FromSlash(currentRel))
	if confErr := EnsurePathConfined(seriesDir, absPath, false); confErr != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("ComicInfo.xml sync skipped: %v", confErr))
		return res, nil
	}

	info := buildComicInfoFromRow(sc, r)
	pageCount, pages, inspectErr := InspectCBZPages(absPath, settings.EmbedComicInfoPages)
	if inspectErr != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("ComicInfo.xml sync failed: %v", inspectErr))
		return res, nil
	}
	info.PageCount = pageCount
	if settings.EmbedComicInfoPages && len(pages) > 0 {
		info.Pages = &ComicPages{Pages: pages}
	}

	if embedErr := EmbedComicInfoInCBZ(absPath, info); embedErr != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("ComicInfo.xml sync failed: %v", embedErr))
		return res, nil
	}
	var updatedSize int64
	if st, statErr := os.Stat(absPath); statErr == nil {
		updatedSize = st.Size()
	}
	hash := ComputeMetadataHash(info, settings.EmbedComicInfoPages)
	now := time.Now().UTC()
	if _, dbErr := s.db.ExecContext(ctx,
		`UPDATE book_files
		 SET metadata_hash = ?, comicinfo_synced_at = ?, page_count = ?,
		     size_bytes = CASE WHEN ? > 0 THEN ? ELSE size_bytes END,
		     is_hardlinked = 0
		 WHERE id = ?`,
		hash, now, pageCount, updatedSize, updatedSize, r.bookFileID,
	); dbErr != nil {
		res.Warnings = append(res.Warnings, fmt.Sprintf("ComicInfo.xml db update failed: %v", dbErr))
		return res, nil
	}

	res.ComicInfoSynced = true
	res.PageCount = pageCount
	return res, nil
}

// PreviewIssueComicInfo builds the ComicInfo v2.0/v2.1 structure and rendered XML for a single issue.
func (s *Service) PreviewIssueComicInfo(ctx context.Context, issueID string, includePagesOverride *bool) (*IssueComicInfoPreview, error) {
	var seriesID string
	err := s.db.QueryRowContext(ctx, "SELECT series_id FROM issues WHERE id = ?", issueID).Scan(&seriesID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	sc, err := s.loadSeriesHeader(ctx, seriesID)
	if err != nil {
		return nil, err
	}
	r, err := s.loadSingleIssueRow(ctx, sc.primaryProvider, issueID)
	if err != nil {
		return nil, err
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}

	includePages := settings.EmbedComicInfoPages
	if includePagesOverride != nil {
		includePages = *includePagesOverride
	}

	info := buildComicInfoFromRow(sc, *r)
	expectedHash := ComputeMetadataHash(info, settings.EmbedComicInfoPages)

	var hasCBZ bool
	var synced bool
	if r.format == "cbz" && r.relativePath != "" {
		absPath := filepath.Join(sc.rootFolderPath, sc.folderName, filepath.FromSlash(r.relativePath))
		if pc, pages, err := InspectCBZPages(absPath, includePages); err == nil {
			hasCBZ = true
			info.PageCount = pc
			if includePages && len(pages) > 0 {
				info.Pages = &ComicPages{Pages: pages}
			}
			synced = r.metadataHash != "" && r.metadataHash == expectedHash
		}
	}

	xmlBytes, err := MarshalComicInfoXML(info)
	if err != nil {
		return nil, err
	}
	return &IssueComicInfoPreview{
		ComicInfo:           info,
		XML:                 string(xmlBytes),
		UsingSeriesSynopsis: strings.TrimSpace(r.issueSummary) == "" && strings.TrimSpace(sc.synopsis) != "",
		IncludePages:        includePages,
		HasCBZFile:          hasCBZ,
		Synced:              synced,
	}, nil
}

func (s *Service) loadSingleIssueRow(ctx context.Context, provider, issueID string) (*seriesFileRow, error) {
	var r seriesFileRow
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(bf.id, ''), i.id, COALESCE(bf.relative_path, ''), COALESCE(bf.format, ''), COALESCE(bf.metadata_hash, ''),
		       i.number, i.title, i.summary, COALESCE(ie.external_url, ''),
		       i.release_date, i.issue_type, i.writers, i.artists, i.inkers, i.colorists,
		       i.letterers, i.cover_artists, i.editors, i.translators, i.imprint, i.genres,
		       i.tags, i.age_rating, i.characters, i.teams, i.locations, i.story_arc,
		       i.story_arc_number, i.community_rating, i.isbn
		FROM issues i
		LEFT JOIN book_files bf ON bf.issue_id = i.id
		LEFT JOIN issue_external_ids ie ON ie.issue_id = i.id AND ie.provider = ?
		WHERE i.id = ?
		LIMIT 1`, provider, issueID,
	).Scan(
		&r.bookFileID, &r.issueID, &r.relativePath, &r.format, &r.metadataHash,
		&r.issueNumber, &r.issueTitle, &r.issueSummary, &r.issueExtURL,
		&r.releaseDate, &r.issueType, &r.writers, &r.artists, &r.inkers, &r.colorists,
		&r.letterers, &r.coverArtists, &r.editors, &r.translators, &r.imprint, &r.genres,
		&r.tags, &r.ageRating, &r.characters, &r.teams, &r.locations, &r.storyArc,
		&r.storyArcNumber, &r.communityRating, &r.isbn,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ConvertSeriesFiles converts CBR (and PDF if enabled) files in a series into CBZ archives.
func (s *Service) ConvertSeriesFiles(ctx context.Context, seriesID string) (*BatchOpResult, error) {
	sc, items, err := s.loadSeriesContext(ctx, seriesID)
	if err != nil {
		return nil, err
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}

	seriesDir := filepath.Join(sc.rootFolderPath, sc.folderName)
	res := &BatchOpResult{}

	var jobID string
	if s.tracker != nil {
		jobID = s.tracker.Start("convert-cbz", "Convert to CBZ — "+sc.title, len(items))
		defer func() {
			s.tracker.Finish(jobID, fmt.Sprintf("%d converted, %d skipped", res.Processed, res.Skipped), len(res.Errors) > 0 && res.Processed == 0)
		}()
	}

	for idx, r := range items {
		if s.tracker != nil {
			s.tracker.Advance(jobID, idx, r.relativePath)
		}
		shouldConvert := r.format == "cbr" || (r.format == "pdf" && settings.AutoConvertMode == "cbr_pdf_to_cbz")
		if !shouldConvert {
			res.Skipped++
			continue
		}

		srcAbs := filepath.Join(seriesDir, filepath.FromSlash(r.relativePath))
		newRel := strings.TrimSuffix(r.relativePath, filepath.Ext(r.relativePath)) + ".cbz"
		dstAbs := filepath.Join(seriesDir, filepath.FromSlash(newRel))

		if err := ConvertToCBZ(ctx, srcAbs, dstAbs); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", r.relativePath, err))
			continue
		}

		var size int64
		if fi, err := os.Stat(dstAbs); err == nil {
			size = fi.Size()
		}

		// Remove old source file only when destination path differs (misnamed .cbz repacks
		// replace dstAbs atomically in-place with a new inode via os.Rename).
		if filepath.Clean(srcAbs) != filepath.Clean(dstAbs) {
			_ = os.Remove(srcAbs)
		}

		_, err = s.db.ExecContext(ctx, `
			UPDATE book_files SET relative_path = ?, format = 'cbz', size_bytes = ?, is_hardlinked = 0, metadata_hash = ''
			WHERE id = ?`, newRel, size, r.bookFileID)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("db update %s: %v", newRel, err))
			continue
		}
		res.Processed++
	}

	if settings.EmbedComicInfo && res.Processed > 0 {
		_, _ = s.SyncSeriesMetadata(ctx, seriesID)
	}

	return res, nil
}

// FolderRenamePreview describes a proposed series folder rename and any collision check.
type FolderRenamePreview struct {
	SeriesID        string `json:"series_id"`
	CurrentFolder   string `json:"current_folder"`
	TargetFolder    string `json:"target_folder"`
	NeedsRename     bool   `json:"needs_rename"`
	CollisionReason string `json:"collision_reason,omitempty"`
}

// PreviewSeriesFolderRename computes the target folder name for a series and checks DB/disk collisions.
func (s *Service) PreviewSeriesFolderRename(ctx context.Context, seriesID string) (*FolderRenamePreview, error) {
	sc, err := s.loadSeriesHeader(ctx, seriesID)
	if err != nil {
		return nil, err
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return nil, err
	}

	target := FormatSeriesFolder(settings.SeriesFolderTemplate, SeriesNamingInfo{
		Title:     sc.title,
		StartYear: sc.startYear,
		Publisher: sc.publisher,
	})
	if strings.TrimSpace(target) == "" {
		target = sc.folderName
	}

	out := &FolderRenamePreview{
		SeriesID:      seriesID,
		CurrentFolder: sc.folderName,
		TargetFolder:  target,
		NeedsRename:   sc.folderName != target,
	}
	if !out.NeedsRename {
		return out, nil
	}

	// Check DB collision within the same root folder.
	var rfID string
	_ = s.db.QueryRowContext(ctx, "SELECT root_folder_id FROM series WHERE id = ?", seriesID).Scan(&rfID)
	var conflictCount int
	_ = s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM series WHERE root_folder_id = ? AND folder_name = ? AND id != ?",
		rfID, target, seriesID,
	).Scan(&conflictCount)
	if conflictCount > 0 {
		out.CollisionReason = "Another series already uses target folder name"
		return out, nil
	}

	// Check disk collision if target directory already exists.
	targetAbs := filepath.Join(sc.rootFolderPath, target)
	if _, err := os.Stat(targetAbs); err == nil {
		out.CollisionReason = "Target folder already exists on disk"
	}
	return out, nil
}

// RenameSeriesFolder safely renames a series folder on disk (when present) and updates series.folder_name.
func (s *Service) RenameSeriesFolder(ctx context.Context, seriesID string) (bool, error) {
	prev, err := s.PreviewSeriesFolderRename(ctx, seriesID)
	if err != nil {
		return false, err
	}
	if !prev.NeedsRename {
		return false, nil
	}
	if prev.CollisionReason != "" {
		return false, fmt.Errorf("%w: %s", ErrConflict, prev.CollisionReason)
	}

	sc, err := s.loadSeriesHeader(ctx, seriesID)
	if err != nil {
		return false, err
	}
	oldAbs := filepath.Join(sc.rootFolderPath, prev.CurrentFolder)
	newAbs := filepath.Join(sc.rootFolderPath, prev.TargetFolder)
	if err := EnsurePathConfined(sc.rootFolderPath, oldAbs, false); err != nil {
		return false, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	if err := EnsurePathConfined(sc.rootFolderPath, newAbs, false); err != nil {
		return false, fmt.Errorf("%w: %v", ErrValidation, err)
	}

	movedOnDisk := false
	if _, statErr := os.Stat(oldAbs); statErr == nil {
		if err := os.Rename(oldAbs, newAbs); err != nil {
			return false, fmt.Errorf("rename folder %s -> %s: %w", prev.CurrentFolder, prev.TargetFolder, err)
		}
		movedOnDisk = true
	}

	if _, err := s.db.ExecContext(ctx,
		"UPDATE series SET folder_name = ?, updated_at = ? WHERE id = ?",
		prev.TargetFolder, time.Now().UTC(), seriesID,
	); err != nil {
		if movedOnDisk {
			if rbErr := os.Rename(newAbs, oldAbs); rbErr != nil {
				return false, fmt.Errorf("update series folder_name: %w (rollback rename also failed: %v)", err, rbErr)
			}
		}
		return false, fmt.Errorf("update series folder_name: %w", err)
	}
	return true, nil
}

// RenameSingleBookFile safely renames one book file according to the series/global naming template,
// refusing to overwrite an existing different file on disk.
func (s *Service) RenameSingleBookFile(ctx context.Context, seriesID, bookFileID string) (bool, error) {
	sc, err := s.loadSeriesHeader(ctx, seriesID)
	if err != nil {
		return false, err
	}
	preview, err := s.PreviewRename(ctx, seriesID)
	if err != nil {
		return false, err
	}

	var target *RenamePreviewItem
	for i := range preview {
		if preview[i].BookFileID == bookFileID {
			target = &preview[i]
			break
		}
	}
	if target == nil {
		return false, ErrNotFound
	}
	if !target.NeedsRename {
		return false, nil
	}

	seriesDir := filepath.Join(sc.rootFolderPath, sc.folderName)
	oldAbs := filepath.Join(seriesDir, filepath.FromSlash(target.CurrentPath))
	newAbs := filepath.Join(seriesDir, filepath.FromSlash(target.NewPath))

	if err := EnsurePathConfined(seriesDir, oldAbs, false); err != nil {
		return false, fmt.Errorf("rename %s: %w", target.CurrentPath, err)
	}
	if err := EnsurePathConfined(seriesDir, newAbs, false); err != nil {
		return false, fmt.Errorf("rename %s: %w", target.CurrentPath, err)
	}
	if newInfo, err := os.Lstat(newAbs); err == nil {
		oldInfo, oldErr := os.Lstat(oldAbs)
		if oldErr != nil || !os.SameFile(oldInfo, newInfo) {
			return false, fmt.Errorf("target file already exists: %s", target.NewPath)
		}
	}
	if err := os.MkdirAll(filepath.Dir(newAbs), 0o750); err != nil {
		return false, fmt.Errorf("create destination directory: %w", err)
	}
	if err := os.Rename(oldAbs, newAbs); err != nil {
		return false, fmt.Errorf("rename %s: %w", target.CurrentPath, err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE book_files SET relative_path = ? WHERE id = ?", target.NewPath, bookFileID); err != nil {
		return false, fmt.Errorf("db update %s: %w", target.NewPath, err)
	}
	return true, nil
}

// SyncSingleBookFileComicInfo embeds ComicInfo.xml into a single CBZ book file.
// When skipUpToDate is true, files whose metadata_hash matches the expected hash are skipped.
func (s *Service) SyncSingleBookFileComicInfo(ctx context.Context, seriesID, bookFileID string, skipUpToDate bool) (bool, error) {
	sc, items, err := s.loadSeriesContext(ctx, seriesID)
	if err != nil {
		return false, err
	}
	settings, err := s.GetSettings(ctx)
	if err != nil {
		return false, err
	}

	var row *seriesFileRow
	for i := range items {
		if items[i].bookFileID == bookFileID {
			row = &items[i]
			break
		}
	}
	if row == nil {
		return false, ErrNotFound
	}
	if row.format != "cbz" {
		return false, nil
	}

	info := buildComicInfoFromRow(sc, *row)
	hash := ComputeMetadataHash(info, settings.EmbedComicInfoPages)
	if skipUpToDate && row.metadataHash == hash {
		return false, nil
	}

	absPath := filepath.Join(sc.rootFolderPath, sc.folderName, filepath.FromSlash(row.relativePath))
	pageCount, pages, err := InspectCBZPages(absPath, settings.EmbedComicInfoPages)
	if err != nil {
		return false, err
	}
	info.PageCount = pageCount
	if settings.EmbedComicInfoPages && len(pages) > 0 {
		info.Pages = &ComicPages{Pages: pages}
	}
	if err := EmbedComicInfoInCBZ(absPath, info); err != nil {
		return false, err
	}

	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx,
		"UPDATE book_files SET metadata_hash = ?, comicinfo_synced_at = ?, page_count = ?, is_hardlinked = 0 WHERE id = ?",
		hash, now, pageCount, row.bookFileID,
	); err != nil {
		return false, err
	}
	return true, nil
}

// ConvertSingleBookFile converts one CBR or PDF book file to CBZ (hardlink-safe)
// and optionally embeds ComicInfo.xml afterward.
func (s *Service) ConvertSingleBookFile(ctx context.Context, seriesID, bookFileID string, convertCBR, convertPDF, embedComicInfoAfter bool) (bool, error) {
	sc, items, err := s.loadSeriesContext(ctx, seriesID)
	if err != nil {
		return false, err
	}

	var row *seriesFileRow
	for i := range items {
		if items[i].bookFileID == bookFileID {
			row = &items[i]
			break
		}
	}
	if row == nil {
		return false, ErrNotFound
	}

	shouldConvert := (row.format == "cbr" && convertCBR) || (row.format == "pdf" && convertPDF)
	if !shouldConvert {
		return false, nil
	}

	seriesDir := filepath.Join(sc.rootFolderPath, sc.folderName)
	srcAbs := filepath.Join(seriesDir, filepath.FromSlash(row.relativePath))
	newRel := strings.TrimSuffix(row.relativePath, filepath.Ext(row.relativePath)) + ".cbz"
	dstAbs := filepath.Join(seriesDir, filepath.FromSlash(newRel))

	if err := ConvertToCBZ(ctx, srcAbs, dstAbs); err != nil {
		return false, err
	}

	var size int64
	if fi, err := os.Stat(dstAbs); err == nil {
		size = fi.Size()
	}
	if filepath.Clean(srcAbs) != filepath.Clean(dstAbs) {
		_ = os.Remove(srcAbs)
	}

	if _, err := s.db.ExecContext(ctx, `
		UPDATE book_files SET relative_path = ?, format = 'cbz', size_bytes = ?, is_hardlinked = 0, metadata_hash = ''
		WHERE id = ?`, newRel, size, row.bookFileID,
	); err != nil {
		return false, err
	}

	if embedComicInfoAfter {
		_, _ = s.SyncSingleBookFileComicInfo(ctx, seriesID, bookFileID, false)
	}
	return true, nil
}

func buildComicInfoFromRow(sc *seriesContext, r seriesFileRow) ComicInfo {
	y, m, d := ParseYMD(r.releaseDate)
	if y == 0 {
		y = sc.startYear
	}

	summary := strings.TrimSpace(r.issueSummary)
	if summary == "" {
		summary = strings.TrimSpace(sc.synopsis)
	}
	webURL := strings.TrimSpace(r.issueExtURL)
	if webURL == "" {
		webURL = strings.TrimSpace(sc.seriesExtURL)
	}
	imprint := strings.TrimSpace(r.imprint)
	if imprint == "" {
		imprint = strings.TrimSpace(sc.imprint)
	}
	genre := strings.TrimSpace(r.genres)
	if genre == "" {
		genre = strings.TrimSpace(sc.genres)
	}
	tags := mergeCSV(sc.tags, r.tags)
	ageRating := strings.TrimSpace(r.ageRating)
	if ageRating == "" {
		ageRating = strings.TrimSpace(sc.ageRating)
	}
	rating := r.communityRating
	if rating <= 0 {
		rating = sc.communityRating
	}

	isOneShot := strings.EqualFold(strings.TrimSpace(r.issueType), "oneshot")
	issueTitle := strings.TrimSpace(r.issueTitle)
	if issueTitle == "" && isOneShot {
		issueTitle = sc.title
	}
	issueNumber := r.issueNumber
	if isOneShot {
		// Omit <Number> on standalone one-shots so Komga and BookOrbit do not display "#1" / "Tome 1",
		// while <Format>One-Shot</Format> (Kavita) and <Count>1</Count> (Komga/Kavita/BookOrbit) signal completion.
		issueNumber = ""
	}
	count := sc.regularIssueCount
	if isOneShot {
		count = 1
	}

	return ComicInfo{
		Title:           issueTitle,
		Series:          sc.title,
		Number:          issueNumber,
		Count:           count,
		Volume:          sc.startYear,
		Summary:         summary,
		Notes:           "Tagged by Guttarr",
		Year:            y,
		Month:           m,
		Day:             d,
		Writer:          r.writers,
		Penciller:       r.artists,
		Inker:           r.inkers,
		Colorist:        r.colorists,
		Letterer:        r.letterers,
		CoverArtist:     r.coverArtists,
		Editor:          r.editors,
		Translator:      r.translators,
		Publisher:       sc.publisher,
		Imprint:         imprint,
		Genre:           genre,
		Tags:            tags,
		Web:             webURL,
		LanguageISO:     ResolveLanguageISO(sc.languageISO, sc.providerDefaultLang, sc.primaryProvider),
		Format:          MapIssueTypeToFormat(r.issueType),
		Manga:           MapMediaTypeToManga(sc.mediaType),
		Characters:      r.characters,
		Teams:           r.teams,
		Locations:       r.locations,
		StoryArc:        r.storyArc,
		StoryArcNumber:  r.storyArcNumber,
		SeriesGroup:     sc.seriesGroup,
		AgeRating:       ageRating,
		CommunityRating: ComicRating(rating),
		GTIN:            r.isbn,
	}
}

func mergeCSV(a, b string) string {
	parts := make([]string, 0)
	seen := make(map[string]bool)
	add := func(raw string) {
		for _, tok := range strings.Split(raw, ",") {
			cleaned := strings.TrimSpace(tok)
			if cleaned == "" {
				continue
			}
			key := strings.ToLower(cleaned)
			if seen[key] {
				continue
			}
			seen[key] = true
			parts = append(parts, cleaned)
		}
	}
	add(a)
	add(b)
	return strings.Join(parts, ", ")
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
