package filesystem

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

var (
	ErrInvalidPath = errors.New("invalid path")
	ErrForbidden   = errors.New("path access forbidden")
	ErrNotFound    = errors.New("directory not found")
)

// DirectoryEntry represents a single child directory returned by Browse.
type DirectoryEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// BrowseResult holds the normalized directory listing for a browsed path.
type BrowseResult struct {
	Path           string           `json:"path"`
	Parent         string           `json:"parent,omitempty"`
	FreeSpaceBytes uint64           `json:"free_space_bytes"`
	AllowedRoots   []string         `json:"allowed_roots,omitempty"`
	Directories    []DirectoryEntry `json:"directories"`
}

// Browser safely lists server-side directories with optional root confinement.
type Browser struct {
	allowedRoots []string
	deniedRoots  []string
}

// NewBrowser constructs a Browser optionally confined to allowedRoots.
func NewBrowser(allowedRoots []string) *Browser {
	normalized := make([]string, 0, len(allowedRoots))
	seen := make(map[string]struct{}, len(allowedRoots))
	for _, raw := range allowedRoots {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		clean := filepath.Clean(trimmed)
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			clean = resolved
		}
		if _, exists := seen[clean]; exists {
			continue
		}
		seen[clean] = struct{}{}
		normalized = append(normalized, clean)
	}
	return &Browser{allowedRoots: normalized}
}

// WithDeniedRoots forbids browsing, configuring, or importing paths inside the given directories
// (e.g. Guttarr's data directory containing guttarr.db and encryption keys), even when allowedRoots is unset.
// Denied roots always take precedence over allowedRoots.
func (b *Browser) WithDeniedRoots(roots ...string) *Browser {
	seen := make(map[string]struct{}, len(b.deniedRoots)+len(roots))
	for _, existing := range b.deniedRoots {
		seen[existing] = struct{}{}
	}
	add := func(p string) {
		if p == "" {
			return
		}
		if _, exists := seen[p]; exists {
			return
		}
		seen[p] = struct{}{}
		b.deniedRoots = append(b.deniedRoots, p)
	}
	for _, raw := range roots {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		clean := filepath.Clean(trimmed)
		if abs, err := filepath.Abs(clean); err == nil {
			clean = filepath.Clean(abs)
		}
		add(clean)
		if resolved, err := filepath.EvalSymlinks(clean); err == nil {
			add(filepath.Clean(resolved))
		}
	}
	return b
}

// HasAllowedRoots reports whether browse-root confinement is active.
func (b *Browser) HasAllowedRoots() bool {
	return len(b.allowedRoots) > 0
}

// HasPathRestrictions reports whether either allowedRoots or deniedRoots confinement is active.
func (b *Browser) HasPathRestrictions() bool {
	return len(b.allowedRoots) > 0 || len(b.deniedRoots) > 0
}

// ValidateConfiguredPath validates a configured directory path (e.g. root folder or remote path mapping local_path).
// Unlike ValidatePath, the leaf directory does not need to exist yet; however, the deepest existing ancestor
// is resolved through symlinks and must remain strictly inside configured allowedRoots (when set) and outside deniedRoots.
func (b *Browser) ValidateConfiguredPath(rawPath string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", fmt.Errorf("%w: path is required", ErrInvalidPath)
	}
	if err := validateRawPath(trimmed); err != nil {
		return "", err
	}

	cleanPath := filepath.Clean(trimmed)
	if len(b.allowedRoots) == 0 && len(b.deniedRoots) == 0 {
		return cleanPath, nil
	}

	resolved, err := resolveWithExistingAncestor(cleanPath)
	if err != nil {
		if errors.Is(err, ErrForbidden) {
			return "", err
		}
		if errors.Is(err, os.ErrPermission) {
			return "", fmt.Errorf("%w: permission denied", ErrForbidden)
		}
		return "", fmt.Errorf("resolve path: %w", err)
	}
	if b.isDenied(cleanPath) || b.isDenied(resolved) {
		return "", fmt.Errorf("%w: path inside application data directory is forbidden", ErrForbidden)
	}
	if len(b.allowedRoots) > 0 && !b.isAllowed(resolved) {
		return "", fmt.Errorf("%w: path is outside allowed browse roots", ErrForbidden)
	}
	return resolved, nil
}

