package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/guttarr/guttarr/internal/redact"
)

// MetronProvider fetches US and international comics metadata from metron.cloud.
type MetronProvider struct {
	client *http.Client
}

// NewMetronProvider constructs a Metron metadata provider.
func NewMetronProvider(client *http.Client) *MetronProvider {
	return &MetronProvider{client: client}
}

func (p *MetronProvider) ID() string          { return "metron" }
func (p *MetronProvider) DisplayName() string { return "Metron" }
func (p *MetronProvider) AuthType() string    { return AuthTypeBasic }

func validateMetronCreds(cfg ProviderConfig) error {
	if strings.TrimSpace(cfg.Username) == "" || strings.TrimSpace(cfg.APIKey) == "" {
		return errors.New("metron username and password are required")
	}
	return nil
}

func (p *MetronProvider) TestConnection(ctx context.Context, cfg ProviderConfig) (*TestResult, error) {
	if err := validateMetronCreds(cfg); err != nil {
		return nil, err
	}

	start := time.Now()
	endpoint := fmt.Sprintf("%s/publisher/?page=1", strings.TrimRight(cfg.BaseURL, "/"))
	var payload struct {
		Count int `json:"count"`
	}
	if err := p.getJSON(ctx, cfg, endpoint, &payload); err != nil {
		return nil, err
	}

	return &TestResult{
		OK:        true,
		LatencyMS: time.Since(start).Milliseconds(),
		Message:   "Metron credentials valid",
	}, nil
}

func (p *MetronProvider) SearchSeries(ctx context.Context, cfg ProviderConfig, query string) ([]SeriesSearchResult, error) {
	if err := validateMetronCreds(cfg); err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/series/?name=%s",
		strings.TrimRight(cfg.BaseURL, "/"), url.QueryEscape(strings.TrimSpace(query)))

	var payload struct {
		Results []struct {
			ID          int    `json:"id"`
			Series      string `json:"series"`
			Name        string `json:"name"`
			YearBegan   int    `json:"year_began"`
			IssueCount  int    `json:"issue_count"`
			Image       string `json:"image"`
			Desc        string `json:"desc"`
			ResourceURL string `json:"resource_url"`
			Publisher   *struct {
				Name string `json:"name"`
			} `json:"publisher"`
		} `json:"results"`
	}
	if err := p.getJSON(ctx, cfg, endpoint, &payload); err != nil {
		return nil, err
	}

	results := make([]SeriesSearchResult, 0, len(payload.Results))
	for _, r := range payload.Results {
		title := strings.TrimSpace(r.Name)
		if title == "" {
			title = strings.TrimSpace(r.Series)
		}
		pub := ""
		if r.Publisher != nil {
			pub = strings.TrimSpace(r.Publisher.Name)
		}
		extURL := strings.TrimSpace(r.ResourceURL)
		if extURL == "" && r.ID > 0 {
			extURL = fmt.Sprintf("https://metron.cloud/series/%d/", r.ID)
		}
		results = append(results, SeriesSearchResult{
			Provider:    p.ID(),
			ExternalID:  strconv.Itoa(r.ID),
			ExternalURL: extURL,
			Title:       title,
			Publisher:   pub,
			StartYear:   r.YearBegan,
			IssueCount:  r.IssueCount,
			Synopsis:    cleanWhitespace(r.Desc),
			CoverURL:    strings.TrimSpace(r.Image),
			MediaType:   "comic",
		})
	}
	return results, nil
}

