package files

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RecycleBinStats summarizes the current contents and settings of the Recycle Bin.
type RecycleBinStats struct {
	Enabled     bool   `json:"enabled"`
	Path        string `json:"path"`
	CleanupDays int    `json:"cleanup_days"`
	FileCount   int    `json:"file_count"`
	TotalBytes  int64  `json:"total_bytes"`
}

// EmptyRecycleBinResult reports how many files and bytes were freed by emptying the Recycle Bin.
type EmptyRecycleBinResult struct {
	RemovedFiles int   `json:"removed_files"`
	FreedBytes   int64 `json:"freed_bytes"`
}

// LoadRecycleBinConfig reads recycle_bin_path and recycle_bin_cleanup_days from file_management_settings.
func LoadRecycleBinConfig(ctx context.Context, db *sql.DB) (string, int, error) {
	var binPath string
	var days int
	err := db.QueryRowContext(ctx, `
		SELECT COALESCE(recycle_bin_path, ''), COALESCE(recycle_bin_cleanup_days, 7)
		FROM file_management_settings WHERE id = 1`,
	).Scan(&binPath, &days)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 7, nil
	}
	if err != nil {
		return "", 0, err
	}
	binPath = strings.TrimSpace(binPath)
	if days < 0 {
		days = 0
	}
	return binPath, days, nil
}

// ValidateRecycleBinPath checks that a configured recycle bin path is absolute, traversal-free,
// not a root directory, and does not equal or enclose any configured root folder.
func ValidateRecycleBinPath(ctx context.Context, db *sql.DB, rawPath string) (string, error) {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return "", nil
	}
	if !filepath.IsAbs(p) {
		return "", fmt.Errorf("%w: recycle_bin_path must be an absolute path", ErrValidation)
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return "", fmt.Errorf("%w: recycle_bin_path must not contain traversal segments", ErrValidation)
		}
	}
	clean := filepath.Clean(p)
	if clean == "/" || clean == "." {
		return "", fmt.Errorf("%w: recycle_bin_path cannot be filesystem root", ErrValidation)
	}
	if st, err := os.Lstat(clean); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: recycle_bin_path must not be a symlink", ErrValidation)
		}
		if !st.IsDir() {
			return "", fmt.Errorf("%w: recycle_bin_path must be a directory", ErrValidation)
		}
	}

	if db != nil {
		rows, err := db.QueryContext(ctx, "SELECT path FROM root_folders")
		if err != nil {
			return "", err
		}
		var rfPaths []string
		for rows.Next() {
			var rp string
			if scanErr := rows.Scan(&rp); scanErr == nil && strings.TrimSpace(rp) != "" {
				rfPaths = append(rfPaths, filepath.Clean(strings.TrimSpace(rp)))
			}
		}
		_ = rows.Close()

		for _, rp := range rfPaths {
			if clean == rp {
				return "", fmt.Errorf("%w: recycle_bin_path cannot be the same as a root folder", ErrValidation)
			}
			// Prevent recycle_bin_path from enclosing a root folder (EmptyRecycleBin would erase it).
			if EnsurePathConfined(clean, rp, false) == nil {
				return "", fmt.Errorf("%w: recycle_bin_path cannot be a parent directory of a root folder", ErrValidation)
			}
		}
	}
	return clean, nil
}

func sanitizeRecycleSegment(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == 0 {
			return -1
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return ""
	}
	return name
}

func uniqueRecycleTarget(basePath string) string {
	if _, err := os.Lstat(basePath); errors.Is(err, os.ErrNotExist) {
		return basePath
	}
	ext := filepath.Ext(basePath)
	stem := strings.TrimSuffix(basePath, ext)
	ts := time.Now().UTC().Format("20060102-150405.000")
	cand := fmt.Sprintf("%s__%s%s", stem, ts, ext)
	if _, err := os.Lstat(cand); errors.Is(err, os.ErrNotExist) {
		return cand
	}
	for i := 2; ; i++ {
		cand = fmt.Sprintf("%s__%s_%d%s", stem, ts, i, ext)
		if _, err := os.Lstat(cand); errors.Is(err, os.ErrNotExist) {
			return cand
		}
	}
}

func copyRegularFileAtomic(srcPath, dstPath string) error {
	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	tmpFile, err := os.CreateTemp(filepath.Dir(dstPath), ".guttarr-recycle-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmpFile.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := io.Copy(tmpFile, src); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return err
	}
	cleanupTmp = false
	return nil
}

