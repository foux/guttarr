package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/filesystem"
	"github.com/guttarr/guttarr/internal/notify"
)

func (s *Server) registerAutomationAndNotificationRoutes() {
	// --- Calendar ---
	huma.Register(s.api, huma.Operation{
		OperationID: "list-calendar",
		Method:      http.MethodGet,
		Path:        "/api/v1/calendar",
		Summary:     "List issue releases in a date range",
		Tags:        []string{"Calendar"},
	}, func(ctx context.Context, input *struct {
		Start string `query:"start" doc:"Start date YYYY-MM-DD"`
		End   string `query:"end" doc:"End date YYYY-MM-DD"`
	}) (*struct {
		Body struct {
			Items []automation.CalendarItem `json:"items"`
		}
	}, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		items, err := s.automation.ListCalendar(ctx, input.Start, input.End)
		if err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}
		res := &struct {
			Body struct {
				Items []automation.CalendarItem `json:"items"`
			}
		}{}
		res.Body.Items = items
		return res, nil
	})

	// --- Wanted (Missing Monitored Issues) ---
	huma.Register(s.api, huma.Operation{
		OperationID: "list-wanted",
		Method:      http.MethodGet,
		Path:        "/api/v1/wanted",
		Summary:     "List monitored issues missing from disk",
		Tags:        []string{"Automation"},
	}, func(ctx context.Context, input *struct {
		ReleaseFilter string `query:"release_filter" doc:"released | upcoming | all"`
		RootFolderID  string `query:"root_folder_id"`
		MediaType     string `query:"media_type"`
		IssueType     string `query:"issue_type"`
		Search        string `query:"search"`
		Sort          string `query:"sort"`
	}) (*struct{ Body automation.WantedListResult }, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		res, err := s.automation.ListWanted(ctx, automation.WantedFilter{
			ReleaseFilter: input.ReleaseFilter,
			RootFolderID:  input.RootFolderID,
			MediaType:     input.MediaType,
			IssueType:     input.IssueType,
			Search:        input.Search,
			Sort:          input.Sort,
		})
		if err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}
		return &struct{ Body automation.WantedListResult }{Body: *res}, nil
	})

	// --- Scheduled Tasks ---
	huma.Register(s.api, huma.Operation{
		OperationID: "list-tasks",
		Method:      http.MethodGet,
		Path:        "/api/v1/automation/tasks",
		Summary:     "List scheduled automation tasks",
		Tags:        []string{"Automation"},
	}, func(ctx context.Context, _ *struct{}) (*struct {
		Body struct {
			Items []automation.ScheduledTask `json:"items"`
		}
	}, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		items, err := s.automation.ListTasks(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}
		res := &struct {
			Body struct {
				Items []automation.ScheduledTask `json:"items"`
			}
		}{}
		res.Body.Items = items
		return res, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "update-task",
		Method:      http.MethodPut,
		Path:        "/api/v1/automation/tasks/{id}",
		Summary:     "Update a scheduled task",
		Tags:        []string{"Automation"},
	}, func(ctx context.Context, input *struct {
		ID   string `path:"id"`
		Body struct {
			Enabled         bool `json:"enabled"`
			IntervalMinutes int  `json:"interval_minutes"`
		}
	}) (*struct{ Body automation.ScheduledTask }, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		t, err := s.automation.UpdateTask(ctx, input.ID, input.Body.Enabled, input.Body.IntervalMinutes)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, huma.Error404NotFound("task not found")
			}
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &struct{ Body automation.ScheduledTask }{Body: *t}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "run-task",
		Method:      http.MethodPost,
		Path:        "/api/v1/automation/tasks/{id}/run",
		Summary:     "Trigger a scheduled task immediately",
		Tags:        []string{"Automation"},
	}, func(ctx context.Context, input *struct {
		ID string `path:"id"`
	}) (*struct{ Body automation.ScheduledTask }, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		t, err := s.automation.RunTaskNow(ctx, input.ID)
		if t == nil {
			if err != nil {
				return nil, huma.Error400BadRequest(err.Error())
			}
			return nil, huma.Error500InternalServerError("task state unavailable after execution")
		}
		return &struct{ Body automation.ScheduledTask }{Body: *t}, nil
	})

	// --- RSS Sync Rules & Dry-Run Preview ---
	huma.Register(s.api, huma.Operation{
		OperationID: "get-rss-settings",
		Method:      http.MethodGet,
		Path:        "/api/v1/automation/rss/settings",
		Summary:     "Get RSS Sync pack policy and minimum seeders settings",
		Tags:        []string{"Automation"},
	}, func(ctx context.Context, _ *struct{}) (*struct{ Body automation.RSSSyncSettings }, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		cfg, err := s.automation.GetRSSSettings(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}
		return &struct{ Body automation.RSSSyncSettings }{Body: *cfg}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "update-rss-settings",
		Method:      http.MethodPut,
		Path:        "/api/v1/automation/rss/settings",
		Summary:     "Update RSS Sync pack policy and minimum seeders settings (admin)",
		Tags:        []string{"Automation"},
	}, func(ctx context.Context, input *struct {
		Body struct {
			PackPolicy string `json:"pack_policy" enum:"skip,majority,any_wanted"`
			MinSeeders int    `json:"min_seeders" minimum:"0"`
		}
	}) (*struct{ Body automation.RSSSyncSettings }, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		cfg, err := s.automation.UpdateRSSSettings(ctx, input.Body.PackPolicy, input.Body.MinSeeders)
		if err != nil {
			if errors.Is(err, automation.ErrValidation) {
				return nil, huma.Error400BadRequest(err.Error())
			}
			return nil, huma.Error500InternalServerError(err.Error())
		}
		return &struct{ Body automation.RSSSyncSettings }{Body: *cfg}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "preview-rss-sync",
		Method:      http.MethodPost,
		Path:        "/api/v1/automation/rss/preview",
		Summary:     "Dry-run RSS Sync against live indexer feeds without grabbing (admin)",
		Tags:        []string{"Automation"},
	}, func(ctx context.Context, input *struct {
		Body struct {
			PackPolicy string `json:"pack_policy,omitempty" required:"false"`
			MinSeeders *int   `json:"min_seeders,omitempty" required:"false"`
		}
	}) (*struct{ Body automation.RSSSyncResult }, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		var override *automation.RSSSyncSettings
		if input.Body.PackPolicy != "" || input.Body.MinSeeders != nil {
			override = &automation.RSSSyncSettings{
				PackPolicy: input.Body.PackPolicy,
				MinSeeders: -1,
			}
			if input.Body.MinSeeders != nil {
				override.MinSeeders = *input.Body.MinSeeders
			}
		}
		res, err := s.automation.PreviewRSSSync(ctx, override)
		if err != nil {
			if errors.Is(err, automation.ErrValidation) {
				return nil, huma.Error400BadRequest(err.Error())
			}
			return nil, huma.Error502BadGateway(err.Error())
		}
		return &struct{ Body automation.RSSSyncResult }{Body: *res}, nil
	})

	// --- Remote Path Mappings ---
	huma.Register(s.api, huma.Operation{
		OperationID: "list-path-mappings",
		Method:      http.MethodGet,
		Path:        "/api/v1/automation/mappings",
		Summary:     "List remote path mappings",
		Tags:        []string{"Automation"},
	}, func(ctx context.Context, _ *struct{}) (*struct {
		Body struct {
			Items []automation.RemotePathMapping `json:"items"`
		}
	}, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		items, err := s.automation.ListMappings(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}
		res := &struct {
			Body struct {
				Items []automation.RemotePathMapping `json:"items"`
			}
		}{}
		res.Body.Items = items
		return res, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID:   "create-path-mapping",
		Method:        http.MethodPost,
		Path:          "/api/v1/automation/mappings",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create a remote path mapping",
		Tags:          []string{"Automation"},
	}, func(ctx context.Context, input *struct {
		Body struct {
			ClientID   string `json:"client_id"`
			RemotePath string `json:"remote_path"`
			LocalPath  string `json:"local_path"`
		}
	}) (*struct{ Body automation.RemotePathMapping }, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		validatedLocal, valErr := s.fsBrowser.ValidateConfiguredPath(input.Body.LocalPath)
		if valErr != nil {
			if errors.Is(valErr, filesystem.ErrForbidden) {
				return nil, huma.Error403Forbidden(valErr.Error())
			}
			return nil, huma.Error400BadRequest(valErr.Error())
		}
		m, err := s.automation.CreateMapping(ctx, input.Body.ClientID, input.Body.RemotePath, validatedLocal)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &struct{ Body automation.RemotePathMapping }{Body: *m}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "delete-path-mapping",
		Method:      http.MethodDelete,
		Path:        "/api/v1/automation/mappings/{id}",
		Summary:     "Delete a remote path mapping",
		Tags:        []string{"Automation"},
	}, func(ctx context.Context, input *struct {
		ID string `path:"id"`
	}) (*struct{}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if err := s.automation.DeleteMapping(ctx, input.ID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, huma.Error404NotFound("mapping not found")
			}
			return nil, huma.Error500InternalServerError(err.Error())
		}
		return nil, nil
	})

	// --- Interactive Manual Import ---
	huma.Register(s.api, huma.Operation{
		OperationID: "inspect-download-import",
		Method:      http.MethodPost,
		Path:        "/api/v1/import/inspect",
		Summary:     "Inspect a completed download path and return auto-matched comic files (admin)",
		Tags:        []string{"Automation"},
	}, func(ctx context.Context, input *struct {
		Body struct {
			ClientID string `json:"client_id,omitempty" required:"false"`
			Title    string `json:"title,omitempty" required:"false"`
			SavePath string `json:"save_path" minLength:"1"`
		}
	}) (*struct{ Body automation.ImportInspection }, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		savePath := input.Body.SavePath
		title := strings.TrimSpace(input.Body.Title)
		clientID := strings.TrimSpace(input.Body.ClientID)
		var pathFilter func(string) bool
		if clientID == "" {
			// Free local folder import: enforce browse root confinement & symlink safety on both root and child files.
			validated, valErr := s.fsBrowser.ValidatePath(savePath)
			if valErr != nil {
				switch {
				case errors.Is(valErr, filesystem.ErrForbidden):
					return nil, huma.Error403Forbidden(valErr.Error())
				case errors.Is(valErr, filesystem.ErrNotFound):
					return nil, huma.Error404NotFound(valErr.Error())
				default:
					return nil, huma.Error400BadRequest(valErr.Error())
				}
			}
			savePath = validated
			if title == "" {
				title = filepath.Base(validated)
			}
			pathFilter = func(p string) bool {
				_, err := s.fsBrowser.ValidatePath(p)
				return err == nil
			}
		} else if clientID == downloader.DirectClientID && s.downloaders.IsManagedDirectDownloadPath(ctx, savePath) {
			// Managed built-in direct download folder (may reside under DataDir/downloads/direct
			// when no custom download_dir is configured): confine strictly to tracked direct_downloads dirs.
			pathFilter = func(p string) bool {
				return s.downloaders.IsManagedDirectDownloadPath(ctx, p)
			}
		} else if s.fsBrowser.HasPathRestrictions() {
			resolvedLocal := s.automation.ResolveDownloadPath(ctx, clientID, savePath)
			if resolvedLocal == "" {
				return nil, huma.Error400BadRequest("invalid download save_path")
			}
			if _, valErr := s.fsBrowser.ValidatePath(resolvedLocal); valErr != nil {
				switch {
				case errors.Is(valErr, filesystem.ErrForbidden):
					return nil, huma.Error403Forbidden(valErr.Error())
				case errors.Is(valErr, filesystem.ErrNotFound):
					return nil, huma.Error404NotFound(valErr.Error())
				default:
					return nil, huma.Error400BadRequest(valErr.Error())
				}
			}
			pathFilter = func(p string) bool {
				_, err := s.fsBrowser.ValidatePath(p)
				return err == nil
			}
		}
		insp, err := s.automation.InspectDownload(ctx, clientID, title, savePath, pathFilter)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &struct{ Body automation.ImportInspection }{Body: *insp}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "execute-manual-import",
		Method:      http.MethodPost,
		Path:        "/api/v1/import/manual",
		Summary:     "Import selected comic files with optional series/issue overrides (admin)",
		Tags:        []string{"Automation"},
	}, func(ctx context.Context, input *struct {
		Body automation.ManualImportRequest
	}) (*struct{ Body automation.ManualImportResult }, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		for i := range input.Body.Items {
			rawPath := input.Body.Items[i].Path
			if input.Body.ClientID == downloader.DirectClientID && s.downloaders.IsManagedDirectDownloadPath(ctx, rawPath) {
				if fi, lerr := os.Lstat(rawPath); lerr != nil || !fi.Mode().IsRegular() {
					return nil, huma.Error400BadRequest("refusing to import symlink or non-regular file")
				}
				input.Body.Items[i].Path = filepath.Clean(rawPath)
				continue
			}
			if s.fsBrowser.HasPathRestrictions() {
				validated, valErr := s.fsBrowser.ValidatePath(rawPath)
				if valErr != nil {
					switch {
					case errors.Is(valErr, filesystem.ErrForbidden):
						return nil, huma.Error403Forbidden(valErr.Error())
					case errors.Is(valErr, filesystem.ErrNotFound):
						return nil, huma.Error404NotFound(valErr.Error())
					default:
						return nil, huma.Error400BadRequest(valErr.Error())
					}
				}
				// Reject symlinks on the original pathname even when their target sits inside BrowseRoots.
				if fi, lerr := os.Lstat(rawPath); lerr == nil && !fi.Mode().IsRegular() {
					return nil, huma.Error400BadRequest("refusing to import symlink or non-regular file")
				}
				input.Body.Items[i].Path = validated
			} else if fi, lerr := os.Lstat(rawPath); lerr == nil && !fi.Mode().IsRegular() {
				return nil, huma.Error400BadRequest("refusing to import symlink or non-regular file")
			}
		}
		res, err := s.automation.ExecuteManualImport(ctx, input.Body)
		if err != nil {
			if errors.Is(err, automation.ErrImportInProgress) {
				return nil, huma.Error409Conflict(err.Error())
			}
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &struct{ Body automation.ManualImportResult }{Body: *res}, nil
	})

	// --- Notifications ---
	huma.Register(s.api, huma.Operation{
		OperationID: "list-notifications",
		Method:      http.MethodGet,
		Path:        "/api/v1/notifications",
		Summary:     "List notification channels",
		Tags:        []string{"Notifications"},
	}, func(ctx context.Context, _ *struct{}) (*struct {
		Body struct {
			Items []notify.Channel `json:"items"`
		}
	}, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		items, err := s.notifier.ListChannels(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError(err.Error())
		}
		res := &struct {
			Body struct {
				Items []notify.Channel `json:"items"`
			}
		}{}
		res.Body.Items = items
		return res, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID:   "create-notification",
		Method:        http.MethodPost,
		Path:          "/api/v1/notifications",
		DefaultStatus: http.StatusCreated,
		Summary:       "Create a notification channel",
		Tags:          []string{"Notifications"},
	}, func(ctx context.Context, input *struct {
		Body struct {
			Name       string `json:"name"`
			Provider   string `json:"provider"`
			URL        string `json:"url"`
			Token      string `json:"token,omitempty" required:"false"`
			Username   string `json:"username,omitempty" required:"false"`
			AvatarURL  string `json:"avatar_url,omitempty" required:"false"`
			CoverStyle string `json:"cover_style,omitempty" required:"false"`
			OnGrab     bool   `json:"on_grab" required:"false"`
			OnImport   bool   `json:"on_import" required:"false"`
			OnNewIssue bool   `json:"on_new_issue" required:"false"`
			OnError    bool   `json:"on_error" required:"false"`
			Enabled    bool   `json:"enabled" required:"false"`
		}
	}) (*struct{ Body notify.Channel }, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		ch, err := s.notifier.CreateChannel(ctx, notify.Channel{
			Name:       input.Body.Name,
			Provider:   input.Body.Provider,
			URL:        input.Body.URL,
			Token:      input.Body.Token,
			Username:   input.Body.Username,
			AvatarURL:  input.Body.AvatarURL,
			CoverStyle: input.Body.CoverStyle,
			OnGrab:     input.Body.OnGrab,
			OnImport:   input.Body.OnImport,
			OnNewIssue: input.Body.OnNewIssue,
			OnError:    input.Body.OnError,
			Enabled:    input.Body.Enabled,
		})
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &struct{ Body notify.Channel }{Body: *ch}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "update-notification",
		Method:      http.MethodPut,
		Path:        "/api/v1/notifications/{id}",
		Summary:     "Update an existing notification channel",
		Tags:        []string{"Notifications"},
	}, func(ctx context.Context, input *struct {
		ID   string `path:"id"`
		Body struct {
			Name       string `json:"name"`
			Provider   string `json:"provider"`
			URL        string `json:"url"`
			Token      string `json:"token,omitempty" required:"false"`
			Username   string `json:"username,omitempty" required:"false"`
			AvatarURL  string `json:"avatar_url,omitempty" required:"false"`
			CoverStyle string `json:"cover_style,omitempty" required:"false"`
			OnGrab     bool   `json:"on_grab" required:"false"`
			OnImport   bool   `json:"on_import" required:"false"`
			OnNewIssue bool   `json:"on_new_issue" required:"false"`
			OnError    bool   `json:"on_error" required:"false"`
			Enabled    bool   `json:"enabled" required:"false"`
		}
	}) (*struct{ Body notify.Channel }, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		ch, err := s.notifier.UpdateChannel(ctx, input.ID, notify.Channel{
			Name:       input.Body.Name,
			Provider:   input.Body.Provider,
			URL:        input.Body.URL,
			Token:      input.Body.Token,
			Username:   input.Body.Username,
			AvatarURL:  input.Body.AvatarURL,
			CoverStyle: input.Body.CoverStyle,
			OnGrab:     input.Body.OnGrab,
			OnImport:   input.Body.OnImport,
			OnNewIssue: input.Body.OnNewIssue,
			OnError:    input.Body.OnError,
			Enabled:    input.Body.Enabled,
		})
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, huma.Error404NotFound("notification channel not found")
			}
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &struct{ Body notify.Channel }{Body: *ch}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "delete-notification",
		Method:      http.MethodDelete,
		Path:        "/api/v1/notifications/{id}",
		Summary:     "Delete a notification channel",
		Tags:        []string{"Notifications"},
	}, func(ctx context.Context, input *struct {
		ID string `path:"id"`
	}) (*struct{}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		if err := s.notifier.DeleteChannel(ctx, input.ID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, huma.Error404NotFound("notification channel not found")
			}
			return nil, huma.Error500InternalServerError(err.Error())
		}
		return nil, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "test-notification",
		Method:      http.MethodPost,
		Path:        "/api/v1/notifications/{id}/test",
		Summary:     "Send a test notification to a channel",
		Tags:        []string{"Notifications"},
	}, func(ctx context.Context, input *struct {
		ID string `path:"id"`
	}) (*struct {
		Body struct {
			OK      bool   `json:"ok"`
			Message string `json:"message"`
		}
	}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res := &struct {
			Body struct {
				OK      bool   `json:"ok"`
				Message string `json:"message"`
			}
		}{}
		if err := s.notifier.TestChannel(ctx, input.ID); err != nil {
			res.Body.OK = false
			res.Body.Message = err.Error()
			return res, nil
		}
		res.Body.OK = true
		res.Body.Message = "Test notification delivered"
		return res, nil
	})
}
