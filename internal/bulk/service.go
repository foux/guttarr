package bulk

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/jobs"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
)

const (
	ActionRefreshSeries = "refresh_series"
	ActionRefreshBooks  = "refresh_books"
	ActionSyncComicInfo = "sync_comicinfo"
	ActionRename        = "rename"
	ActionConvert       = "convert"
)

var (
	ErrBulkJobRunning = errors.New("another bulk job is already running")
	ErrValidation     = errors.New("validation error")
)

// SeriesBulkStatus summarizes pending bulk maintenance counts for a single series.
type SeriesBulkStatus struct {
	SeriesID               string `json:"series_id"`
	UnenrichedCount        int    `json:"unenriched_count"`
	OutdatedComicInfoCount int    `json:"outdated_comicinfo_count"`
	NeedsRenameCount       int    `json:"needs_rename_count"`
	FolderNeedsRename      bool   `json:"folder_needs_rename"`
	ConvertibleCount       int    `json:"convertible_count"`
}

// Options configures action-specific filtering and post-processing behavior.
type Options struct {
	OnlyMonitored       bool   `json:"only_monitored,omitempty"`
	OnlyDownloaded      bool   `json:"only_downloaded,omitempty"`
	SkipMode            string `json:"skip_mode,omitempty"` // never | 30d | force
	ExcludeExtras       bool   `json:"exclude_extras,omitempty"`
	SyncComicInfoAfter  bool   `json:"sync_comicinfo_after,omitempty"`
	MaxItems            int    `json:"max_items,omitempty"`
	SkipUpToDate        *bool  `json:"skip_up_to_date,omitempty"`
	RenameFolders       *bool  `json:"rename_folders,omitempty"`
	RenameFiles         *bool  `json:"rename_files,omitempty"`
	ConvertCBR          *bool  `json:"convert_cbr,omitempty"`
	ConvertPDF          *bool  `json:"convert_pdf,omitempty"`
	EmbedComicInfoAfter *bool  `json:"embed_comicinfo_after,omitempty"`
}

// PreviewRequest computes a dry-run preview for a bulk operation.
type PreviewRequest struct {
	Action    string   `json:"action"`
	SeriesIDs []string `json:"series_ids,omitempty"`
	IssueIDs  []string `json:"issue_ids,omitempty"`
	Options   Options  `json:"options,omitempty"`
}

// RunRequest executes a bulk operation asynchronously, excluding any user-unchecked item keys.
type RunRequest struct {
	Action       string   `json:"action"`
	SeriesIDs    []string `json:"series_ids,omitempty"`
	IssueIDs     []string `json:"issue_ids,omitempty"`
	ExcludedKeys []string `json:"excluded_keys,omitempty"`
	Options      Options  `json:"options,omitempty"`
}

// PreviewItem represents a single target (series, book, file, or folder) in a bulk preview.
type PreviewItem struct {
	Key         string `json:"key"`
	Kind        string `json:"kind"` // series | issue | file | folder
	SeriesID    string `json:"series_id"`
	SeriesTitle string `json:"series_title,omitempty"`
	IssueID     string `json:"issue_id,omitempty"`
	BookFileID  string `json:"book_file_id,omitempty"`
	Label       string `json:"label"`
	Detail      string `json:"detail"`
	Provider    string `json:"provider,omitempty"`
	SkipReason  string `json:"skip_reason,omitempty"`
}

// PreviewGroup groups preview items under their parent series.
type PreviewGroup struct {
	SeriesID      string        `json:"series_id"`
	SeriesTitle   string        `json:"series_title"`
	Provider      string        `json:"provider"`
	EligibleCount int           `json:"eligible_count"`
	SkippedCount  int           `json:"skipped_count"`
	Items         []PreviewItem `json:"items"`
}

