package metadata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ComicVineProvider fetches US and international comics metadata via the Comic Vine API.
type ComicVineProvider struct {
	client *http.Client
}

// NewComicVineProvider constructs a Comic Vine provider.
func NewComicVineProvider(client *http.Client) *ComicVineProvider {
	return &ComicVineProvider{client: client}
}

func (p *ComicVineProvider) ID() string          { return "comicvine" }
func (p *ComicVineProvider) DisplayName() string { return "Comic Vine" }

func (p *ComicVineProvider) TestConnection(ctx context.Context, cfg ProviderConfig) (*TestResult, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("comic vine API key is required")
	}

	start := time.Now()
	endpoint := fmt.Sprintf("%s/types/?api_key=%s&format=json",
		strings.TrimRight(cfg.BaseURL, "/"), url.QueryEscape(cfg.APIKey))

	var payload struct {
		StatusCode int    `json:"status_code"`
		Error      string `json:"error"`
	}
	if err := p.getJSON(ctx, endpoint, &payload); err != nil {
		return nil, err
	}
	if payload.StatusCode != 1 {
		return nil, fmt.Errorf("comic vine error: %s", payload.Error)
	}

	return &TestResult{
		OK:        true,
		LatencyMS: time.Since(start).Milliseconds(),
		Message:   "API key valid",
	}, nil
}

func (p *ComicVineProvider) SearchSeries(ctx context.Context, cfg ProviderConfig, query string) ([]SeriesSearchResult, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("comic vine API key is required")
	}

	endpoint := fmt.Sprintf(
		"%s/search/?api_key=%s&format=json&resources=volume&limit=20&query=%s&field_list=id,name,start_year,count_of_issues,publisher,image,deck,site_detail_url",
		strings.TrimRight(cfg.BaseURL, "/"),
		url.QueryEscape(cfg.APIKey),
		url.QueryEscape(query),
	)

	var payload struct {
		StatusCode int    `json:"status_code"`
		Error      string `json:"error"`
		Results    []struct {
			ID            int    `json:"id"`
			Name          string `json:"name"`
			StartYear     string `json:"start_year"`
			CountOfIssues int    `json:"count_of_issues"`
			Deck          string `json:"deck"`
			SiteDetailURL string `json:"site_detail_url"`
			Publisher     *struct {
				Name string `json:"name"`
			} `json:"publisher"`
			Image *struct {
				MediumURL string `json:"medium_url"`
			} `json:"image"`
		} `json:"results"`
	}

	if err := p.getJSON(ctx, endpoint, &payload); err != nil {
		return nil, err
	}
	if payload.StatusCode != 1 {
		return nil, fmt.Errorf("comic vine search error: %s", payload.Error)
	}

	results := make([]SeriesSearchResult, 0, len(payload.Results))
	for _, r := range payload.Results {
		year, _ := strconv.Atoi(strings.TrimSpace(r.StartYear))
		pub := ""
		if r.Publisher != nil {
			pub = r.Publisher.Name
		}
		cover := ""
		if r.Image != nil {
			cover = r.Image.MediumURL
		}
		results = append(results, SeriesSearchResult{
			Provider:    p.ID(),
			ExternalID:  strconv.Itoa(r.ID),
			ExternalURL: r.SiteDetailURL,
			Title:       r.Name,
			Publisher:   pub,
			StartYear:   year,
			IssueCount:  r.CountOfIssues,
			Synopsis:    r.Deck,
			CoverURL:    cover,
			MediaType:   "comic",
		})
	}
	return results, nil
}

