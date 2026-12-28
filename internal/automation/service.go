package automation

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/foux/guttarr/internal/downloader"
	"github.com/foux/guttarr/internal/files"
	"github.com/foux/guttarr/internal/indexer"
	"github.com/foux/guttarr/internal/library"
	"github.com/foux/guttarr/internal/notify"
	"github.com/google/uuid"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// CalendarItem represents a single issue release on the calendar.
type CalendarItem struct {
	IssueID     string `json:"issue_id"`
	SeriesID    string `json:"series_id"`
	SeriesTitle string `json:"series_title"`
	IssueNumber string `json:"issue_number"`
	IssueTitle  string `json:"issue_title"`
	ReleaseDate string `json:"release_date"`
	Status      string `json:"status"`
	Monitored   bool   `json:"monitored"`
	HasFile     bool   `json:"has_file"`
}

// ScheduledTask represents a configurable background job.
type ScheduledTask struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	Description     string     `json:"description"`
	Enabled         bool       `json:"enabled"`
	IntervalMinutes int        `json:"interval_minutes"`
	LastRunAt       *time.Time `json:"last_run_at,omitempty"`
	LastStatus      string     `json:"last_status"`
	LastMessage     string     `json:"last_message"`
}

// RemotePathMapping translates a download client's path into Guttarr's container path.
type RemotePathMapping struct {
	ID         string    `json:"id"`
	ClientID   string    `json:"client_id"`
	ClientName string    `json:"client_name"`
	RemotePath string    `json:"remote_path"`
	LocalPath  string    `json:"local_path"`
	CreatedAt  time.Time `json:"created_at"`
}

// Service coordinates the release calendar, scheduled background tasks, auto-import, and path mappings.
type Service struct {
	db          *sql.DB
	library     *library.Service
	files       *files.Service
	indexers    *indexer.Service
	downloaders *downloader.Service
	notifier    *notify.Service

	mu      sync.Mutex
	running map[string]bool
}

// NewService creates a new automation service.
func NewService(
	db *sql.DB,
	lib *library.Service,
	fileSvc *files.Service,
	idxSvc *indexer.Service,
	dlSvc *downloader.Service,
	notSvc *notify.Service,
) *Service {
	return &Service{
		db:          db,
		library:     lib,
		files:       fileSvc,
		indexers:    idxSvc,
		downloaders: dlSvc,
		notifier:    notSvc,
		running:     make(map[string]bool),
	}
}

// Start runs the background scheduler loop until ctx is canceled.
func (s *Service) Start(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.tickDueTasks(ctx)
		}
	}
}

func (s *Service) tickDueTasks(ctx context.Context) {
	tasks, err := s.ListTasks(ctx)
	if err != nil {
		return
	}
	now := time.Now().UTC()
	for _, t := range tasks {
		if !t.Enabled || t.IntervalMinutes <= 0 {
			continue
		}
		if t.LastRunAt != nil && now.Sub(*t.LastRunAt) < time.Duration(t.IntervalMinutes)*time.Minute {
			continue
		}
		go func(taskID string) {
			if _, err := s.RunTaskNow(ctx, taskID); err != nil {
				slog.Warn("scheduled task failed", "task", taskID, "error", err)
			}
		}(t.ID)
	}
}