// ProviderLoadEstimate estimates upstream request count and duration for one metadata provider.
type ProviderLoadEstimate struct {
	Provider         string `json:"provider"`
	DisplayName      string `json:"display_name"`
	Requests         int    `json:"requests"`
	RateLimitRPM     int    `json:"rate_limit_rpm"`
	EstimatedSeconds int    `json:"estimated_seconds"`
}

// PreviewResponse is returned by the dry-run preview endpoint.
type PreviewResponse struct {
	Action            string                 `json:"action"`
	Groups            []PreviewGroup         `json:"groups"`
	TotalEligible     int                    `json:"total_eligible"`
	TotalSkipped      int                    `json:"total_skipped"`
	ProviderLoad      []ProviderLoadEstimate `json:"provider_load"`
	TotalEstimatedSec int                    `json:"total_estimated_seconds"`
	ActiveBulkJobID   string                 `json:"active_bulk_job_id,omitempty"`
}

// RunResponse is returned immediately (202 Accepted) when a bulk job starts.
type RunResponse struct {
	JobID   string `json:"job_id"`
	Action  string `json:"action"`
	Total   int    `json:"total"`
	Skipped int    `json:"skipped"`
}

// Service coordinates bulk previews, library status badges, and single-concurrency async bulk jobs.
type Service struct {
	db       *sql.DB
	library  *library.Service
	files    *files.Service
	metadata *metadata.Manager
	tracker  *jobs.Tracker

	mu          sync.Mutex
	activeJobID string
}

// NewService constructs a bulk operations service.
func NewService(
	db *sql.DB,
	lib *library.Service,
	fileSvc *files.Service,
	meta *metadata.Manager,
	tracker *jobs.Tracker,
) *Service {
	return &Service{
		db:       db,
		library:  lib,
		files:    fileSvc,
		metadata: meta,
		tracker:  tracker,
	}
}

// ActiveJobID returns the currently running bulk job ID, or empty string if idle.
func (s *Service) ActiveJobID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.activeJobID
}

// LibraryStatus computes per-series bulk status counts for the library grid badges and filters.
func (s *Service) LibraryStatus(ctx context.Context) ([]SeriesBulkStatus, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM series ORDER BY sort_title ASC")
	if err != nil {
		return nil, err
	}
	var seriesIDs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			seriesIDs = append(seriesIDs, id)
		}
	}
	_ = rows.Close()

	// Unenriched counts for downloaded issues in one query.
	unenrichedBySeries := make(map[string]int)
	uRows, err := s.db.QueryContext(ctx, `
		SELECT bf.series_id, COUNT(DISTINCT i.id)
		FROM book_files bf
		JOIN issues i ON i.id = bf.issue_id
		WHERE i.enriched_at IS NULL
		GROUP BY bf.series_id`)
	if err == nil {
		for uRows.Next() {
			var sid string
			var cnt int
			if err := uRows.Scan(&sid, &cnt); err == nil {
				unenrichedBySeries[sid] = cnt
			}
		}
		_ = uRows.Close()
	}

	out := make([]SeriesBulkStatus, 0, len(seriesIDs))
	for _, sid := range seriesIDs {
		st := SeriesBulkStatus{
			SeriesID:        sid,
			UnenrichedCount: unenrichedBySeries[sid],
		}
		if fPrev, err := s.files.PreviewSeriesFolderRename(ctx, sid); err == nil && fPrev.NeedsRename && fPrev.CollisionReason == "" {
			st.FolderNeedsRename = true
			st.NeedsRenameCount++
		}
		if items, err := s.files.PreviewRename(ctx, sid); err == nil {
			for _, it := range items {
				if it.Format == "cbz" && !it.ComicInfoSynced {
					st.OutdatedComicInfoCount++
				}
				if it.NeedsRename {
					st.NeedsRenameCount++
				}
				if it.Format == "cbr" || it.Format == "pdf" {
					st.ConvertibleCount++
				}
			}
		}
		out = append(out, st)
	}
	return out, nil
}

