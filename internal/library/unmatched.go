package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/guttarr/guttarr/internal/files"
)

// MatchBookFileInput defines parameters for manually matching a book_file to an issue.
type MatchBookFileInput struct {
	IssueID         string
	ReplaceExisting bool
}

// MatchBookFileResult summarizes the outcome of matching a book_file to an issue.
type MatchBookFileResult struct {
	BookFile      BookFile `json:"book_file"`
	Issue         Issue    `json:"issue"`
	ReplacedCount int      `json:"replaced_count"`
	Renamed       bool     `json:"renamed,omitempty"`
	ComicInfoSync bool     `json:"comicinfo_synced,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
}

// UnmatchBookFileResult summarizes detaching a book_file from its assigned issue.
type UnmatchBookFileResult struct {
	BookFile BookFile `json:"book_file"`
	Issue    *Issue   `json:"issue,omitempty"`
}

// GetBookFile loads a single book_file row by ID.
func (s *Service) GetBookFile(ctx context.Context, bookFileID string) (*BookFile, error) {
	var bf BookFile
	var hl int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, series_id, COALESCE(issue_id, ''), relative_path, format, size_bytes, page_count, is_hardlinked, created_at
		FROM book_files
		WHERE id = ?`, bookFileID,
	).Scan(&bf.ID, &bf.SeriesID, &bf.IssueID, &bf.RelativePath, &bf.Format, &bf.SizeBytes, &bf.PageCount, &hl, &bf.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load book file: %w", err)
	}
	bf.IsHardlinked = hl == 1
	return &bf, nil
}

