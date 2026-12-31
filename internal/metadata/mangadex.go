package metadata

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/guttarr/guttarr/internal/redact"
)

const mangaDexUploadsBase = "https://uploads.mangadex.org"

// MangaDexProvider fetches Manga, Manhwa, and Manhua metadata from api.mangadex.org.
type MangaDexProvider struct {
	client *http.Client
}

// NewMangaDexProvider constructs a MangaDex metadata provider.
func NewMangaDexProvider(client *http.Client) *MangaDexProvider {
	return &MangaDexProvider{client: client}
}

func (p *MangaDexProvider) ID() string          { return "mangadex" }
func (p *MangaDexProvider) DisplayName() string { return "MangaDex" }
func (p *MangaDexProvider) AuthType() string    { return AuthTypeNone }

func (p *MangaDexProvider) TestConnection(ctx context.Context, cfg ProviderConfig) (*TestResult, error) {
	start := time.Now()
	endpoint := fmt.Sprintf("%s/ping", strings.TrimRight(cfg.BaseURL, "/"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := p.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("mangadex ping failed: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, &RateLimitError{
			Provider:   p.ID(),
			StatusCode: resp.StatusCode,
			RetryAfter: ParseRetryAfter(resp.Header.Get("Retry-After"), 60*time.Second),
		}
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("mangadex ping returned HTTP %d", resp.StatusCode)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))

	return &TestResult{
		OK:        true,
		LatencyMS: time.Since(start).Milliseconds(),
		Message:   "MangaDex API reachable",
	}, nil
}

type mangaDexEntity struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Attributes struct {
		Title         map[string]string   `json:"title"`
		AltTitles     []map[string]string `json:"altTitles"`
		Description   map[string]string   `json:"description"`
		Status        string              `json:"status"`
		Year          *int                `json:"year"`
		ContentRating string              `json:"contentRating"`
		LastVolume    *string             `json:"lastVolume"`
		Tags          []struct {
			Attributes struct {
				Name  map[string]string `json:"name"`
				Group string            `json:"group"`
			} `json:"attributes"`
		} `json:"tags"`
	} `json:"attributes"`
	Relationships []struct {
		ID         string `json:"id"`
		Type       string `json:"type"`
		Attributes struct {
			Name     string `json:"name"`
			FileName string `json:"fileName"`
		} `json:"attributes"`
	} `json:"relationships"`
}

func (p *MangaDexProvider) SearchSeries(ctx context.Context, cfg ProviderConfig, query string) ([]SeriesSearchResult, error) {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	params := url.Values{}
	params.Set("title", strings.TrimSpace(query))
	params.Set("limit", "20")
	params.Add("includes[]", "cover_art")
	params.Add("includes[]", "author")
	params.Add("includes[]", "artist")
	params.Add("contentRating[]", "safe")
	params.Add("contentRating[]", "suggestive")
	params.Add("contentRating[]", "erotica")

	endpoint := fmt.Sprintf("%s/manga?%s", baseURL, params.Encode())
	var payload struct {
		Data []mangaDexEntity `json:"data"`
	}
	if err := p.getJSON(ctx, endpoint, &payload); err != nil {
		return nil, err
	}

	prefLang := NormalizeLanguageISO(cfg.DefaultLanguageISO)
	if prefLang == "" {
		prefLang = "en"
	}

	results := make([]SeriesSearchResult, 0, len(payload.Data))
	for _, m := range payload.Data {
		title := pickMangaDexTitle(m.Attributes.Title, m.Attributes.AltTitles, prefLang)
		if title == "" {
			continue
		}
		synopsis := pickMangaDexText(m.Attributes.Description, prefLang)
		year := 0
		if m.Attributes.Year != nil {
			year = *m.Attributes.Year
		}
		cover := ""
		for _, rel := range m.Relationships {
			if rel.Type == "cover_art" && strings.TrimSpace(rel.Attributes.FileName) != "" {
				cover = fmt.Sprintf("%s/covers/%s/%s.256.jpg", mangaDexUploadsBase, m.ID, rel.Attributes.FileName)
				break
			}
		}
		issueCount := 0
		if m.Attributes.LastVolume != nil {
			if v, err := strconv.Atoi(strings.TrimSpace(*m.Attributes.LastVolume)); err == nil && v > 0 {
				issueCount = v
			}
		}
		results = append(results, SeriesSearchResult{
			Provider:    p.ID(),
			ExternalID:  m.ID,
			ExternalURL: fmt.Sprintf("https://mangadex.org/title/%s", m.ID),
			Title:       title,
			StartYear:   year,
			IssueCount:  issueCount,
			Synopsis:    cleanWhitespace(synopsis),
			CoverURL:    cover,
			MediaType:   "manga",
		})
	}
	return results, nil
}

