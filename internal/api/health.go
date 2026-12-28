package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
)

// HealthOutput represents the payload returned by the health endpoint.
type HealthOutput struct {
	Body struct {
		Status   string `json:"status" example:"ok" doc:"Overall service status"`
		Database string `json:"database" example:"ok" doc:"SQLite database connectivity status"`
		Version  string `json:"version,omitempty" example:"0.1.0" doc:"Running Guttarr version (authenticated only)"`
	}
}

func (s *Server) registerHealthRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "get-health",
		Method:      http.MethodGet,
		Path:        "/api/v1/health",
		Summary:     "Check service health",
		Tags:        []string{"System"},
	}, func(ctx context.Context, _ *struct{}) (*HealthOutput, error) {
		resp := &HealthOutput{}
		resp.Body.Status = "ok"
		resp.Body.Database = "ok"
		if userFromContext(ctx) != nil {
			resp.Body.Version = s.version
		}

		if s.db != nil {
			if err := s.db.PingContext(ctx); err != nil {
				resp.Body.Status = "degraded"
				resp.Body.Database = "error"
			}
		}

		return resp, nil
	})
}
