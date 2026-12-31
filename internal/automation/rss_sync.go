package automation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/notify"
)

// ErrValidation indicates invalid caller-supplied input parameters.
var ErrValidation = errors.New("validation error")

const (
	RSSPackPolicySkip      = "skip"
	RSSPackPolicyMajority  = "majority"
	RSSPackPolicyAnyWanted = "any_wanted"
)

// RSSSyncSettings controls how RSS Sync evaluates packs and seeder counts.
type RSSSyncSettings struct {
	PackPolicy string    `json:"pack_policy"` // skip | majority | any_wanted
	MinSeeders int       `json:"min_seeders"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// RSSSyncItemDecision records the evaluation outcome for one RSS feed release.
type RSSSyncItemDecision struct {
	GUID           string                `json:"guid"`
	Title          string                `json:"title"`
	Indexer        string                `json:"indexer"`
	Protocol       string                `json:"protocol"`
	DownloadURL    string                `json:"download_url"`
	SizeBytes      int64                 `json:"size_bytes"`
	Seeders        int                   `json:"seeders"`
	PublishDate    string                `json:"publish_date"`
	Parsed         indexer.ParsedRelease `json:"parsed"`
	SeriesID       string                `json:"series_id,omitempty"`
	SeriesTitle    string                `json:"series_title,omitempty"`
	SeriesLanguage string                `json:"series_language,omitempty"`
	IssueID        string                `json:"issue_id,omitempty"`
	TargetLabel    string                `json:"target_label,omitempty"`
	Decision       string                `json:"decision"` // grab | skip | unmatched
	Reason         string                `json:"reason"`
	Grabbed        bool                  `json:"grabbed,omitempty"`
}

// RSSSyncResult summarizes a live or dry-run RSS Sync pass.
type RSSSyncResult struct {
	DryRun         bool                  `json:"dry_run"`
	Settings       RSSSyncSettings       `json:"settings"`
	ScannedCount   int                   `json:"scanned_count"`
	GrabCount      int                   `json:"grab_count"`
	SkippedCount   int                   `json:"skipped_count"`
	UnmatchedCount int                   `json:"unmatched_count"`
	Items          []RSSSyncItemDecision `json:"items"`
}

// GetRSSSettings returns the persisted RSS Sync rules.
func (s *Service) GetRSSSettings(ctx context.Context) (*RSSSyncSettings, error) {
	var cfg RSSSyncSettings
	err := s.db.QueryRowContext(ctx, `
		SELECT pack_policy, min_seeders, updated_at FROM rss_sync_settings WHERE id = 1`,
	).Scan(&cfg.PackPolicy, &cfg.MinSeeders, &cfg.UpdatedAt)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("load RSS settings: %w", err)
		}
		return &RSSSyncSettings{
			PackPolicy: RSSPackPolicySkip,
			MinSeeders: 0,
			UpdatedAt:  time.Now().UTC(),
		}, nil
	}
	if !isValidRSSPackPolicy(cfg.PackPolicy) {
		cfg.PackPolicy = RSSPackPolicySkip
	}
	if cfg.MinSeeders < 0 {
		cfg.MinSeeders = 0
	}
	return &cfg, nil
}

// UpdateRSSSettings persists RSS Sync pack policy and minimum seeders.
func (s *Service) UpdateRSSSettings(ctx context.Context, packPolicy string, minSeeders int) (*RSSSyncSettings, error) {
	packPolicy = strings.TrimSpace(packPolicy)
	if !isValidRSSPackPolicy(packPolicy) {
		return nil, fmt.Errorf("%w: pack_policy must be skip, majority, or any_wanted", ErrValidation)
	}
	if minSeeders < 0 {
		return nil, fmt.Errorf("%w: min_seeders must be at least 0", ErrValidation)
	}
	now := time.Now().UTC()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO rss_sync_settings (id, pack_policy, min_seeders, updated_at)
		VALUES (1, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET pack_policy = excluded.pack_policy, min_seeders = excluded.min_seeders, updated_at = excluded.updated_at`,
		packPolicy, minSeeders, now,
	)
	if err != nil {
		return nil, err
	}
	return s.GetRSSSettings(ctx)
}

func isValidRSSPackPolicy(p string) bool {
	return p == RSSPackPolicySkip || p == RSSPackPolicyMajority || p == RSSPackPolicyAnyWanted
}

