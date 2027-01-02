package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/notify"
)

type DownloadClientsOutput struct {
	Body struct {
		Clients []downloader.ClientConfig `json:"clients"`
	}
}

type DownloadClientOutput struct {
	Body *downloader.ClientConfig
}

type CreateDownloadClientInput struct {
	Body struct {
		Name               string `json:"name" minLength:"1"`
		ClientType         string `json:"client_type" enum:"qbittorrent,sabnzbd,nzbget,amule"`
		URL                string `json:"url" minLength:"1"`
		Username           string `json:"username,omitempty"`
		Password           string `json:"password,omitempty"`
		APIKey             string `json:"api_key,omitempty"`
		Category           string `json:"category,omitempty"`
		PostImportCategory string `json:"post_import_category,omitempty"`
		RemoveCompleted    *bool  `json:"remove_completed,omitempty"`
		PostImportAction   string `json:"post_import_action,omitempty"`
		Priority           int    `json:"priority,omitempty"`
		Enabled            bool   `json:"enabled"`
	}
}

type UpdateDownloadClientInput struct {
	ID   string `path:"id"`
	Body struct {
		Name               string `json:"name" minLength:"1"`
		URL                string `json:"url" minLength:"1"`
		Username           string `json:"username,omitempty"`
		Password           string `json:"password,omitempty"`
		APIKey             string `json:"api_key,omitempty"`
		Category           string `json:"category,omitempty"`
		PostImportCategory string `json:"post_import_category,omitempty"`
		RemoveCompleted    *bool  `json:"remove_completed,omitempty"`
		PostImportAction   string `json:"post_import_action,omitempty"`
		Priority           int    `json:"priority,omitempty"`
		Enabled            bool   `json:"enabled"`
	}
}

type GrabReleaseInput struct {
	Body struct {
		SeriesID    string `json:"series_id,omitempty"`
		IssueID     string `json:"issue_id,omitempty"`
		GUID        string `json:"guid,omitempty"`
		Title       string `json:"title" minLength:"1"`
		Indexer     string `json:"indexer,omitempty"`
		Protocol    string `json:"protocol" enum:"torrent,usenet,ddl,ed2k"`
		DownloadURL string `json:"download_url" minLength:"1"`
		SizeBytes   int64  `json:"size_bytes,omitempty"`
	}
}

type QueueOutput struct {
	Body struct {
		Items   []automation.EnrichedQueueItem `json:"items"`
		Watcher automation.QueueWatcherStatus  `json:"watcher"`
	}
}

