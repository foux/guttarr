package library

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/guttarr/guttarr/internal/metadata"
)

// MonitoringRule holds the effective monitoring policy for a series or root folder.
type MonitoringRule struct {
	Policy           string
	MonitorSpecials  bool
	MonitorOmnibuses bool
	Inherited        bool
}

// UpdateSeriesMonitoringInput updates monitoring flags, policy overrides, and/or language override on an existing series.
type UpdateSeriesMonitoringInput struct {
	Monitored        *bool
	Inherit          *bool
	MonitorPolicy    string // "", "inherit", "main_only", "all", "future", "none"
	MonitorSpecials  *bool
	MonitorOmnibuses *bool
	ApplyToExisting  bool
	LanguageISO      *string
	SearchAliases    *[]string
	CustomTitle      *string
}

func resolvePolicyInput(
	rfRule MonitoringRule,
	rawPolicy string,
	specialsPtr *bool,
	omnibusesPtr *bool,
	explicitInherit bool,
) (storedPolicy string, storedSpecials sql.NullInt64, storedOmnibuses sql.NullInt64, effective MonitoringRule, err error) {
	p := strings.ToLower(strings.TrimSpace(rawPolicy))

	if explicitInherit || ((p == "" || p == "inherit") && specialsPtr == nil && omnibusesPtr == nil) {
		eff := rfRule
		eff.Inherited = true
		return "", sql.NullInt64{}, sql.NullInt64{}, eff, nil
	}

	if p == "" || p == "inherit" {
		p = rfRule.Policy
	}

	switch p {
	case "main_only", "all", "future", "none":
	default:
		return "", sql.NullInt64{}, sql.NullInt64{}, MonitoringRule{}, fmt.Errorf(
			"%w: monitor_policy must be one of inherit, main_only, all, future, none", ErrValidation,
		)
	}

	var spec, omni bool
	switch p {
	case "none":
		spec = false
		omni = false
	case "all":
		spec = true
		if specialsPtr != nil {
			spec = *specialsPtr
		}
		omni = true
		if omnibusesPtr != nil {
			omni = *omnibusesPtr
		}
	default: // "main_only", "future"
		if specialsPtr != nil {
			spec = *specialsPtr
		}
		if omnibusesPtr != nil {
			omni = *omnibusesPtr
		}
	}

	eff := MonitoringRule{
		Policy:           p,
		MonitorSpecials:  spec,
		MonitorOmnibuses: omni,
		Inherited:        false,
	}
	return p, sql.NullInt64{Int64: int64(boolToInt(spec)), Valid: true}, sql.NullInt64{Int64: int64(boolToInt(omni)), Valid: true}, eff, nil
}

func computeEffectiveRule(
	seriesPolicy string,
	seriesSpecials sql.NullInt64,
	seriesOmnibuses sql.NullInt64,
	rfPolicy string,
	rfSpecials int,
	rfOmnibuses int,
) MonitoringRule {
	if seriesPolicy == "" {
		return MonitoringRule{
			Policy:           normalizePolicyName(rfPolicy),
			MonitorSpecials:  rfSpecials == 1,
			MonitorOmnibuses: rfOmnibuses == 1,
			Inherited:        true,
		}
	}
	p := normalizePolicyName(seriesPolicy)
	if p == "none" {
		return MonitoringRule{Policy: "none", MonitorSpecials: false, MonitorOmnibuses: false, Inherited: false}
	}
	spec := seriesSpecials.Valid && seriesSpecials.Int64 == 1
	omni := seriesOmnibuses.Valid && seriesOmnibuses.Int64 == 1
	return MonitoringRule{
		Policy:           p,
		MonitorSpecials:  spec,
		MonitorOmnibuses: omni,
		Inherited:        false,
	}
}

func normalizePolicyName(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "all", "future", "none", "main_only":
		return strings.ToLower(strings.TrimSpace(p))
	default:
		return "main_only"
	}
}