func (p *ComicVineProvider) GetSeries(ctx context.Context, cfg ProviderConfig, externalID string) (*SeriesDetails, error) {
	if strings.TrimSpace(cfg.APIKey) == "" {
		return nil, errors.New("comic vine API key is required")
	}

	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	volURL := fmt.Sprintf(
		"%s/volume/4050-%s/?api_key=%s&format=json&field_list=id,name,start_year,publisher,image,deck,site_detail_url",
		baseURL, url.PathEscape(externalID), url.QueryEscape(cfg.APIKey),
	)

	var volPayload struct {
		StatusCode int    `json:"status_code"`
		Error      string `json:"error"`
		Results    struct {
			ID            int    `json:"id"`
			Name          string `json:"name"`
			StartYear     string `json:"start_year"`
			Deck          string `json:"deck"`
			SiteDetailURL string `json:"site_detail_url"`
			Publisher     *struct {
				Name string `json:"name"`
			} `json:"publisher"`
			Image *struct {
				MediumURL string `json:"medium_url"`
			} `json:"image"`
		} `json:"results"`
	}

	if err := p.getJSON(ctx, volURL, &volPayload); err != nil {
		return nil, err
	}
	if volPayload.StatusCode != 1 {
		return nil, fmt.Errorf("comic vine volume error: %s", volPayload.Error)
	}

	year, _ := strconv.Atoi(strings.TrimSpace(volPayload.Results.StartYear))
	pub := ""
	if volPayload.Results.Publisher != nil {
		pub = volPayload.Results.Publisher.Name
	}
	cover := ""
	if volPayload.Results.Image != nil {
		cover = volPayload.Results.Image.MediumURL
	}

	issues := make([]IssueMetadata, 0)
	offset := 0
	const pageSize = 100

	for offset < 1000 {
		issuesURL := fmt.Sprintf(
			"%s/issues/?api_key=%s&format=json&filter=volume:%s&sort=issue_number:asc&limit=%d&offset=%d&field_list=id,issue_number,name,cover_date,image",
			baseURL, url.QueryEscape(cfg.APIKey), url.QueryEscape(externalID), pageSize, offset,
		)

		var issPayload struct {
			StatusCode           int    `json:"status_code"`
			Error                string `json:"error"`
			NumberOfTotalResults int    `json:"number_of_total_results"`
			Results              []struct {
				ID          int    `json:"id"`
				IssueNumber string `json:"issue_number"`
				Name        string `json:"name"`
				CoverDate   string `json:"cover_date"`
				Image       *struct {
					SmallURL string `json:"small_url"`
				} `json:"image"`
			} `json:"results"`
		}

		if err := p.getJSON(ctx, issuesURL, &issPayload); err != nil {
			return nil, err
		}
		if issPayload.StatusCode != 1 {
			return nil, fmt.Errorf("comic vine issues error: %s", issPayload.Error)
		}

		for i, it := range issPayload.Results {
			num := strings.TrimSpace(it.IssueNumber)
			if num == "" {
				num = strconv.Itoa(offset + i + 1)
			}
			issCover := ""
			if it.Image != nil {
				issCover = it.Image.SmallURL
			}
			issues = append(issues, IssueMetadata{
				ExternalID:  strconv.Itoa(it.ID),
				Number:      num,
				SortOrder:   parseSortOrder(num, offset+i+1),
				IssueType:   "issue",
				Title:       it.Name,
				ReleaseDate: it.CoverDate,
				CoverURL:    issCover,
			})
		}

		offset += len(issPayload.Results)
		if len(issPayload.Results) < pageSize || offset >= issPayload.NumberOfTotalResults {
			break
		}
	}
	sortIssues(issues)

	return &SeriesDetails{
		Provider:    p.ID(),
		ExternalID:  externalID,
		ExternalURL: volPayload.Results.SiteDetailURL,
		Title:       volPayload.Results.Name,
		Publisher:   pub,
		Status:      "continuing",
		StartYear:   year,
		Synopsis:    volPayload.Results.Deck,
		CoverURL:    cover,
		MediaType:   "comic",
		Issues:      issues,
	}, nil
}

func (p *ComicVineProvider) getJSON(ctx context.Context, endpoint string, target any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("comic vine request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("comic vine returned HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(target); err != nil {
		return fmt.Errorf("decode comic vine JSON: %w", err)
	}
	return nil
}
