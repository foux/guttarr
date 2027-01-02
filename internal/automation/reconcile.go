package automation

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"github.com/guttarr/guttarr/internal/indexer"
)

type downloadingIssueRow struct {
	id        string
	seriesID  string
	number    string
	normNum   string
	issueType string
	monitored bool
	updatedAt time.Time
	hasFile   bool
}

type reconcileHistoryRow struct {
	id           string
	seriesID     string
	issueID      string
	releaseTitle string
	status       string
	createdAt    time.Time
	parsed       indexer.ParsedRelease
}

type preparedQueueItem struct {
	item     EnrichedQueueItem
	seriesID string
	parsed   indexer.ParsedRelease
}

func (s *Service) resetDownloadingIssue(ctx context.Context, issueID string, now time.Time) {
	_, _ = s.db.ExecContext(ctx, `
		UPDATE issues
		SET status = CASE WHEN monitored = 1 THEN 'wanted' ELSE 'unmonitored' END,
		    updated_at = ?
		WHERE id = ? AND status = 'downloading'`,
		now, issueID,
	)
}

// reconcileDownloadingIssues clears stale 'downloading' statuses on issues that are no longer
// backed by an active or pending download in any enabled download client.
// It only runs when at least one enabled client was queried and every enabled client responded cleanly,
// preventing false resets during transient client outages.
func (s *Service) reconcileDownloadingIssues(ctx context.Context, items []EnrichedQueueItem, allClientsHealthy bool, queriedClients int) {
	if !allClientsHealthy || queriedClients == 0 {
		return
	}

	// 1. Load all issues currently marked 'downloading' (close rows before issuing further queries).
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.id, i.series_id, i.number, i.issue_type, i.monitored, i.updated_at,
		       EXISTS(SELECT 1 FROM book_files bf WHERE bf.issue_id = i.id) AS has_file
		FROM issues i
		WHERE i.status = 'downloading'`)
	if err != nil {
		return
	}
	var downloading []downloadingIssueRow
	for rows.Next() {
		var r downloadingIssueRow
		var mon, hf int
		if scanErr := rows.Scan(&r.id, &r.seriesID, &r.number, &r.issueType, &mon, &r.updatedAt, &hf); scanErr == nil {
			r.normNum = normalizeIssueKey(r.number)
			r.monitored = mon == 1
			r.hasFile = hf == 1
			downloading = append(downloading, r)
		}
	}
	_ = rows.Close()

	if len(downloading) == 0 {
		return
	}

	now := time.Now().UTC()

	// Fast-fix any downloading issue that already has a file on disk.
	pending := make([]downloadingIssueRow, 0, len(downloading))
	for _, iss := range downloading {
		if iss.hasFile {
			_, _ = s.db.ExecContext(ctx, "UPDATE issues SET status = 'downloaded', updated_at = ? WHERE id = ?", now, iss.id)
			continue
		}
		pending = append(pending, iss)
	}
	if len(pending) == 0 {
		return
	}

	// 2. Load recent download_history rows (grabbed + imported + failed) for grace window & title matching.
	hRows, err := s.db.QueryContext(ctx, `
		SELECT id, COALESCE(series_id, ''), COALESCE(issue_id, ''), release_title, status, created_at
		FROM download_history
		WHERE status IN ('grabbed', 'imported', 'failed')
		ORDER BY created_at DESC
		LIMIT 200`)
	if err != nil {
		return
	}
	var history []reconcileHistoryRow
	for hRows.Next() {
		var h reconcileHistoryRow
		if scanErr := hRows.Scan(&h.id, &h.seriesID, &h.issueID, &h.releaseTitle, &h.status, &h.createdAt); scanErr == nil {
			h.parsed = indexer.ParseReleaseTitle(reTrailingExt.ReplaceAllString(strings.TrimSpace(h.releaseTitle), ""))
			history = append(history, h)
		}
	}
	_ = hRows.Close()

	// 3. Partition live queue items into non-imported active items, already-imported (seeding),
	//    and terminally failed direct downloads (which no longer actively cover downloading issues).
	var activeQueue, importedQueue, failedDirectQueue []preparedQueueItem
	if len(items) > 0 {
		seriesList := s.loadAllSeriesForMatch(ctx)
		for _, q := range items {
			sid := matchSeriesInText(seriesList, q.Title)
			if sid == "" && q.LocalPath != "" {
				sid = matchSeriesInText(seriesList, filepath.Base(q.LocalPath))
			}
			cleanTitle := reTrailingExt.ReplaceAllString(strings.TrimSpace(q.Title), "")
			pq := preparedQueueItem{
				item:     q,
				seriesID: sid,
				parsed:   indexer.ParseReleaseTitle(cleanTitle),
			}
			if q.ImportState == "imported" {
				importedQueue = append(importedQueue, pq)
			} else if q.ClientType == "direct" && q.Status == "error" {
				failedDirectQueue = append(failedDirectQueue, pq)
			} else {
				activeQueue = append(activeQueue, pq)
			}
		}
	}

	// Lazy cache of series issues for fallback title matching on unparsed torrent names.
	issuesBySeries := make(map[string][]issueCandidateRow)
	getSeriesIssues := func(seriesID string) []issueCandidateRow {
		if list, ok := issuesBySeries[seriesID]; ok {
			return list
		}
		list := s.loadSeriesIssuesForMatch(ctx, seriesID)
		issuesBySeries[seriesID] = list
		return list
	}

	s.watcher.mu.Lock()
	grace := s.watcher.cfg.GraceWindow
	s.watcher.mu.Unlock()
	if grace <= 0 {
		grace = defaultWatcherConfig().GraceWindow
	}

	// 4. Evaluate each downloading issue.
	for _, iss := range pending {
		// If any active/pending/stalled/unimported queue item covers this issue, keep it downloading.
		coveredActive := false
		for _, pq := range activeQueue {
			if queueItemCoversIssue(pq, iss, history, "grabbed", getSeriesIssues) {
				coveredActive = true
				break
			}
		}
		if coveredActive {
			continue
		}

		// If the download covering this issue is already marked imported (either still seeding in the queue
		// as ImportState=="imported" or recorded as imported in download_history after this grab),
		// clear the stale downloading status immediately without waiting for the post-grab grace window.
		alreadyImported := false
		for _, pq := range importedQueue {
			if queueItemCoversIssue(pq, iss, history, "", getSeriesIssues) {
				alreadyImported = true
				break
			}
		}
		if !alreadyImported {
			for _, h := range history {
				if h.status == "imported" && historyRowCoversIssue(h, iss) && !h.createdAt.Before(iss.updatedAt.Add(-5*time.Second)) {
					alreadyImported = true
					break
				}
			}
		}

		hasNewerActiveGrab := false
		for _, h := range history {
			if h.status == "grabbed" && historyRowCoversIssue(h, iss) && !h.createdAt.Before(iss.updatedAt.Add(-5*time.Second)) {
				hasNewerActiveGrab = true
				break
			}
		}

		terminallyFailedDirect := false
		if !hasNewerActiveGrab {
			for _, pq := range failedDirectQueue {
				if pq.item.AddedAt != nil && pq.item.AddedAt.Before(iss.updatedAt.Add(-5*time.Second)) {
					continue
				}
				if queueItemCoversIssue(pq, iss, history, "", getSeriesIssues) {
					terminallyFailedDirect = true
					break
				}
			}
		}

		if !alreadyImported && !terminallyFailedDirect {
			// Respect post-grab grace window so freshly grabbed downloads not yet visible in the client aren't cleared.
			if now.Sub(iss.updatedAt) < grace {
				continue
			}
			inHistoryGrace := false
			for _, h := range history {
				if h.status == "grabbed" && historyRowCoversIssue(h, iss) && now.Sub(h.createdAt) < grace {
					inHistoryGrace = true
					break
				}
			}
			if inHistoryGrace {
				continue
			}
		}

		nextStatus := "unmonitored"
		if iss.monitored {
			nextStatus = "wanted"
		}
		s.resetDownloadingIssue(ctx, iss.id, now)
		slog.Info("reconciled stale downloading issue",
			"issue_id", iss.id,
			"series_id", iss.seriesID,
			"number", iss.number,
			"next_status", nextStatus,
			"already_imported", alreadyImported,
		)
	}
}

func historyRowCoversIssue(h reconcileHistoryRow, iss downloadingIssueRow) bool {
	if h.issueID != "" {
		return h.issueID == iss.id
	}
	if h.seriesID == "" || h.seriesID != iss.seriesID {
		return false
	}
	if h.parsed.IsPack && h.parsed.PackEnd > h.parsed.PackStart {
		if h.parsed.CoversIssue(iss.number) {
			return true
		}
		return iss.issueType == "omnibus" && h.parsed.IssueType == "omnibus"
	}
	return true
}

func queueItemCoversIssue(
	pq preparedQueueItem,
	iss downloadingIssueRow,
	history []reconcileHistoryRow,
	historyStatusFilter string,
	getSeriesIssues func(seriesID string) []issueCandidateRow,
) bool {
	// 1. Check download_history entries covering this issue whose release_title matches the queue item title.
	// If the queue item's normalized title exactly matches one or more history rows (without a parsed
	// structural conflict), trust only those exact-title rows rather than letting a fuzzy overlap bind
	// this download to a sibling issue.
	hasExactHistoryTitle := false
	for _, h := range history {
		if !releaseTitlesExactMatch(h.releaseTitle, pq.item.Title) {
			continue
		}
		if historyStatusFilter != "" && h.status != historyStatusFilter {
			// A status-excluded exact-title row for another issue still proves this download
			// belongs to that sibling, so keep blocking fuzzy matches. Ignore excluded rows
			// for the same issue so an older 'imported' entry does not hide a newer fuzzy grab.
			if !historyRowCoversIssue(h, iss) {
				hasExactHistoryTitle = true
			}
			continue
		}
		hasExactHistoryTitle = true
		if historyRowCoversIssue(h, iss) {
			return true
		}
	}
	if !hasExactHistoryTitle {
		for _, h := range history {
			if historyStatusFilter != "" && h.status != historyStatusFilter {
				continue
			}
			if historyRowCoversIssue(h, iss) && titlesOverlap(h.releaseTitle, pq.item.Title) {
				return true
			}
		}
	}

	// 2. Direct series + issue/pack match on the queue item's own title (handles renamed scene/tracker torrents).
	if pq.seriesID != iss.seriesID {
		return false
	}
	if pq.parsed.IsPack {
		if pq.parsed.PackEnd > pq.parsed.PackStart {
			if pq.parsed.CoversIssue(iss.number) {
				return true
			}
			return iss.issueType == "omnibus" && pq.parsed.IssueType == "omnibus"
		}
		// Unbounded pack/omnibus (e.g. "Integrale") for this series.
		return true
	}
	if pq.parsed.IssueNumber != "" {
		return normalizeIssueKey(pq.parsed.IssueNumber) == iss.normNum
	}

	// 3. Fallback: try filename-vs-issue matching (standalone numbers, non-generic album titles).
	matchedID, _ := matchFileAgainstIssues(pq.item.Title, getSeriesIssues(iss.seriesID))
	if matchedID != "" {
		return matchedID == iss.id
	}

	// Ambiguously named active download matching this series with no conflicting issue number:
	// conservatively treat as covering the series's downloading issue.
	return true
}