func (p *MangaDexProvider) GetSeries(ctx context.Context, cfg ProviderConfig, externalID string) (*SeriesDetails, error) {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	mangaID := strings.TrimSpace(externalID)
	if mangaID == "" {
		return nil, ErrSeriesNotFound
	}

	mangaURL := fmt.Sprintf("%s/manga/%s?includes[]=cover_art&includes[]=author&includes[]=artist",
		baseURL, url.PathEscape(mangaID))

	var mangaPayload struct {
		Data mangaDexEntity `json:"data"`
	}
	if err := p.getJSON(ctx, mangaURL, &mangaPayload); err != nil {
		return nil, err
	}
	m := mangaPayload.Data
	if m.ID == "" {
		return nil, ErrSeriesNotFound
	}

	prefLang := NormalizeLanguageISO(cfg.DefaultLanguageISO)
	if prefLang == "" {
		prefLang = "en"
	}

	title := pickMangaDexTitle(m.Attributes.Title, m.Attributes.AltTitles, prefLang)
	synopsis := cleanWhitespace(pickMangaDexText(m.Attributes.Description, prefLang))
	year := 0
	if m.Attributes.Year != nil {
		year = *m.Attributes.Year
	}

	var writers, artists, coverURL string
	for _, rel := range m.Relationships {
		switch rel.Type {
		case "author":
			writers = AppendUniqueCSV(writers, rel.Attributes.Name)
		case "artist":
			artists = AppendUniqueCSV(artists, rel.Attributes.Name)
		case "cover_art":
			if coverURL == "" && strings.TrimSpace(rel.Attributes.FileName) != "" {
				coverURL = fmt.Sprintf("%s/covers/%s/%s", mangaDexUploadsBase, m.ID, rel.Attributes.FileName)
			}
		}
	}

	var genres, tags string
	isOneShotTag := false
	for _, t := range m.Attributes.Tags {
		name := pickMangaDexText(t.Attributes.Name, "en")
		if name == "" {
			continue
		}
		lowerName := strings.ToLower(strings.TrimSpace(name))
		if lowerName == "oneshot" || lowerName == "one-shot" || lowerName == "one shot" {
			isOneShotTag = true
		}
		if strings.EqualFold(t.Attributes.Group, "genre") {
			genres = AppendUniqueCSV(genres, name)
		} else {
			tags = AppendUniqueCSV(tags, name)
		}
	}

	coverIssues, err := p.fetchVolumesFromCovers(ctx, baseURL, m.ID, prefLang, writers, artists)
	if err != nil {
		return nil, err
	}
	aggIssues, err := p.fetchVolumesFromAggregate(ctx, baseURL, m.ID, writers, artists)
	if err != nil {
		return nil, err
	}
	issues := mergeMangaDexVolumes(coverIssues, aggIssues)
	status := mapMangaDexStatus(m.Attributes.Status)
	if isOneShotTag {
		if len(issues) == 0 {
			// Standalone MangaDex one-shots frequently omit volume numbers ("none"),
			// so synthesize the single one-shot issue entry from the manga metadata.
			issues = append(issues, IssueMetadata{
				ExternalID:  m.ID,
				ExternalURL: fmt.Sprintf("https://mangadex.org/title/%s", m.ID),
				Number:      "1",
				SortOrder:   1,
				IssueType:   "oneshot",
				Title:       title,
				Writers:     writers,
				Artists:     artists,
				CoverURL:    coverURL,
			})
			if status == "continuing" {
				status = "ended"
			}
		} else {
			regularIdx := -1
			regularCount := 0
			for i := range issues {
				if issues[i].IssueType == "volume" || issues[i].IssueType == "issue" || issues[i].IssueType == "oneshot" {
					regularIdx = i
					regularCount++
				}
			}
			if regularCount == 1 && regularIdx >= 0 {
				issues[regularIdx].IssueType = "oneshot"
				if status == "continuing" {
					status = "ended"
				}
			}
		}
	}
	sortIssues(issues)

	if coverURL == "" && len(issues) > 0 {
		for _, iss := range issues {
			if iss.CoverURL != "" {
				coverURL = iss.CoverURL
				break
			}
		}
	}

	return &SeriesDetails{
		Provider:    p.ID(),
		ExternalID:  m.ID,
		ExternalURL: fmt.Sprintf("https://mangadex.org/title/%s", m.ID),
		Title:       title,
		Status:      status,
		StartYear:   year,
		Synopsis:    synopsis,
		CoverURL:    coverURL,
		MediaType:   "manga",
		LanguageISO: prefLang,
		Genres:      genres,
		Tags:        tags,
		AgeRating:   mapMangaDexAgeRating(m.Attributes.ContentRating),
		Issues:      issues,
	}, nil
}