// PreviewRSSSync evaluates the live RSS feed in dry-run mode without grabbing any release.
// Optional override settings allow testing unsaved rule changes in the UI.
func (s *Service) PreviewRSSSync(ctx context.Context, override *RSSSyncSettings) (*RSSSyncResult, error) {
	cfg, err := s.GetRSSSettings(ctx)
	if err != nil {
		return nil, err
	}
	if override != nil {
		if override.PackPolicy != "" {
			if !isValidRSSPackPolicy(override.PackPolicy) {
				return nil, fmt.Errorf("%w: pack_policy must be skip, majority, or any_wanted", ErrValidation)
			}
			cfg.PackPolicy = override.PackPolicy
		}
		if override.MinSeeders >= 0 {
			cfg.MinSeeders = override.MinSeeders
		}
	}
	return s.executeRSSSync(ctx, *cfg, true)
}

func (s *Service) runRSSSync(ctx context.Context) (string, error) {
	cfg, err := s.GetRSSSettings(ctx)
	if err != nil {
		return "", err
	}
	res, err := s.executeRSSSync(ctx, *cfg, false)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d scanned · %d grabbed · %d skipped", res.ScannedCount, res.GrabCount, res.SkippedCount), nil
}

type rssSeriesMeta struct {
	id            string
	title         string
	providerTitle string
	aliases       []string
	monitored     bool
	startYear     int
	effectiveLang string // uppercase ISO 639-1, e.g. "FR", "EN", ""
}

func (m rssSeriesMeta) allTitles() []string {
	out := make([]string, 0, 2+len(m.aliases))
	if m.title != "" {
		out = append(out, m.title)
	}
	if m.providerTitle != "" && m.providerTitle != m.title {
		out = append(out, m.providerTitle)
	}
	out = append(out, m.aliases...)
	return out
}

type rssIssueRow struct {
	id          string
	seriesID    string
	number      string
	normNum     string
	issueType   string
	title       string
	foldedName  string
	releaseDate string
	releaseYear int
	status      string
	monitored   bool
	hasFile     bool
}