type targetSeriesInfo struct {
	id          string
	title       string
	provider    string
	monitored   bool
	hasExtID    bool
	issueCount  int
}

type targetIssueInfo struct {
	id           string
	seriesID     string
	number       string
	title        string
	issueType    string
	hasExtID     bool
	enrichedAt   *time.Time
	bookFileID   string
	filePath     string
	fileFormat   string
}

// Preview builds a dry-run plan with per-item skip reasons and provider load estimates.
func (s *Service) Preview(ctx context.Context, req PreviewRequest) (*PreviewResponse, error) {
	if err := validateAction(req.Action); err != nil {
		return nil, err
	}
	if len(req.SeriesIDs) == 0 && len(req.IssueIDs) == 0 {
		return nil, fmt.Errorf("%w: at least one series_id or issue_id is required", ErrValidation)
	}

	issueFilter := make(map[string]bool, len(req.IssueIDs))
	for _, id := range req.IssueIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			issueFilter[trimmed] = true
		}
	}

	seriesIDSet := make(map[string]bool, len(req.SeriesIDs))
	for _, id := range req.SeriesIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			seriesIDSet[trimmed] = true
		}
	}

	// If issue IDs were passed without series IDs, derive their series IDs.
	if len(issueFilter) > 0 {
		for issueID := range issueFilter {
			var sid string
			if err := s.db.QueryRowContext(ctx, "SELECT series_id FROM issues WHERE id = ?", issueID).Scan(&sid); err == nil && sid != "" {
				seriesIDSet[sid] = true
			}
		}
	}

	seriesList, err := s.loadTargetSeries(ctx, seriesIDSet)
	if err != nil {
		return nil, err
	}

	providerConfigs := make(map[string]metadata.ProviderConfig)
	if cfgs, err := s.metadata.ListConfigs(ctx); err == nil {
		for _, c := range cfgs {
			providerConfigs[c.ID] = c
		}
	}

	resp := &PreviewResponse{
		Action:          req.Action,
		Groups:          make([]PreviewGroup, 0, len(seriesList)),
		ProviderLoad:    make([]ProviderLoadEstimate, 0),
		ActiveBulkJobID: s.ActiveJobID(),
	}

	now := time.Now().UTC()
	skipUpToDate := boolOrDefault(req.Options.SkipUpToDate, true)
	renameFolders := boolOrDefault(req.Options.RenameFolders, true)
	renameFiles := boolOrDefault(req.Options.RenameFiles, true)
	convertCBR := boolOrDefault(req.Options.ConvertCBR, true)
	convertPDF := boolOrDefault(req.Options.ConvertPDF, true)
	skipMode := strings.ToLower(strings.TrimSpace(req.Options.SkipMode))
	if skipMode == "" {
		skipMode = "never"
	}

	capCount := 0
	providerReqCounts := make(map[string]int)

	for _, sr := range seriesList {
		grp := PreviewGroup{
			SeriesID:    sr.id,
			SeriesTitle: sr.title,
			Provider:    sr.provider,
			Items:       make([]PreviewItem, 0),
		}

		switch req.Action {
		case ActionRefreshSeries:
			skip := ""
			if !sr.hasExtID {
				skip = "No external ID linked for provider"
			} else if req.Options.OnlyMonitored && !sr.monitored {
				skip = "Unmonitored series"
			}
			provName := sr.provider
			if c, ok := providerConfigs[sr.provider]; ok && c.DisplayName != "" {
				provName = c.DisplayName
			}
			grp.Items = append(grp.Items, PreviewItem{
				Key:        "ser:" + sr.id,
				Kind:       "series",
				SeriesID:   sr.id,
				Label:      fmt.Sprintf("%s (%d known issues)", sr.title, sr.issueCount),
				Detail:     fmt.Sprintf("Fetch series metadata & issue list from %s", provName),
				Provider:   sr.provider,
				SkipReason: skip,
			})

		case ActionRefreshBooks:
			issues, err := s.loadSeriesIssues(ctx, sr.id, sr.provider, issueFilter)
			if err != nil {
				return nil, err
			}
			supportsDetail := s.metadata.SupportsIssueDetail(sr.provider)
			detailHint := "Fetch per-book metadata"
			if sr.provider == "comicvine" {
				detailHint = "Comic Vine /issue/ (creators, characters, story arcs)"
			} else if sr.provider == "bedetheque" {
				detailHint = "Bedetheque album page (per-album summary)"
			}
			for _, iss := range issues {
				// Scope filters remove out-of-scope issues rather than inflating the skipped count
				// (consistent with Sync ComicInfo, Rename, and Convert).
				if req.Options.OnlyDownloaded && iss.bookFileID == "" {
					continue
				}
				if req.Options.ExcludeExtras && (iss.issueType == "special" || iss.issueType == "omnibus") {
					continue
				}

				skip := ""
				switch {
				case !supportsDetail:
					skip = "Provider does not support per-book metadata"
				case !iss.hasExtID:
					skip = "No external issue ID linked"
				case skipMode == "never" && iss.enrichedAt != nil:
					skip = fmt.Sprintf("Already enriched (%s)", formatAge(now, *iss.enrichedAt))
				case skipMode == "30d" && iss.enrichedAt != nil && now.Sub(*iss.enrichedAt) < 30*24*time.Hour:
					skip = fmt.Sprintf("Enriched recently (%s)", formatAge(now, *iss.enrichedAt))
				}
				if skip == "" && req.Options.MaxItems > 0 {
					capCount++
					if capCount > req.Options.MaxItems {
						skip = fmt.Sprintf("Above batch cap (%d)", req.Options.MaxItems)
					}
				}
				label := "#" + iss.number
				if strings.TrimSpace(iss.title) != "" {
					label += " — " + iss.title
				}
				grp.Items = append(grp.Items, PreviewItem{
					Key:        "iss:" + iss.id,
					Kind:       "issue",
					SeriesID:   sr.id,
					IssueID:    iss.id,
					BookFileID: iss.bookFileID,
					Label:      label,
					Detail:     detailHint,
					Provider:   sr.provider,
					SkipReason: skip,
				})
			}

		case ActionSyncComicInfo:
			previewItems, err := s.files.PreviewRename(ctx, sr.id)
			if err != nil {
				return nil, err
			}
			for _, p := range previewItems {
				if len(issueFilter) > 0 && !issueFilter[p.IssueID] {
					continue
				}
				skip := ""
				detail := "Hash mismatch → embed fresh ComicInfo.xml"
				if p.Format != "cbz" {
					skip = fmt.Sprintf("Format is %s (needs CBZ)", strings.ToUpper(p.Format))
					detail = "Convert to CBZ first"
				} else if skipUpToDate && p.ComicInfoSynced {
					skip = "Already up to date (hash matches)"
					detail = "ComicInfo.xml hash matches database"
				} else if p.ComicInfoSynced {
					detail = "Force rewrite ComicInfo.xml"
				}
				grp.Items = append(grp.Items, PreviewItem{
					Key:        "ci:" + p.BookFileID,
					Kind:       "file",
					SeriesID:   sr.id,
					IssueID:    p.IssueID,
					BookFileID: p.BookFileID,
					Label:      p.CurrentPath,
					Detail:     detail,
					SkipReason: skip,
				})
			}

		case ActionRename:
			if renameFolders && len(issueFilter) == 0 {
				if fPrev, err := s.files.PreviewSeriesFolderRename(ctx, sr.id); err == nil {
					skip := ""
					detail := "→ " + fPrev.TargetFolder
					if !fPrev.NeedsRename {
						skip = "Folder matches template"
						detail = "Folder matches template"
					} else if fPrev.CollisionReason != "" {
						skip = fPrev.CollisionReason
					}
					grp.Items = append(grp.Items, PreviewItem{
						Key:        "dir:" + sr.id,
						Kind:       "folder",
						SeriesID:   sr.id,
						Label:      fPrev.CurrentFolder,
						Detail:     detail,
						SkipReason: skip,
					})
				}
			}
			if renameFiles {
				previewItems, err := s.files.PreviewRename(ctx, sr.id)
				if err != nil {
					return nil, err
				}
				// Track claimed target paths to detect intra-series naming collisions.
				claimedTargets := make(map[string]bool)
				for _, p := range previewItems {
					if !p.NeedsRename {
						claimedTargets[strings.ToLower(p.CurrentPath)] = true
					}
				}
				for _, p := range previewItems {
					if len(issueFilter) > 0 && !issueFilter[p.IssueID] {
						continue
					}
					skip := ""
					detail := "→ " + p.NewPath
					if !p.NeedsRename {
						skip = "Filename matches template"
						detail = "Filename matches template"
					} else {
						targetKey := strings.ToLower(p.NewPath)
						if claimedTargets[targetKey] {
							skip = "Target filename collision"
						} else {
							claimedTargets[targetKey] = true
						}
					}
					grp.Items = append(grp.Items, PreviewItem{
						Key:        "ren:" + p.BookFileID,
						Kind:       "file",
						SeriesID:   sr.id,
						IssueID:    p.IssueID,
						BookFileID: p.BookFileID,
						Label:      p.CurrentPath,
						Detail:     detail,
						SkipReason: skip,
					})
				}
			}

		case ActionConvert:
			previewItems, err := s.files.PreviewRename(ctx, sr.id)
			if err != nil {
				return nil, err
			}
			for _, p := range previewItems {
				if len(issueFilter) > 0 && !issueFilter[p.IssueID] {
					continue
				}
				skip := ""
				switch p.Format {
				case "cbz":
					skip = "Already CBZ"
				case "cbr":
					if !convertCBR {
						skip = "CBR conversion unchecked"
					}
				case "pdf":
					if !convertPDF {
						skip = "PDF conversion unchecked"
					}
				default:
					skip = fmt.Sprintf("Unsupported format (%s)", strings.ToUpper(p.Format))
				}
				detail := fmt.Sprintf("%s → CBZ (atomic, hardlink-safe)", strings.ToUpper(p.Format))
				if strings.EqualFold(filepath.Ext(p.CurrentPath), ".cbz") && p.Format != "cbz" {
					detail = fmt.Sprintf("Misnamed %s (.cbz) → real CBZ (atomic, hardlink-safe)", strings.ToUpper(p.Format))
				}
				grp.Items = append(grp.Items, PreviewItem{
					Key:        "conv:" + p.BookFileID,
					Kind:       "file",
					SeriesID:   sr.id,
					IssueID:    p.IssueID,
					BookFileID: p.BookFileID,
					Label:      p.CurrentPath,
					Detail:     detail,
					SkipReason: skip,
				})
			}
		}

		if len(grp.Items) == 0 {
			continue
		}
		for i := range grp.Items {
			grp.Items[i].SeriesTitle = sr.title
			it := grp.Items[i]
			if it.SkipReason == "" {
				grp.EligibleCount++
				resp.TotalEligible++
				if it.Provider != "" {
					providerReqCounts[it.Provider]++
				}
			} else {
				grp.SkippedCount++
				resp.TotalSkipped++
			}
		}
		resp.Groups = append(resp.Groups, grp)
	}

	// Build deterministic provider load estimates.
	provIDs := make([]string, 0, len(providerReqCounts))
	for pid := range providerReqCounts {
		provIDs = append(provIDs, pid)
	}
	sort.Strings(provIDs)

	for _, pid := range provIDs {
		reqCount := providerReqCounts[pid]
		rpm := 20
		displayName := pid
		if cfg, ok := providerConfigs[pid]; ok {
			if cfg.RateLimitRPM > 0 {
				rpm = cfg.RateLimitRPM
			}
			if cfg.DisplayName != "" {
				displayName = cfg.DisplayName
			}
		}
		estSec := int(math.Ceil(float64(reqCount) * 60.0 / float64(rpm)))
		resp.ProviderLoad = append(resp.ProviderLoad, ProviderLoadEstimate{
			Provider:         pid,
			DisplayName:      displayName,
			Requests:         reqCount,
			RateLimitRPM:     rpm,
			EstimatedSeconds: estSec,
		})
		resp.TotalEstimatedSec += estSec
	}

	return resp, nil
}