func (p *MangaDexProvider) fetchVolumesFromCovers(ctx context.Context, baseURL, mangaID, prefLang, writers, artists string) ([]IssueMetadata, error) {
	type volCover struct {
		volume   string
		fileName string
		rank     int
	}
	byVol := make(map[string]volCover)

	const pageSize = 100
	const maxPages = 50
	offset := 0
	total := -1

	for page := 0; page < maxPages; page++ {
		params := url.Values{}
		params.Add("manga[]", mangaID)
		params.Set("limit", strconv.Itoa(pageSize))
		params.Set("offset", strconv.Itoa(offset))
		params.Set("order[volume]", "asc")

		endpoint := fmt.Sprintf("%s/cover?%s", baseURL, params.Encode())
		var payload struct {
			Total int `json:"total"`
			Data  []struct {
				ID         string `json:"id"`
				Attributes struct {
					Volume   *string `json:"volume"`
					FileName string  `json:"fileName"`
					Locale   string  `json:"locale"`
				} `json:"attributes"`
			} `json:"data"`
		}
		if err := p.getJSON(ctx, endpoint, &payload); err != nil {
			return nil, err
		}
		total = payload.Total

		for _, c := range payload.Data {
			if c.Attributes.Volume == nil {
				continue
			}
			vol := strings.TrimSpace(*c.Attributes.Volume)
			if vol == "" || strings.EqualFold(vol, "none") {
				continue
			}
			rank := mangaDexLocaleRank(c.Attributes.Locale, prefLang)
			prev, exists := byVol[vol]
			if !exists || rank < prev.rank {
				byVol[vol] = volCover{
					volume:   vol,
					fileName: strings.TrimSpace(c.Attributes.FileName),
					rank:     rank,
				}
			}
		}

		offset += len(payload.Data)
		if len(payload.Data) < pageSize || offset >= total {
			total = offset
			break
		}
	}
	if total > offset {
		return nil, fmt.Errorf("mangadex cover pagination exceeded limit (%d pages)", maxPages)
	}

	issues := make([]IssueMetadata, 0, len(byVol))
	extURL := fmt.Sprintf("https://mangadex.org/title/%s", mangaID)
	idx := 0
	for _, vc := range byVol {
		idx++
		cov := ""
		if vc.fileName != "" {
			cov = fmt.Sprintf("%s/covers/%s/%s", mangaDexUploadsBase, mangaID, vc.fileName)
		}
		issues = append(issues, IssueMetadata{
			ExternalID:  fmt.Sprintf("%s:vol:%s", mangaID, vc.volume),
			ExternalURL: extURL,
			Number:      vc.volume,
			SortOrder:   parseSortOrder(vc.volume, idx),
			IssueType:   "volume",
			Writers:     writers,
			Artists:     artists,
			CoverURL:    cov,
		})
	}
	return issues, nil
}