func (s *Service) loadRSSMatchingContext(ctx context.Context) (
	seriesCandidates []seriesCandidateRow,
	seriesByID map[string]rssSeriesMeta,
	issuesBySeries map[string][]rssIssueRow,
	grabbedGUIDs map[string]bool,
	grabbedTitles map[string]bool,
	err error,
) {
	seriesByID = make(map[string]rssSeriesMeta)
	issuesBySeries = make(map[string][]rssIssueRow)
	grabbedGUIDs = make(map[string]bool)
	grabbedTitles = make(map[string]bool)

	// 1. Load all series with effective language (explicit series override or metadata provider default),
	// publisher, and configured custom search aliases.
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.id, COALESCE(NULLIF(s.custom_title, ''), s.title), s.title, s.monitored, s.start_year,
		       COALESCE(NULLIF(s.language_iso, ''), mp.default_language_iso, ''),
		       COALESCE(s.search_aliases, '[]'),
		       COALESCE(s.publisher, '')
		FROM series s
		LEFT JOIN metadata_providers mp ON mp.id = s.primary_metadata_provider`)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	for rows.Next() {
		var sm rssSeriesMeta
		var mon int
		var provTitle, lang, aliasesRaw, publisher string
		if scanErr := rows.Scan(&sm.id, &sm.title, &provTitle, &mon, &sm.startYear, &lang, &aliasesRaw, &publisher); scanErr == nil {
			sm.providerTitle = provTitle
			sm.monitored = mon == 1
			sm.effectiveLang = strings.ToUpper(strings.TrimSpace(lang))
			if trimmed := strings.TrimSpace(aliasesRaw); trimmed != "" && trimmed != "[]" {
				_ = json.Unmarshal([]byte(trimmed), &sm.aliases)
			}
			seriesByID[sm.id] = sm
			seriesCandidates = appendSeriesCandidates(seriesCandidates, sm.id, sm.title, aliasesRaw, publisher)
			if provTitle != "" && provTitle != sm.title {
				seriesCandidates = appendSeriesCandidates(seriesCandidates, sm.id, provTitle, "", publisher)
			}
		}
	}
	_ = rows.Close()

	// 2. Load issues for all series (plus writers/artists, release_date, and non-generic titles for strict matching).
	iRows, err := s.db.QueryContext(ctx, `
		SELECT i.id, i.series_id, i.number, i.issue_type, i.title, COALESCE(i.release_date, ''), i.status, i.monitored,
		       EXISTS(SELECT 1 FROM book_files bf WHERE bf.issue_id = i.id) AS has_file,
		       COALESCE(i.writers, ''), COALESCE(i.artists, '')
		FROM issues i`)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	authorsBySeries := make(map[string]map[string]bool)
	issueTitlesBySeries := make(map[string][]string)
	for iRows.Next() {
		var r rssIssueRow
		var mon, hf int
		var writers, artists string
		if scanErr := iRows.Scan(&r.id, &r.seriesID, &r.number, &r.issueType, &r.title, &r.releaseDate, &r.status, &mon, &hf, &writers, &artists); scanErr == nil {
			r.normNum = normalizeIssueKey(r.number)
			r.releaseYear = indexer.ExtractYearFromDate(r.releaseDate)
			r.monitored = mon == 1
			r.hasFile = hf == 1
			if authorsBySeries[r.seriesID] == nil {
				authorsBySeries[r.seriesID] = make(map[string]bool)
			}
			addAuthorTokens(authorsBySeries[r.seriesID], writers)
			addAuthorTokens(authorsBySeries[r.seriesID], artists)
			if !indexer.IsGenericIssueTitle(r.title, r.number) {
				r.foldedName = indexer.FoldForTitleMatch(r.title)
				if r.foldedName != "" {
					issueTitlesBySeries[r.seriesID] = append(issueTitlesBySeries[r.seriesID], r.foldedName)
				}
			}
			issuesBySeries[r.seriesID] = append(issuesBySeries[r.seriesID], r)
		}
	}
	_ = iRows.Close()

	populateSeriesContextOnCandidates(seriesCandidates, authorsBySeries, issueTitlesBySeries)
	// Longest normalized series title first so specific titles win over prefixes.
	sort.SliceStable(seriesCandidates, func(i, j int) bool {
		return len(seriesCandidates[i].normClean) > len(seriesCandidates[j].normClean)
	})

	// 3. Load previously grabbed GUIDs & titles for duplicate prevention.
	// Active, imported, and user-deleted rows always block automatic re-grabs.
	// Failed rows only block once cumulative failed attempts reach the configured retry limit,
	// so a single failed download can be retried automatically without causing infinite re-grab loops.
	retryCap := 3
	if err := s.db.QueryRowContext(ctx, "SELECT COALESCE(max_retries, 3) FROM getcomics_config WHERE id = 1").Scan(&retryCap); err != nil {
		retryCap = 3
	}
	if retryCap < 1 {
		retryCap = 1
	}

	hRows, err := s.db.QueryContext(ctx, `
		SELECT guid, release_title, status, COALESCE(failed_attempts, 0)
		FROM download_history`)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	failedGUIDAttempts := make(map[string]int)
	failedTitleAttempts := make(map[string]int)
	for hRows.Next() {
		var guid, title, status string
		var attempts int
		if scanErr := hRows.Scan(&guid, &title, &status, &attempts); scanErr == nil {
			g := strings.TrimSpace(guid)
			nt := normalizeForMatch(title)
			if status == "failed" {
				if attempts < 1 {
					attempts = 1
				}
				if g != "" {
					failedGUIDAttempts[g] += attempts
				}
				if nt != "" {
					failedTitleAttempts[nt] += attempts
				}
				continue
			}
			if g != "" {
				grabbedGUIDs[g] = true
			}
			if nt != "" {
				grabbedTitles[nt] = true
			}
		}
	}
	_ = hRows.Close()

	for g, cnt := range failedGUIDAttempts {
		if cnt >= retryCap {
			grabbedGUIDs[g] = true
		}
	}
	for nt, cnt := range failedTitleAttempts {
		if cnt >= retryCap {
			grabbedTitles[nt] = true
		}
	}

	return seriesCandidates, seriesByID, issuesBySeries, grabbedGUIDs, grabbedTitles, nil
}

func isRegularIssueType(issueType string) bool {
	return issueType == "" || issueType == "volume" || issueType == "issue" || issueType == "oneshot"
}

func issueTypeMatchesRelease(issueType, releaseType string) bool {
	switch releaseType {
	case "special":
		return issueType == "special"
	case "omnibus":
		return issueType == "omnibus"
	case "volume":
		return isRegularIssueType(issueType)
	default:
		return true
	}
}

func matchRSSSingleIssue(rel indexer.Release, seriesTitles []string, issues []rssIssueRow) *rssIssueRow {
	resolved := indexer.ResolveParsedForSeries(rel.Title, rel.Parsed, seriesTitles...)
	parsedNum := normalizeIssueKey(resolved.IssueNumber)
	if parsedNum != "" {
		// Exact issue number match respecting issue type so a volume release (T01)
		// never accidentally grabs a Special (HS) or Omnibus with the same number.
		for i := range issues {
			if indexer.IssueNumbersMatch(issues[i].issueType, issues[i].normNum, parsedNum) && issueTypeMatchesRelease(issues[i].issueType, resolved.IssueType) {
				return &issues[i]
			}
		}
		return nil
	}

	// Fallback: non-generic album title contained as a whole phrase in release title,
	// excluding issue titles that merely repeat the series title itself (e.g. Issue #1 titled "Saga").
	excluded := make(map[string]bool, len(seriesTitles)*2)
	for _, st := range seriesTitles {
		if raw := indexer.FoldForTitleMatch(st); raw != "" {
			excluded[raw] = true
		}
		if clean := indexer.FoldForTitleMatch(indexer.NormalizeSearchTitle(st)); clean != "" {
			excluded[clean] = true
		}
	}
	foldedRel := indexer.FoldForTitleMatch(rel.Title)
	if foldedRel != "" {
		bestLen := 0
		var best *rssIssueRow
		for i := range issues {
			iss := &issues[i]
			if iss.foldedName == "" || !issueTypeMatchesRelease(iss.issueType, rel.Parsed.IssueType) {
				continue
			}
			if excluded[iss.foldedName] {
				continue
			}
			if len(iss.foldedName) > bestLen && containsWholePhrase(foldedRel, iss.foldedName) {
				bestLen = len(iss.foldedName)
				best = iss
			}
		}
		if best != nil {
			return best
		}
	}

	// Standalone one-shot / sole single-issue fallback (e.g. Bedetheque oneshot or Comic Vine
	// single-issue one-shot listed as #1 with issue_type='issue'): when the release has no explicit
	// volume/special/omnibus number and no conflicting standalone issue number, match directly.
	if rel.Parsed.IssueType == "volume" && !indexer.HasStandaloneIssueNumber(rel.Title, seriesTitles...) {
		var sole *rssIssueRow
		regularCount := 0
		for i := range issues {
			if isRegularIssueType(issues[i].issueType) {
				sole = &issues[i]
				regularCount++
			}
		}
		if regularCount == 1 && sole != nil && (sole.issueType == "oneshot" || sole.normNum == "1") {
			return sole
		}
	}
	return nil
}

func (s *Service) executeRSSSync(ctx context.Context, cfg RSSSyncSettings, dryRun bool) (*RSSSyncResult, error) {
	if s.indexers == nil {
		return &RSSSyncResult{DryRun: dryRun, Settings: cfg, Items: []RSSSyncItemDecision{}}, nil
	}

	// Load DB matching context upfront (all rows closed before network I/O!).
	seriesCandidates, seriesByID, issuesBySeries, grabbedGUIDs, grabbedTitles, err := s.loadRSSMatchingContext(ctx)
	if err != nil {
		return nil, err
	}

	feed, err := s.indexers.FetchRSSFeed(ctx)
	if err != nil {
		return nil, err
	}

	decisions := make([]RSSSyncItemDecision, len(feed))
	type singleCandidate struct {
		idx      int
		seriesID string
		issueID  string
		score    int
		seeders  int
	}
	type packCandidate struct {
		idx             int
		seriesID        string
		wantedIssueIDs  []string
		score           int
		seeders         int
	}

	singleByTarget := make(map[string][]singleCandidate)
	var packCandidates []packCandidate

	for i, rel := range feed {
		d := RSSSyncItemDecision{
			GUID:        rel.GUID,
			Title:       rel.Title,
			Indexer:     rel.Indexer,
			Protocol:    rel.Protocol,
			DownloadURL: rel.DownloadURL,
			SizeBytes:   rel.SizeBytes,
			Seeders:     rel.Seeders,
			PublishDate: rel.PublishDate,
			Parsed:      rel.Parsed,
			Decision:    "unmatched",
			Reason:      "No library series match",
		}

		seriesID := matchSeriesStrict(seriesCandidates, rel.Title)
		if seriesID == "" {
			decisions[i] = d
			continue
		}

		sm := seriesByID[seriesID]
		d.SeriesID = sm.id
		d.SeriesTitle = sm.title
		d.SeriesLanguage = sm.effectiveLang

		if !sm.monitored {
			d.Decision = "skip"
			d.Reason = "Series not monitored"
			decisions[i] = d
			continue
		}

		issues := issuesBySeries[seriesID]

		// Helper for common release-level filters (history, strict language, min seeders).
		checkReleaseFilters := func() (ok bool, reason string) {
			if g := strings.TrimSpace(rel.GUID); g != "" && grabbedGUIDs[g] {
				return false, "Already grabbed (GUID in history)"
			}
			if nt := normalizeForMatch(rel.Title); nt != "" && grabbedTitles[nt] {
				return false, "Already grabbed (title in history)"
			}
			// Hard per-series language filter: reject known mismatched languages.
			relLang := strings.ToUpper(strings.TrimSpace(rel.Parsed.Language))
			if relLang != "" && relLang != "MULTI" && sm.effectiveLang != "" && relLang != sm.effectiveLang {
				return false, fmt.Sprintf("Language mismatch (%s ≠ series %s)", relLang, sm.effectiveLang)
			}
			if rel.Protocol == "torrent" && rel.Seeders < cfg.MinSeeders {
				return false, fmt.Sprintf("Below min seeders (%d < %d)", rel.Seeders, cfg.MinSeeders)
			}
			if strings.TrimSpace(rel.DownloadURL) == "" {
				return false, "Missing download URL"
			}
			return true, ""
		}

		effScore := rel.Parsed.Score
		if sm.effectiveLang != "" && strings.EqualFold(rel.Parsed.Language, sm.effectiveLang) {
			// Mild tie-breaker favoring explicitly matching language over untagged releases of same format.
			effScore += 5
		}

		if rel.Parsed.IsPack {
			packTotal := rel.Parsed.PackEnd - rel.Parsed.PackStart + 1
			if packTotal < 2 {
				packTotal = 2
			}
			var wantedIDs []string
			var wantedNums []string
			downloadingCount := 0
			ownedCount := 0
			var packMinYear, packMaxYear int
			for _, iss := range issues {
				if !isRegularIssueType(iss.issueType) {
					continue
				}
				if !rel.Parsed.CoversIssue(iss.number) {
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
				if iss.hasFile {
					ownedCount++
					continue
				}
				if !iss.monitored {
					continue
				}
				if iss.status == "downloading" {
					downloadingCount++
					continue
				}
				if iss.status == "wanted" {
					wantedIDs = append(wantedIDs, iss.id)
					wantedNums = append(wantedNums, "#"+iss.number)
				}
			}

			if len(wantedNums) > 0 {
				sort.Slice(wantedNums, func(a, b int) bool {
					na, _ := strconv.Atoi(strings.TrimPrefix(wantedNums[a], "#"))
					nb, _ := strconv.Atoi(strings.TrimPrefix(wantedNums[b], "#"))
					return na < nb
				})
				d.TargetLabel = fmt.Sprintf("%s (%d/%d wanted: %s)", rel.Parsed.PackLabel, len(wantedIDs), packTotal, strings.Join(wantedNums, ", "))
			} else {
				d.TargetLabel = fmt.Sprintf("%s (0/%d wanted)", rel.Parsed.PackLabel, packTotal)
			}

			if len(wantedIDs) == 0 {
				d.Decision = "skip"
				switch {
				case downloadingCount > 0:
					d.Reason = "Covered issue(s) already downloading"
				case ownedCount > 0:
					d.Reason = "Covered issues already on disk"
				default:
					d.Reason = "No monitored wanted issues in pack"
				}
				decisions[i] = d
				continue
			}

			if ok, reason := checkReleaseFilters(); !ok {
				d.Decision = "skip"
				d.Reason = reason
				decisions[i] = d
				continue
			}

			relYears := indexer.ExtractReleaseYears(rel.Title, sm.allTitles()...)
			if ok, badYear := indexer.ReleaseYearsMatchPack(relYears, packMinYear, packMaxYear, sm.startYear); !ok {
				d.Decision = "skip"
				if relYears.SeriesYear == badYear && sm.startYear > 0 {
					d.Reason = fmt.Sprintf("Year mismatch (%d ≠ series %d)", badYear, sm.startYear)
				} else if packMinYear > 0 && packMaxYear > packMinYear {
					d.Reason = fmt.Sprintf("Year mismatch (%d ≠ issues %d–%d)", badYear, packMinYear, packMaxYear)
				} else if packMinYear > 0 {
					d.Reason = fmt.Sprintf("Year mismatch (%d ≠ issues %d)", badYear, packMinYear)
				} else {
					d.Reason = fmt.Sprintf("Year mismatch (%d < series %d)", badYear, sm.startYear)
				}
				decisions[i] = d
				continue
			}

			switch cfg.PackPolicy {
			case RSSPackPolicySkip:
				d.Decision = "skip"
				d.Reason = "Skipped by pack policy (single issues only)"
				decisions[i] = d
				continue
			case RSSPackPolicyMajority:
				if len(wantedIDs)*2 < packTotal {
					d.Decision = "skip"
					d.Reason = fmt.Sprintf("Pack below 50%% wanted (%d/%d)", len(wantedIDs), packTotal)
					decisions[i] = d
					continue
				}
			}

			decisions[i] = d
			packCandidates = append(packCandidates, packCandidate{
				idx:            i,
				seriesID:       sm.id,
				wantedIssueIDs: wantedIDs,
				score:          effScore,
				seeders:        rel.Seeders,
			})
			continue
		}

		// Single issue match.
		matched := matchRSSSingleIssue(rel, sm.allTitles(), issues)
		if matched == nil {
			d.Decision = "unmatched"
			d.Reason = "Series matched, but no matching issue number/title"
			decisions[i] = d
			continue
		}

		d.IssueID = matched.id
		d.TargetLabel = "#" + matched.number
		if matched.title != "" && !indexer.IsGenericIssueTitle(matched.title, matched.number) {
			d.TargetLabel = fmt.Sprintf("#%s — %s", matched.number, matched.title)
		}

		switch {
		case matched.hasFile:
			d.Decision = "skip"
			d.Reason = "Already on disk"
			decisions[i] = d
			continue
		case !matched.monitored:
			d.Decision = "skip"
			d.Reason = "Issue not monitored"
			decisions[i] = d
			continue
		case matched.status == "downloading":
			d.Decision = "skip"
			d.Reason = "Already downloading"
			decisions[i] = d
			continue
		case matched.status != "wanted":
			d.Decision = "skip"
			d.Reason = fmt.Sprintf("Issue status is %s", matched.status)
			decisions[i] = d
			continue
		}

		if ok, reason := checkReleaseFilters(); !ok {
			d.Decision = "skip"
			d.Reason = reason
			decisions[i] = d
			continue
		}

		relYears := indexer.ExtractReleaseYears(rel.Title, sm.allTitles()...)
		if ok, badYear := indexer.ReleaseYearsMatchIssue(relYears, matched.releaseYear, sm.startYear); !ok {
			d.Decision = "skip"
			if relYears.SeriesYear == badYear && sm.startYear > 0 {
				d.Reason = fmt.Sprintf("Year mismatch (%d ≠ series %d)", badYear, sm.startYear)
			} else if matched.releaseYear > 0 {
				d.Reason = fmt.Sprintf("Year mismatch (%d ≠ issue %d)", badYear, matched.releaseYear)
			} else {
				d.Reason = fmt.Sprintf("Year mismatch (%d < series %d)", badYear, sm.startYear)
			}
			decisions[i] = d
			continue
		}

		decisions[i] = d
		key := sm.id + "|" + matched.id
		singleByTarget[key] = append(singleByTarget[key], singleCandidate{
			idx:      i,
			seriesID: sm.id,
			issueID:  matched.id,
			score:    effScore,
			seeders:  rel.Seeders,
		})
	}

	// Second pass: select the single best release for each target issue.
	coveredIssues := make(map[string]bool)
	var winningIndexes []int

	for _, group := range singleByTarget {
		sort.SliceStable(group, func(a, b int) bool {
			if group[a].score != group[b].score {
				return group[a].score > group[b].score
			}
			return group[a].seeders > group[b].seeders
		})
		winner := group[0]
		decisions[winner.idx].Decision = "grab"
		decisions[winner.idx].Reason = "Best quality match"
		coveredIssues[winner.issueID] = true
		winningIndexes = append(winningIndexes, winner.idx)

		bestFmt := strings.ToUpper(decisions[winner.idx].Parsed.Format)
		if bestFmt == "" || bestFmt == "UNKNOWN" {
			bestFmt = "higher-ranked"
		}
		for _, loser := range group[1:] {
			decisions[loser.idx].Decision = "skip"
			decisions[loser.idx].Reason = fmt.Sprintf("Lower quality than %s release", bestFmt)
		}
	}

	// Third pass: evaluate eligible packs (prefer packs with more wanted issues, then quality & seeders).
	// Reject any pack that overlaps an issue already selected in this run to avoid duplicate downloads.
	packWantedByIdx := make(map[int][]string, len(packCandidates))
	sort.SliceStable(packCandidates, func(a, b int) bool {
		if len(packCandidates[a].wantedIssueIDs) != len(packCandidates[b].wantedIssueIDs) {
			return len(packCandidates[a].wantedIssueIDs) > len(packCandidates[b].wantedIssueIDs)
		}
		if packCandidates[a].score != packCandidates[b].score {
			return packCandidates[a].score > packCandidates[b].score
		}
		return packCandidates[a].seeders > packCandidates[b].seeders
	})
	for _, pc := range packCandidates {
		overlaps := false
		for _, iid := range pc.wantedIssueIDs {
			if coveredIssues[iid] {
				overlaps = true
				break
			}
		}
		if overlaps {
			decisions[pc.idx].Decision = "skip"
			decisions[pc.idx].Reason = "Overlaps with another selected release in this feed"
			continue
		}
		decisions[pc.idx].Decision = "grab"
		decisions[pc.idx].Reason = fmt.Sprintf("Would grab pack (%d wanted)", len(pc.wantedIssueIDs))
		packWantedByIdx[pc.idx] = pc.wantedIssueIDs
		for _, iid := range pc.wantedIssueIDs {
			coveredIssues[iid] = true
		}
		winningIndexes = append(winningIndexes, pc.idx)
	}

	// Execute actual grabs when not in dry-run mode.
	if !dryRun && s.downloaders != nil {
		for _, idx := range winningIndexes {
			d := &decisions[idx]
			clientName, grabErr := s.downloaders.GrabRelease(ctx, downloader.GrabInput{
				SeriesID:    d.SeriesID,
				IssueID:     d.IssueID,
				IssueIDs:    packWantedByIdx[idx],
				GUID:        d.GUID,
				Title:       d.Title,
				Indexer:     d.Indexer,
				Protocol:    d.Protocol,
				DownloadURL: d.DownloadURL,
			})
			if grabErr != nil {
				d.Decision = "skip"
				d.Reason = "Grab failed: " + grabErr.Error()
				continue
			}
			d.Grabbed = true
			d.Reason = "Grabbed → " + clientName
			s.NotifyGrab()
			if s.notifier != nil {
				_ = s.notifier.DispatchEvent(ctx, notify.Event{
					Type:           notify.EventGrab,
					SeriesID:       d.SeriesID,
					IssueID:        d.IssueID,
					IssueIDs:       packWantedByIdx[idx],
					SeriesTitle:    d.SeriesTitle,
					IssueLabel:     d.TargetLabel,
					ReleaseTitle:   d.Title,
					DownloadClient: clientName,
					Indexer:        d.Indexer,
					Protocol:       d.Protocol,
					GrabSource:     "RSS Sync",
					SizeBytes:      d.SizeBytes,
				})
			}
		}
	}

	res := &RSSSyncResult{
		DryRun:       dryRun,
		Settings:     cfg,
		ScannedCount: len(decisions),
		Items:        decisions,
	}
	for _, d := range decisions {
		switch d.Decision {
		case "grab":
			res.GrabCount++
		case "skip":
			res.SkippedCount++
		default:
			res.UnmatchedCount++
		}
	}
	return res, nil
}
