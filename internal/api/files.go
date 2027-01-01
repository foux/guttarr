package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/filesystem"
)

type FileSettingsOutput struct {
	Body *files.FileManagementSettings
}

type RecycleBinStatsOutput struct {
	Body *files.RecycleBinStats
}

type EmptyRecycleBinOutput struct {
	Body *files.EmptyRecycleBinResult
}

type UpdateFileSettingsInput struct {
	Body struct {
		SeriesFolderTemplate  string  `json:"series_folder_template"`
		FileNamingTemplate    string  `json:"file_naming_template"`
		OneShotNamingTemplate string  `json:"oneshot_naming_template,omitempty"`
		UseHardlinks          bool    `json:"use_hardlinks"`
		AutoConvertMode       string  `json:"auto_convert_mode" enum:"none,cbr_to_cbz,cbr_pdf_to_cbz"`
		EmbedComicInfo        bool    `json:"embed_comicinfo"`
		AutoSyncComicInfo     bool    `json:"auto_sync_comicinfo"`
		EmbedComicInfoPages   bool    `json:"embed_comicinfo_pages,omitempty"`
		RecycleBinEnabled     *bool   `json:"recycle_bin_enabled,omitempty"`
		RecycleBinPath        *string `json:"recycle_bin_path,omitempty"`
		RecycleBinCleanupDays *int    `json:"recycle_bin_cleanup_days,omitempty"`
	}
}

type IssueComicInfoPreviewOutput struct {
	Body *files.IssueComicInfoPreview
}

type RenamePreviewOutput struct {
	Body struct {
		Items []files.RenamePreviewItem `json:"items"`
	}
}

type BatchOpOutput struct {
	Body *files.BatchOpResult
}