// Run validates the request, enforces single-bulk-job concurrency, and launches an async cancellable job.
func (s *Service) Run(ctx context.Context, req RunRequest) (*RunResponse, error) {
	preview, err := s.Preview(ctx, PreviewRequest{
		Action:    req.Action,
		SeriesIDs: req.SeriesIDs,
		IssueIDs:  req.IssueIDs,
		Options:   req.Options,
	})
	if err != nil {
		return nil, err
	}

	excluded := make(map[string]bool, len(req.ExcludedKeys))
	for _, k := range req.ExcludedKeys {
		excluded[k] = true
	}

	queue := make([]PreviewItem, 0, preview.TotalEligible)
	autoSkipped := preview.TotalSkipped
	for _, g := range preview.Groups {
		for _, it := range g.Items {
			if it.SkipReason != "" {
				continue
			}
			if excluded[it.Key] {
				autoSkipped++
				continue
			}
			queue = append(queue, it)
		}
	}
	if len(queue) == 0 {
		return nil, fmt.Errorf("%w: no eligible items to process", ErrValidation)
	}

	s.mu.Lock()
	if s.activeJobID != "" {
		s.mu.Unlock()
		return nil, ErrBulkJobRunning
	}

	jobCtx, cancel := context.WithCancel(context.Background())
	jobID := s.tracker.StartCancellable("bulk-"+req.Action, actionLabel(req.Action), len(queue), cancel)
	s.activeJobID = jobID
	s.mu.Unlock()

	go s.executeBulkJob(jobCtx, cancel, jobID, req.Action, req.Options, queue, autoSkipped)

	return &RunResponse{
		JobID:   jobID,
		Action:  req.Action,
		Total:   len(queue),
		Skipped: autoSkipped,
	}, nil
}