func (p *MetronProvider) GetSeries(ctx context.Context, cfg ProviderConfig, externalID string) (*SeriesDetails, error) {
	if err := validateMetronCreds(cfg); err != nil {
		return nil, err
	}

	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	seriesURL := fmt.Sprintf("%s/series/%s/", baseURL, url.PathEscape(strings.TrimSpace(externalID)))

	var sPayload struct {
		ID          int    `json:"id"`
		Name        string `json:"name"`
		Series      string `json:"series"`
		YearBegan   int    `json:"year_began"`
		YearEnd     *int   `json:"year_end"`
		Desc        string `json:"desc"`
		Image       string `json:"image"`
		ResourceURL string `json:"resource_url"`
		SeriesType  *struct {
			Name string `json:"name"`
		} `json:"series_type"`
		Publisher *struct {
			Name string `json:"name"`
		} `json:"publisher"`
		Imprint *struct {
			Name string `json:"name"`
		} `json:"imprint"`
		Genres []struct {
			Name string `json:"name"`
		} `json:"genres"`
	}
	if err := p.getJSON(ctx, cfg, seriesURL, &sPayload); err != nil {
		return nil, err
	}

	title := strings.TrimSpace(sPayload.Name)
	if title == "" {
		title = strings.TrimSpace(sPayload.Series)
	}
	pub := ""
	if sPayload.Publisher != nil {
		pub = strings.TrimSpace(sPayload.Publisher.Name)
	}
	imprint := ""
	if sPayload.Imprint != nil {
		imprint = strings.TrimSpace(sPayload.Imprint.Name)
	}
	seriesTypeName := ""
	if sPayload.SeriesType != nil {
		seriesTypeName = strings.TrimSpace(sPayload.SeriesType.Name)
	}
	status := "continuing"
	if sPayload.YearEnd != nil && *sPayload.YearEnd > 0 {
		status = "ended"
	}
	lowerSeriesType := strings.ToLower(seriesTypeName)
	if strings.Contains(lowerSeriesType, "one-shot") || strings.Contains(lowerSeriesType, "one shot") {
		status = "ended"
	}
	genres := ""
	for _, g := range sPayload.Genres {
		genres = AppendUniqueCSV(genres, g.Name)
	}

	issues := make([]IssueMetadata, 0)
	nextURL := fmt.Sprintf("%s/issue/?series_id=%s", baseURL, url.QueryEscape(strings.TrimSpace(externalID)))
	const maxPages = 50

	for page := 0; page < maxPages && nextURL != ""; page++ {
		var listPayload struct {
			Next    *string `json:"next"`
			Results []struct {
				ID          int             `json:"id"`
				Number      string          `json:"number"`
				Issue       string          `json:"issue"`
				Name        json.RawMessage `json:"name"`
				CoverDate   string          `json:"cover_date"`
				StoreDate   string          `json:"store_date"`
				Image       string          `json:"image"`
				ResourceURL string          `json:"resource_url"`
			} `json:"results"`
		}
		if err := p.getJSON(ctx, cfg, nextURL, &listPayload); err != nil {
			return nil, err
		}

		for _, it := range listPayload.Results {
			num := strings.TrimSpace(it.Number)
			if num == "" {
				num = strconv.Itoa(len(issues) + 1)
			}
			relDate := strings.TrimSpace(it.StoreDate)
			if relDate == "" {
				relDate = strings.TrimSpace(it.CoverDate)
			}
			issTitle := parseMetronStringOrList(it.Name)
			extURL := strings.TrimSpace(it.ResourceURL)
			if extURL == "" && it.ID > 0 {
				extURL = fmt.Sprintf("https://metron.cloud/issue/%d/", it.ID)
			}
			issues = append(issues, IssueMetadata{
				ExternalID:  strconv.Itoa(it.ID),
				ExternalURL: extURL,
				Number:      num,
				SortOrder:   parseSortOrder(num, len(issues)+1),
				IssueType:   classifyMetronIssueType(seriesTypeName, num),
				Title:       issTitle,
				ReleaseDate: relDate,
				CoverURL:    strings.TrimSpace(it.Image),
			})
		}

		if listPayload.Next != nil && strings.TrimSpace(*listPayload.Next) != "" {
			candidate := strings.TrimSpace(*listPayload.Next)
			if err := validateSameOriginURL(baseURL, candidate); err != nil {
				return nil, fmt.Errorf("metron pagination URL rejected: %w", err)
			}
			nextURL = candidate
		} else {
			nextURL = ""
		}
	}
	if nextURL != "" {
		return nil, fmt.Errorf("metron series %s exceeded pagination limit (%d pages)", externalID, maxPages)
	}
	sortIssues(issues)

	cover := strings.TrimSpace(sPayload.Image)
	if cover == "" && len(issues) > 0 {
		for _, iss := range issues {
			if iss.CoverURL != "" {
				cover = iss.CoverURL
				break
			}
		}
	}

	extURL := strings.TrimSpace(sPayload.ResourceURL)
	if extURL == "" && sPayload.ID > 0 {
		extURL = fmt.Sprintf("https://metron.cloud/series/%d/", sPayload.ID)
	}

	return &SeriesDetails{
		Provider:    p.ID(),
		ExternalID:  strconv.Itoa(sPayload.ID),
		ExternalURL: extURL,
		Title:       title,
		Publisher:   pub,
		Imprint:     imprint,
		Status:      status,
		StartYear:   sPayload.YearBegan,
		Synopsis:    cleanWhitespace(sPayload.Desc),
		CoverURL:    cover,
		MediaType:   "comic",
		LanguageISO: "en",
		Genres:      genres,
		Issues:      issues,
	}, nil
}