func (p *MangaDexProvider) fetchVolumesFromAggregate(ctx context.Context, baseURL, mangaID, writers, artists string) ([]IssueMetadata, error) {
	endpoint := fmt.Sprintf("%s/manga/%s/aggregate", baseURL, url.PathEscape(mangaID))
	var payload struct {
		Volumes json.RawMessage `json:"volumes"`
	}
	if err := p.getJSON(ctx, endpoint, &payload); err != nil {
		return nil, err
	}
	if len(payload.Volumes) == 0 || string(payload.Volumes) == "null" || string(payload.Volumes) == "[]" {
		return []IssueMetadata{}, nil
	}

	var volMap map[string]struct {
		Volume string `json:"volume"`
	}
	if err := json.Unmarshal(payload.Volumes, &volMap); err != nil {
		return nil, fmt.Errorf("decode mangadex aggregate volumes: %w", err)
	}

	vols := make([]string, 0, len(volMap))
	for k, v := range volMap {
		num := strings.TrimSpace(v.Volume)
		if num == "" {
			num = strings.TrimSpace(k)
		}
		if num == "" || strings.EqualFold(num, "none") {
			continue
		}
		vols = append(vols, num)
	}
	sort.Strings(vols)

	extURL := fmt.Sprintf("https://mangadex.org/title/%s", mangaID)
	issues := make([]IssueMetadata, 0, len(vols))
	for i, vol := range vols {
		issues = append(issues, IssueMetadata{
			ExternalID:  fmt.Sprintf("%s:vol:%s", mangaID, vol),
			ExternalURL: extURL,
			Number:      vol,
			SortOrder:   parseSortOrder(vol, i+1),
			IssueType:   "volume",
			Writers:     writers,
			Artists:     artists,
		})
	}
	return issues, nil
}

func mergeMangaDexVolumes(coverIssues, aggIssues []IssueMetadata) []IssueMetadata {
	byNum := make(map[string]IssueMetadata, len(coverIssues)+len(aggIssues))
	for _, iss := range coverIssues {
		byNum[iss.Number] = iss
	}
	for _, iss := range aggIssues {
		if _, exists := byNum[iss.Number]; !exists {
			byNum[iss.Number] = iss
		}
	}
	merged := make([]IssueMetadata, 0, len(byNum))
	for _, iss := range byNum {
		merged = append(merged, iss)
	}
	return merged
}

func (p *MangaDexProvider) httpClient() *http.Client {
	if p.client != nil {
		return p.client
	}
	return http.DefaultClient
}

func (p *MangaDexProvider) getJSON(ctx context.Context, endpoint string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("mangadex request failed: %w", redact.Error(err))
	}
	defer func() { _ = resp.Body.Close() }()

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
		return fmt.Errorf("mangadex HTTP %d", resp.StatusCode)
	}

	limited := io.LimitReader(resp.Body, maxMetadataBodyBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return err
	}
	if int64(len(body)) > maxMetadataBodyBytes {
		return fmt.Errorf("mangadex response exceeds %d bytes", maxMetadataBodyBytes)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode mangadex JSON: %w", err)
	}
	return nil
}

func pickMangaDexTitle(primary map[string]string, altTitles []map[string]string, prefLang string) string {
	// 1. Exact preferred language in primary title, then in altTitles.
	if v := strings.TrimSpace(primary[prefLang]); v != "" {
		return v
	}
	for _, alt := range altTitles {
		if v := strings.TrimSpace(alt[prefLang]); v != "" {
			return v
		}
	}
	// 2. Fallback order in primary title.
	if v := pickMangaDexText(primary, prefLang); v != "" {
		return v
	}
	// 3. Fallback in altTitles.
	for _, alt := range altTitles {
		if v := pickMangaDexText(alt, prefLang); v != "" {
			return v
		}
	}
	return ""
}

func pickMangaDexText(m map[string]string, prefLang string) string {
	if len(m) == 0 {
		return ""
	}
	order := []string{prefLang, "en", "ja-ro", "ja"}
	for _, k := range order {
		if k == "" {
			continue
		}
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := strings.TrimSpace(m[k]); v != "" {
			return v
		}
	}
	return ""
}

func mangaDexLocaleRank(locale, prefLang string) int {
	loc := strings.ToLower(strings.TrimSpace(locale))
	pref := strings.ToLower(strings.TrimSpace(prefLang))
	switch {
	case pref != "" && loc == pref:
		return 0
	case loc == "ja":
		return 1
	case loc == "en":
		return 2
	case loc == "":
		return 4
	default:
		return 3
	}
}

func mapMangaDexStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "completed", "cancelled":
		return "ended"
	case "hiatus":
		return "hiatus"
	default:
		return "continuing"
	}
}

func mapMangaDexAgeRating(rating string) string {
	switch strings.ToLower(strings.TrimSpace(rating)) {
	case "safe":
		return "Everyone"
	case "suggestive":
		return "Teen"
	case "erotica":
		return "Mature 17+"
	case "pornographic":
		return "Adults Only 18+"
	default:
		return ""
	}
}
