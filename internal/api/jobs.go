package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/jobs"
)

// sseHeartbeatInterval controls how often SSE keep-alive comments are flushed.
var sseHeartbeatInterval = 25 * time.Second

// maxConcurrentSSEStreams caps active /api/v1/jobs/stream connections to prevent resource exhaustion.
var maxConcurrentSSEStreams int32 = 32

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
		Summary:     "Request cancellation of a running background job",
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

		cur := s.activeSSEStreams.Add(1)
		defer s.activeSSEStreams.Add(-1)
		if maxConcurrentSSEStreams > 0 && cur > maxConcurrentSSEStreams {
			http.Error(w, "too many concurrent event streams", http.StatusTooManyRequests)
			return
		}

		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}

		meta := metaFromContext(r.Context())

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")

		// Subscribe before sending initial snapshots so no updates are missed on reconnect.
		ch, unsub := s.jobs.Subscribe()
		defer unsub()

		queueCh, unsubQueue := s.automation.SubscribeQueue()
		defer unsubQueue()

		// Flush an initial SSE comment immediately so reverse proxies (Traefik/Nginx)
		// establish the stream without buffering even when no jobs are currently active.
		_, _ = fmt.Fprint(w, ": connected\n\n")

		// Send any currently running jobs immediately on connect.
		for _, j := range s.jobs.List() {
			if j.Status == "running" {
				if payload, err := json.Marshal(j); err == nil {
					_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
				}
			}
		}

		// Resynchronize the latest queue snapshot immediately on connect/reconnect.
		if snap := s.automation.LastQueueSnapshot(); snap != nil {
			if payload, err := json.Marshal(snap); err == nil {
				_, _ = fmt.Fprintf(w, "event: queue\ndata: %s\n\n", payload)
			}
		}
		flusher.Flush()

		ticker := time.NewTicker(sseHeartbeatInterval)
		defer ticker.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				// Revalidate session cookie on heartbeat so revoked/expired sessions close promptly.
				if meta.SessionToken != "" {
					if _, _, err := s.auth.AuthenticateSession(r.Context(), meta.SessionToken); err != nil {
						return
					}
				}
				_, _ = fmt.Fprint(w, ": ping\n\n")
				flusher.Flush()
			case job, open := <-ch:
				if !open {
					return
				}
				if payload, err := json.Marshal(job); err == nil {
					_, _ = fmt.Fprintf(w, "data: %s\n\n", payload)
					flusher.Flush()
				}
			case snap, open := <-queueCh:
				if !open {
					return
				}
				if payload, err := json.Marshal(snap); err == nil {
					_, _ = fmt.Fprintf(w, "event: queue\ndata: %s\n\n", payload)
					flusher.Flush()
				}
			}
		}
	})
}
