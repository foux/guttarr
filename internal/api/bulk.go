package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/bulk"
)

type BulkLibraryStatusOutput struct {
	Body struct {
		Statuses        []bulk.SeriesBulkStatus `json:"statuses"`
		ActiveBulkJobID string                  `json:"active_bulk_job_id,omitempty"`
	}
}

type BulkPreviewInput struct {
	Body bulk.PreviewRequest
}

type BulkPreviewOutput struct {
	Body *bulk.PreviewResponse
}

type BulkRunInput struct {
	Body bulk.RunRequest
}

type BulkRunOutput struct {
	Body *bulk.RunResponse
}

func (s *Server) registerBulkRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "get-bulk-library-status",
		Method:      http.MethodGet,
		Path:        "/api/v1/bulk/library-status",
		Summary:     "Get per-series pending bulk counts (enrichment, ComicInfo, rename, conversion)",
		Tags:        []string{"Bulk"},
	}, func(ctx context.Context, _ *struct{}) (*BulkLibraryStatusOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		statuses, err := s.bulk.LibraryStatus(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to compute bulk library status", err)
		}
		out := &BulkLibraryStatusOutput{}
		out.Body.Statuses = statuses
		out.Body.ActiveBulkJobID = s.bulk.ActiveJobID()
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "preview-bulk-action",
		Method:      http.MethodPost,
		Path:        "/api/v1/bulk/preview",
		Summary:     "Dry-run preview of a bulk operation with skip reasons and provider load estimate (admin)",
		Tags:        []string{"Bulk"},
	}, func(ctx context.Context, in *BulkPreviewInput) (*BulkPreviewOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.bulk.Preview(ctx, in.Body)
		if errors.Is(err, bulk.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to build bulk preview", err)
		}
		return &BulkPreviewOutput{Body: res}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID:   "run-bulk-action",
		Method:        http.MethodPost,
		Path:          "/api/v1/bulk/run",
		DefaultStatus: http.StatusAccepted,
		Summary:       "Start an asynchronous single-concurrency bulk job (admin)",
		Tags:          []string{"Bulk"},
	}, func(ctx context.Context, in *BulkRunInput) (*BulkRunOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.bulk.Run(ctx, in.Body)
		if errors.Is(err, bulk.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, bulk.ErrBulkJobRunning) {
			return nil, huma.Error409Conflict(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to start bulk job", err)
		}
		return &BulkRunOutput{Body: res}, nil
	})
}