func (s *Service) releaseActiveJob(jobID string) {
	s.mu.Lock()
	if s.activeJobID == jobID {
		s.activeJobID = ""
	}
	s.mu.Unlock()
}

func (s *Service) executeBulkJob(
	ctx context.Context,
	cancel context.CancelFunc,
	jobID string,
	action string,
	opts Options,
	queue []PreviewItem,
	initialSkipped int,
) {
	defer func() {
		cancel()
		s.releaseActiveJob(jobID)
	}()

	finish := func(status, message string, processed, skipped int, errs []string) {
		// Release the single-job lock BEFORE broadcasting completion so callers reacting to SSE
		// or polling tracker state can immediately start the next job without racing.
		s.releaseActiveJob(jobID)
		s.tracker.FinishWithStats(jobID, status, message, processed, skipped, errs)
	}

	processed := 0
	skipped := initialSkipped
	skippedDisabled := 0
	errs := make([]string, 0)

	skipUpToDate := boolOrDefault(opts.SkipUpToDate, true)
	convertCBR := boolOrDefault(opts.ConvertCBR, true)
	convertPDF := boolOrDefault(opts.ConvertPDF, true)
	embedAfter := boolOrDefault(opts.EmbedComicInfoAfter, true)

	for idx, item := range queue {
		if ctx.Err() != nil {
			finish(
				"cancelled",
				fmt.Sprintf("Cancelled after %d/%d (%d processed, %d skipped)", idx, len(queue), processed, skipped),
				processed,
				skipped,
				errs,
			)
			return
		}

		displayLabel := item.Label
		if item.SeriesTitle != "" && item.Kind != "series" && !strings.HasPrefix(strings.ToLower(item.Label), strings.ToLower(item.SeriesTitle)) {
			displayLabel = item.SeriesTitle + " · " + item.Label
		}
		s.tracker.AdvanceStats(jobID, idx, processed, skipped, len(errs), fmt.Sprintf("Processing %s", displayLabel))

		var itemProcessed bool
		var itemErr error

		switch action {
		case ActionRefreshSeries:
			_, itemErr = s.library.RefreshSeries(ctx, item.SeriesID)
			if itemErr == nil {
				itemProcessed = true
				if opts.SyncComicInfoAfter {
					s.syncSeriesFilesQuietly(ctx, item.SeriesID)
				}
			}

		case ActionRefreshBooks:
			_, itemErr = s.library.RefreshIssue(ctx, item.IssueID)
			if itemErr == nil {
				itemProcessed = true
				if opts.SyncComicInfoAfter && item.BookFileID != "" {
					_, _ = s.files.SyncSingleBookFileComicInfo(ctx, item.SeriesID, item.BookFileID, true)
				}
			}

		case ActionSyncComicInfo:
			itemProcessed, itemErr = s.files.SyncSingleBookFileComicInfo(ctx, item.SeriesID, item.BookFileID, skipUpToDate)

		case ActionRename:
			if item.Kind == "folder" {
				itemProcessed, itemErr = s.files.RenameSeriesFolder(ctx, item.SeriesID)
			} else {
				itemProcessed, itemErr = s.files.RenameSingleBookFile(ctx, item.SeriesID, item.BookFileID)
			}

		case ActionConvert:
			itemProcessed, itemErr = s.files.ConvertSingleBookFile(ctx, item.SeriesID, item.BookFileID, convertCBR, convertPDF, embedAfter)
		}

		if itemErr != nil {
			if errors.Is(itemErr, metadata.ErrProviderDisabled) {
				skipped++
				skippedDisabled++
				s.tracker.AdvanceStats(jobID, idx+1, processed, skipped, len(errs), displayLabel)
				continue
			}
			if errors.Is(itemErr, context.Canceled) || ctx.Err() != nil {
				finish(
					"cancelled",
					fmt.Sprintf("Cancelled after %d/%d (%d processed, %d skipped)", idx, len(queue), processed, skipped),
					processed,
					skipped,
					errs,
				)
				return
			}
			errs = append(errs, fmt.Sprintf("%s: %v", displayLabel, itemErr))
			if errors.Is(itemErr, metadata.ErrRateLimited) {
				// Stop early on upstream rate limit instead of hammering the provider.
				finish(
					"failed",
					fmt.Sprintf("Stopped: provider rate limited after %d processed (%v)", processed, itemErr),
					processed,
					skipped,
					errs,
				)
				return
			}
		} else if itemProcessed {
			processed++
		} else {
			skipped++
		}

		s.tracker.AdvanceStats(jobID, idx+1, processed, skipped, len(errs), displayLabel)
	}

	finalStatus := "completed"
	if len(errs) > 0 && processed == 0 {
		finalStatus = "failed"
	}
	summary := fmt.Sprintf("%d processed, %d skipped", processed, skipped)
	if skippedDisabled > 0 {
		summary += fmt.Sprintf(" (%d provider disabled)", skippedDisabled)
	}
	if len(errs) > 0 {
		summary += fmt.Sprintf(", %d error(s)", len(errs))
	}
	finish(finalStatus, summary, processed, skipped, errs)
}