func (s *Server) registerFileRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "get-file-management-settings",
		Method:      http.MethodGet,
		Path:        "/api/v1/settings/file-management",
		Summary:     "Get file management, naming, conversion, and tagging settings",
		Tags:        []string{"Files"},
	}, func(ctx context.Context, _ *struct{}) (*FileSettingsOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		cfg, err := s.files.GetSettings(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load file settings", err)
		}
		return &FileSettingsOutput{Body: cfg}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "update-file-management-settings",
		Method:      http.MethodPut,
		Path:        "/api/v1/settings/file-management",
		Summary:     "Update file management settings (admin)",
		Tags:        []string{"Files"},
	}, func(ctx context.Context, in *UpdateFileSettingsInput) (*FileSettingsOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		existing, err := s.files.GetSettings(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load file settings", err)
		}

		rbPath := existing.RecycleBinPath
		if in.Body.RecycleBinPath != nil {
			rbPath = strings.TrimSpace(*in.Body.RecycleBinPath)
		}
		rbEnabled := existing.RecycleBinEnabled
		if in.Body.RecycleBinEnabled != nil {
			rbEnabled = *in.Body.RecycleBinEnabled
		} else if in.Body.RecycleBinPath != nil {
			// Legacy API callers omitting recycle_bin_enabled infer enabled from a non-empty path.
			rbEnabled = rbPath != ""
		}
		if rbEnabled && rbPath != "" {
			validated, valErr := s.fsBrowser.ValidateConfiguredPath(rbPath)
			if valErr != nil {
				if errors.Is(valErr, filesystem.ErrForbidden) {
					return nil, huma.Error403Forbidden(valErr.Error())
				}
				return nil, huma.Error400BadRequest(valErr.Error())
			}
			rbPath = validated
		}
		rbDays := existing.RecycleBinCleanupDays
		if in.Body.RecycleBinCleanupDays != nil {
			rbDays = *in.Body.RecycleBinCleanupDays
		}

		cfg, err := s.files.UpdateSettings(ctx, files.FileManagementSettings{
			SeriesFolderTemplate:  in.Body.SeriesFolderTemplate,
			FileNamingTemplate:    in.Body.FileNamingTemplate,
			OneShotNamingTemplate: in.Body.OneShotNamingTemplate,
			UseHardlinks:          in.Body.UseHardlinks,
			AutoConvertMode:       in.Body.AutoConvertMode,
			EmbedComicInfo:        in.Body.EmbedComicInfo,
			AutoSyncComicInfo:     in.Body.AutoSyncComicInfo,
			EmbedComicInfoPages:   in.Body.EmbedComicInfoPages,
			RecycleBinEnabled:     rbEnabled,
			RecycleBinPath:        rbPath,
			RecycleBinCleanupDays: rbDays,
		})
		if errors.Is(err, files.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to update file settings", err)
		}
		return &FileSettingsOutput{Body: cfg}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "get-recycle-bin-stats",
		Method:      http.MethodGet,
		Path:        "/api/v1/settings/file-management/recycle-bin",
		Summary:     "Get Recycle Bin file count and size",
		Tags:        []string{"Files"},
	}, func(ctx context.Context, _ *struct{}) (*RecycleBinStatsOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		stats, err := s.files.GetRecycleBinStats(ctx)
		if errors.Is(err, files.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to inspect recycle bin", err)
		}
		return &RecycleBinStatsOutput{Body: stats}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "empty-recycle-bin",
		Method:      http.MethodPost,
		Path:        "/api/v1/settings/file-management/recycle-bin/empty",
		Summary:     "Empty the configured Recycle Bin folder (admin)",
		Tags:        []string{"Files"},
	}, func(ctx context.Context, _ *struct{}) (*EmptyRecycleBinOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.files.EmptyRecycleBin(ctx)
		if errors.Is(err, files.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to empty recycle bin", err)
		}
		return &EmptyRecycleBinOutput{Body: res}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "preview-series-rename",
		Method:      http.MethodGet,
		Path:        "/api/v1/series/{id}/rename-preview",
		Summary:     "Preview file renames, conversion needs, and ComicInfo.xml sync state for a series",
		Tags:        []string{"Files"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*RenamePreviewOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		items, err := s.files.PreviewRename(ctx, in.ID)
		if errors.Is(err, files.ErrNotFound) {
			return nil, huma.Error404NotFound("series not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to build rename preview", err)
		}
		out := &RenamePreviewOutput{}
		out.Body.Items = items
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "apply-series-rename",
		Method:      http.MethodPost,
		Path:        "/api/v1/series/{id}/rename",
		Summary:     "Rename matched files in a series according to naming template (admin)",
		Tags:        []string{"Files"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*BatchOpOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.files.ApplyRename(ctx, in.ID)
		if errors.Is(err, files.ErrNotFound) {
			return nil, huma.Error404NotFound("series not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("rename failed", err)
		}
		return &BatchOpOutput{Body: res}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "rename-series-folder",
		Method:      http.MethodPost,
		Path:        "/api/v1/series/{id}/rename-folder",
		Summary:     "Rename a series directory on disk according to series_folder_template (admin)",
		Tags:        []string{"Files"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*struct {
		Body struct {
			Renamed    bool   `json:"renamed"`
			FolderName string `json:"folder_name"`
		}
	}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		renamed, err := s.files.RenameSeriesFolder(ctx, in.ID)
		if errors.Is(err, files.ErrNotFound) {
			return nil, huma.Error404NotFound("series not found")
		}
		if errors.Is(err, files.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, files.ErrConflict) {
			return nil, huma.Error409Conflict(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to rename series folder", err)
		}
		detail, err := s.library.GetSeries(ctx, in.ID)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to reload series after folder rename", err)
		}
		out := &struct {
			Body struct {
				Renamed    bool   `json:"renamed"`
				FolderName string `json:"folder_name"`
			}
		}{}
		out.Body.Renamed = renamed
		out.Body.FolderName = detail.FolderName
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "sync-series-metadata",
		Method:      http.MethodPost,
		Path:        "/api/v1/series/{id}/sync-metadata",
		Summary:     "Embed updated ComicInfo.xml into CBZ archives for a series (admin)",
		Tags:        []string{"Files"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*BatchOpOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.files.SyncSeriesMetadata(ctx, in.ID)
		if errors.Is(err, files.ErrNotFound) {
			return nil, huma.Error404NotFound("series not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("metadata sync failed", err)
		}
		return &BatchOpOutput{Body: res}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "convert-series-files",
		Method:      http.MethodPost,
		Path:        "/api/v1/series/{id}/convert",
		Summary:     "Convert CBR/PDF files in a series to CBZ (admin)",
		Tags:        []string{"Files"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*BatchOpOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.files.ConvertSeriesFiles(ctx, in.ID)
		if errors.Is(err, files.ErrNotFound) {
			return nil, huma.Error404NotFound("series not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("conversion failed", err)
		}
		return &BatchOpOutput{Body: res}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "preview-issue-comicinfo",
		Method:      http.MethodGet,
		Path:        "/api/v1/issues/{id}/comicinfo",
		Summary:     "Preview the full Anansi ComicInfo v2.0/v2.1 metadata and XML for an issue",
		Tags:        []string{"Files"},
	}, func(ctx context.Context, in *struct {
		ID           string `path:"id"`
		IncludePages string `query:"include_pages"`
	}) (*IssueComicInfoPreviewOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		var includePagesPtr *bool
		if in.IncludePages == "true" || in.IncludePages == "1" {
			v := true
			includePagesPtr = &v
		} else if in.IncludePages == "false" || in.IncludePages == "0" {
			v := false
			includePagesPtr = &v
		}
		preview, err := s.files.PreviewIssueComicInfo(ctx, in.ID, includePagesPtr)
		if errors.Is(err, files.ErrNotFound) {
			return nil, huma.Error404NotFound("issue not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to preview ComicInfo.xml", err)
		}
		return &IssueComicInfoPreviewOutput{Body: preview}, nil
	})
}