// ListCalendar returns issues with release dates between startDate and endDate (YYYY-MM-DD inclusive).
func (s *Service) ListCalendar(ctx context.Context, startDate, endDate string) ([]CalendarItem, error) {
	if startDate == "" {
		now := time.Now().UTC()
		startDate = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC).Format("2006-01-02")
	}
	if endDate == "" {
		t, err := time.Parse("2006-01-02", startDate)
		if err != nil {
			t = time.Now().UTC()
		}
		endDate = t.AddDate(0, 1, 0).Format("2006-01-02")
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT i.id, i.series_id, s.title, i.number, i.title, i.release_date, i.status, i.monitored,
		       EXISTS(SELECT 1 FROM book_files bf WHERE bf.issue_id = i.id) AS has_file
		FROM issues i
		JOIN series s ON s.id = i.series_id
		WHERE i.release_date != ''
		  AND i.release_date >= ?
		  AND i.release_date <= ?
		ORDER BY i.release_date ASC, s.sort_title ASC, i.sort_order ASC`,
		startDate, endDate,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]CalendarItem, 0)
	for rows.Next() {
		var item CalendarItem
		var mon, hasFile int
		if err := rows.Scan(
			&item.IssueID, &item.SeriesID, &item.SeriesTitle, &item.IssueNumber, &item.IssueTitle,
			&item.ReleaseDate, &item.Status, &mon, &hasFile,
		); err != nil {
			return nil, err
		}
		item.Monitored = mon == 1
		item.HasFile = hasFile == 1
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListTasks returns all scheduled tasks.
func (s *Service) ListTasks(ctx context.Context) ([]ScheduledTask, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, description, enabled, interval_minutes, last_run_at, last_status, last_message
		FROM scheduled_tasks ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]ScheduledTask, 0)
	for rows.Next() {
		var t ScheduledTask
		var enabled int
		var lastRun sql.NullTime
		if err := rows.Scan(&t.ID, &t.Name, &t.Description, &enabled, &t.IntervalMinutes, &lastRun, &t.LastStatus, &t.LastMessage); err != nil {
			return nil, err
		}
		t.Enabled = enabled == 1
		if lastRun.Valid {
			tm := lastRun.Time
			t.LastRunAt = &tm
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// UpdateTask updates enabled flag and interval for a scheduled task.
func (s *Service) UpdateTask(ctx context.Context, id string, enabled bool, intervalMinutes int) (*ScheduledTask, error) {
	if intervalMinutes < 1 {
		return nil, errors.New("interval_minutes must be at least 1")
	}
	en := 0
	if enabled {
		en = 1
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE scheduled_tasks SET enabled = ?, interval_minutes = ? WHERE id = ?`,
		en, intervalMinutes, id,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, sql.ErrNoRows
	}
	return s.getTask(ctx, id)
}