// shouldMonitorIssue evaluates whether an issue should be monitored under the given rule.
// cutoff is used only when rule.Policy == "future" (today on AddSeries, series.CreatedAt on RefreshSeries).
func shouldMonitorIssue(issueType string, releaseDate string, rule MonitoringRule, cutoff time.Time) bool {
	if rule.Policy == "none" {
		return false
	}
	switch normalizeIssueType(issueType) {
	case "special":
		if !rule.MonitorSpecials {
			return false
		}
	case "omnibus":
		if !rule.MonitorOmnibuses {
			return false
		}
	}
	if rule.Policy == "future" {
		return isReleaseAfter(releaseDate, cutoff)
	}
	return true
}

// shouldMonitorNewIssueOnRefresh evaluates whether a newly discovered issue during RefreshSeries
// should be monitored. Unlike AddSeries, if a provider (e.g. MangaDex) omits release_date on a
// brand-new volume discovered after the series was added, policy "future" treats it as a new
// release so upcoming volumes are tracked automatically.
func shouldMonitorNewIssueOnRefresh(issueType string, releaseDate string, rule MonitoringRule, cutoff time.Time) bool {
	if strings.TrimSpace(releaseDate) != "" || rule.Policy != "future" {
		return shouldMonitorIssue(issueType, releaseDate, rule, cutoff)
	}
	switch normalizeIssueType(issueType) {
	case "special":
		return rule.MonitorSpecials
	case "omnibus":
		return rule.MonitorOmnibuses
	default:
		return true
	}
}

// isReleaseAfter returns true if releaseDate represents a date strictly after cutoff (UTC calendar date).
// Supports YYYY-MM-DD, YYYY-MM, MM/YYYY, and YYYY. Empty or unparseable dates return false.
func isReleaseAfter(releaseDate string, cutoff time.Time) bool {
	s := strings.TrimSpace(releaseDate)
	if s == "" {
		return false
	}
	c := cutoff.UTC()
	cy, cm, cd := c.Year(), int(c.Month()), c.Day()

	if t, err := time.Parse("2006-01-02", s); err == nil {
		y, m, d := t.Year(), int(t.Month()), t.Day()
		if y != cy {
			return y > cy
		}
		if m != cm {
			return m > cm
		}
		return d > cd
	}
	if t, err := time.Parse("2006-01", s); err == nil {
		y, m := t.Year(), int(t.Month())
		if y != cy {
			return y > cy
		}
		return m > cm
	}
	if t, err := time.Parse("01/2006", s); err == nil {
		y, m := t.Year(), int(t.Month())
		if y != cy {
			return y > cy
		}
		return m > cm
	}
	if len(s) == 4 {
		if y, err := strconv.Atoi(s); err == nil && y >= 1900 && y <= 2999 {
			return y > cy
		}
	}
	return false
}

