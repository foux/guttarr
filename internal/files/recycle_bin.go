package files

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// MaxRecycleBinCleanupDays is the maximum supported retention period (10 years),
// safely avoiding time.Duration overflow (int64 nanoseconds maxes out near 106,751 days).
const MaxRecycleBinCleanupDays = 3650

// RecycleBinMarkerFile identifies a dedicated Guttarr Recycle Bin folder so cleanup and
// manual empty operations never delete files from an unrelated populated directory.
const RecycleBinMarkerFile = ".guttarr-recycle-bin"

const maxRecycleStemBytes = 160

// recycleBinMu serializes recycle moves with EmptyRecycleBin and CleanupExpiredRecycleBin
// so cleanup never observes a newly published file before its retention mtime is refreshed.
var recycleBinMu sync.Mutex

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

// LoadRecycleBinConfig reads recycle_bin_enabled, recycle_bin_path, and recycle_bin_cleanup_days
// from file_management_settings. It returns an empty path when the Recycle Bin is disabled.
func LoadRecycleBinConfig(ctx context.Context, db *sql.DB) (string, int, error) {
	var enabled int
	var binPath string
	var days int
	err := db.QueryRowContext(ctx, `
		SELECT COALESCE(recycle_bin_enabled, 0), COALESCE(recycle_bin_path, ''), COALESCE(recycle_bin_cleanup_days, 7)
		FROM file_management_settings WHERE id = 1`,
	).Scan(&enabled, &binPath, &days)
	if errors.Is(err, sql.ErrNoRows) {
		return "", 7, nil
	}
	if err != nil {
		return "", 0, err
	}
	if days < 0 {
		days = 0
	} else if days > MaxRecycleBinCleanupDays {
		days = MaxRecycleBinCleanupDays
	}
	if enabled != 1 {
		return "", days, nil
	}
	binPath = strings.TrimSpace(binPath)
	return binPath, days, nil
}

// ValidateRecycleBinPath checks that a configured recycle bin path is absolute, traversal-free,
// not a filesystem root, does not equal or enclose any configured root folder,
// and does not overlap any existing series or download directory.
func ValidateRecycleBinPath(ctx context.Context, db *sql.DB, rawPath string) (string, error) {
	return ValidateRecycleBinPathWithDataDir(ctx, db, rawPath, "")
}