func (s *Server) registerDownloaderRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "list-download-clients",
		Method:      http.MethodGet,
		Path:        "/api/v1/download-clients",
		Summary:     "List configured download clients",
		Tags:        []string{"Downloaders"},
	}, func(ctx context.Context, _ *struct{}) (*DownloadClientsOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		list, err := s.downloaders.ListClients(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list download clients", err)
		}
		out := &DownloadClientsOutput{}
		out.Body.Clients = list
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "create-download-client",
		Method:      http.MethodPost,
		Path:        "/api/v1/download-clients",
		Summary:     "Add a download client (qBittorrent, SABnzbd, NZBGet, aMule) (admin)",
		Tags:        []string{"Downloaders"},
	}, func(ctx context.Context, in *CreateDownloadClientInput) (*DownloadClientOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		removeCompleted := in.Body.ClientType == "sabnzbd" || in.Body.ClientType == "nzbget"
		if in.Body.RemoveCompleted != nil {
			removeCompleted = *in.Body.RemoveCompleted
		}
		postImportAction := in.Body.PostImportAction
		if in.Body.ClientType == "amule" && postImportAction == "" {
			postImportAction = "clear_completed"
		}
		created, err := s.downloaders.CreateClient(ctx, downloader.ClientConfig{
			Name:               in.Body.Name,
			ClientType:         in.Body.ClientType,
			URL:                in.Body.URL,
			Username:           in.Body.Username,
			Password:           in.Body.Password,
			APIKey:             in.Body.APIKey,
			Category:           in.Body.Category,
			PostImportCategory: in.Body.PostImportCategory,
			RemoveCompleted:    removeCompleted,
			PostImportAction:   postImportAction,
			Priority:           in.Body.Priority,
			Enabled:            in.Body.Enabled,
		})
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &DownloadClientOutput{Body: created}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "update-download-client",
		Method:      http.MethodPut,
		Path:        "/api/v1/download-clients/{id}",
		Summary:     "Update an existing download client in place (admin)",
		Tags:        []string{"Downloaders"},
	}, func(ctx context.Context, in *UpdateDownloadClientInput) (*DownloadClientOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		existing, err := s.downloaders.GetClient(ctx, in.ID)
		if errors.Is(err, downloader.ErrNotFound) {
			return nil, huma.Error404NotFound("download client not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load download client", err)
		}
		removeCompleted := existing.RemoveCompleted
		if in.Body.RemoveCompleted != nil {
			removeCompleted = *in.Body.RemoveCompleted
		}
		postImportAction := existing.PostImportAction
		if in.Body.PostImportAction != "" {
			postImportAction = in.Body.PostImportAction
		}
		updated, err := s.downloaders.UpdateClient(ctx, in.ID, downloader.ClientConfig{
			Name:               in.Body.Name,
			URL:                in.Body.URL,
			Username:           in.Body.Username,
			Password:           in.Body.Password,
			APIKey:             in.Body.APIKey,
			Category:           in.Body.Category,
			PostImportCategory: in.Body.PostImportCategory,
			RemoveCompleted:    removeCompleted,
			PostImportAction:   postImportAction,
			Priority:           in.Body.Priority,
			Enabled:            in.Body.Enabled,
		})
		if errors.Is(err, downloader.ErrNotFound) {
			return nil, huma.Error404NotFound("download client not found")
		}
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &DownloadClientOutput{Body: updated}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "delete-download-client",
		Method:      http.MethodDelete,
		Path:        "/api/v1/download-clients/{id}",
		Summary:     "Delete a download client (admin)",
		Tags:        []string{"Downloaders"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*struct{}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		err := s.downloaders.DeleteClient(ctx, in.ID)
		if errors.Is(err, downloader.ErrNotFound) {
			return nil, huma.Error404NotFound("download client not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to delete download client", err)
		}
		return nil, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "test-download-client",
		Method:      http.MethodPost,
		Path:        "/api/v1/download-clients/{id}/test",
		Summary:     "Test connectivity to a download client (admin)",
		Tags:        []string{"Downloaders"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*MessageOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		msg, err := s.downloaders.TestClient(ctx, in.ID)
		if errors.Is(err, downloader.ErrNotFound) {
			return nil, huma.Error404NotFound("download client not found")
		}
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		out := &MessageOutput{}
		out.Body.OK = true
		out.Body.Message = msg
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "grab-release",
		Method:      http.MethodPost,
		Path:        "/api/v1/releases/grab",
		Summary:     "Send a release to the matching download client (admin)",
		Tags:        []string{"Downloaders"},
	}, func(ctx context.Context, in *GrabReleaseInput) (*MessageOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		clientName, err := s.downloaders.GrabRelease(ctx, downloader.GrabInput{
			SeriesID:    in.Body.SeriesID,
			IssueID:     in.Body.IssueID,
			GUID:        in.Body.GUID,
			Title:       in.Body.Title,
			Indexer:     in.Body.Indexer,
			Protocol:    in.Body.Protocol,
			DownloadURL: in.Body.DownloadURL,
		})
		if errors.Is(err, downloader.ErrNoClient) ||
			errors.Is(err, downloader.ErrDirectDownloadDisabled) ||
			errors.Is(err, downloader.ErrDirectDownloadURLNotAllowed) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			slog.Warn("grab release failed", "protocol", in.Body.Protocol, "indexer", in.Body.Indexer, "title", in.Body.Title, "error", err)
			return nil, huma.Error502BadGateway(err.Error())
		}
		s.automation.NotifyGrab()
		grabEvent := notify.Event{
			Type:           notify.EventGrab,
			SeriesID:       in.Body.SeriesID,
			IssueID:        in.Body.IssueID,
			ReleaseTitle:   in.Body.Title,
			DownloadClient: clientName,
			Indexer:        in.Body.Indexer,
			Protocol:       in.Body.Protocol,
			GrabSource:     "Manual Grab",
			SizeBytes:      in.Body.SizeBytes,
		}
		go func(ev notify.Event) {
			_ = s.notifier.DispatchEvent(context.Background(), ev)
		}(grabEvent)
		out := &MessageOutput{}
		out.Body.OK = true
		out.Body.Message = "Sent to " + clientName
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "list-queue",
		Method:      http.MethodGet,
		Path:        "/api/v1/queue",
		Summary:     "Get unified live download queue enriched with Guttarr import status",
		Tags:        []string{"Downloaders"},
	}, func(ctx context.Context, _ *struct{}) (*QueueOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		snap, err := s.automation.CheckQueueSnapshot(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to query download queue", err)
		}
		out := &QueueOutput{}
		out.Body.Items = snap.Items
		out.Body.Watcher = snap.Watcher
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "cancel-direct-download",
		Method:      http.MethodPost,
		Path:        "/api/v1/queue/direct/{id}/cancel",
		Summary:     "Cancel an active or queued direct download (admin)",
		Tags:        []string{"Downloaders"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*MessageOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		err := s.downloaders.CancelDirectDownload(ctx, in.ID)
		if errors.Is(err, downloader.ErrDirectDownloadNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		s.automation.NotifyQueueChange()
		out := &MessageOutput{}
		out.Body.OK = true
		out.Body.Message = "Direct download cancelled"
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "retry-direct-download",
		Method:      http.MethodPost,
		Path:        "/api/v1/queue/direct/{id}/retry",
		Summary:     "Retry a failed direct download (admin)",
		Tags:        []string{"Downloaders"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*MessageOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		err := s.downloaders.RetryDirectDownload(ctx, in.ID)
		if errors.Is(err, downloader.ErrDirectDownloadNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		s.automation.NotifyGrab()
		out := &MessageOutput{}
		out.Body.OK = true
		out.Body.Message = "Direct download re-queued"
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "remove-direct-download",
		Method:      http.MethodDelete,
		Path:        "/api/v1/queue/direct/{id}",
		Summary:     "Remove a direct download entry from the queue (admin)",
		Tags:        []string{"Downloaders"},
	}, func(ctx context.Context, in *struct {
		ID          string `path:"id"`
		DeleteFiles bool   `query:"delete_files"`
	}) (*struct{}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		err := s.downloaders.RemoveDirectDownload(ctx, in.ID, in.DeleteFiles)
		if errors.Is(err, downloader.ErrDirectDownloadNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		s.automation.NotifyQueueChange()
		return nil, nil
	})
}