// UpdateSeriesMonitoring updates a series' monitored flag and/or monitoring policy,
// optionally re-applying the effective policy to existing undownloaded issues.
func (s *Service) UpdateSeriesMonitoring(ctx context.Context, id string, in UpdateSeriesMonitoringInput) (*SeriesDetail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var rfPolicy string
	var rfSpec, rfOmni int
	var curMon int
	var curTitle, curCustomTitle, curPolicy, curLang, curAliasesRaw string
	var curSpec, curOmni sql.NullInt64

	err = tx.QueryRowContext(ctx, `
		SELECT s.title, COALESCE(s.custom_title, ''), s.monitored, s.monitor_policy, s.monitor_specials, s.monitor_omnibuses, s.language_iso,
		       COALESCE(s.search_aliases, '[]'),
		       rf.default_monitor_policy, rf.default_monitor_specials, rf.default_monitor_omnibuses
		FROM series s
		JOIN root_folders rf ON rf.id = s.root_folder_id
		WHERE s.id = ?`, id,
	).Scan(&curTitle, &curCustomTitle, &curMon, &curPolicy, &curSpec, &curOmni, &curLang, &curAliasesRaw, &rfPolicy, &rfSpec, &rfOmni)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("load series monitoring state: %w", err)
	}

	nextCustomTitle := curCustomTitle
	if in.CustomTitle != nil {
		normTitle, titleErr := normalizeCustomTitle(*in.CustomTitle)
		if titleErr != nil {
			return nil, titleErr
		}
		nextCustomTitle = normTitle
	}
	nextSortTitle := computeSortTitle(effectiveSeriesTitle(curTitle, nextCustomTitle))

	nextAliasesRaw := curAliasesRaw
	if in.SearchAliases != nil {
		normAliases, aliasErr := normalizeSearchAliases(*in.SearchAliases)
		if aliasErr != nil {
			return nil, aliasErr
		}
		nextAliasesRaw = marshalSearchAliases(normAliases)
	}

	nextLang := curLang
	if in.LanguageISO != nil {
		rawLang := strings.TrimSpace(*in.LanguageISO)
		if rawLang == "" {
			nextLang = ""
		} else {
			norm := metadata.NormalizeLanguageISO(rawLang)
			if norm == "" {
				return nil, fmt.Errorf("%w: language_iso must be a valid 2-letter ISO 639-1 code", ErrValidation)
			}
			nextLang = norm
		}
	}

	rfRule := MonitoringRule{
		Policy:           normalizePolicyName(rfPolicy),
		MonitorSpecials:  rfSpec == 1,
		MonitorOmnibuses: rfOmni == 1,
		Inherited:        true,
	}

	hasPolicyChange := (in.Inherit != nil && *in.Inherit) ||
		strings.TrimSpace(in.MonitorPolicy) != "" ||
		in.MonitorSpecials != nil ||
		in.MonitorOmnibuses != nil

	now := time.Now().UTC()
	nextMon := curMon == 1
	nextPolicy := curPolicy
	nextSpec := curSpec
	nextOmni := curOmni
	effective := computeEffectiveRule(curPolicy, curSpec, curOmni, rfPolicy, rfSpec, rfOmni)

	if hasPolicyChange {
		explicitInherit := in.Inherit != nil && *in.Inherit
		sp, ss, so, eff, err := resolvePolicyInput(rfRule, in.MonitorPolicy, in.MonitorSpecials, in.MonitorOmnibuses, explicitInherit)
		if err != nil {
			return nil, err
		}
		nextPolicy = sp
		nextSpec = ss
		nextOmni = so
		effective = eff
		nextMon = eff.Policy != "none"
	} else if in.Monitored != nil {
		nextMon = *in.Monitored
		if nextMon && effective.Policy == "none" {
			// Re-enabling monitoring on a series that had policy 'none' restores inheritance.
			nextPolicy = ""
			nextSpec = sql.NullInt64{}
			nextOmni = sql.NullInt64{}
			effective = rfRule
		}
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE series
		SET custom_title = ?, sort_title = ?, monitored = ?, monitor_policy = ?, monitor_specials = ?, monitor_omnibuses = ?, language_iso = ?, search_aliases = ?, updated_at = ?
		WHERE id = ?`,
		nextCustomTitle, nextSortTitle, boolToInt(nextMon), nextPolicy, nextSpec, nextOmni, nextLang, nextAliasesRaw, now, id,
	)
	if err != nil {
		return nil, fmt.Errorf("update series monitoring: %w", err)
	}

	if in.ApplyToExisting {
		type issueRow struct {
			id          string
			issueType   string
			releaseDate string
			status      string
		}
		rows, err := tx.QueryContext(ctx, `
			SELECT id, issue_type, release_date, status
			FROM issues
			WHERE series_id = ?`, id)
		if err != nil {
			return nil, fmt.Errorf("load issues for policy apply: %w", err)
		}
		items := make([]issueRow, 0)
		for rows.Next() {
			var r issueRow
			if err := rows.Scan(&r.id, &r.issueType, &r.releaseDate, &r.status); err != nil {
				_ = rows.Close()
				return nil, err
			}
			items = append(items, r)
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		_ = rows.Close()

		for _, it := range items {
			if it.status == "downloaded" {
				continue
			}
			mon := nextMon && shouldMonitorIssue(it.issueType, it.releaseDate, effective, now)
			status := nextStatusForMonitorToggle(it.status, mon)
			if _, err := tx.ExecContext(ctx, `
				UPDATE issues SET monitored = ?, status = ?, updated_at = ? WHERE id = ?`,
				boolToInt(mon), status, now, it.id,
			); err != nil {
				return nil, fmt.Errorf("apply monitoring policy to issue %s: %w", it.id, err)
			}
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit series monitoring: %w", err)
	}

	return s.GetSeries(ctx, id)
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