func resolveWithExistingAncestor(cleanPath string) (string, error) {
	if resolved, err := filepath.EvalSymlinks(cleanPath); err == nil {
		return resolved, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if fi, lerr := os.Lstat(cleanPath); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%w: dangling symlink %s", ErrForbidden, cleanPath)
	}

	var missingParts []string
	curr := cleanPath
	for {
		parent := filepath.Dir(curr)
		missingParts = append([]string{filepath.Base(curr)}, missingParts...)
		if parent == curr {
			return cleanPath, nil
		}
		resolved, err := filepath.EvalSymlinks(parent)
		if err == nil {
			parts := append([]string{resolved}, missingParts...)
			return filepath.Join(parts...), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if fi, lerr := os.Lstat(parent); lerr == nil && fi.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: dangling symlink %s", ErrForbidden, parent)
		}
		curr = parent
	}
}

// ValidatePath validates that rawPath is a clean existing path inside configured allowedRoots (if any).
// Unlike Browse, ValidatePath allows both directories and regular files.
func (b *Browser) ValidatePath(rawPath string) (string, error) {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return "", fmt.Errorf("%w: path is required", ErrInvalidPath)
	}
	if err := validateRawPath(trimmed); err != nil {
		return "", err
	}

	cleanPath := filepath.Clean(trimmed)
	targetPath := cleanPath
	resolved, resolveErr := filepath.EvalSymlinks(cleanPath)
	if b.isDenied(cleanPath) || (resolveErr == nil && b.isDenied(resolved)) {
		return "", fmt.Errorf("%w: path inside application data directory is forbidden", ErrForbidden)
	}
	if len(b.allowedRoots) > 0 {
		if resolveErr != nil {
			if !b.isAllowed(cleanPath) {
				return "", fmt.Errorf("%w: path is outside allowed browse roots", ErrForbidden)
			}
			if errors.Is(resolveErr, os.ErrNotExist) {
				return "", fmt.Errorf("%w: %s", ErrNotFound, cleanPath)
			}
			if errors.Is(resolveErr, os.ErrPermission) {
				return "", fmt.Errorf("%w: permission denied", ErrForbidden)
			}
			return "", fmt.Errorf("resolve path: %w", resolveErr)
		}
		if !b.isAllowed(resolved) {
			return "", fmt.Errorf("%w: path is outside allowed browse roots", ErrForbidden)
		}
		targetPath = resolved
	} else if resolveErr == nil {
		targetPath = resolved
	}
	if b.isDenied(targetPath) {
		return "", fmt.Errorf("%w: path inside application data directory is forbidden", ErrForbidden)
	}

	if _, err := os.Stat(targetPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("%w: %s", ErrNotFound, cleanPath)
		}
		if errors.Is(err, os.ErrPermission) {
			return "", fmt.Errorf("%w: permission denied", ErrForbidden)
		}
		return "", fmt.Errorf("stat path: %w", err)
	}
	return targetPath, nil
}

