package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/filesystem"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/netutil"
)

type ProwlarrConfigOutput struct {
	Body *indexer.ProwlarrConfig
}

type GetComicsConfigOutput struct {
	Body *indexer.GetComicsConfig
}

type EMuleConfigOutput struct {
	Body *indexer.EMuleConfig
}

type UpdateEMuleInput struct {
	Body struct {
		Enabled              bool    `json:"enabled"`
		ClientID             *string `json:"client_id,omitempty"`
		SearchType           string  `json:"search_type,omitempty" enum:"all,global,kad,local,"`
		FileType             *string `json:"file_type,omitempty"`
		SearchTimeoutSeconds int     `json:"search_timeout_seconds,omitempty"`
		MinCompleteSources   *int    `json:"min_complete_sources,omitempty"`
		AllowedExtensions    string  `json:"allowed_extensions,omitempty"`
		IncludeInAutoSearch  *bool   `json:"include_in_auto_search,omitempty"`
	}
}

type UpdateGetComicsInput struct {
	Body struct {
		Enabled           bool   `json:"enabled"`
		BaseURL           string `json:"base_url,omitempty"`
		DownloadDir       string `json:"download_dir,omitempty"`
		RemoveCompleted   *bool  `json:"remove_completed,omitempty"`
		PixeldrainEnabled *bool  `json:"pixeldrain_enabled,omitempty"`
		SpeedLimitKBps    *int   `json:"speed_limit_kbps,omitempty"`
		MaxConcurrent     int    `json:"max_concurrent,omitempty"`
		MaxRetries        *int   `json:"max_retries,omitempty"`
	}
}

type UpdateProwlarrInput struct {
	Body struct {
		Enabled    bool   `json:"enabled"`
		URL        string `json:"url"`
		APIKey     string `json:"api_key,omitempty"`
		Categories string `json:"categories,omitempty"`
	}
}

type MessageOutput struct {
	Body struct {
		OK      bool   `json:"ok"`
		Message string `json:"message"`
		Count   int    `json:"count,omitempty"`
	}
}

type IndexersOutput struct {
	Body struct {
		Indexers []indexer.Indexer `json:"indexers"`
	}
}

type IndexerOutput struct {
	Body *indexer.Indexer
}

type CreateIndexerInput struct {
	Body struct {
		Name       string `json:"name" minLength:"1"`
		Protocol   string `json:"protocol" enum:"torznab,newznab"`
		URL        string `json:"url" minLength:"1"`
		APIKey     string `json:"api_key,omitempty"`
		Categories string `json:"categories,omitempty"`
	}
}

type ReleasesOutput struct {
	Body struct {
		Releases []indexer.Release     `json:"releases"`
		Queries  []indexer.SearchQuery `json:"queries,omitempty"`
	}
}

