package files

import (
	"context"
	"database/sql"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// CBLReadingList models the ComicBookLover (.cbl) XML format.
type CBLReadingList struct {
	XMLName xml.Name `xml:"ReadingList"`
	Name    string   `xml:"Name"`
	Books   struct {
		Books []CBLBook `xml:"Book"`
	} `xml:"Books"`
}

// CBLBook represents a single entry inside a .cbl reading list.
type CBLBook struct {
	Series string `xml:"Series,attr"`
	Number string `xml:"Number,attr"`
	Volume string `xml:"Volume,attr,omitempty"`
	Year   int    `xml:"Year,attr,omitempty"`
}

// ReadingListSummary represents a stored reading list with ownership counts.
type ReadingListSummary struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	TotalCount  int       `json:"total_count"`
	OwnedCount  int       `json:"owned_count"`
	CreatedAt   time.Time `json:"created_at"`
}

// ReadingListEntry represents one ordered entry in a reading list.
type ReadingListEntry struct {
	ID              string `json:"id"`
	Position        int    `json:"position"`
	SeriesName      string `json:"series_name"`
	IssueNumber     string `json:"issue_number"`
	Volume          string `json:"volume"`
	Year            int    `json:"year"`
	MatchedSeriesID string `json:"matched_series_id,omitempty"`
	MatchedIssueID  string `json:"matched_issue_id,omitempty"`
	Status          string `json:"status"` // "owned", "wanted", "unmatched"
}

// ReadingListDetail includes all ordered entries of a reading list.
type ReadingListDetail struct {
	ReadingListSummary
	Entries []ReadingListEntry `json:"entries"`
}

// ParseCBL decodes a ComicBookLover .cbl XML document.
func ParseCBL(data []byte) (*CBLReadingList, error) {
	var list CBLReadingList
	if err := xml.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("parse cbl xml: %w", err)
	}
	list.Name = strings.TrimSpace(list.Name)
	if list.Name == "" {
		list.Name = "Imported Reading List"
	}
	return &list, nil
}

// MarshalCBL encodes a reading list into standard ComicBookLover .cbl XML.
func MarshalCBL(detail *ReadingListDetail) ([]byte, error) {
	cbl := CBLReadingList{Name: detail.Name}
	for _, e := range detail.Entries {
		cbl.Books.Books = append(cbl.Books.Books, CBLBook{
			Series: e.SeriesName,
			Number: e.IssueNumber,
			Volume: e.Volume,
			Year:   e.Year,
		})
	}
	body, err := xml.MarshalIndent(cbl, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xml.Header), body...), nil
}

// ImportCBL parses a .cbl XML document, matches entries to the local library, and stores it.
func (s *Service) ImportCBL(ctx context.Context, rawXML []byte, description string) (*ReadingListDetail, error) {
	parsed, err := ParseCBL(rawXML)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	listID := uuid.NewString()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO reading_lists (id, name, description, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?)`, listID, parsed.Name, strings.TrimSpace(description), now, now)
	if err != nil {
		return nil, fmt.Errorf("insert reading list: %w", err)
	}

	for idx, b := range parsed.Books.Books {
		seriesID, issueID := s.matchCBLEntry(ctx, tx, b.Series, b.Number)
		var sArg, iArg any
		if seriesID != "" {
			sArg = seriesID
		}
		if issueID != "" {
			iArg = issueID
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO reading_list_entries (
				id, reading_list_id, position, series_name, issue_number, volume, year, matched_series_id, matched_issue_id
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			uuid.NewString(), listID, idx+1, strings.TrimSpace(b.Series), strings.TrimSpace(b.Number),
			strings.TrimSpace(b.Volume), b.Year, sArg, iArg,
		)
		if err != nil {
			return nil, fmt.Errorf("insert cbl entry %d: %w", idx+1, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}

	return s.GetReadingList(ctx, listID)
}

func (s *Service) matchCBLEntry(ctx context.Context, tx *sql.Tx, seriesName, issueNum string) (seriesID, issueID string) {
	err := tx.QueryRowContext(ctx, `
		SELECT id FROM series WHERE LOWER(title) = LOWER(?) LIMIT 1`, strings.TrimSpace(seriesName),
	).Scan(&seriesID)
	if err != nil || seriesID == "" {
		return "", ""
	}
	normNum := strings.TrimLeft(strings.TrimSpace(issueNum), "#0")
	if normNum == "" {
		normNum = "0"
	}
	_ = tx.QueryRowContext(ctx, `
		SELECT id FROM issues
		WHERE series_id = ? AND (LOWER(number) = LOWER(?) OR LOWER(LTRIM(number, '0')) = LOWER(?))
		LIMIT 1`, seriesID, strings.TrimSpace(issueNum), normNum,
	).Scan(&issueID)
	return seriesID, issueID
}

// ListReadingLists returns all reading lists with ownership counts.
func (s *Service) ListReadingLists(ctx context.Context) ([]ReadingListSummary, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT rl.id, rl.name, rl.description, rl.created_at,
		       (SELECT COUNT(*) FROM reading_list_entries e WHERE e.reading_list_id = rl.id) AS total_count,
		       (SELECT COUNT(*) FROM reading_list_entries e JOIN issues i ON i.id = e.matched_issue_id
		        WHERE e.reading_list_id = rl.id AND i.status = 'downloaded') AS owned_count
		FROM reading_lists rl
		ORDER BY rl.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	lists := make([]ReadingListSummary, 0)
	for rows.Next() {
		var item ReadingListSummary
		if err := rows.Scan(&item.ID, &item.Name, &item.Description, &item.CreatedAt, &item.TotalCount, &item.OwnedCount); err != nil {
			return nil, err
		}
		lists = append(lists, item)
	}
	return lists, rows.Err()
}

// GetReadingList loads a reading list and all ordered entries with live ownership status.
func (s *Service) GetReadingList(ctx context.Context, id string) (*ReadingListDetail, error) {
	var detail ReadingListDetail
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, description, created_at FROM reading_lists WHERE id = ?`, id,
	).Scan(&detail.ID, &detail.Name, &detail.Description, &detail.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT e.id, e.position, e.series_name, e.issue_number, e.volume, e.year,
		       COALESCE(e.matched_series_id, ''), COALESCE(e.matched_issue_id, ''),
		       COALESCE(i.status, '')
		FROM reading_list_entries e
		LEFT JOIN issues i ON i.id = e.matched_issue_id
		WHERE e.reading_list_id = ?
		ORDER BY e.position ASC`, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	detail.Entries = make([]ReadingListEntry, 0)
	for rows.Next() {
		var entry ReadingListEntry
		var issueStatus string
		if err := rows.Scan(
			&entry.ID, &entry.Position, &entry.SeriesName, &entry.IssueNumber, &entry.Volume, &entry.Year,
			&entry.MatchedSeriesID, &entry.MatchedIssueID, &issueStatus,
		); err != nil {
			return nil, err
		}
		switch {
		case issueStatus == "downloaded":
			entry.Status = "owned"
			detail.OwnedCount++
		case entry.MatchedIssueID != "":
			entry.Status = "wanted"
		default:
			entry.Status = "unmatched"
		}
		detail.TotalCount++
		detail.Entries = append(detail.Entries, entry)
	}
	return &detail, rows.Err()
}

// DeleteReadingList deletes a reading list by ID.
func (s *Service) DeleteReadingList(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM reading_lists WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
