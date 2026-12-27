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

	"github.com/foux/guttarr/internal/jobs"
)

var ErrNotFound = errors.New("not found")

// FileManagementSettings holds global naming, hardlink, conversion, and tagging preferences.
type FileManagementSettings struct {
	SeriesFolderTemplate string    `json:"series_folder_template"`
	FileNamingTemplate   string    `json:"file_naming_template"`
	UseHardlinks         bool      `json:"use_hardlinks"`
	AutoConvertMode      string    `json:"auto_convert_mode"` // none | cbr_to_cbz | cbr_pdf_to_cbz
	EmbedComicInfo       bool      `json:"embed_comicinfo"`
	AutoSyncComicInfo    bool      `json:"auto_sync_comicinfo"`
	UpdatedAt            time.Time `json:"updated_at"`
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
}

// NewService creates a new file management service.
func NewService(db *sql.DB, tracker ...*jobs.Tracker) *Service {
	var t *jobs.Tracker
	if len(tracker) > 0 {
		t = tracker[0]
	}
	return &Service{db: db, tracker: t}
}

// GetSettings returns the global file management configuration.
func (s *Service) GetSettings(ctx context.Context) (*FileManagementSettings, error) {
	var cfg FileManagementSettings
	var hl, embed, autoSync int
	err := s.db.QueryRowContext(ctx, `
		SELECT series_folder_template, file_naming_template, use_hardlinks, auto_convert_mode,
		       embed_comicinfo, auto_sync_comicinfo, updated_at
		FROM file_management_settings WHERE id = 1`,
	).Scan(&cfg.SeriesFolderTemplate, &cfg.FileNamingTemplate, &hl, &cfg.AutoConvertMode, &embed, &autoSync, &cfg.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("load file management settings: %w", err)
	}
	cfg.UseHardlinks = hl == 1
	cfg.EmbedComicInfo = embed == 1
	cfg.AutoSyncComicInfo = autoSync == 1
	return &cfg, nil
}

// UpdateSettings persists global file management configuration.
func (s *Service) UpdateSettings(ctx context.Context, cfg FileManagementSettings) (*FileManagementSettings, error) {
	if strings.TrimSpace(cfg.SeriesFolderTemplate) == "" {
		cfg.SeriesFolderTemplate = "{Series Title} ({Year})"
	}
	if strings.TrimSpace(cfg.FileNamingTemplate) == "" {
		cfg.FileNamingTemplate = "{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}"
	}
	switch cfg.AutoConvertMode {
	case "none", "cbr_to_cbz", "cbr_pdf_to_cbz":
	default:
		cfg.AutoConvertMode = "cbr_to_cbz"
	}

	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		UPDATE file_management_settings
		SET series_folder_template = ?, file_naming_template = ?, use_hardlinks = ?,
		    auto_convert_mode = ?, embed_comicinfo = ?, auto_sync_comicinfo = ?, updated_at = ?
		WHERE id = 1`,
		strings.TrimSpace(cfg.SeriesFolderTemplate), strings.TrimSpace(cfg.FileNamingTemplate),
		boolToInt(cfg.UseHardlinks), cfg.AutoConvertMode,
		boolToInt(cfg.EmbedComicInfo), boolToInt(cfg.AutoSyncComicInfo), now,
	)
	if err != nil {
		return nil, fmt.Errorf("update file management settings: %w", err)
	}
	return s.GetSettings(ctx)
}

type seriesFileRow struct {
	bookFileID   string
	issueID      string
	relativePath string
	format       string
	metadataHash string
	issueNumber  string
	issueTitle   string
	releaseDate  string
	issueType    string
	writers      string
	artists      string
	isbn         string
}

type seriesContext struct {
	id             string
	title          string
	publisher      string
	startYear      int
	synopsis       string
	rootFolderPath string
	folderName     string
	namingTemplate string
}

func (s *Service) loadSeriesContext(ctx context.Context, seriesID string) (*seriesContext, []seriesFileRow, error) {
	var sc seriesContext
	err := s.db.QueryRowContext(ctx, `
		SELECT s.id, s.title, s.publisher, s.start_year, s.synopsis,
		       rf.path, s.folder_name, rf.default_naming_template
		FROM series s
		JOIN root_folders rf ON rf.id = s.root_folder_id
		WHERE s.id = ?`, seriesID,
	).Scan(&sc.id, &sc.title, &sc.publisher, &sc.startYear, &sc.synopsis, &sc.rootFolderPath, &sc.folderName, &sc.namingTemplate)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT bf.id, i.id, bf.relative_path, bf.format, bf.metadata_hash,
		       i.number, i.title, i.release_date, i.issue_type, i.writers, i.artists, i.isbn
		FROM book_files bf
		JOIN issues i ON i.id = bf.issue_id
		WHERE bf.series_id = ?
		ORDER BY i.sort_order ASC`, seriesID)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()

	items := make([]seriesFileRow, 0)
	for rows.Next() {
		var r seriesFileRow
		if err := rows.Scan(
			&r.bookFileID, &r.issueID, &r.relativePath, &r.format, &r.metadataHash,
			&r.issueNumber, &r.issueTitle, &r.releaseDate, &r.issueType, &r.writers, &r.artists, &r.isbn,
		); err != nil {
			return nil, nil, err
		}
		items = append(items, r)
	}
	return &sc, items, rows.Err()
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

	tpl := sc.namingTemplate
	if strings.TrimSpace(tpl) == "" {
		tpl = settings.FileNamingTemplate
	}

	out := make([]RenamePreviewItem, 0, len(items))
	for _, r := range items {
		newName := FormatIssueFilename(tpl,
			SeriesNamingInfo{Title: sc.title, StartYear: sc.startYear, Publisher: sc.publisher},
			IssueNamingInfo{Number: r.issueNumber, Title: r.issueTitle, ReleaseDate: r.releaseDate, IssueType: r.issueType},
			r.format,
		)
		info := buildComicInfoFromRow(sc, r)
		expectedHash := ComputeMetadataHash(info)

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
		hash := ComputeMetadataHash(info)
		if r.metadataHash == hash {
			res.Skipped++
			continue
		}

		absPath := filepath.Join(seriesDir, filepath.FromSlash(r.relativePath))
		if err := EmbedComicInfoInCBZ(absPath, info); err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", r.relativePath, err))
			continue
		}
		if _, err := s.db.ExecContext(ctx,
			"UPDATE book_files SET metadata_hash = ?, comicinfo_synced_at = ?, is_hardlinked = 0 WHERE id = ?",
			hash, now, r.bookFileID,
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

		// Remove old source file (safe even if it was hardlinked; removes only this directory entry).
		_ = os.Remove(srcAbs)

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

func buildComicInfoFromRow(sc *seriesContext, r seriesFileRow) ComicInfo {
	y, m, d := ParseYMD(r.releaseDate)
	if y == 0 {
		y = sc.startYear
	}
	return ComicInfo{
		Title:     r.issueTitle,
		Series:    sc.title,
		Number:    r.issueNumber,
		Summary:   sc.synopsis,
		Year:      y,
		Month:     m,
		Day:       d,
		Writer:    r.writers,
		Penciller: r.artists,
		Publisher: sc.publisher,
		GTIN:      r.isbn,
		Notes:     "Tagged by Guttarr",
	}
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