func (s *Service) getTask(ctx context.Context, id string) (*ScheduledTask, error) {
	var t ScheduledTask
	var enabled int
	var lastRun sql.NullTime
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, description, enabled, interval_minutes, last_run_at, last_status, last_message
		FROM scheduled_tasks WHERE id = ?`, id).
		Scan(&t.ID, &t.Name, &t.Description, &enabled, &t.IntervalMinutes, &lastRun, &t.LastStatus, &t.LastMessage)
	if err != nil {
		return nil, err
	}
	t.Enabled = enabled == 1
	if lastRun.Valid {
		tm := lastRun.Time
		t.LastRunAt = &tm
	}
	return &t, nil
}

// RunTaskNow executes a scheduled task immediately and records its outcome.
func (s *Service) RunTaskNow(ctx context.Context, id string) (*ScheduledTask, error) {
	s.mu.Lock()
	if s.running[id] {
		s.mu.Unlock()
		return nil, fmt.Errorf("task %s is already running", id)
	}
	s.running[id] = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.running, id)
		s.mu.Unlock()
	}()

	_, _ = s.db.ExecContext(ctx, "UPDATE scheduled_tasks SET last_status = 'running', last_message = 'Running…' WHERE id = ?", id)

	var msg string
	var runErr error
	switch id {
	case "import_completed":
		msg, runErr = s.runImportCompleted(ctx)
	case "refresh_metadata":
		msg, runErr = s.runRefreshMetadata(ctx)
	case "search_wanted":
		msg, runErr = s.runSearchWanted(ctx)
	default:
		runErr = fmt.Errorf("unknown task: %s", id)
	}

	now := time.Now().UTC()
	status := "ok"
	if runErr != nil {
		status = "error"
		msg = runErr.Error()
		if s.notifier != nil {
			_ = s.notifier.Dispatch(ctx, notify.EventError, "Guttarr Task Failed: "+id, msg)
		}
	}
	_, _ = s.db.ExecContext(ctx, `
		UPDATE scheduled_tasks SET last_run_at = ?, last_status = ?, last_message = ? WHERE id = ?`,
		now, status, msg, id,
	)

	t, err := s.getTask(ctx, id)
	if err != nil {
		return nil, runErr
	}
	return t, runErr
}

// --- Remote Path Mappings ---

// ListMappings returns all configured remote path mappings.
func (s *Service) ListMappings(ctx context.Context) ([]RemotePathMapping, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT m.id, m.client_id, COALESCE(c.name, ''), m.remote_path, m.local_path, m.created_at
		FROM remote_path_mappings m
		LEFT JOIN download_clients c ON c.id = m.client_id
		ORDER BY m.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]RemotePathMapping, 0)
	for rows.Next() {
		var m RemotePathMapping
		if err := rows.Scan(&m.ID, &m.ClientID, &m.ClientName, &m.RemotePath, &m.LocalPath, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// CreateMapping stores a new remote path mapping.
func (s *Service) CreateMapping(ctx context.Context, clientID, remotePath, localPath string) (*RemotePathMapping, error) {
	clientID = strings.TrimSpace(clientID)
	remotePath = strings.TrimRight(strings.TrimSpace(remotePath), "/")
	localPath = strings.TrimRight(strings.TrimSpace(localPath), "/")
	if clientID == "" || remotePath == "" || localPath == "" {
		return nil, errors.New("client_id, remote_path and local_path are required")
	}

	id := uuid.NewString()
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO remote_path_mappings (id, client_id, remote_path, local_path, created_at)
		VALUES (?, ?, ?, ?, ?)`,
		id, clientID, remotePath, localPath, now,
	)
	if err != nil {
		return nil, err
	}
	return &RemotePathMapping{
		ID: id, ClientID: clientID, RemotePath: remotePath, LocalPath: localPath, CreatedAt: now,
	}, nil
}