func ensureSafeRecycleRoot(binPath string) (string, error) {
	cleanBin := filepath.Clean(strings.TrimSpace(binPath))
	if cleanBin == "" || cleanBin == "/" || cleanBin == "." || !filepath.IsAbs(cleanBin) {
		return "", errors.New("invalid recycle bin path")
	}
	if st, err := os.Lstat(cleanBin); err == nil {
		if st.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("refusing to use symlinked recycle bin directory")
		}
		if !st.IsDir() {
			return "", errors.New("recycle bin path is not a directory")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(cleanBin, 0o755); err != nil {
		return "", fmt.Errorf("create recycle bin directory: %w", err)
	}
	return cleanBin, nil
}

// MoveFileToRecycleBin moves a regular file into the configured Recycle Bin under an optional subfolder
// (typically the series folder name) and updates its mtime to now so retention counts from recycle time.
// If overrideName is non-empty, it is used as the destination filename instead of filepath.Base(srcPath).
// Returns (true, destPath, nil) when moved to the recycle bin, or (false, "", nil) if the recycle bin is disabled.
func MoveFileToRecycleBin(ctx context.Context, db *sql.DB, srcPath, subFolder, overrideName string) (bool, string, error) {
	binPath, _, err := LoadRecycleBinConfig(ctx, db)
	if err != nil {
		return false, "", err
	}
	if binPath == "" {
		return false, "", nil
	}
	cleanBin, err := ensureSafeRecycleRoot(binPath)
	if err != nil {
		return false, "", err
	}

	fi, err := os.Lstat(srcPath)
	if errors.Is(err, os.ErrNotExist) {
		return true, "", nil
	}
	if err != nil {
		return false, "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return false, "", errors.New("refusing to recycle non-regular or symlinked file")
	}

	baseName := sanitizeRecycleSegment(overrideName)
	if baseName == "" {
		baseName = sanitizeRecycleSegment(filepath.Base(srcPath))
	}
	if baseName == "" {
		baseName = "recycled-file"
	}

	targetDir := cleanBin
	if sub := sanitizeRecycleSegment(subFolder); sub != "" {
		targetDir = filepath.Join(cleanBin, sub)
		if err := EnsurePathConfined(cleanBin, targetDir, false); err != nil {
			return false, "", err
		}
		if st, statErr := os.Lstat(targetDir); statErr == nil && st.Mode()&os.ModeSymlink != 0 {
			return false, "", errors.New("refusing to write into symlinked recycle bin subfolder")
		}
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			return false, "", err
		}
	}

	dstPath := uniqueRecycleTarget(filepath.Join(targetDir, baseName))
	if err := EnsurePathConfined(cleanBin, dstPath, false); err != nil {
		return false, "", err
	}

	if err := os.Rename(srcPath, dstPath); err != nil {
		// Fallback for cross-filesystem moves (EXDEV).
		if copyErr := copyRegularFileAtomic(srcPath, dstPath); copyErr != nil {
			return false, "", fmt.Errorf("move file to recycle bin: %w", copyErr)
		}
		if rmErr := os.Remove(srcPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return false, "", fmt.Errorf("remove source after recycle copy: %w", rmErr)
		}
	}

	now := time.Now().UTC()
	_ = os.Chtimes(dstPath, now, now)
	return true, dstPath, nil
}

// MoveDirToRecycleBin moves a series directory into the configured Recycle Bin and updates mtimes
// to now so retention counts from deletion time.
// Returns (true, destDir, nil) when moved to the recycle bin, or (false, "", nil) if disabled.
func MoveDirToRecycleBin(ctx context.Context, db *sql.DB, srcDir, folderName string) (bool, string, error) {
	binPath, _, err := LoadRecycleBinConfig(ctx, db)
	if err != nil {
		return false, "", err
	}
	if binPath == "" {
		return false, "", nil
	}
	cleanBin, err := ensureSafeRecycleRoot(binPath)
	if err != nil {
		return false, "", err
	}

	fi, err := os.Lstat(srcDir)
	if errors.Is(err, os.ErrNotExist) {
		return true, "", nil
	}
	if err != nil {
		return false, "", err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return false, "", errors.New("refusing to recycle symlinked or non-directory path")
	}

	seg := sanitizeRecycleSegment(folderName)
	if seg == "" {
		seg = sanitizeRecycleSegment(filepath.Base(srcDir))
	}
	if seg == "" {
		seg = "recycled-series"
	}

	dstDir := uniqueRecycleTarget(filepath.Join(cleanBin, seg))
	if err := EnsurePathConfined(cleanBin, dstDir, false); err != nil {
		return false, "", err
	}

	if err := os.Rename(srcDir, dstDir); err != nil {
		// Cross-filesystem fallback: copy regular files safely, skipping symlinks, then remove srcDir.
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return false, "", err
		}
		walkErr := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, wErr error) error {
			if wErr != nil {
				return wErr
			}
			if d.Type()&os.ModeSymlink != 0 {
				return nil
			}
			rel, relErr := filepath.Rel(srcDir, path)
			if relErr != nil || rel == "." {
				return relErr
			}
			target := filepath.Join(dstDir, rel)
			if confErr := EnsurePathConfined(dstDir, target, false); confErr != nil {
				return confErr
			}
			if d.IsDir() {
				return os.MkdirAll(target, 0o755)
			}
			if d.Type().IsRegular() {
				if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
					return err
				}
				return copyRegularFileAtomic(path, target)
			}
			return nil
		})
		if walkErr != nil {
			_ = os.RemoveAll(dstDir)
			return false, "", fmt.Errorf("copy directory to recycle bin: %w", walkErr)
		}
		if rmErr := os.RemoveAll(srcDir); rmErr != nil {
			return false, "", fmt.Errorf("remove source directory after recycle copy: %w", rmErr)
		}
	}

	now := time.Now().UTC()
	_ = filepath.WalkDir(dstDir, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		_ = os.Chtimes(path, now, now)
		return nil
	})
	return true, dstDir, nil
}