// ValidateRecycleBinPathWithDataDir validates a Recycle Bin path against root folders, series,
// configured/retained download directories, and the application DataDir.
func ValidateRecycleBinPathWithDataDir(ctx context.Context, db *sql.DB, rawPath, dataDir string) (string, error) {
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

	if dd := strings.TrimSpace(dataDir); dd != "" && filepath.IsAbs(dd) {
		cleanDD := filepath.Clean(dd)
		if clean == cleanDD || EnsurePathConfined(clean, cleanDD, false) == nil || EnsurePathConfined(cleanDD, clean, false) == nil {
			return "", fmt.Errorf("%w: recycle_bin_path cannot overlap the application data directory", ErrValidation)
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

		// Also reject overlap with any configured series directory in either direction.
		sRows, sErr := db.QueryContext(ctx, `
			SELECT rf.path, s.folder_name
			FROM series s
			JOIN root_folders rf ON rf.id = s.root_folder_id`)
		if sErr != nil {
			return "", sErr
		}
		var seriesDirs []string
		for sRows.Next() {
			var rfPath, folderName string
			if scanErr := sRows.Scan(&rfPath, &folderName); scanErr == nil {
				rfPath = strings.TrimSpace(rfPath)
				folderName = strings.TrimSpace(folderName)
				if rfPath != "" && folderName != "" && folderName != "." && folderName != ".." {
					seriesDirs = append(seriesDirs, filepath.Clean(filepath.Join(rfPath, folderName)))
				}
			}
		}
		_ = sRows.Close()

		for _, sd := range seriesDirs {
			if clean == sd || EnsurePathConfined(clean, sd, false) == nil || EnsurePathConfined(sd, clean, false) == nil {
				return "", fmt.Errorf("%w: recycle_bin_path cannot overlap an existing series directory", ErrValidation)
			}
		}

		// Also reject overlap with the configured GetComics direct download directory.
		var gcDLDir string
		if dlErr := db.QueryRowContext(ctx, "SELECT COALESCE(download_dir, '') FROM getcomics_config WHERE id = 1").Scan(&gcDLDir); dlErr == nil {
			gcDLDir = strings.TrimSpace(gcDLDir)
			if gcDLDir != "" && filepath.IsAbs(gcDLDir) {
				cleanDL := filepath.Clean(gcDLDir)
				if clean == cleanDL || EnsurePathConfined(clean, cleanDL, false) == nil || EnsurePathConfined(cleanDL, clean, false) == nil {
					return "", fmt.Errorf("%w: recycle_bin_path cannot overlap the configured GetComics download directory", ErrValidation)
				}
			}
		}

		// Also reject overlap with storage directories retained by existing direct download jobs.
		if jobRows, jErr := db.QueryContext(ctx, "SELECT DISTINCT COALESCE(root_dir, ''), COALESCE(dest_dir, '') FROM direct_downloads"); jErr == nil {
			var jobDirs []string
			for jobRows.Next() {
				var rDir, dDir string
				if scanErr := jobRows.Scan(&rDir, &dDir); scanErr == nil {
					if rDir = strings.TrimSpace(rDir); rDir != "" && filepath.IsAbs(rDir) {
						jobDirs = append(jobDirs, filepath.Clean(rDir))
					}
					if dDir = strings.TrimSpace(dDir); dDir != "" && filepath.IsAbs(dDir) {
						jobDirs = append(jobDirs, filepath.Clean(dDir))
					}
				}
			}
			_ = jobRows.Close()
			for _, jd := range jobDirs {
				if clean == jd || EnsurePathConfined(clean, jd, false) == nil || EnsurePathConfined(jd, clean, false) == nil {
					return "", fmt.Errorf("%w: recycle_bin_path cannot overlap an active or retained direct download directory", ErrValidation)
				}
			}
		}
	}
	return clean, nil
}

func hasRecycleBinMarker(binPath string) bool {
	markerPath := filepath.Join(binPath, RecycleBinMarkerFile)
	st, err := os.Lstat(markerPath)
	return err == nil && st.Mode().IsRegular() && st.Mode()&os.ModeSymlink == 0
}

func ensureRecycleBinMarkerLocked(binPath string) (string, error) {
	cleanBin, err := ensureSafeRecycleRoot(binPath)
	if err != nil {
		return "", err
	}
	if hasRecycleBinMarker(cleanBin) {
		return cleanBin, nil
	}
	entries, err := os.ReadDir(cleanBin)
	if err != nil {
		return "", err
	}
	if len(entries) > 0 {
		return "", fmt.Errorf("%w: recycle_bin_path must be a new or empty dedicated folder (refusing populated directory without Guttarr marker)", ErrValidation)
	}
	markerPath := filepath.Join(cleanBin, RecycleBinMarkerFile)
	f, err := os.OpenFile(markerPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil && !errors.Is(err, os.ErrExist) {
		return "", fmt.Errorf("initialize recycle bin marker: %w", err)
	}
	if err == nil {
		_, _ = f.WriteString("Guttarr dedicated recycle bin marker. Do not remove.\n")
		_ = f.Close()
	}
	return cleanBin, nil
}

// EnsureRecycleBinInitialized validates that binPath is either newly created, empty, or already
// carries Guttarr's recycle bin marker, and writes the marker if missing on an empty directory.
func EnsureRecycleBinInitialized(binPath string) error {
	recycleBinMu.Lock()
	defer recycleBinMu.Unlock()
	_, err := ensureRecycleBinMarkerLocked(binPath)
	return err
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

func truncateUTF8Bytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	if maxBytes <= 0 {
		return ""
	}
	b := []byte(s)
	n := maxBytes
	for n > 0 && !utf8.Valid(b[:n]) {
		n--
	}
	return string(b[:n])
}

func clampRecycleFilename(name string, maxStem int) (stem, ext string) {
	ext = filepath.Ext(name)
	if len(ext) > 20 {
		ext = ""
	}
	stem = strings.TrimSuffix(name, ext)
	stem = strings.TrimSpace(truncateUTF8Bytes(stem, maxStem))
	if stem == "" || stem == "." || stem == ".." {
		stem = "recycled"
	}
	return stem, ext
}

// reserveUniqueRecycleFile atomically reserves an unused file path inside dir using O_CREATE|O_EXCL,
// truncating long stems so collision suffixes never hit ENAMETOOLONG.
func reserveUniqueRecycleFile(dir, baseName string) (string, error) {
	stem, ext := clampRecycleFilename(baseName, maxRecycleStemBytes)
	ts := time.Now().UTC().Format("20060102-150405.000")

	candidates := []string{
		filepath.Join(dir, stem+ext),
		filepath.Join(dir, fmt.Sprintf("%s__%s%s", stem, ts, ext)),
	}
	for _, cand := range candidates {
		f, err := os.OpenFile(cand, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_ = f.Close()
			return cand, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	for i := 2; i <= 1000; i++ {
		cand := filepath.Join(dir, fmt.Sprintf("%s__%s_%d%s", stem, ts, i, ext))
		f, err := os.OpenFile(cand, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			_ = f.Close()
			return cand, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("could not reserve unique filename in recycle bin")
}

// reserveUniqueRecycleDir atomically reserves an unused empty directory inside binRoot using os.Mkdir.
func reserveUniqueRecycleDir(binRoot, folderSeg string) (string, error) {
	stem, _ := clampRecycleFilename(folderSeg, maxRecycleStemBytes)
	ts := time.Now().UTC().Format("20060102-150405.000")

	candidates := []string{
		filepath.Join(binRoot, stem),
		filepath.Join(binRoot, fmt.Sprintf("%s__%s", stem, ts)),
	}
	for _, cand := range candidates {
		err := os.Mkdir(cand, 0o755)
		if err == nil {
			return cand, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	for i := 2; i <= 1000; i++ {
		cand := filepath.Join(binRoot, fmt.Sprintf("%s__%s_%d", stem, ts, i))
		err := os.Mkdir(cand, 0o755)
		if err == nil {
			return cand, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", errors.New("could not reserve unique directory in recycle bin")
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

// refreshRecycledFileMtime updates a recycled file's mtime to now.
// If os.Chtimes fails (e.g. EPERM on a file owned by another UID), it atomically rewrites
// the file so Guttarr owns it with a fresh mtime and retention is never cut short.
func refreshRecycledFileMtime(path string, now time.Time) error {
	if err := os.Chtimes(path, now, now); err == nil {
		return nil
	}
	if err := copyRegularFileAtomic(path, path); err != nil {
		return fmt.Errorf("refresh recycled file timestamp: %w", err)
	}
	_ = os.Chtimes(path, now, now)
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

	recycleBinMu.Lock()
	defer recycleBinMu.Unlock()

	cleanBin, err := ensureRecycleBinMarkerLocked(binPath)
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
		sub = truncateUTF8Bytes(sub, maxRecycleStemBytes)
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

	dstPath, err := reserveUniqueRecycleFile(targetDir, baseName)
	if err != nil {
		return false, "", err
	}
	if err := EnsurePathConfined(cleanBin, dstPath, false); err != nil {
		_ = os.Remove(dstPath)
		return false, "", err
	}

	if err := os.Rename(srcPath, dstPath); err != nil {
		// Fallback for cross-filesystem moves (EXDEV).
		if copyErr := copyRegularFileAtomic(srcPath, dstPath); copyErr != nil {
			_ = os.Remove(dstPath)
			return false, "", fmt.Errorf("move file to recycle bin: %w", copyErr)
		}
		if rmErr := os.Remove(srcPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return false, "", fmt.Errorf("remove source after recycle copy: %w", rmErr)
		}
	}

	if err := refreshRecycledFileMtime(dstPath, time.Now().UTC()); err != nil {
		// Move already completed; log rather than returning an error so callers do not leave stale DB rows.
		slog.Warn("recycled file moved but failed to refresh mtime", "path", dstPath, "error", err)
	}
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

	recycleBinMu.Lock()
	defer recycleBinMu.Unlock()

	cleanBin, err := ensureRecycleBinMarkerLocked(binPath)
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

	cleanSrc := filepath.Clean(srcDir)
	if cleanSrc == cleanBin || EnsurePathConfined(cleanSrc, cleanBin, false) == nil || EnsurePathConfined(cleanBin, cleanSrc, false) == nil {
		return false, "", fmt.Errorf("%w: refusing to recycle directory overlapping the Recycle Bin", ErrValidation)
	}

	seg := sanitizeRecycleSegment(folderName)
	if seg == "" {
		seg = sanitizeRecycleSegment(filepath.Base(srcDir))
	}
	if seg == "" {
		seg = "recycled-series"
	}

	dstDir, err := reserveUniqueRecycleDir(cleanBin, seg)
	if err != nil {
		return false, "", err
	}
	if err := EnsurePathConfined(cleanBin, dstDir, false); err != nil {
		_ = os.Remove(dstDir)
		return false, "", err
	}

	if err := os.Rename(srcDir, dstDir); err != nil {
		// Cross-filesystem fallback: copy regular files safely into reserved dstDir, skipping symlinks, then remove srcDir.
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
	var mtimeErr error
	_ = filepath.WalkDir(dstDir, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			_ = os.Chtimes(path, now, now)
			return nil
		}
		if d.Type().IsRegular() {
			if err := refreshRecycledFileMtime(path, now); err != nil && mtimeErr == nil {
				mtimeErr = err
			}
		}
		return nil
	})
	if mtimeErr != nil {
		// Move already completed; log rather than returning an error so callers do not leave stale DB rows.
		slog.Warn("recycled directory moved but failed to refresh mtime on one or more files", "dir", dstDir, "error", mtimeErr)
	}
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
		if d.Name() == RecycleBinMarkerFile && filepath.Dir(path) == binPath {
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
	// Re-validate current library/series/download/dataDir ownership before any destructive bin operation.
	if _, err := ValidateRecycleBinPathWithDataDir(ctx, s.db, binPath, s.dataDir); err != nil {
		return nil, err
	}

	recycleBinMu.Lock()
	defer recycleBinMu.Unlock()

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
	if !hasRecycleBinMarker(binPath) {
		return nil, fmt.Errorf("%w: recycle bin folder is missing its Guttarr marker; refusing to delete contents", ErrValidation)
	}

	entries, err := os.ReadDir(binPath)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Name() == RecycleBinMarkerFile {
			continue
		}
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
	if days > MaxRecycleBinCleanupDays {
		days = MaxRecycleBinCleanupDays
	}
	// Re-validate current library/series/download/dataDir ownership before any destructive bin operation.
	if _, err := ValidateRecycleBinPathWithDataDir(ctx, s.db, binPath, s.dataDir); err != nil {
		return nil, err
	}

	recycleBinMu.Lock()
	defer recycleBinMu.Unlock()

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
	if !hasRecycleBinMarker(binPath) {
		return nil, fmt.Errorf("%w: recycle bin folder is missing its Guttarr marker; refusing automatic cleanup", ErrValidation)
	}

	cutoff := now.Add(-time.Duration(days) * 24 * time.Hour)
	markerPath := filepath.Join(binPath, RecycleBinMarkerFile)
	var dirs []string
	_ = filepath.WalkDir(binPath, func(path string, d fs.DirEntry, wErr error) error {
		if wErr != nil || path == binPath || path == markerPath || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, path)
			return nil
		}
		if info, infoErr := d.Info(); infoErr == nil && info.Mode().IsRegular() && info.ModTime().Before(cutoff) {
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