// DeleteMapping removes a remote path mapping.
func (s *Service) DeleteMapping(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM remote_path_mappings WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// ResolveLocalPath translates a download client's reported path using the longest matching prefix.
func ResolveLocalPath(mappings []RemotePathMapping, clientID, remotePath string) string {
	bestLen := 0
	bestLocal := remotePath
	for _, m := range mappings {
		if m.ClientID != clientID {
			continue
		}
		prefix := strings.TrimRight(m.RemotePath, "/")
		if prefix == "" {
			continue
		}
		if remotePath == prefix || strings.HasPrefix(remotePath, prefix+"/") {
			if len(prefix) > bestLen {
				bestLen = len(prefix)
				rel := strings.TrimPrefix(remotePath, prefix)
				bestLocal = strings.TrimRight(m.LocalPath, "/") + rel
			}
		}
	}
	return bestLocal
}

// --- Task Implementations ---

func (s *Service) runImportCompleted(ctx context.Context) (string, error) {
	if s.downloaders == nil || s.files == nil {
		return "0 imported (services unavailable)", nil
	}
	queue, err := s.downloaders.ListQueue(ctx)
	if err != nil {
		return "", err
	}
	mappings, _ := s.ListMappings(ctx)
	settings, err := s.files.GetSettings(ctx)
	if err != nil {
		return "", err
	}

	imported := 0
	failed := 0
	var lastErr string
	for _, item := range queue {
		if item.Status != "completed" || strings.TrimSpace(item.SavePath) == "" {
			continue
		}

		// Skip if already imported in download_history.
		var already int
		_ = s.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM download_history WHERE release_title = ? AND status = 'imported'`,
			item.Title,
		).Scan(&already)
		if already > 0 {
			continue
		}

		localPath := ResolveLocalPath(mappings, item.ClientID, item.SavePath)
		comicFiles := collectComicFiles(localPath)
		if len(comicFiles) == 0 {
			continue
		}

		seriesID, issueID := s.matchDownloadTarget(ctx, item.Title)
		if seriesID == "" || issueID == "" {
			continue
		}

		// Skip if this issue already has a file in the library.
		var hasFile int
		_ = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE issue_id = ?", issueID).Scan(&hasFile)
		if hasFile > 0 {
			continue
		}

		if err := s.importSingleFile(ctx, settings, seriesID, issueID, comicFiles[0]); err != nil {
			slog.Warn("auto-import failed", "title", item.Title, "error", err)
			failed++
			lastErr = err.Error()
			continue
		}

		_, _ = s.db.ExecContext(ctx, `
			UPDATE download_history SET status = 'imported'
			WHERE (issue_id = ? OR release_title = ?) AND status = 'grabbed'`,
			issueID, item.Title,
		)
		imported++

		if s.notifier != nil {
			_ = s.notifier.Dispatch(ctx, notify.EventImport, "Imported Release", fmt.Sprintf("%s imported into library.", item.Title))
		}
	}

	if failed > 0 {
		return fmt.Sprintf("%d imported, %d failed (%s)", imported, failed, lastErr), nil
	}
	return fmt.Sprintf("%d imported", imported), nil
}

func (s *Service) matchDownloadTarget(ctx context.Context, releaseTitle string) (seriesID, issueID string) {
	normTitle := normalizeForMatch(releaseTitle)

	// 1. Match in download_history for grabbed releases (exact or normalized prefix/contains,
	// since torrent names often omit the indexer's release-group suffix like "-SHARIF").
	// Always close rows before issuing any subsequent query because SQLite uses MaxOpenConns(1).
	type histEntry struct{ seriesID, issueID, title string }
	var history []histEntry
	if hRows, err := s.db.QueryContext(ctx, `
		SELECT series_id, issue_id, release_title FROM download_history
		WHERE status = 'grabbed' AND series_id IS NOT NULL AND issue_id IS NOT NULL
		ORDER BY created_at DESC LIMIT 50`); err == nil {
		for hRows.Next() {
			var e histEntry
			if err := hRows.Scan(&e.seriesID, &e.issueID, &e.title); err == nil {
				history = append(history, e)
			}
		}
		_ = hRows.Close()
	}
	for _, e := range history {
		normHist := normalizeForMatch(e.title)
		if normHist != "" && normTitle != "" &&
			(normHist == normTitle || strings.Contains(normHist, normTitle) || strings.Contains(normTitle, normHist)) {
			return e.seriesID, e.issueID
		}
	}

	// 2. Fallback: parse issue number and match against normalized series title (handles dots, underscores, accents).
	parsed := indexer.ParseReleaseTitle(releaseTitle)
	if parsed.IssueNumber == "" {
		return "", ""
	}
	type seriesRow struct{ id, title string }
	var seriesList []seriesRow
	rows, err := s.db.QueryContext(ctx, "SELECT id, title FROM series")
	if err != nil {
		return "", ""
	}
	for rows.Next() {
		var sr seriesRow
		if err := rows.Scan(&sr.id, &sr.title); err == nil {
			seriesList = append(seriesList, sr)
		}
	}
	_ = rows.Close()

	for _, sr := range seriesList {
		normSeries := normalizeForMatch(sr.title)
		if normSeries != "" && strings.Contains(normTitle, normSeries) {
			var matchedIssue string
			if err := s.db.QueryRowContext(ctx, `
				SELECT id FROM issues WHERE series_id = ? AND number = ? LIMIT 1`,
				sr.id, parsed.IssueNumber,
			).Scan(&matchedIssue); err == nil && matchedIssue != "" {
				return sr.id, matchedIssue
			}
		}
	}
	return "", ""
}

func normalizeForMatch(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	folded, _, err := transform.String(t, s)
	if err != nil {
		folded = s
	}
	var b strings.Builder
	lastSpace := true
	for _, r := range strings.ToLower(folded) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func (s *Service) importSingleFile(ctx context.Context, settings *files.FileManagementSettings, seriesID, issueID, srcPath string) error {
	// Best-effort per-book metadata enrichment on auto-import before renaming & embedding ComicInfo.xml.
	if s.library != nil {
		var alreadyEnriched int
		_ = s.db.QueryRowContext(ctx,
			"SELECT CASE WHEN enriched_at IS NOT NULL THEN 1 ELSE 0 END FROM issues WHERE id = ?",
			issueID,
		).Scan(&alreadyEnriched)
		if alreadyEnriched == 0 {
			if _, enrichErr := s.library.RefreshIssue(ctx, issueID); enrichErr != nil {
				slog.Warn("auto-import issue enrichment skipped", "issue_id", issueID, "error", enrichErr)
			}
		}
	}

	var seriesTitle, publisher, rfPath, folderName string
	var startYear int
	err := s.db.QueryRowContext(ctx, `
		SELECT s.title, s.publisher, s.start_year, rf.path, s.folder_name
		FROM series s
		JOIN root_folders rf ON rf.id = s.root_folder_id
		WHERE s.id = ?`, seriesID).
		Scan(&seriesTitle, &publisher, &startYear, &rfPath, &folderName)
	if err != nil {
		return err
	}
	seriesPath := filepath.Join(rfPath, folderName)

	var issNum, issTitle, relDate, issueType string
	err = s.db.QueryRowContext(ctx, `
		SELECT number, title, release_date, issue_type FROM issues WHERE id = ?`, issueID).
		Scan(&issNum, &issTitle, &relDate, &issueType)
	if err != nil {
		return err
	}

	if err := os.MkdirAll(seriesPath, 0o755); err != nil {
		return err
	}

	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(srcPath)), ".")
	needConvert := (settings.AutoConvertMode == "cbr_to_cbz" && ext == "cbr") ||
		(settings.AutoConvertMode == "cbr_pdf_to_cbz" && (ext == "cbr" || ext == "pdf"))
	targetExt := ext
	if needConvert {
		targetExt = "cbz"
	}

	filename := files.FormatIssueFilename(
		settings.FileNamingTemplate,
		files.SeriesNamingInfo{Title: seriesTitle, StartYear: startYear, Publisher: publisher},
		files.IssueNamingInfo{Number: issNum, Title: issTitle, ReleaseDate: relDate, IssueType: issueType},
		targetExt,
	)
	dstPath := filepath.Join(seriesPath, filename)

	var isHardlink bool
	if needConvert {
		if err := files.ConvertToCBZ(ctx, srcPath, dstPath); err != nil {
			return err
		}
	} else {
		isHardlink, err = files.SafeImportFile(srcPath, dstPath, settings.UseHardlinks)
		if err != nil {
			return err
		}
	}

	var metaHash string
	var pageCount int
	if settings.EmbedComicInfo && targetExt == "cbz" && s.files != nil {
		if h, pc, err := s.files.BuildAndEmbedIssueComicInfo(ctx, seriesID, issueID, dstPath); err == nil {
			metaHash = h
			pageCount = pc
			isHardlink = false // EmbedComicInfoInCBZ breaks hardlinks safely on write
		}
	}

	st, err := os.Stat(dstPath)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	hlInt := 0
	if isHardlink {
		hlInt = 1
	}
	var syncedAt any
	if metaHash != "" {
		syncedAt = now
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, page_count, is_hardlinked, metadata_hash, comicinfo_synced_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(series_id, relative_path) DO UPDATE SET
			issue_id = excluded.issue_id,
			format = excluded.format,
			size_bytes = excluded.size_bytes,
			page_count = excluded.page_count,
			is_hardlinked = excluded.is_hardlinked,
			metadata_hash = excluded.metadata_hash,
			comicinfo_synced_at = excluded.comicinfo_synced_at`,
		uuid.NewString(), seriesID, issueID, filename, targetExt, st.Size(), pageCount, hlInt, metaHash, syncedAt, now,
	)
	if err != nil {
		return err
	}

	_, err = s.db.ExecContext(ctx, "UPDATE issues SET status = 'downloaded', updated_at = ? WHERE id = ?", now, issueID)
	return err
}

func (s *Service) runRefreshMetadata(ctx context.Context) (string, error) {
	if s.library == nil {
		return "0 series refreshed", nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, title FROM series WHERE monitored = 1")
	if err != nil {
		return "", err
	}
	type row struct{ id, title string }
	var list []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.title); err == nil {
			list = append(list, r)
		}
	}
	_ = rows.Close()

	refreshed := 0
	newIssues := 0
	for _, r := range list {
		var before int
		_ = s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM issues WHERE series_id = ?", r.id).Scan(&before)

		detail, err := s.library.RefreshSeries(ctx, r.id)
		if err != nil {
			slog.Warn("refresh series failed", "series", r.title, "error", err)
			continue
		}
		refreshed++
		if delta := len(detail.Issues) - before; delta > 0 {
			newIssues += delta
			if s.notifier != nil {
				_ = s.notifier.Dispatch(ctx, notify.EventNewIssue, "New Issue Discovered",
					fmt.Sprintf("%s: %d new issue(s) added from %s.", r.title, delta, detail.PrimaryMetadataProvider))
			}
		}
	}

	return fmt.Sprintf("%d series refreshed, %d new issues", refreshed, newIssues), nil
}