// Browse returns the subdirectories of rawPath (or the default root when empty).
func (b *Browser) Browse(rawPath string, includeHidden bool) (*BrowseResult, error) {
	trimmed := strings.TrimSpace(rawPath)

	if trimmed == "" {
		switch len(b.allowedRoots) {
		case 0:
			trimmed = string(filepath.Separator)
		case 1:
			trimmed = b.allowedRoots[0]
		default:
			return b.virtualRootsResult(), nil
		}
	}

	if err := validateRawPath(trimmed); err != nil {
		return nil, err
	}

	cleanPath := filepath.Clean(trimmed)
	if b.isDenied(cleanPath) {
		return nil, fmt.Errorf("%w: path inside application data directory is forbidden", ErrForbidden)
	}
	if resolved, err := filepath.EvalSymlinks(cleanPath); err == nil && b.isDenied(resolved) {
		return nil, fmt.Errorf("%w: path inside application data directory is forbidden", ErrForbidden)
	}

	if len(b.allowedRoots) > 0 {
		resolved, err := filepath.EvalSymlinks(cleanPath)
		if err != nil {
			// Check lexical containment before revealing existence.
			if !b.isAllowed(cleanPath) {
				return nil, fmt.Errorf("%w: path is outside allowed browse roots", ErrForbidden)
			}
			if errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("%w: %s", ErrNotFound, cleanPath)
			}
			if errors.Is(err, os.ErrPermission) {
				return nil, fmt.Errorf("%w: permission denied", ErrForbidden)
			}
			return nil, fmt.Errorf("resolve path: %w", err)
		}
		if !b.isAllowed(resolved) {
			return nil, fmt.Errorf("%w: path is outside allowed browse roots", ErrForbidden)
		}
	}

	info, err := os.Stat(cleanPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, cleanPath)
		}
		if errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("%w: permission denied", ErrForbidden)
		}
		return nil, fmt.Errorf("stat directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: path is not a directory", ErrInvalidPath)
	}

	entries, err := os.ReadDir(cleanPath)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("%w: permission denied", ErrForbidden)
		}
		return nil, fmt.Errorf("read directory: %w", err)
	}

	dirs := make([]DirectoryEntry, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !includeHidden && strings.HasPrefix(name, ".") {
			continue
		}

		childPath := filepath.Join(cleanPath, name)
		if b.isDenied(childPath) {
			continue
		}
		if !entry.IsDir() {
			if entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			targetInfo, statErr := os.Stat(childPath)
			if statErr != nil || !targetInfo.IsDir() {
				continue
			}
		}

		if len(b.deniedRoots) > 0 {
			if resolvedChild, resolveErr := filepath.EvalSymlinks(childPath); resolveErr == nil && b.isDenied(resolvedChild) {
				continue
			}
		}
		if len(b.allowedRoots) > 0 {
			resolvedChild, resolveErr := filepath.EvalSymlinks(childPath)
			if resolveErr != nil || !b.isAllowed(resolvedChild) {
				continue
			}
		}

		dirs = append(dirs, DirectoryEntry{
			Name: name,
			Path: childPath,
		})
	}

	sort.Slice(dirs, func(i, j int) bool {
		li := strings.ToLower(dirs[i].Name)
		lj := strings.ToLower(dirs[j].Name)
		if li == lj {
			return dirs[i].Name < dirs[j].Name
		}
		return li < lj
	})

	parent := b.parentFor(cleanPath)
	res := &BrowseResult{
		Path:           cleanPath,
		Parent:         parent,
		FreeSpaceBytes: freeSpaceBytes(cleanPath),
		Directories:    dirs,
	}
	if len(b.allowedRoots) > 0 {
		res.AllowedRoots = append([]string(nil), b.allowedRoots...)
	}
	return res, nil
}

func (b *Browser) virtualRootsResult() *BrowseResult {
	baseCounts := make(map[string]int, len(b.allowedRoots))
	for _, r := range b.allowedRoots {
		baseCounts[filepath.Base(r)]++
	}

	dirs := make([]DirectoryEntry, 0, len(b.allowedRoots))
	for _, r := range b.allowedRoots {
		name := filepath.Base(r)
		if name == "" || name == string(filepath.Separator) || baseCounts[name] > 1 {
			name = r
		}
		dirs = append(dirs, DirectoryEntry{
			Name: name,
			Path: r,
		})
	}
	return &BrowseResult{
		Path:         "",
		Parent:       "",
		AllowedRoots: append([]string(nil), b.allowedRoots...),
		Directories:  dirs,
	}
}

func (b *Browser) parentFor(cleanPath string) string {
	if cleanPath == string(filepath.Separator) {
		return ""
	}
	cand := filepath.Dir(cleanPath)
	if cand == cleanPath {
		return ""
	}
	if len(b.allowedRoots) == 0 {
		return cand
	}

	check := cand
	if resolved, err := filepath.EvalSymlinks(cand); err == nil {
		check = resolved
	}
	if !b.isAllowed(check) {
		return ""
	}
	return cand
}

func (b *Browser) isAllowed(target string) bool {
	for _, root := range b.allowedRoots {
		if isWithinRoot(target, root) {
			return true
		}
	}
	return false
}

func (b *Browser) isDenied(target string) bool {
	for _, root := range b.deniedRoots {
		if isWithinRoot(target, root) {
			return true
		}
	}
	return false
}

func isWithinRoot(target, root string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

func validateRawPath(raw string) error {
	if strings.ContainsRune(raw, '\x00') {
		return fmt.Errorf("%w: path contains null byte", ErrInvalidPath)
	}
	if !filepath.IsAbs(raw) {
		return fmt.Errorf("%w: path must be absolute", ErrInvalidPath)
	}
	for _, seg := range strings.FieldsFunc(raw, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return fmt.Errorf("%w: directory traversal segments are not allowed", ErrInvalidPath)
		}
	}
	return nil
}

func freeSpaceBytes(path string) uint64 {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err == nil {
		return stat.Bavail * uint64(stat.Bsize)
	}
	return 0
}
