package files

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// ValidateFolderTemplate rejects path traversal, null bytes, absolute paths, and path separators
// in a series_folder_template so rendered folder names remain a single child directory inside a root folder.
func ValidateFolderTemplate(tpl string) error {
	trimmed := strings.TrimSpace(tpl)
	if trimmed == "" {
		return nil
	}
	if strings.ContainsRune(trimmed, '\x00') {
		return errors.New("series folder template must not contain null bytes")
	}
	if strings.ContainsAny(trimmed, `/\`) {
		return errors.New("series folder template must not contain path separators")
	}
	if trimmed == "." || trimmed == ".." {
		return errors.New("series folder template must not contain path traversal segments")
	}
	return nil
}

// ValidateFileTemplate rejects path traversal, null bytes, and absolute paths in a file naming template.
func ValidateFileTemplate(tpl string) error {
	trimmed := strings.TrimSpace(tpl)
	if trimmed == "" {
		return nil
	}
	if strings.ContainsRune(trimmed, '\x00') {
		return errors.New("file naming template must not contain null bytes")
	}
	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\`) {
		return errors.New("file naming template must be a relative path")
	}
	for _, seg := range strings.FieldsFunc(trimmed, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return errors.New("file naming template must not contain '..' traversal segments")
		}
	}
	return nil
}

// IsPathWithinDir reports whether targetPath resolves lexically inside baseDir (strictly below baseDir).
func IsPathWithinDir(baseDir, targetPath string) bool {
	cleanBase := filepath.Clean(baseDir)
	cleanTarget := filepath.Clean(targetPath)
	rel, err := filepath.Rel(cleanBase, cleanTarget)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// EnsurePathConfined verifies that targetPath is lexically inside baseDir and that no existing
// path component strictly below baseDir is a symlink (preventing symlink escapes on mkdir/write/rename).
func EnsurePathConfined(baseDir, targetPath string, allowEqual bool) error {
	cleanBase := filepath.Clean(baseDir)
	cleanTarget := filepath.Clean(targetPath)
	rel, err := filepath.Rel(cleanBase, cleanTarget)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || (!allowEqual && rel == ".") {
		return fmt.Errorf("path escapes confined directory")
	}
	if rel == "." {
		return nil
	}
	curr := cleanBase
	for _, seg := range strings.Split(filepath.ToSlash(rel), "/") {
		if seg == "" || seg == "." {
			continue
		}
		curr = filepath.Join(curr, seg)
		fi, err := os.Lstat(curr)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to traverse symlink inside confined directory: %s", seg)
		}
	}
	return nil
}

// SeriesNamingInfo holds metadata tokens used in folder and file templates.
type SeriesNamingInfo struct {
	Title     string
	StartYear int
	Publisher string
}

// IssueNamingInfo holds issue-level metadata tokens.
type IssueNamingInfo struct {
	Number      string
	Title       string
	ReleaseDate string
	IssueType   string
}

var (
	reInvalidChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)
	reMultiSpace   = regexp.MustCompile(`\s{2,}`)
	reEmptyParens  = regexp.MustCompile(`\(\s*\)|\[\s*\]`)
	reTrailingDash = regexp.MustCompile(`[\s\-_]+$`)
)

const (
	// DefaultSeriesFolderTemplate is the fallback series folder naming template.
	DefaultSeriesFolderTemplate = "{Series Title} ({Year})"
	// DefaultFileNamingTemplate is the fallback file naming template for regular issues/volumes.
	DefaultFileNamingTemplate = "{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}"
	// DefaultOneShotNamingTemplate is the fallback file naming template for standalone one-shot albums.
	DefaultOneShotNamingTemplate = "{Series Title} ({Year}).{Ext}"
)

// SelectIssueNamingTemplate picks the effective file naming template for an issue.
// Standalone one-shot issues use oneShotTpl (falling back to DefaultOneShotNamingTemplate) so they
// never inherit a multi-volume T{Issue:00} template from the root folder or global settings.
func SelectIssueNamingTemplate(issueType, rootFolderTpl, globalFileTpl, oneShotTpl string) string {
	if strings.EqualFold(strings.TrimSpace(issueType), "oneshot") {
		if tpl := strings.TrimSpace(oneShotTpl); tpl != "" {
			return tpl
		}
		return DefaultOneShotNamingTemplate
	}
	if tpl := strings.TrimSpace(rootFolderTpl); tpl != "" {
		return tpl
	}
	if tpl := strings.TrimSpace(globalFileTpl); tpl != "" {
		return tpl
	}
	return DefaultFileNamingTemplate
}

// FormatSeriesFolder renders a series folder name from a template such as "{Series Title} ({Year})".
func FormatSeriesFolder(template string, s SeriesNamingInfo) string {
	if strings.TrimSpace(template) == "" {
		template = DefaultSeriesFolderTemplate
	}
	yearStr := ""
	if s.StartYear > 0 {
		yearStr = strconv.Itoa(s.StartYear)
	}

	out := template
	out = strings.ReplaceAll(out, "{Series Title}", sanitizeSegment(s.Title))
	out = strings.ReplaceAll(out, "{Year}", yearStr)
	out = strings.ReplaceAll(out, "{Publisher}", sanitizeSegment(s.Publisher))
	return cleanRenderedName(out)
}

// FormatIssueFilename renders an issue filename from a template such as "{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}".
func FormatIssueFilename(template string, s SeriesNamingInfo, i IssueNamingInfo, ext string) string {
	if strings.TrimSpace(template) == "" {
		template = "{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}"
	}

	ext = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ext)), ".")
	if ext == "" {
		ext = "cbz"
	}

	yearStr := extractYear(i.ReleaseDate)
	if yearStr == "" && s.StartYear > 0 {
		yearStr = strconv.Itoa(s.StartYear)
	}

	out := template
	out = strings.ReplaceAll(out, "{Series Title}", sanitizeSegment(s.Title))
	out = strings.ReplaceAll(out, "{Publisher}", sanitizeSegment(s.Publisher))
	out = strings.ReplaceAll(out, "{Issue:000}", padIssueNumber(i.Number, 3))
	out = strings.ReplaceAll(out, "{Issue:00}", padIssueNumber(i.Number, 2))
	out = strings.ReplaceAll(out, "{Issue}", sanitizeSegment(i.Number))
	out = strings.ReplaceAll(out, "{Issue Title}", sanitizeSegment(i.Title))
	out = strings.ReplaceAll(out, "{Year}", yearStr)
	out = strings.ReplaceAll(out, "{Ext}", ext)

	// Clean base separately from extension so trailing dashes before ".cbz" are stripped.
	if dotIdx := strings.LastIndex(out, "."); dotIdx > 0 {
		base := cleanRenderedName(out[:dotIdx])
		suffix := strings.TrimSpace(out[dotIdx:])
		return base + suffix
	}
	return cleanRenderedName(out) + "." + ext
}

func padIssueNumber(num string, width int) string {
	num = strings.TrimSpace(num)
	if n, err := strconv.Atoi(num); err == nil && n >= 0 {
		return fmt.Sprintf("%0*d", width, n)
	}
	return sanitizeSegment(num)
}

func extractYear(dateStr string) string {
	dateStr = strings.TrimSpace(dateStr)
	if len(dateStr) >= 4 {
		if y, err := strconv.Atoi(dateStr[:4]); err == nil && y >= 1800 && y <= 2200 {
			return dateStr[:4]
		}
	}
	return ""
}

func sanitizeSegment(s string) string {
	s = reInvalidChars.ReplaceAllString(s, " ")
	return strings.TrimSpace(reMultiSpace.ReplaceAllString(s, " "))
}

func cleanRenderedName(s string) string {
	s = reEmptyParens.ReplaceAllString(s, "")
	s = reMultiSpace.ReplaceAllString(s, " ")
	s = strings.ReplaceAll(s, " - - ", " - ")
	s = reTrailingDash.ReplaceAllString(strings.TrimSpace(s), "")
	return strings.TrimSpace(s)
}