func (s *Service) syncSeriesFilesQuietly(ctx context.Context, seriesID string) {
	items, err := s.files.PreviewRename(ctx, seriesID)
	if err != nil {
		return
	}
	for _, it := range items {
		if ctx.Err() != nil {
			return
		}
		if it.Format == "cbz" && !it.ComicInfoSynced {
			_, _ = s.files.SyncSingleBookFileComicInfo(ctx, seriesID, it.BookFileID, true)
		}
	}
}

func (s *Service) loadTargetSeries(ctx context.Context, idSet map[string]bool) ([]targetSeriesInfo, error) {
	if len(idSet) == 0 {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, COALESCE(NULLIF(s.custom_title, ''), s.title), s.primary_metadata_provider, s.monitored,
		       EXISTS(SELECT 1 FROM series_external_ids se WHERE se.series_id = s.id AND se.provider = s.primary_metadata_provider),
		       (SELECT COUNT(*) FROM issues i WHERE i.series_id = s.id)
		FROM series s
		ORDER BY s.sort_title ASC`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]targetSeriesInfo, 0, len(idSet))
	for rows.Next() {
		var sr targetSeriesInfo
		var mon, hasExt int
		if err := rows.Scan(&sr.id, &sr.title, &sr.provider, &mon, &hasExt, &sr.issueCount); err != nil {
			return nil, err
		}
		if !idSet[sr.id] {
			continue
		}
		sr.monitored = mon == 1
		sr.hasExtID = hasExt == 1
		out = append(out, sr)
	}
	return out, rows.Err()
}

func (s *Service) loadSeriesIssues(ctx context.Context, seriesID, provider string, issueFilter map[string]bool) ([]targetIssueInfo, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT i.id, i.series_id, i.number, i.title, i.issue_type, i.enriched_at,
		       COALESCE(ie.external_id, ''),
		       COALESCE(bf.id, ''), COALESCE(bf.relative_path, ''), COALESCE(bf.format, '')
		FROM issues i
		LEFT JOIN issue_external_ids ie ON ie.issue_id = i.id AND ie.provider = ?
		LEFT JOIN book_files bf ON bf.issue_id = i.id
		WHERE i.series_id = ?
		ORDER BY CASE i.issue_type WHEN 'volume' THEN 0 WHEN 'issue' THEN 0 WHEN 'oneshot' THEN 1 WHEN 'special' THEN 2 WHEN 'omnibus' THEN 3 ELSE 4 END, i.sort_order ASC`,
		provider, seriesID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]targetIssueInfo, 0)
	for rows.Next() {
		var it targetIssueInfo
		var enrichedAt sql.NullTime
		var extID string
		if err := rows.Scan(
			&it.id, &it.seriesID, &it.number, &it.title, &it.issueType, &enrichedAt,
			&extID, &it.bookFileID, &it.filePath, &it.fileFormat,
		); err != nil {
			return nil, err
		}
		if len(issueFilter) > 0 && !issueFilter[it.id] {
			continue
		}
		it.hasExtID = strings.TrimSpace(extID) != ""
		if enrichedAt.Valid {
			t := enrichedAt.Time
			it.enrichedAt = &t
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

func validateAction(action string) error {
	switch action {
	case ActionRefreshSeries, ActionRefreshBooks, ActionSyncComicInfo, ActionRename, ActionConvert:
		return nil
	default:
		return fmt.Errorf("%w: unsupported bulk action %q", ErrValidation, action)
	}
}

func actionLabel(action string) string {
	switch action {
	case ActionRefreshSeries:
		return "Bulk Refresh Series"
	case ActionRefreshBooks:
		return "Bulk Refresh Books"
	case ActionSyncComicInfo:
		return "Bulk Sync ComicInfo.xml"
	case ActionRename:
		return "Bulk Rename Files & Folders"
	case ActionConvert:
		return "Bulk Convert to CBZ"
	default:
		return "Bulk Action"
	}
}

func boolOrDefault(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func formatAge(now, past time.Time) string {
	d := now.Sub(past)
	if d < time.Hour {
		return "< 1h ago"
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}
