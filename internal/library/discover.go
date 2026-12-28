package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// DiscoveredFolder represents an unmapped series directory found inside a Root Folder.
type DiscoveredFolder struct {
	FolderName          string `json:"folder_name"`
	ParsedTitle         string `json:"parsed_title"`
	ParsedYear          int    `json:"parsed_year"`
	FileCount           int    `json:"file_count"`
	DetectedComicVineID string `json:"detected_comicvine_id,omitempty"`
}

var (
	reTrailingYear = regexp.MustCompile(`\s*[\(\[](\d{4})[\)\]]\s*$`)
	reCVInfoID     = regexp.MustCompile(`4050-(\d+)`)
)

// DiscoverUnmappedFolders lists subdirectories inside a Root Folder that are not yet tracked in series.
func (s *Service) DiscoverUnmappedFolders(ctx context.Context, rootFolderID string) ([]DiscoveredFolder, error) {
	var rootPath string
	err := s.db.QueryRowContext(ctx, "SELECT path FROM root_folders WHERE id = ?", rootFolderID).Scan(&rootPath)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lookup root folder: %w", err)
	}

	// Load already-mapped folder names for this root folder.
	mapped := make(map[string]bool)
	rows, err := s.db.QueryContext(ctx, "SELECT folder_name FROM series WHERE root_folder_id = ?", rootFolderID)
	if err != nil {
		return nil, fmt.Errorf("list mapped folders: %w", err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil {
			mapped[name] = true
		}
	}
	_ = rows.Close()

	entries, err := os.ReadDir(rootPath)
	if err != nil {
		return nil, fmt.Errorf("read root folder directory: %w", err)
	}

	discovered := make([]DiscoveredFolder, 0)
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		if mapped[entry.Name()] {
			continue
		}

		fullDir := filepath.Join(rootPath, entry.Name())
		fileCount := countBookFiles(fullDir)
		cvID := readMylarCVInfo(fullDir)
		title, year := parseFolderTitleAndYear(entry.Name())

		discovered = append(discovered, DiscoveredFolder{
			FolderName:          entry.Name(),
			ParsedTitle:         title,
			ParsedYear:          year,
			FileCount:           fileCount,
			DetectedComicVineID: cvID,
		})
	}

	sort.Slice(discovered, func(i, j int) bool {
		return strings.ToLower(discovered[i].FolderName) < strings.ToLower(discovered[j].FolderName)
	})

	return discovered, nil
}

func parseFolderTitleAndYear(folderName string) (string, int) {
	m := reTrailingYear.FindStringSubmatch(folderName)
	if len(m) >= 2 {
		year, _ := strconv.Atoi(m[1])
		title := strings.TrimSpace(reTrailingYear.ReplaceAllString(folderName, ""))
		return title, year
	}
	return strings.TrimSpace(folderName), 0
}

func countBookFiles(dir string) int {
	count := 0
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(d.Name())) {
		case ".cbz", ".cbr", ".pdf", ".epub":
			count++
		}
		return nil
	})
	return count
}

func readMylarCVInfo(dir string) string {
	p := filepath.Join(dir, "cvinfo")
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return ""
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, 64*1024))
	if err != nil {
		return ""
	}
	if m := reCVInfoID.FindStringSubmatch(string(data)); len(m) >= 2 {
		return m[1]
	}
	return ""
}