// GetIssue implements IssueDetailProvider for Metron (/api/issue/{id}/).
func (p *MetronProvider) GetIssue(ctx context.Context, cfg ProviderConfig, externalID string) (*IssueMetadata, error) {
	if err := validateMetronCreds(cfg); err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s/issue/%s/", strings.TrimRight(cfg.BaseURL, "/"), url.PathEscape(strings.TrimSpace(externalID)))

	var payload struct {
		ID          int             `json:"id"`
		Number      string          `json:"number"`
		Name        json.RawMessage `json:"name"`
		Desc        string          `json:"desc"`
		CoverDate   string          `json:"cover_date"`
		StoreDate   string          `json:"store_date"`
		ISBN        string          `json:"isbn"`
		Image       string          `json:"image"`
		ResourceURL string          `json:"resource_url"`
		Rating      json.RawMessage `json:"rating"`
		Arcs        []struct {
			Name string `json:"name"`
		} `json:"arcs"`
		Characters []struct {
			Name string `json:"name"`
		} `json:"characters"`
		Teams []struct {
			Name string `json:"name"`
		} `json:"teams"`
		Credits []struct {
			Creator string          `json:"creator"`
			Role    json.RawMessage `json:"role"`
		} `json:"credits"`
	}
	if err := p.getJSON(ctx, cfg, endpoint, &payload); err != nil {
		return nil, err
	}

	relDate := strings.TrimSpace(payload.StoreDate)
	if relDate == "" {
		relDate = strings.TrimSpace(payload.CoverDate)
	}

	var writers, artists, inkers, colorists, letterers, coverArtists, editors string
	for _, cr := range payload.Credits {
		name := strings.TrimSpace(cr.Creator)
		if name == "" {
			continue
		}
		for _, role := range parseMetronRoles(cr.Role) {
			rl := strings.ToLower(role)
			switch {
			case strings.Contains(rl, "writer") || strings.Contains(rl, "script") || strings.Contains(rl, "plot"):
				writers = AppendUniqueCSV(writers, name)
			case strings.Contains(rl, "cover"):
				coverArtists = AppendUniqueCSV(coverArtists, name)
			case strings.Contains(rl, "pencil") || strings.Contains(rl, "artist") || strings.Contains(rl, "illustrat"):
				artists = AppendUniqueCSV(artists, name)
			case strings.Contains(rl, "inker") || strings.Contains(rl, "ink"):
				inkers = AppendUniqueCSV(inkers, name)
			case strings.Contains(rl, "color") || strings.Contains(rl, "colour"):
				colorists = AppendUniqueCSV(colorists, name)
			case strings.Contains(rl, "letter"):
				letterers = AppendUniqueCSV(letterers, name)
			case strings.Contains(rl, "editor"):
				editors = AppendUniqueCSV(editors, name)
			}
		}
	}

	var arcs, chars, teams string
	for _, a := range payload.Arcs {
		arcs = AppendUniqueCSV(arcs, a.Name)
	}
	for _, c := range payload.Characters {
		chars = AppendUniqueCSV(chars, c.Name)
	}
	for _, t := range payload.Teams {
		teams = AppendUniqueCSV(teams, t.Name)
	}

	num := strings.TrimSpace(payload.Number)
	extURL := strings.TrimSpace(payload.ResourceURL)
	if extURL == "" && payload.ID > 0 {
		extURL = fmt.Sprintf("https://metron.cloud/issue/%d/", payload.ID)
	}

	return &IssueMetadata{
		ExternalID:   strconv.Itoa(payload.ID),
		ExternalURL:  extURL,
		Number:       num,
		SortOrder:    parseSortOrder(num, 0),
		IssueType:    classifyMetronIssueType("", num),
		Title:        parseMetronStringOrList(payload.Name),
		Summary:      cleanWhitespace(payload.Desc),
		ReleaseDate:  relDate,
		ISBN:         strings.TrimSpace(payload.ISBN),
		Writers:      writers,
		Artists:      artists,
		Inkers:       inkers,
		Colorists:    colorists,
		Letterers:    letterers,
		CoverArtists: coverArtists,
		Editors:      editors,
		AgeRating:    parseMetronName(payload.Rating),
		Characters:   chars,
		Teams:        teams,
		StoryArc:     arcs,
		CoverURL:     strings.TrimSpace(payload.Image),
	}, nil
}

