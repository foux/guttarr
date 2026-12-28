package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/foux/guttarr/internal/jobs"
)

type JobsListOutput struct {
	Body struct {
		Jobs []jobs.Job `json:"jobs"`
	}
}

func (s *Server) registerJobRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "list-jobs",
		Method:      http.MethodGet,
		Path:        "/api/v1/jobs",
		Summary:     "List active and recent background jobs",
		Tags:        []string{"System"},
	}, func(ctx context.Context, _ *struct{}) (*JobsListOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		out := &JobsListOutput{}
		out.Body.Jobs = s.jobs.List()
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "cancel-job",
		Method:      http.MethodPost,
		Path:        "/api/v1/jobs/{id}/cancel",
		Summary:     "Request cancellation of a running background job (admin)",
		Tags:        []string{"System"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*struct {
		Body struct {
			Cancelled bool `json:"cancelled"`
		}
	}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		ok := s.jobs.Cancel(in.ID)
		if !ok {
			return nil, huma.Error404NotFound("running cancellable job not found")
		}
		out := &struct {
			Body struct {
				Cancelled bool `json:"cancelled"`
			}
		}{}
		out.Body.Cancelled = true
		return out, nil
	})

	// SSE endpoint streaming live job progress updates.
	s.router.Get("/api/v1/jobs/stream", func(w http.ResponseWriter, r *http.Request) {
		if userFromContext(r.Context()) == nil {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}

		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")

		// Send any currently running jobs immediately on connect.
		for _, j := range s.jobs.List() {
			if j.Status == "running" {
				if payload, err := json.Marshal(j); err == nil {
					_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
				}
			}
		}
		flusher.Flush()

		ch, unsub := s.jobs.Subscribe()
		defer unsub()

		for {
			select {
			case <-r.Context().Done():
				return
			case job, open := <-ch:
				if !open {
					return
				}
				if payload, err := json.Marshal(job); err == nil {
					_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
					flusher.Flush()
				}
			}
		}
	})
}
