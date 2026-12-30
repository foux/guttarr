package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/netutil"
)

type ProwlarrConfigOutput struct {
	Body *indexer.ProwlarrConfig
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
}