func (p *MetronProvider) getJSON(ctx context.Context, cfg ProviderConfig, endpoint string, out any) error {
	if err := validateMetronTransportURL(endpoint); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(strings.TrimSpace(cfg.Username), strings.TrimSpace(cfg.APIKey))
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")

	baseClient := p.client
	if baseClient == nil {
		baseClient = http.DefaultClient
	}
	safeClient := *baseClient
	origOrigin := endpoint
	safeClient.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		if err := validateMetronTransportURL(r.URL.String()); err != nil {
			return err
		}
		if err := validateSameOriginURL(origOrigin, r.URL.String()); err != nil {
			return err
		}
		return nil
	}

	resp, err := safeClient.Do(req)
	if err != nil {
		return fmt.Errorf("metron request failed: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("metron authentication failed (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode == http.StatusNotFound {
		return ErrSeriesNotFound
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return &RateLimitError{
			Provider:   p.ID(),
			StatusCode: resp.StatusCode,
			RetryAfter: ParseRetryAfter(resp.Header.Get("Retry-After"), 60*time.Second),
		}
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("metron HTTP %d", resp.StatusCode)
	}

	limited := io.LimitReader(resp.Body, maxMetadataBodyBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return err
	}
	if int64(len(body)) > maxMetadataBodyBytes {
		return fmt.Errorf("metron response exceeds %d bytes", maxMetadataBodyBytes)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode metron response: %w", err)
	}
	return nil
}

func validateMetronTransportURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" || u.Host == "" {
		return fmt.Errorf("invalid metron URL")
	}
	if strings.EqualFold(u.Scheme, "https") {
		return nil
	}
	if strings.EqualFold(u.Scheme, "http") && isLoopbackHost(u.Hostname()) {
		return nil
	}
	return fmt.Errorf("metron credentials require HTTPS (got %s://%s)", u.Scheme, u.Host)
}

func validateSameOriginURL(baseRaw, targetRaw string) error {
	base, err := url.Parse(strings.TrimSpace(baseRaw))
	if err != nil {
		return err
	}
	target, err := url.Parse(strings.TrimSpace(targetRaw))
	if err != nil {
		return err
	}
	if !strings.EqualFold(base.Scheme, target.Scheme) || !strings.EqualFold(base.Host, target.Host) {
		return fmt.Errorf("origin mismatch (%s://%s != %s://%s)", target.Scheme, target.Host, base.Scheme, base.Host)
	}
	return nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func classifyMetronIssueType(seriesType, num string) string {
	st := strings.ToLower(seriesType)
	n := strings.ToLower(num)
	switch {
	case strings.Contains(st, "omnibus") || strings.Contains(st, "hardcover") || strings.Contains(st, "hard cover") || strings.Contains(st, "trade paperback"):
		return "omnibus"
	case strings.Contains(st, "one-shot") || strings.Contains(st, "one shot"):
		return "oneshot"
	case strings.Contains(st, "annual") || strings.Contains(n, "annual") || strings.Contains(n, "special"):
		return "special"
	default:
		return "issue"
	}
}

func parseMetronStringOrList(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return cleanWhitespace(single)
	}
	var list []string
	if err := json.Unmarshal(raw, &list); err == nil {
		parts := make([]string, 0, len(list))
		for _, s := range list {
			if c := cleanWhitespace(s); c != "" {
				parts = append(parts, c)
			}
		}
		return strings.Join(parts, "; ")
	}
	return ""
}

func parseMetronName(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		return strings.TrimSpace(single)
	}
	var obj struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil {
		return strings.TrimSpace(obj.Name)
	}
	return ""
}

func parseMetronRoles(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil && strings.TrimSpace(single) != "" {
		return []string{strings.TrimSpace(single)}
	}
	var list []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &list); err == nil {
		out := make([]string, 0, len(list))
		for _, r := range list {
			if n := strings.TrimSpace(r.Name); n != "" {
				out = append(out, n)
			}
		}
		return out
	}
	var strList []string
	if err := json.Unmarshal(raw, &strList); err == nil {
		return strList
	}
	return nil
}
