package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/metadata"
)

type ProvidersOutput struct {
	Body struct {
		Providers []metadata.ProviderConfig `json:"providers"`
	}
}

type ProviderOutput struct {
	Body *metadata.ProviderConfig
}

type UpdateProviderInput struct {
	ID   string `path:"id"`
	Body struct {
		Enabled            bool    `json:"enabled"`
		BaseURL            string  `json:"base_url,omitempty"`
		Username           *string `json:"username,omitempty"`
		APIKey             string  `json:"api_key,omitempty"`
		RateLimitRPM       int     `json:"rate_limit_rpm,omitempty"`
		DefaultLanguageISO string  `json:"default_language_iso,omitempty"`
	}
}

type ProviderTestOutput struct {
	Body *metadata.TestResult
}

type MetadataSearchOutput struct {
	Body struct {
		Results []metadata.SeriesSearchResult `json:"results"`
	}
}

func (s *Server) registerProviderRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "list-providers",
		Method:      http.MethodGet,
		Path:        "/api/v1/providers",
		Summary:     "List metadata providers and their settings",
		Tags:        []string{"Metadata"},
	}, func(ctx context.Context, _ *struct{}) (*ProvidersOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		list, err := s.metadata.ListConfigs(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list providers", err)
		}
		out := &ProvidersOutput{}
		out.Body.Providers = list
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "update-provider",
		Method:      http.MethodPut,
		Path:        "/api/v1/providers/{id}",
		Summary:     "Update metadata provider configuration (admin)",
		Tags:        []string{"Metadata"},
	}, func(ctx context.Context, in *UpdateProviderInput) (*ProviderOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		updateIn := metadata.UpdateConfigInput{
			Enabled:            in.Body.Enabled,
			BaseURL:            in.Body.BaseURL,
			APIKey:             in.Body.APIKey,
			RateLimitRPM:       in.Body.RateLimitRPM,
			DefaultLanguageISO: in.Body.DefaultLanguageISO,
		}
		if in.Body.Username != nil {
			if strings.TrimSpace(*in.Body.Username) == "" {
				updateIn.ClearUsername = true
			} else {
				updateIn.Username = *in.Body.Username
			}
		}
		updated, err := s.metadata.UpdateConfig(ctx, in.ID, updateIn)
		if errors.Is(err, metadata.ErrProviderNotFound) {
			return nil, huma.Error404NotFound("provider not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to update provider", err)
		}
		return &ProviderOutput{Body: updated}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "test-provider",
		Method:      http.MethodPost,
		Path:        "/api/v1/providers/{id}/test",
		Summary:     "Test metadata provider connectivity (admin)",
		Tags:        []string{"Metadata"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*ProviderTestOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.metadata.TestProvider(ctx, in.ID)
		if errors.Is(err, metadata.ErrProviderNotFound) {
			return nil, huma.Error404NotFound("provider not found")
		}
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &ProviderTestOutput{Body: res}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "search-metadata",
		Method:      http.MethodGet,
		Path:        "/api/v1/metadata/search",
		Summary:     "Search series across enabled metadata providers",
		Tags:        []string{"Metadata"},
	}, func(ctx context.Context, in *struct {
		Query    string `query:"query" minLength:"1"`
		Provider string `query:"provider"`
	}) (*MetadataSearchOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		results, err := s.metadata.Search(ctx, in.Query, in.Provider)
		if errors.Is(err, metadata.ErrProviderNotFound) {
			return nil, huma.Error404NotFound("provider not found")
		}
		if errors.Is(err, metadata.ErrProviderDisabled) {
			return nil, huma.Error400BadRequest("provider is disabled")
		}
		if err != nil {
			return nil, huma.Error502BadGateway(err.Error())
		}
		out := &MetadataSearchOutput{}
		out.Body.Results = results
		return out, nil
	})

	s.router.Get("/api/v1/metadata/cover/mangadex/{mangaID}/{fileName}", s.handleMangaDexCoverProxy)
}