// MatchBookFile links an existing book_file (unmatched or previously matched) to a target issue
// within the same series. If the target issue already has file(s) attached, ErrConflict is returned
// unless ReplaceExisting is true, in which case existing file(s) are safely moved to the Recycle Bin
// (or deleted if disabled) before attaching the new file.
func (s *Service) MatchBookFile(ctx context.Context, bookFileID string, in MatchBookFileInput) (*MatchBookFileResult, error) {
	targetIssueID := strings.TrimSpace(in.IssueID)
	if strings.TrimSpace(bookFileID) == "" || targetIssueID == "" {
		return nil, fmt.Errorf("%w: book_file id and issue_id are required", ErrValidation)
	}

	var bf BookFile
	var hl int
	var rfPath, folderName, provider string
	err := s.db.QueryRowContext(ctx, `
		SELECT bf.id, bf.series_id, COALESCE(bf.issue_id, ''), bf.relative_path, bf.format,
		       bf.size_bytes, bf.page_count, bf.is_hardlinked, bf.created_at,
		       rf.path, s.folder_name, s.primary_metadata_provider
		FROM book_files bf
		JOIN series s ON s.id = bf.series_id
		JOIN root_folders rf ON rf.id = s.root_folder_id
		WHERE bf.id = ?`, bookFileID,
	).Scan(
		&bf.ID, &bf.SeriesID, &bf.IssueID, &bf.RelativePath, &bf.Format,
		&bf.SizeBytes, &bf.PageCount, &hl, &bf.CreatedAt,
		&rfPath, &folderName, &provider,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lookup book file for match: %w", err)
	}
	bf.IsHardlinked = hl == 1
	prevIssueID := bf.IssueID

	// Validate target issue exists and belongs to the same series.
	var targetSeriesID string
	err = s.db.QueryRowContext(ctx, "SELECT series_id FROM issues WHERE id = ?", targetIssueID).Scan(&targetSeriesID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lookup target issue: %w", err)
	}
	if targetSeriesID != bf.SeriesID {
		return nil, fmt.Errorf("%w: target issue belongs to a different series", ErrValidation)
	}

	// Validate the incoming book_file path on disk (confinement + OS-level root containment + anti-symlink).
	seriesDir := filepath.Join(rfPath, folderName)
	if err := files.EnsurePathConfined(rfPath, seriesDir, false); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	incomingRelOS := filepath.FromSlash(bf.RelativePath)
	incomingAbs := filepath.Join(seriesDir, incomingRelOS)
	if err := files.EnsurePathConfined(seriesDir, incomingAbs, false); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	seriesRoot, rootErr := os.OpenRoot(seriesDir)
	if rootErr != nil {
		if errors.Is(rootErr, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: series directory no longer exists on disk", ErrValidation)
		}
		return nil, fmt.Errorf("open series root: %w", rootErr)
	}
	defer func() { _ = seriesRoot.Close() }()

	incomingInfo, statErr := seriesRoot.Lstat(incomingRelOS)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: file no longer exists on disk; run Scan Disk to refresh", ErrValidation)
		}
		return nil, fmt.Errorf("%w: invalid book file path %s: %v", ErrValidation, bf.RelativePath, statErr)
	}
	if incomingInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("%w: refusing to match symlinked file %s", ErrValidation, bf.RelativePath)
	}
	if incomingInfo.IsDir() {
		return nil, fmt.Errorf("%w: book file path is a directory: %s", ErrValidation, bf.RelativePath)
	}

	// Check existing files already attached to the target issue (excluding this book_file itself).
	type existingRow struct {
		id           string
		relativePath string
		format       string
		sizeBytes    int64
		pageCount    int
		isHardlinked int
		relOS        string
		absPath      string
		stagedRelOS  string
		stagedAbs    string
		existsOnDisk bool
		staged       bool
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, relative_path, format, size_bytes, page_count, is_hardlinked
		FROM book_files
		WHERE issue_id = ? AND series_id = ? AND id != ?`,
		targetIssueID, bf.SeriesID, bf.ID,
	)
	if err != nil {
		return nil, fmt.Errorf("load existing issue files: %w", err)
	}
	existingFiles := make([]existingRow, 0)
	for rows.Next() {
		var r existingRow
		if scanErr := rows.Scan(&r.id, &r.relativePath, &r.format, &r.sizeBytes, &r.pageCount, &r.isHardlinked); scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		existingFiles = append(existingFiles, r)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	if len(existingFiles) > 0 && !in.ReplaceExisting {
		return nil, fmt.Errorf("%w: target issue already has a file on disk; enable replace_existing to replace it", ErrConflict)
	}

	// Validate all existing files to be replaced BEFORE modifying anything on disk or in DB.
	for i := range existingFiles {
		relOS := filepath.FromSlash(existingFiles[i].relativePath)
		oldAbs := filepath.Join(seriesDir, relOS)
		if err := files.EnsurePathConfined(seriesDir, oldAbs, false); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrValidation, err)
		}
		fi, oldStatErr := seriesRoot.Lstat(relOS)
		if oldStatErr != nil && !errors.Is(oldStatErr, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: invalid existing file path %s: %v", ErrValidation, existingFiles[i].relativePath, oldStatErr)
		}
		if oldStatErr == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				return nil, fmt.Errorf("%w: refusing to delete symlinked file %s", ErrValidation, existingFiles[i].relativePath)
			}
			if fi.IsDir() {
				return nil, fmt.Errorf("%w: refusing to delete directory %s as issue file", ErrValidation, existingFiles[i].relativePath)
			}
			existingFiles[i].existsOnDisk = true
		}
		existingFiles[i].relOS = relOS
		existingFiles[i].absPath = oldAbs
	}

	// Stage replaced files inside their parent directory so any DB error or context cancellation
	// can atomically restore them before permanently deleting or recycling post-commit.
	restoreStaged := func() {
		for i := len(existingFiles) - 1; i >= 0; i-- {
			if existingFiles[i].staged {
				_ = os.Rename(existingFiles[i].stagedAbs, existingFiles[i].absPath)
				existingFiles[i].staged = false
			}
		}
	}
	for i := range existingFiles {
		if !existingFiles[i].existsOnDisk {
			continue
		}
		stageName := ".guttarr-replace-stage-" + uuid.NewString()
		stageRelOS := filepath.Join(filepath.Dir(existingFiles[i].relOS), stageName)
		stageAbs := filepath.Join(seriesDir, stageRelOS)
		if err := os.Rename(existingFiles[i].absPath, stageAbs); err != nil {
			restoreStaged()
			return nil, fmt.Errorf("stage replaced file %s: %w", existingFiles[i].relativePath, err)
		}
		existingFiles[i].stagedRelOS = stageRelOS
		existingFiles[i].stagedAbs = stageAbs
		existingFiles[i].staged = true
	}

	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		restoreStaged()
		return nil, fmt.Errorf("begin match tx: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
			restoreStaged()
		}
	}()

	for _, ef := range existingFiles {
		if _, err := tx.ExecContext(ctx, "DELETE FROM book_files WHERE id = ?", ef.id); err != nil {
			return nil, fmt.Errorf("delete replaced book_file %s: %w", ef.id, err)
		}
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE book_files
		SET issue_id = ?, manually_unmatched = 0, metadata_hash = '', comicinfo_synced_at = NULL
		WHERE id = ?`, targetIssueID, bf.ID,
	); err != nil {
		return nil, fmt.Errorf("assign book_file to issue: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE issues SET status = 'downloaded', updated_at = ?
		WHERE id = ?`, now, targetIssueID,
	); err != nil {
		return nil, fmt.Errorf("mark target issue downloaded: %w", err)
	}

	// If this book_file was reassigned from a different issue, reconcile the old issue if now empty.
	if prevIssueID != "" && prevIssueID != targetIssueID {
		var remaining int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE issue_id = ?", prevIssueID).Scan(&remaining); err != nil {
			return nil, fmt.Errorf("count remaining files on previous issue: %w", err)
		}
		if remaining == 0 {
			if _, err := tx.ExecContext(ctx, `
				UPDATE issues
				SET status = CASE WHEN monitored = 1 THEN 'wanted' ELSE 'unmonitored' END,
				    updated_at = ?
				WHERE id = ? AND status = 'downloaded'`, now, prevIssueID,
			); err != nil {
				return nil, fmt.Errorf("reconcile previous issue status: %w", err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit match tx: %w", err)
	}
	committed = true

	// Post-commit cleanup of staged replaced files: recycle with original base filename or unlink via seriesRoot.
	// If cleanup fails, restore the staged archive to its original filename and re-track it as
	// manually unmatched so no hidden extensionless stage file is left orphaned on disk.
	var warnings []string
	restoreAsUnmatched := func(ef existingRow, cleanupErr error, action string) {
		if renErr := os.Rename(ef.stagedAbs, ef.absPath); renErr != nil {
			warnings = append(warnings, fmt.Sprintf("failed to %s replaced file %s (%v) and failed to restore from %s (%v)", action, ef.relativePath, cleanupErr, ef.stagedRelOS, renErr))
			return
		}
		if _, dbErr := s.db.ExecContext(ctx, `
			INSERT INTO book_files (id, series_id, issue_id, manually_unmatched, relative_path, format, size_bytes, page_count, is_hardlinked, created_at)
			VALUES (?, ?, NULL, 1, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(series_id, relative_path) DO UPDATE SET
				issue_id = NULL,
				manually_unmatched = 1,
				format = excluded.format,
				size_bytes = excluded.size_bytes,
				page_count = excluded.page_count,
				is_hardlinked = excluded.is_hardlinked`,
			ef.id, bf.SeriesID, ef.relativePath, ef.format, ef.sizeBytes, ef.pageCount, ef.isHardlinked, now,
		); dbErr != nil {
			warnings = append(warnings, fmt.Sprintf("failed to %s replaced file %s (%v); restored on disk but DB re-track failed (%v)", action, ef.relativePath, cleanupErr, dbErr))
			return
		}
		warnings = append(warnings, fmt.Sprintf("failed to %s replaced file %s (%v); restored as unmatched file", action, ef.relativePath, cleanupErr))
	}

	for _, ef := range existingFiles {
		if !ef.staged {
			continue
		}
		recycled, _, rbErr := files.MoveFileToRecycleBin(ctx, s.db, ef.stagedAbs, folderName, filepath.Base(ef.relativePath))
		if rbErr != nil {
			restoreAsUnmatched(ef, rbErr, "move to recycle bin")
			continue
		}
		if !recycled {
			if rmErr := seriesRoot.Remove(ef.stagedRelOS); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				restoreAsUnmatched(ef, rmErr, "remove")
			}
		}
	}

	bf.IssueID = targetIssueID
	updatedIssue, err := s.getSingleIssue(ctx, targetIssueID, provider)
	if err != nil {
		return nil, err
	}

	return &MatchBookFileResult{
		BookFile:      bf,
		Issue:         *updatedIssue,
		ReplacedCount: len(existingFiles),
		Warnings:      warnings,
	}, nil
}

// UnmatchBookFile detaches a book_file from its assigned issue (keeping the file on disk) and
// reconciles the issue status back to wanted/unmonitored when no other files remain attached.
func (s *Service) UnmatchBookFile(ctx context.Context, bookFileID string) (*UnmatchBookFileResult, error) {
	if strings.TrimSpace(bookFileID) == "" {
		return nil, fmt.Errorf("%w: book_file id is required", ErrValidation)
	}

	var bf BookFile
	var hl int
	var provider string
	err := s.db.QueryRowContext(ctx, `
		SELECT bf.id, bf.series_id, COALESCE(bf.issue_id, ''), bf.relative_path, bf.format,
		       bf.size_bytes, bf.page_count, bf.is_hardlinked, bf.created_at,
		       s.primary_metadata_provider
		FROM book_files bf
		JOIN series s ON s.id = bf.series_id
		WHERE bf.id = ?`, bookFileID,
	).Scan(
		&bf.ID, &bf.SeriesID, &bf.IssueID, &bf.RelativePath, &bf.Format,
		&bf.SizeBytes, &bf.PageCount, &hl, &bf.CreatedAt,
		&provider,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lookup book file for unmatch: %w", err)
	}
	bf.IsHardlinked = hl == 1

	prevIssueID := bf.IssueID
	if prevIssueID == "" {
		return &UnmatchBookFileResult{BookFile: bf}, nil
	}

	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin unmatch tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `
		UPDATE book_files
		SET issue_id = NULL, manually_unmatched = 1, metadata_hash = '', comicinfo_synced_at = NULL
		WHERE id = ?`, bf.ID,
	); err != nil {
		return nil, fmt.Errorf("clear book_file issue_id: %w", err)
	}

	var remaining int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE issue_id = ?", prevIssueID).Scan(&remaining); err != nil {
		return nil, fmt.Errorf("count remaining issue files: %w", err)
	}
	if remaining == 0 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE issues
			SET status = CASE WHEN monitored = 1 THEN 'wanted' ELSE 'unmonitored' END,
			    updated_at = ?
			WHERE id = ? AND status = 'downloaded'`, now, prevIssueID,
		); err != nil {
			return nil, fmt.Errorf("reconcile unmatched issue status: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit unmatch tx: %w", err)
	}

	bf.IssueID = ""
	updatedIssue, err := s.getSingleIssue(ctx, prevIssueID, provider)
	if err != nil {
		return nil, err
	}
	return &UnmatchBookFileResult{
		BookFile: bf,
		Issue:    updatedIssue,
	}, nil
}

// DeleteUnmatchedBookFile deletes a single unmatched book_file from disk (respecting Recycle Bin,
// path confinement, and anti-symlink checks) and removes its database record. Matched files are
// rejected with ErrConflict so matched deletions always go through DeleteIssueFiles.
func (s *Service) DeleteUnmatchedBookFile(ctx context.Context, bookFileID string) error {
	if strings.TrimSpace(bookFileID) == "" {
		return fmt.Errorf("%w: book_file id is required", ErrValidation)
	}

	var issueID, relPath, rfPath, folderName string
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(bf.issue_id, ''), bf.relative_path, rf.path, s.folder_name
		FROM book_files bf
		JOIN series s ON s.id = bf.series_id
		JOIN root_folders rf ON rf.id = s.root_folder_id
		WHERE bf.id = ?`, bookFileID,
	).Scan(&issueID, &relPath, &rfPath, &folderName)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lookup unmatched book file: %w", err)
	}
	if issueID != "" {
		return fmt.Errorf("%w: file is currently matched to an issue; unmatch it first or delete via issue file deletion", ErrConflict)
	}

	seriesDir := filepath.Join(rfPath, folderName)
	if err := files.EnsurePathConfined(rfPath, seriesDir, false); err != nil {
		return fmt.Errorf("%w: %v", ErrValidation, err)
	}
	relOS := filepath.FromSlash(relPath)
	absPath := filepath.Join(seriesDir, relOS)
	if err := files.EnsurePathConfined(seriesDir, absPath, false); err != nil {
		return fmt.Errorf("%w: %v", ErrValidation, err)
	}

	seriesRoot, rootErr := os.OpenRoot(seriesDir)
	if rootErr != nil && !errors.Is(rootErr, os.ErrNotExist) {
		return fmt.Errorf("open series root: %w", rootErr)
	}
	if seriesRoot != nil {
		defer func() { _ = seriesRoot.Close() }()

		fi, statErr := seriesRoot.Lstat(relOS)
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("%w: invalid unmatched file path %s: %v", ErrValidation, relPath, statErr)
		}
		if statErr == nil {
			if fi.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("%w: refusing to delete symlinked file %s", ErrValidation, relPath)
			}
			if fi.IsDir() {
				return fmt.Errorf("%w: refusing to delete directory %s as book file", ErrValidation, relPath)
			}
			recycled, _, rbErr := files.MoveFileToRecycleBin(ctx, s.db, absPath, folderName, filepath.Base(absPath))
			if rbErr != nil {
				return fmt.Errorf("move unmatched file %s to recycle bin: %w", relPath, rbErr)
			}
			if !recycled {
				if err := seriesRoot.Remove(relOS); err != nil && !errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("remove unmatched file %s: %w", relPath, err)
				}
			}
		}
	}

	if _, err := s.db.ExecContext(ctx, "DELETE FROM book_files WHERE id = ? AND issue_id IS NULL", bookFileID); err != nil {
		return fmt.Errorf("delete unmatched book_file record: %w", err)
	}
	return nil
}

// DeleteUnmatchedBookFiles deletes multiple unmatched book_files in one batch.
func (s *Service) DeleteUnmatchedBookFiles(ctx context.Context, bookFileIDs []string) (*BulkDeleteFilesResult, error) {
	res := &BulkDeleteFilesResult{}
	seen := make(map[string]bool, len(bookFileIDs))
	for _, raw := range bookFileIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		err := s.DeleteUnmatchedBookFile(ctx, id)
		if errors.Is(err, ErrNotFound) {
			res.Skipped++
			continue
		}
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("%s: %v", id, err))
			continue
		}
		res.Deleted++
	}
	return res, nil
}