// GetRecycleBinStats returns current file count and disk usage of the configured Recycle Bin.
func (s *Service) GetRecycleBinStats(ctx context.Context) (*RecycleBinStats, error) {
	binPath, days, err := LoadRecycleBinConfig(ctx, s.db)
	if err != nil {
		return nil, err
	}
	stats := &RecycleBinStats{
		Enabled:     binPath != "",
		Path:        binPath,
		CleanupDays: days,
	}
	if binPath == "" {
		return stats, nil
	}
	st, err := os.Lstat(binPath)
	if errors.Is(err, os.ErrNotExist) {
		return stats, nil
	}
	if err != nil {
		return nil, err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil, fmt.Errorf("%w: recycle bin path is not a regular directory", ErrValidation)
	}
	_ = filepath.WalkDir(binPath, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil || d.Type()&os.ModeSymlink != 0 || d.IsDir() {
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil && info.Mode().IsRegular() {
			stats.FileCount++
			stats.TotalBytes += info.Size()
		}
		return nil
	})
	return stats, nil
}

// EmptyRecycleBin deletes all files and subdirectories inside the configured Recycle Bin
// without deleting the Recycle Bin root directory itself.
func (s *Service) EmptyRecycleBin(ctx context.Context) (*EmptyRecycleBinResult, error) {
	binPath, _, err := LoadRecycleBinConfig(ctx, s.db)
	if err != nil {
		return nil, err
	}
	res := &EmptyRecycleBinResult{}
	if binPath == "" {
		return res, nil
	}
	st, err := os.Lstat(binPath)
	if errors.Is(err, os.ErrNotExist) {
		return res, nil
	}
	if err != nil {
		return nil, err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return nil, fmt.Errorf("%w: refusing to empty symlinked or non-directory recycle bin", ErrValidation)
	}

	entries, err := os.ReadDir(binPath)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		childPath := filepath.Join(binPath, entry.Name())
		if err := EnsurePathConfined(binPath, childPath, false); err != nil {
			continue
		}
		info, lErr := os.Lstat(childPath)
		if lErr != nil {
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			_ = os.Remove(childPath)
			continue
		}
		if info.IsDir() {
			_ = filepath.WalkDir(childPath, func(p string, d fs.DirEntry, wErr error) error {
				if wErr != nil || d.Type()&os.ModeSymlink != 0 || d.IsDir() {
					return nil
				}
				if fi, iErr := d.Info(); iErr == nil && fi.Mode().IsRegular() {
					res.RemovedFiles++
					res.FreedBytes += fi.Size()
				}
				return nil
			})
			if err := os.RemoveAll(childPath); err != nil {
				return res, err
			}
		} else {
			res.RemovedFiles++
			res.FreedBytes += info.Size()
			if err := os.Remove(childPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return res, err
			}
		}
	}
	return res, nil
}

// CleanupExpiredRecycleBin deletes files in the configured Recycle Bin whose modification time
// is older than recycle_bin_cleanup_days and prunes any resulting empty subdirectories.
func (s *Service) CleanupExpiredRecycleBin(ctx context.Context, now time.Time) (*EmptyRecycleBinResult, error) {
	binPath, days, err := LoadRecycleBinConfig(ctx, s.db)
	if err != nil {
		return nil, err
	}
	res := &EmptyRecycleBinResult{}
	if binPath == "" || days <= 0 {
		return res, nil
	}
	st, err := os.Lstat(binPath)
	if errors.Is(err, os.ErrNotExist) {
		return res, nil
	}
	if err != nil {
		return nil, err
	}
	if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
		return res, nil
	}

	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	var dirs []string
	_ = filepath.WalkDir(binPath, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil {
			return nil
		}
		if path == binPath {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, path)
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil || !info.Mode().IsRegular() {
			return nil
		}
		if info.ModTime().Before(cutoff) {
			if rmErr := os.Remove(path); rmErr == nil {
				res.RemovedFiles++
				res.FreedBytes += info.Size()
			}
		}
		return nil
	})

	// Prune empty subdirectories bottom-up (never removing binPath itself).
	for i := len(dirs) - 1; i >= 0; i-- {
		entries, rErr := os.ReadDir(dirs[i])
		if rErr == nil && len(entries) == 0 {
			_ = os.Remove(dirs[i])
		}
	}
	return res, nil
}
