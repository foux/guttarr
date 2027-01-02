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

	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/jobs"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/notify"
	"github.com/guttarr/guttarr/internal/redact"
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
	jobs        *jobs.Tracker

	mu                 sync.Mutex
	running            map[string]bool
	pendingPostImports map[string]pendingPostImportAction
	importGuard        *importGuard
	watcher            *queueWatcher
	beforeImportHook   func(ctx context.Context, seriesID, issueID, srcPath string)
}

// NewService creates a new automation service.
func NewService(
	db *sql.DB,
	lib *library.Service,
	fileSvc *files.Service,
	idxSvc *indexer.Service,
	dlSvc *downloader.Service,
	notSvc *notify.Service,
	tracker ...*jobs.Tracker,
) *Service {
	var jt *jobs.Tracker
	if len(tracker) > 0 {
		jt = tracker[0]
	}
	return &Service{
		db:          db,
		library:     lib,
		files:       fileSvc,
		indexers:    idxSvc,
		downloaders: dlSvc,
		notifier:    notSvc,
		jobs:               jt,
		running:            make(map[string]bool),
		pendingPostImports: make(map[string]pendingPostImportAction),
		importGuard:        newImportGuard(),
		watcher:            newQueueWatcher(),
	}
}

// Start runs the background scheduler loop and adaptive queue watcher until ctx is canceled.
func (s *Service) Start(ctx context.Context) {
	// Reset any task left in 'running' state after an abrupt shutdown.
	_, _ = s.db.ExecContext(ctx, `
		UPDATE scheduled_tasks
		SET last_status = 'idle', last_message = 'Interrupted by restart'
		WHERE last_status = 'running'`)
	if s.downloaders != nil {
		s.downloaders.SetDirectChangeHook(s.NotifyQueueChange)
		s.downloaders.StartDirectManager(ctx)
	}
	go s.StartQueueWatcher(ctx)
	go s.runRecycleBinCleanupLoop(ctx)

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

func (s *Service) runRecycleBinCleanupLoop(ctx context.Context) {
	if s.files == nil {
		return
	}
	runOnce := func() {
		res, err := s.files.CleanupExpiredRecycleBin(ctx, time.Now().UTC())
		if err != nil {
			slog.Warn("silent recycle bin cleanup failed", "error", err)
			return
		}
		if res != nil && res.RemovedFiles > 0 {
			slog.Info("cleaned expired files from recycle bin", "removed_files", res.RemovedFiles, "freed_bytes", res.FreedBytes)
		}
	}
	runOnce()

	ticker := time.NewTicker(24 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runOnce()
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
		if s.isTaskRunning(t.ID) {
			continue
		}
		go func(taskID string) {
			if _, err := s.RunTaskNow(ctx, taskID); err != nil {
				slog.Warn("scheduled task failed", "task", taskID, "error", err)
			}
		}(t.ID)
	}
}

func (s *Service) isTaskRunning(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.running[id]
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
		SELECT i.id, i.series_id, COALESCE(NULLIF(s.custom_title, ''), s.title), i.number, i.title, i.release_date, i.status, i.monitored,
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
		FROM scheduled_tasks
		ORDER BY CASE id
			WHEN 'rss_sync' THEN 0
			WHEN 'import_completed' THEN 1
			WHEN 'refresh_metadata' THEN 2
			WHEN 'search_wanted' THEN 3
			ELSE 4
		END, id ASC`)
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
	if id == "rss_sync" && intervalMinutes < 5 {
		return nil, errors.New("rss_sync interval_minutes must be at least 5")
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
	case "rss_sync":
		msg, runErr = s.runRSSSync(ctx)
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
		runErr = redact.Error(runErr)
		status = "error"
		msg = runErr.Error()
		if s.notifier != nil {
			var taskName string
			_ = s.db.QueryRowContext(ctx, "SELECT name FROM scheduled_tasks WHERE id = ?", id).Scan(&taskName)
			_ = s.notifier.DispatchEvent(ctx, notify.Event{
				Type:     notify.EventError,
				TaskID:   id,
				TaskName: taskName,
				ErrorMsg: msg,
			})
		}
	}
	dbCtx, cancelDB := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancelDB()

	_, _ = s.db.ExecContext(dbCtx, `
		UPDATE scheduled_tasks SET last_run_at = ?, last_status = ?, last_message = ? WHERE id = ?`,
		now, status, msg, id,
	)

	t, err := s.getTask(dbCtx, id)
	if id == "import_completed" {
		// Refresh and broadcast updated import states (e.g. pending_import -> imported) to SSE subscribers,
		// and run one follow-up pass if another download completed while this import was running.
		runCtx := s.watcher.context()
		if runCtx.Err() == nil {
			retrigger := s.consumePendingInstantImport()
			go func() {
				_, _ = s.pollQueue(runCtx, false)
				if retrigger {
					s.triggerInstantAutoImport()
				}
			}()
		}
	}
	if err != nil {
		return nil, errors.Join(runErr, err)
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

// ResolveDownloadPath resolves a download client's reported save_path into a local path using stored mappings.
func (s *Service) ResolveDownloadPath(ctx context.Context, clientID, remotePath string) string {
	mappings, _ := s.ListMappings(ctx)
	return ResolveLocalPath(mappings, clientID, remotePath)
}

// ResolveLocalPath translates a download client's reported path using the longest matching prefix,
// normalizing traversal segments and ensuring mapped paths stay confined under the mapping's LocalPath.
func ResolveLocalPath(mappings []RemotePathMapping, clientID, remotePath string) string {
	normalizedRemote := filepath.Clean(strings.ReplaceAll(strings.TrimSpace(remotePath), "\\", "/"))
	if normalizedRemote == "" || normalizedRemote == "." {
		return ""
	}
	bestLen := 0
	matched := false
	bestLocal := normalizedRemote
	for _, m := range mappings {
		if m.ClientID != clientID {
			continue
		}
		prefix := filepath.Clean(strings.ReplaceAll(strings.TrimSpace(m.RemotePath), "\\", "/"))
		localBase := filepath.Clean(strings.TrimSpace(m.LocalPath))
		if prefix == "" || prefix == "." || localBase == "" || localBase == "." {
			continue
		}
		if normalizedRemote == prefix || strings.HasPrefix(normalizedRemote, prefix+"/") {
			if len(prefix) > bestLen {
				bestLen = len(prefix)
				rel := strings.TrimPrefix(normalizedRemote, prefix)
				cand := filepath.Join(localBase, filepath.FromSlash(rel))
				if err := files.EnsurePathConfined(localBase, cand, true); err != nil {
					return ""
				}
				bestLocal = cand
				matched = true
			}
		}
	}
	if !matched {
		// Reject raw unmapped traversal attempts that escape via explicit ".." segments.
		for _, seg := range strings.FieldsFunc(remotePath, func(r rune) bool { return r == '/' || r == '\\' }) {
			if seg == ".." {
				return ""
			}
		}
	}
	return bestLocal
}

// --- Task Implementations ---

func (s *Service) runImportCompleted(ctx context.Context) (string, error) {
	return s.runImportCompletedV2(ctx)
}

func normalizeForMatch(s string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	folded, _, err := transform.String(t, s)
	if err != nil {
		folded = s
	}
	folded = strings.ToLower(folded)
	folded = strings.ReplaceAll(folded, "œ", "oe")
	folded = strings.ReplaceAll(folded, "æ", "ae")
	var b strings.Builder
	lastSpace := true
	for _, r := range folded {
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

func (s *Service) importSingleFile(ctx context.Context, settings *files.FileManagementSettings, seriesID, issueID, srcPath string) (string, error) {
	if hook := s.beforeImportHook; hook != nil {
		hook(ctx, seriesID, issueID, srcPath)
	}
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

	var seriesTitle, publisher, rfPath, folderName, rfNamingTemplate string
	var startYear int
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(NULLIF(s.custom_title, ''), s.title), s.publisher, s.start_year, rf.path, s.folder_name, rf.default_naming_template
		FROM series s
		JOIN root_folders rf ON rf.id = s.root_folder_id
		WHERE s.id = ?`, seriesID).
		Scan(&seriesTitle, &publisher, &startYear, &rfPath, &folderName, &rfNamingTemplate)
	if err != nil {
		return "", err
	}
	seriesPath := filepath.Join(rfPath, folderName)
	if err := files.EnsurePathConfined(rfPath, seriesPath, false); err != nil {
		return "", fmt.Errorf("series directory escapes root folder: %w", err)
	}

	var issNum, issTitle, relDate, issueType string
	err = s.db.QueryRowContext(ctx, `
		SELECT number, title, release_date, issue_type FROM issues WHERE id = ?`, issueID).
		Scan(&issNum, &issTitle, &relDate, &issueType)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(seriesPath, 0o755); err != nil {
		return "", err
	}

	detectedFmt := files.DetectArchiveFormat(srcPath)
	needConvert := (settings.AutoConvertMode == "cbr_to_cbz" && detectedFmt == "cbr") ||
		(settings.AutoConvertMode == "cbr_pdf_to_cbz" && (detectedFmt == "cbr" || detectedFmt == "pdf"))
	targetExt := detectedFmt
	if needConvert {
		targetExt = "cbz"
	}

	namingTpl := files.SelectIssueNamingTemplate(issueType, rfNamingTemplate, settings.FileNamingTemplate, settings.OneShotNamingTemplate)
	filename := files.FormatIssueFilename(
		namingTpl,
		files.SeriesNamingInfo{Title: seriesTitle, StartYear: startYear, Publisher: publisher},
		files.IssueNamingInfo{Number: issNum, Title: issTitle, ReleaseDate: relDate, IssueType: issueType},
		targetExt,
	)
	dstPath := filepath.Join(seriesPath, filename)
	if err := files.EnsurePathConfined(seriesPath, dstPath, false); err != nil {
		return "", fmt.Errorf("rendered destination path escapes series directory: %w", err)
	}
	relFilename := filepath.ToSlash(filename)
	var existingOwnerID string
	if ownerErr := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(issue_id, '') FROM book_files
		WHERE series_id = ? AND relative_path = ?`,
		seriesID, relFilename,
	).Scan(&existingOwnerID); ownerErr == nil && existingOwnerID != "" && existingOwnerID != issueID {
		return "", fmt.Errorf("destination file %s already belongs to another issue", relFilename)
	}

	var isHardlink bool
	if needConvert {
		if err := files.ConvertToCBZ(ctx, srcPath, dstPath); err != nil {
			return "", err
		}
	} else {
		isHardlink, err = files.SafeImportFile(srcPath, dstPath, settings.UseHardlinks)
		if err != nil {
			return "", err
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
		return "", err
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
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
		uuid.NewString(), seriesID, issueID, relFilename, targetExt, st.Size(), pageCount, hlInt, metaHash, syncedAt, now,
	)
	if err != nil {
		return "", err
	}

	if _, err = tx.ExecContext(ctx, "UPDATE issues SET status = 'downloaded', updated_at = ? WHERE id = ?", now, issueID); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return relFilename, nil
}

func (s *Service) runRefreshMetadata(ctx context.Context) (string, error) {
	if s.library == nil {
		return "0 series refreshed", nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id, COALESCE(NULLIF(custom_title, ''), title) FROM series WHERE monitored = 1")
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
	skippedDisabled := 0
	for _, r := range list {
		existingIDs := make(map[string]bool)
		snapshotOK := false
		if idRows, qErr := s.db.QueryContext(ctx, "SELECT id FROM issues WHERE series_id = ?", r.id); qErr == nil {
			scanFailed := false
			for idRows.Next() {
				var iid string
				if err := idRows.Scan(&iid); err != nil {
					scanFailed = true
					break
				}
				existingIDs[iid] = true
			}
			rowsErr := idRows.Err()
			_ = idRows.Close()
			snapshotOK = !scanFailed && rowsErr == nil
		}

		detail, err := s.library.RefreshSeries(ctx, r.id)
		if err != nil {
			if errors.Is(err, metadata.ErrProviderDisabled) {
				slog.Info("skipping series refresh because metadata provider is disabled", "series", r.title)
				skippedDisabled++
				continue
			}
			slog.Warn("refresh series failed", "series", r.title, "error", err)
			continue
		}
		refreshed++

		if !snapshotOK {
			slog.Warn("skipping new-issue diff because pre-refresh snapshot was incomplete", "series", r.title)
			continue
		}

		var added []notify.AddedIssueSummary
		for _, iss := range detail.Issues {
			if !existingIDs[iss.ID] {
				added = append(added, notify.AddedIssueSummary{
					Number:      iss.Number,
					IssueType:   iss.IssueType,
					Title:       iss.Title,
					ReleaseDate: iss.ReleaseDate,
					ExternalURL: iss.ExternalURL,
				})
			}
		}
		if len(added) > 0 {
			newIssues += len(added)
			if s.notifier != nil {
				_ = s.notifier.DispatchEvent(ctx, notify.Event{
					Type:        notify.EventNewIssue,
					SeriesID:    r.id,
					SeriesTitle: r.title,
					Provider:    detail.PrimaryMetadataProvider,
					AddedIssues: added,
				})
			}
		}
	}

	if skippedDisabled > 0 {
		return fmt.Sprintf("%d series refreshed, %d new issues, %d skipped (provider disabled)", refreshed, newIssues, skippedDisabled), nil
	}
	return fmt.Sprintf("%d series refreshed, %d new issues", refreshed, newIssues), nil
}

func (s *Service) runSearchWanted(ctx context.Context) (string, error) {
	if s.indexers == nil || s.downloaders == nil {
		return "0 grabbed", nil
	}
	rssCfg, err := s.GetRSSSettings(ctx)
	if err != nil {
		return "", err
	}
	// Load series candidates, languages, and grab history upfront (all rows closed before network I/O!).
	seriesCandidates, seriesByID, issuesBySeries, grabbedGUIDs, grabbedTitles, err := s.loadRSSMatchingContext(ctx)
	if err != nil {
		return "", err
	}

	today := time.Now().UTC().Format("2006-01-02")
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.id, i.series_id, COALESCE(NULLIF(s.custom_title, ''), s.title), i.number, i.issue_type, COALESCE(i.release_date, '')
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
	type wanted struct{ issueID, seriesID, seriesTitle, number, issueType, releaseDate string }
	var items []wanted
	for rows.Next() {
		var w wanted
		if err := rows.Scan(&w.issueID, &w.seriesID, &w.seriesTitle, &w.number, &w.issueType, &w.releaseDate); err == nil {
			items = append(items, w)
		}
	}
	_ = rows.Close()

	grabbed := 0
	coveredIssueIDs := make(map[string]bool)
	for _, w := range items {
		if coveredIssueIDs[w.issueID] {
			continue
		}
		searchRes, err := s.indexers.SearchSmart(ctx, indexer.SearchOptions{
			SeriesID:    w.seriesID,
			IssueID:     w.issueID,
			IssueNumber: w.number,
			Smart:       true,
			AutoSearch:  true,
		})
		if err != nil || searchRes == nil || len(searchRes.Releases) == 0 {
			continue
		}
		sm := seriesByID[w.seriesID]
		wantNum := normalizeIssueKey(w.number)
		wantIssueYear := indexer.ExtractYearFromDate(w.releaseDate)

		var best *indexer.Release
		bestScore := -1
		for i := range searchRes.Releases {
			rel := &searchRes.Releases[i]
			if rel.Parsed.IsPack || strings.TrimSpace(rel.DownloadURL) == "" {
				continue
			}
			// Enforce strict series prefix matching to reject stemmed/unrelated tracker results.
			if !matchesSeriesStrictForID(seriesCandidates, w.seriesID, rel.Title) {
				continue
			}
			// Reject releases from a different publication run (e.g. 2026 reboot vs 1993 issue),
			// validating pre-marker series years and post-marker issue years independently.
			relYears := indexer.ExtractReleaseYears(rel.Title, sm.allTitles()...)
			if ok, _ := indexer.ReleaseYearsMatchIssue(relYears, wantIssueYear, sm.startYear); !ok {
				continue
			}
			// Exact issue number and issue type match (volume vs special vs omnibus).
			// For numberless releases, reuse RSS single-issue matching (album title match or
			// unambiguous sole-one-shot fallback guarded against conflicting standalone numbers).
			parsedNum := normalizeIssueKey(rel.Parsed.IssueNumber)
			if parsedNum != "" {
				if !indexer.IssueNumbersMatch(w.issueType, wantNum, parsedNum) || !issueTypeMatchesRelease(w.issueType, rel.Parsed.IssueType) {
					continue
				}
			} else {
				matched := matchRSSSingleIssue(*rel, sm.allTitles(), issuesBySeries[w.seriesID])
				if matched == nil || matched.id != w.issueID {
					continue
				}
			}
			// Duplicate prevention against download_history.
			if g := strings.TrimSpace(rel.GUID); g != "" && grabbedGUIDs[g] {
				continue
			}
			if nt := normalizeForMatch(rel.Title); nt != "" && grabbedTitles[nt] {
				continue
			}
			// Hard per-series language filter matching RSS Sync.
			relLang := strings.ToUpper(strings.TrimSpace(rel.Parsed.Language))
			if relLang != "" && relLang != "MULTI" && sm.effectiveLang != "" && relLang != sm.effectiveLang {
				continue
			}
			if rel.Protocol == "torrent" && rel.Seeders < rssCfg.MinSeeders {
				continue
			}

			effScore := rel.Parsed.Score
			if sm.effectiveLang != "" && strings.EqualFold(rel.Parsed.Language, sm.effectiveLang) {
				effScore += 5
			}
			if best == nil || effScore > bestScore || (effScore == bestScore && rel.Seeders > best.Seeders) {
				best = rel
				bestScore = effScore
			}
		}
		if best != nil {
			clientName, err := s.downloaders.GrabRelease(ctx, downloader.GrabInput{
				SeriesID:    w.seriesID,
				IssueID:     w.issueID,
				GUID:        best.GUID,
				Title:       best.Title,
				Indexer:     best.Indexer,
				Protocol:    best.Protocol,
				DownloadURL: best.DownloadURL,
			})
			if err != nil {
				continue
			}
			coveredIssueIDs[w.issueID] = true
			if g := strings.TrimSpace(best.GUID); g != "" {
				grabbedGUIDs[g] = true
			}
			if nt := normalizeForMatch(best.Title); nt != "" {
				grabbedTitles[nt] = true
			}
			grabbed++
			s.NotifyGrab()
			if s.notifier != nil {
				_ = s.notifier.DispatchEvent(ctx, notify.Event{
					Type:           notify.EventGrab,
					SeriesID:       w.seriesID,
					IssueID:        w.issueID,
					SeriesTitle:    w.seriesTitle,
					IssueNumber:    w.number,
					ReleaseTitle:   best.Title,
					DownloadClient: clientName,
					Indexer:        best.Indexer,
					Protocol:       best.Protocol,
					GrabSource:     "Auto-Search",
					SizeBytes:      best.SizeBytes,
				})
			}
			continue
		}

		// Pack fallback: only when no single-issue release matched and the shared pack policy allows packs.
		if rssCfg.PackPolicy == RSSPackPolicySkip || !isRegularIssueType(w.issueType) {
			continue
		}

		type packMatch struct {
			rel       *indexer.Release
			wantedIDs []string
			effScore  int
		}
		var bestPack *packMatch
		seriesIssues := issuesBySeries[w.seriesID]
		for i := range searchRes.Releases {
			rel := &searchRes.Releases[i]
			if !rel.Parsed.IsPack || strings.TrimSpace(rel.DownloadURL) == "" {
				continue
			}
			if !rel.Parsed.CoversIssue(w.number) {
				continue
			}
			if !matchesSeriesStrictForID(seriesCandidates, w.seriesID, rel.Title) {
				continue
			}
			if g := strings.TrimSpace(rel.GUID); g != "" && grabbedGUIDs[g] {
				continue
			}
			if nt := normalizeForMatch(rel.Title); nt != "" && grabbedTitles[nt] {
				continue
			}
			relLang := strings.ToUpper(strings.TrimSpace(rel.Parsed.Language))
			if relLang != "" && relLang != "MULTI" && sm.effectiveLang != "" && relLang != sm.effectiveLang {
				continue
			}
			if rel.Protocol == "torrent" && rel.Seeders < rssCfg.MinSeeders {
				continue
			}

			packTotal := rel.Parsed.PackEnd - rel.Parsed.PackStart + 1
			if packTotal < 2 {
				packTotal = 2
			}
			var wantedIDs []string
			var packMinYear, packMaxYear int
			for _, iss := range seriesIssues {
				if !isRegularIssueType(iss.issueType) || !rel.Parsed.CoversIssue(iss.number) {
					continue
				}
				if iss.releaseYear > 0 {
					if packMinYear == 0 || iss.releaseYear < packMinYear {
						packMinYear = iss.releaseYear
					}
					if iss.releaseYear > packMaxYear {
						packMaxYear = iss.releaseYear
					}
				}
				if iss.hasFile || !iss.monitored || iss.status != "wanted" || coveredIssueIDs[iss.id] {
					continue
				}
				wantedIDs = append(wantedIDs, iss.id)
			}
			if len(wantedIDs) == 0 {
				continue
			}
			if rssCfg.PackPolicy == RSSPackPolicyMajority && len(wantedIDs)*2 < packTotal {
				continue
			}

			relYears := indexer.ExtractReleaseYears(rel.Title, sm.allTitles()...)
			if ok, _ := indexer.ReleaseYearsMatchPack(relYears, packMinYear, packMaxYear, sm.startYear); !ok {
				continue
			}

			effScore := rel.Parsed.Score
			if sm.effectiveLang != "" && strings.EqualFold(rel.Parsed.Language, sm.effectiveLang) {
				effScore += 5
			}
			if bestPack == nil ||
				len(wantedIDs) > len(bestPack.wantedIDs) ||
				(len(wantedIDs) == len(bestPack.wantedIDs) && effScore > bestPack.effScore) ||
				(len(wantedIDs) == len(bestPack.wantedIDs) && effScore == bestPack.effScore && rel.Seeders > bestPack.rel.Seeders) {
				bestPack = &packMatch{rel: rel, wantedIDs: wantedIDs, effScore: effScore}
			}
		}
		if bestPack == nil {
			continue
		}

		clientName, err := s.downloaders.GrabRelease(ctx, downloader.GrabInput{
			SeriesID:    w.seriesID,
			IssueIDs:    bestPack.wantedIDs,
			GUID:        bestPack.rel.GUID,
			Title:       bestPack.rel.Title,
			Indexer:     bestPack.rel.Indexer,
			Protocol:    bestPack.rel.Protocol,
			DownloadURL: bestPack.rel.DownloadURL,
		})
		if err != nil {
			continue
		}
		for _, iid := range bestPack.wantedIDs {
			coveredIssueIDs[iid] = true
		}
		if g := strings.TrimSpace(bestPack.rel.GUID); g != "" {
			grabbedGUIDs[g] = true
		}
		if nt := normalizeForMatch(bestPack.rel.Title); nt != "" {
			grabbedTitles[nt] = true
		}
		grabbed++
		s.NotifyGrab()
		if s.notifier != nil {
			packLabel := bestPack.rel.Parsed.PackLabel
			if packLabel == "" {
				packLabel = fmt.Sprintf("#%d-%d", bestPack.rel.Parsed.PackStart, bestPack.rel.Parsed.PackEnd)
			}
			_ = s.notifier.DispatchEvent(ctx, notify.Event{
				Type:           notify.EventGrab,
				SeriesID:       w.seriesID,
				IssueIDs:       bestPack.wantedIDs,
				SeriesTitle:    w.seriesTitle,
				IssueLabel:     fmt.Sprintf("%s (%d wanted)", packLabel, len(bestPack.wantedIDs)),
				ReleaseTitle:   bestPack.rel.Title,
				DownloadClient: clientName,
				Indexer:        bestPack.rel.Indexer,
				Protocol:       bestPack.rel.Protocol,
				GrabSource:     "Auto-Search",
				SizeBytes:      bestPack.rel.SizeBytes,
			})
		}
	}
	return fmt.Sprintf("%d grabbed", grabbed), nil
}

func collectComicFiles(root string) []string {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	st, err := os.Lstat(root)
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if !st.IsDir() {
		if st.Mode().IsRegular() && isComicExt(root) {
			return []string{root}
		}
		return nil
	}
	var out []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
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