func (s *Server) registerIndexerRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "get-prowlarr-config",
		Method:      http.MethodGet,
		Path:        "/api/v1/settings/prowlarr",
		Summary:     "Get Prowlarr integration settings",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, _ *struct{}) (*ProwlarrConfigOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		cfg, err := s.indexers.GetProwlarrConfig(ctx, true)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load prowlarr config", err)
		}
		return &ProwlarrConfigOutput{Body: cfg}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "update-prowlarr-config",
		Method:      http.MethodPut,
		Path:        "/api/v1/settings/prowlarr",
		Summary:     "Update Prowlarr integration settings (admin)",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, in *UpdateProwlarrInput) (*ProwlarrConfigOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		cfg, err := s.indexers.UpdateProwlarrConfig(ctx, in.Body.Enabled, in.Body.URL, in.Body.APIKey, in.Body.Categories)
		if errors.Is(err, netutil.ErrInvalidURL) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to save prowlarr config", err)
		}
		return &ProwlarrConfigOutput{Body: cfg}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "test-prowlarr",
		Method:      http.MethodPost,
		Path:        "/api/v1/settings/prowlarr/test",
		Summary:     "Test Prowlarr connectivity (admin)",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, _ *struct{}) (*MessageOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		msg, err := s.indexers.TestProwlarr(ctx)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		out := &MessageOutput{}
		out.Body.OK = true
		out.Body.Message = msg
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "sync-prowlarr",
		Method:      http.MethodPost,
		Path:        "/api/v1/settings/prowlarr/sync",
		Summary:     "Sync enabled indexers from Prowlarr (admin)",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, _ *struct{}) (*MessageOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		n, err := s.indexers.SyncProwlarrIndexers(ctx)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		out := &MessageOutput{}
		out.Body.OK = true
		out.Body.Count = n
		out.Body.Message = "Synced indexers from Prowlarr"
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "list-indexers",
		Method:      http.MethodGet,
		Path:        "/api/v1/indexers",
		Summary:     "List configured Torznab/Newznab indexers",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, _ *struct{}) (*IndexersOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		list, err := s.indexers.ListIndexers(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list indexers", err)
		}
		out := &IndexersOutput{}
		out.Body.Indexers = list
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "create-indexer",
		Method:      http.MethodPost,
		Path:        "/api/v1/indexers",
		Summary:     "Add a manual Torznab or Newznab indexer (admin)",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, in *CreateIndexerInput) (*IndexerOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		ix, err := s.indexers.CreateIndexer(ctx, in.Body.Name, in.Body.Protocol, in.Body.URL, in.Body.APIKey, in.Body.Categories)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &IndexerOutput{Body: ix}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "delete-indexer",
		Method:      http.MethodDelete,
		Path:        "/api/v1/indexers/{id}",
		Summary:     "Delete an indexer (admin)",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*struct{}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		err := s.indexers.DeleteIndexer(ctx, in.ID)
		if errors.Is(err, indexer.ErrNotFound) {
			return nil, huma.Error404NotFound("indexer not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to delete indexer", err)
		}
		return nil, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "search-releases",
		Method:      http.MethodGet,
		Path:        "/api/v1/releases/search",
		Summary:     "Search releases across Prowlarr and enabled Torznab/Newznab indexers (single or smart multi-query)",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, in *struct {
		Query       string `query:"query"`
		SeriesID    string `query:"series_id"`
		IssueID     string `query:"issue_id"`
		IssueNumber string `query:"issue_number"`
		Smart       bool   `query:"smart"`
	}) (*ReleasesOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		res, err := s.indexers.SearchSmart(ctx, indexer.SearchOptions{
			Query:       in.Query,
			SeriesID:    in.SeriesID,
			IssueID:     in.IssueID,
			IssueNumber: in.IssueNumber,
			Smart:       in.Smart,
		})
		if err != nil {
			return nil, huma.Error502BadGateway(err.Error())
		}
		out := &ReleasesOutput{}
		out.Body.Releases = res.Releases
		out.Body.Queries = res.Queries
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "get-getcomics-config",
		Method:      http.MethodGet,
		Path:        "/api/v1/settings/getcomics",
		Summary:     "Get GetComics direct download source settings",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, _ *struct{}) (*GetComicsConfigOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		cfg, err := s.indexers.GetGetComicsConfig(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load GetComics config", err)
		}
		return &GetComicsConfigOutput{Body: cfg}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "update-getcomics-config",
		Method:      http.MethodPut,
		Path:        "/api/v1/settings/getcomics",
		Summary:     "Update GetComics direct download source settings (admin)",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, in *UpdateGetComicsInput) (*GetComicsConfigOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}

		dlDir := strings.TrimSpace(in.Body.DownloadDir)
		if dlDir != "" {
			validatedDir, valErr := s.fsBrowser.ValidateConfiguredPath(dlDir)
			if valErr != nil {
				if errors.Is(valErr, filesystem.ErrForbidden) {
					return nil, huma.Error403Forbidden(valErr.Error())
				}
				return nil, huma.Error400BadRequest(valErr.Error())
			}
			dlDir = validatedDir
		}

		var updated *indexer.GetComicsConfig
		runUpdate := func() error {
			existing, err := s.indexers.GetGetComicsConfig(ctx)
			if err != nil {
				return huma.Error500InternalServerError("failed to load GetComics config", err)
			}

			removeCompleted := existing.RemoveCompleted
			if in.Body.RemoveCompleted != nil {
				removeCompleted = *in.Body.RemoveCompleted
			}
			pixeldrainEnabled := existing.PixeldrainEnabled
			if in.Body.PixeldrainEnabled != nil {
				pixeldrainEnabled = *in.Body.PixeldrainEnabled
			}
			speedLimitKBps := existing.SpeedLimitKBps
			if in.Body.SpeedLimitKBps != nil {
				speedLimitKBps = *in.Body.SpeedLimitKBps
			}
			maxConc := in.Body.MaxConcurrent
			if maxConc == 0 {
				maxConc = existing.MaxConcurrent
			}
			maxRetries := existing.MaxRetries
			if in.Body.MaxRetries != nil {
				maxRetries = *in.Body.MaxRetries
			}

			saved, err := s.indexers.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
				Enabled:           in.Body.Enabled,
				BaseURL:           in.Body.BaseURL,
				DownloadDir:       dlDir,
				RemoveCompleted:   removeCompleted,
				PixeldrainEnabled: pixeldrainEnabled,
				SpeedLimitKBps:    speedLimitKBps,
				MaxConcurrent:     maxConc,
				MaxRetries:        maxRetries,
			})
			if err != nil {
				return huma.Error400BadRequest(err.Error())
			}
			if s.downloaders != nil {
				s.downloaders.SetDirectSpeedLimit(saved.SpeedLimitKBps)
			}
			updated = saved
			return nil
		}

		if s.downloaders != nil {
			if err := s.downloaders.WithDirectConfigLock(runUpdate); err != nil {
				return nil, err
			}
		} else if err := runUpdate(); err != nil {
			return nil, err
		}
		return &GetComicsConfigOutput{Body: updated}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "test-getcomics",
		Method:      http.MethodPost,
		Path:        "/api/v1/settings/getcomics/test",
		Summary:     "Test GetComics connectivity (admin)",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, _ *struct{}) (*MessageOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		msg, err := s.indexers.TestGetComics(ctx)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		out := &MessageOutput{}
		out.Body.OK = true
		out.Body.Message = msg
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "get-emule-config",
		Method:      http.MethodGet,
		Path:        "/api/v1/settings/emule",
		Summary:     "Get eMule (aMule) search source settings",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, _ *struct{}) (*EMuleConfigOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		cfg, err := s.indexers.GetEMuleConfig(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load eMule config", err)
		}
		return &EMuleConfigOutput{Body: cfg}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "update-emule-config",
		Method:      http.MethodPut,
		Path:        "/api/v1/settings/emule",
		Summary:     "Update eMule (aMule) search source settings (admin)",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, in *UpdateEMuleInput) (*EMuleConfigOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		existing, err := s.indexers.GetEMuleConfig(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load eMule config", err)
		}
		clientID := existing.ClientID
		if in.Body.ClientID != nil {
			clientID = *in.Body.ClientID
		}
		searchType := existing.SearchType
		if strings.TrimSpace(in.Body.SearchType) != "" {
			searchType = in.Body.SearchType
		}
		fileType := existing.FileType
		if in.Body.FileType != nil {
			fileType = *in.Body.FileType
		}
		timeout := existing.SearchTimeoutSeconds
		if in.Body.SearchTimeoutSeconds > 0 {
			timeout = in.Body.SearchTimeoutSeconds
		}
		minSources := existing.MinCompleteSources
		if in.Body.MinCompleteSources != nil {
			minSources = *in.Body.MinCompleteSources
		}
		exts := existing.AllowedExtensions
		if strings.TrimSpace(in.Body.AllowedExtensions) != "" {
			exts = in.Body.AllowedExtensions
		}
		includeAuto := existing.IncludeInAutoSearch
		if in.Body.IncludeInAutoSearch != nil {
			includeAuto = *in.Body.IncludeInAutoSearch
		}
		saved, err := s.indexers.UpdateEMuleConfig(ctx, indexer.EMuleConfig{
			Enabled:              in.Body.Enabled,
			ClientID:             clientID,
			SearchType:           searchType,
			FileType:             fileType,
			SearchTimeoutSeconds: timeout,
			MinCompleteSources:   minSources,
			AllowedExtensions:    exts,
			IncludeInAutoSearch:  includeAuto,
		})
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &EMuleConfigOutput{Body: saved}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "test-emule",
		Method:      http.MethodPost,
		Path:        "/api/v1/settings/emule/test",
		Summary:     "Test eMule (aMule) search connectivity and capabilities (admin)",
		Tags:        []string{"Indexers"},
	}, func(ctx context.Context, _ *struct{}) (*MessageOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		msg, err := s.indexers.TestEMule(ctx)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		out := &MessageOutput{}
		out.Body.OK = true
		out.Body.Message = msg
		return out, nil
	})
}