func (s *Service) runSearchWanted(ctx context.Context) (string, error) {
	if s.indexers == nil || s.downloaders == nil {
		return "0 grabbed", nil
	}
	today := time.Now().UTC().Format("2006-01-02")
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.id, i.series_id, s.title, i.number
		FROM issues i
		JOIN series s ON s.id = i.series_id
		WHERE s.monitored = 1
		  AND i.monitored = 1
		  AND i.status = 'wanted'
		  AND (i.release_date = '' OR i.release_date <= ?)
		ORDER BY i.release_date DESC
		LIMIT 20`, today)
	if err != nil {
		return "", err
	}
	type wanted struct{ issueID, seriesID, seriesTitle, number string }
	var items []wanted
	for rows.Next() {
		var w wanted
		if err := rows.Scan(&w.issueID, &w.seriesID, &w.seriesTitle, &w.number); err == nil {
			items = append(items, w)
		}
	}
	_ = rows.Close()

	grabbed := 0
	for _, w := range items {
		releases, err := s.indexers.SearchReleases(ctx, w.seriesTitle+" "+w.number, w.number)
		if err != nil || len(releases) == 0 {
			continue
		}
		var best *indexer.Release
		for i := range releases {
			if strings.EqualFold(releases[i].Parsed.IssueNumber, w.number) {
				best = &releases[i]
				break
			}
		}
		if best == nil {
			continue
		}
		clientName, err := s.downloaders.GrabRelease(ctx, downloader.GrabInput{
			SeriesID:    w.seriesID,
			IssueID:     w.issueID,
			Title:       best.Title,
			Indexer:     best.Indexer,
			Protocol:    best.Protocol,
			DownloadURL: best.DownloadURL,
		})
		if err != nil {
			continue
		}
		grabbed++
		if s.notifier != nil {
			_ = s.notifier.Dispatch(ctx, notify.EventGrab, "Grabbed Release",
				fmt.Sprintf("%s #%s sent to %s (%s).", w.seriesTitle, w.number, clientName, best.Title))
		}
	}
	return fmt.Sprintf("%d grabbed", grabbed), nil
}

func collectComicFiles(root string) []string {
	st, err := os.Stat(root)
	if err != nil {
		return nil
	}
	if !st.IsDir() {
		if isComicExt(root) {
			return []string{root}
		}
		return nil
	}
	var out []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if isComicExt(path) {
			out = append(out, path)
		}
		return nil
	})
	return out
}

func isComicExt(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".cbz", ".cbr", ".pdf":
		return true
	default:
		return false
	}
}
