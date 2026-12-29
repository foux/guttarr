package automation

import (
	"context"
	"sort"
	"strings"
	"time"
)

// WantedIssue represents a single monitored issue that has no file on disk yet.
type WantedIssue struct {
	IssueID        string  `json:"issue_id"`
	SeriesID       string  `json:"series_id"`
	SeriesTitle    string  `json:"series_title"`
	MediaType      string  `json:"media_type"`
	RootFolderID   string  `json:"root_folder_id"`
	RootFolderName string  `json:"root_folder_name"`
	IssueNumber    string  `json:"issue_number"`
	SortOrder      float64 `json:"sort_order"`
	IssueTitle     string  `json:"issue_title"`
	IssueType      string  `json:"issue_type"`
	ReleaseDate    string  `json:"release_date"`
	Status         string  `json:"status"`
	Upcoming       bool    `json:"upcoming"`
}

// WantedCounts summarizes monitored missing issue totals across release states.
type WantedCounts struct {
	Released    int `json:"released"`
	Upcoming    int `json:"upcoming"`
	Total       int `json:"total"`
	SeriesCount int `json:"series_count"`
}

// WantedFilter controls filtering and sorting of GET /api/v1/wanted.
type WantedFilter struct {
	ReleaseFilter string // released | upcoming | all (default: released)
	RootFolderID  string
	MediaType     string
	IssueType     string
	Search        string
	Sort          string // release_date_desc | release_date_asc | series_asc
}

// WantedListResult is returned by ListWanted.
type WantedListResult struct {
	Items  []WantedIssue `json:"items"`
	Counts WantedCounts  `json:"counts"`
}

// ListWanted returns monitored issues missing from disk across all monitored series.
func (s *Service) ListWanted(ctx context.Context, filter WantedFilter) (*WantedListResult, error) {
	today := time.Now().UTC().Format("2006-01-02")

	rows, err := s.db.QueryContext(ctx, `
		SELECT i.id, i.series_id, COALESCE(NULLIF(s.custom_title, ''), s.title), s.media_type, s.root_folder_id, COALESCE(rf.name, ''),
		       i.number, i.sort_order, i.title, i.issue_type, COALESCE(i.release_date, ''), i.status
		FROM issues i
		JOIN series s ON s.id = i.series_id
		LEFT JOIN root_folders rf ON rf.id = s.root_folder_id
		WHERE s.monitored = 1
		  AND i.monitored = 1
		  AND NOT EXISTS (SELECT 1 FROM book_files bf WHERE bf.issue_id = i.id)`)
	if err != nil {
		return nil, err
	}

	var all []WantedIssue
	for rows.Next() {
		var w WantedIssue
		if err := rows.Scan(
			&w.IssueID, &w.SeriesID, &w.SeriesTitle, &w.MediaType, &w.RootFolderID, &w.RootFolderName,
			&w.IssueNumber, &w.SortOrder, &w.IssueTitle, &w.IssueType, &w.ReleaseDate, &w.Status,
		); err != nil {
			_ = rows.Close()
			return nil, err
		}
		w.Upcoming = w.ReleaseDate != "" && w.ReleaseDate > today
		all = append(all, w)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	_ = rows.Close()

	counts := WantedCounts{Total: len(all)}
	for _, w := range all {
		if w.Upcoming {
			counts.Upcoming++
		} else {
			counts.Released++
		}
	}

	releaseFilter := strings.ToLower(strings.TrimSpace(filter.ReleaseFilter))
	if releaseFilter == "" {
		releaseFilter = "released"
	}
	rfFilter := strings.TrimSpace(filter.RootFolderID)
	mediaFilter := strings.ToLower(strings.TrimSpace(filter.MediaType))
	typeFilter := strings.ToLower(strings.TrimSpace(filter.IssueType))
	searchQ := strings.ToLower(strings.TrimSpace(filter.Search))

	filtered := make([]WantedIssue, 0, len(all))
	seriesSeen := make(map[string]struct{})
	for _, w := range all {
		switch releaseFilter {
		case "released":
			if w.Upcoming {
				continue
			}
		case "upcoming":
			if !w.Upcoming {
				continue
			}
		case "all":
		}
		if rfFilter != "" && rfFilter != "all" && w.RootFolderID != rfFilter {
			continue
		}
		if mediaFilter != "" && mediaFilter != "all" && strings.ToLower(w.MediaType) != mediaFilter {
			continue
		}
		if typeFilter != "" && typeFilter != "all" {
			if typeFilter == "volume" {
				if w.IssueType != "volume" && w.IssueType != "issue" && w.IssueType != "oneshot" {
					continue
				}
			} else if strings.ToLower(w.IssueType) != typeFilter {
				continue
			}
		}
		if searchQ != "" {
			if !strings.Contains(strings.ToLower(w.SeriesTitle), searchQ) &&
				!strings.Contains(strings.ToLower(w.IssueTitle), searchQ) &&
				!strings.Contains(strings.ToLower(w.IssueNumber), searchQ) {
				continue
			}
		}
		filtered = append(filtered, w)
		seriesSeen[w.SeriesID] = struct{}{}
	}
	counts.SeriesCount = len(seriesSeen)

	sortMode := strings.ToLower(strings.TrimSpace(filter.Sort))
	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		switch sortMode {
		case "series_asc":
			sa, sb := strings.ToLower(a.SeriesTitle), strings.ToLower(b.SeriesTitle)
			if sa != sb {
				return sa < sb
			}
			return a.SortOrder < b.SortOrder
		case "release_date_asc":
			da, db := a.ReleaseDate, b.ReleaseDate
			if da == "" && db != "" {
				return false
			}
			if da != "" && db == "" {
				return true
			}
			if da != db {
				return da < db
			}
			return strings.ToLower(a.SeriesTitle) < strings.ToLower(b.SeriesTitle)
		default: // release_date_desc
			da, db := a.ReleaseDate, b.ReleaseDate
			if da != db {
				return da > db
			}
			sa, sb := strings.ToLower(a.SeriesTitle), strings.ToLower(b.SeriesTitle)
			if sa != sb {
				return sa < sb
			}
			return a.SortOrder > b.SortOrder
		}
	})

	return &WantedListResult{
		Items:  filtered,
		Counts: counts,
	}, nil
}
