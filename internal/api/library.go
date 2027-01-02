package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
)

type SeriesListOutput struct {
	Body struct {
		Series []library.Series `json:"series"`
	}
}

type SeriesDetailOutput struct {
	Body *library.SeriesDetail
}

type AddSeriesInput struct {
	Body struct {
		RootFolderID     string `json:"root_folder_id" minLength:"1"`
		FolderName       string `json:"folder_name,omitempty"`
		CustomTitle      string `json:"custom_title,omitempty"`
		Provider         string `json:"provider" minLength:"1"`
		ExternalID       string `json:"external_id" minLength:"1"`
		MediaType        string `json:"media_type,omitempty"`
		MonitorStrategy  string `json:"monitor_strategy,omitempty"`
		MonitorPolicy    string `json:"monitor_policy,omitempty"`
		MonitorSpecials  *bool  `json:"monitor_specials,omitempty"`
		MonitorOmnibuses *bool  `json:"monitor_omnibuses,omitempty"`
	}
}

type PatchSeriesInput struct {
	ID   string `path:"id"`
	Body struct {
		Monitored        *bool   `json:"monitored,omitempty"`
		Inherit          *bool   `json:"inherit,omitempty"`
		MonitorPolicy    string  `json:"monitor_policy,omitempty"`
		MonitorSpecials  *bool   `json:"monitor_specials,omitempty"`
		MonitorOmnibuses *bool   `json:"monitor_omnibuses,omitempty"`
		ApplyToExisting  bool      `json:"apply_to_existing,omitempty"`
		LanguageISO      *string   `json:"language_iso,omitempty"`
		SearchAliases    *[]string `json:"search_aliases,omitempty"`
		CustomTitle      *string   `json:"custom_title,omitempty"`
	}
}

type PatchMonitorInput struct {
	ID   string `path:"id"`
	Body struct {
		Monitored *bool   `json:"monitored,omitempty"`
		IssueType *string `json:"issue_type,omitempty"`
	}
}

type IssueOutput struct {
	Body *library.Issue
}

type ScanOutput struct {
	Body *library.ScanResult
}

type DiscoverOutput struct {
	Body struct {
		Folders []library.DiscoveredFolder `json:"folders"`
	}
}

func (s *Server) registerLibraryRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "list-series",
		Method:      http.MethodGet,
		Path:        "/api/v1/series",
		Summary:     "List series in the library",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		RootFolderID string `query:"root_folder_id"`
		MediaType    string `query:"media_type"`
		Query        string `query:"query"`
	}) (*SeriesListOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		list, err := s.library.ListSeries(ctx, library.ListFilter{
			RootFolderID: in.RootFolderID,
			MediaType:    in.MediaType,
			Query:        in.Query,
		})
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list series", err)
		}
		out := &SeriesListOutput{}
		out.Body.Series = list
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "add-series",
		Method:      http.MethodPost,
		Path:        "/api/v1/series",
		Summary:     "Add a series from a metadata provider (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *AddSeriesInput) (*SeriesDetailOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		detail, err := s.library.AddSeries(ctx, library.AddSeriesInput{
			RootFolderID:     in.Body.RootFolderID,
			FolderName:       in.Body.FolderName,
			CustomTitle:      in.Body.CustomTitle,
			Provider:         in.Body.Provider,
			ExternalID:       in.Body.ExternalID,
			MediaType:        in.Body.MediaType,
			MonitorStrategy:  in.Body.MonitorStrategy,
			MonitorPolicy:    in.Body.MonitorPolicy,
			MonitorSpecials:  in.Body.MonitorSpecials,
			MonitorOmnibuses: in.Body.MonitorOmnibuses,
		})
		if errors.Is(err, library.ErrValidation) || errors.Is(err, metadata.ErrProviderDisabled) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, library.ErrConflict) {
			return nil, huma.Error409Conflict(err.Error())
		}
		if errors.Is(err, metadata.ErrSeriesNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to add series", err)
		}
		return &SeriesDetailOutput{Body: detail}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "get-series",
		Method:      http.MethodGet,
		Path:        "/api/v1/series/{id}",
		Summary:     "Get series details, issues, and matched files",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*SeriesDetailOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		detail, err := s.library.GetSeries(ctx, in.ID)
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound("series not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to get series", err)
		}
		return &SeriesDetailOutput{Body: detail}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "patch-series",
		Method:      http.MethodPatch,
		Path:        "/api/v1/series/{id}",
		Summary:     "Update series monitoring state and rules (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *PatchSeriesInput) (*SeriesDetailOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		detail, err := s.library.UpdateSeriesMonitoring(ctx, in.ID, library.UpdateSeriesMonitoringInput{
			Monitored:        in.Body.Monitored,
			Inherit:          in.Body.Inherit,
			MonitorPolicy:    in.Body.MonitorPolicy,
			MonitorSpecials:  in.Body.MonitorSpecials,
			MonitorOmnibuses: in.Body.MonitorOmnibuses,
			ApplyToExisting:  in.Body.ApplyToExisting,
			LanguageISO:      in.Body.LanguageISO,
			SearchAliases:    in.Body.SearchAliases,
			CustomTitle:      in.Body.CustomTitle,
		})
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound("series not found")
		}
		if errors.Is(err, library.ErrValidation) || errors.Is(err, metadata.ErrProviderDisabled) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to update series", err)
		}
		return &SeriesDetailOutput{Body: detail}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "delete-series",
		Method:      http.MethodDelete,
		Path:        "/api/v1/series/{id}",
		Summary:     "Remove a series from library database and optionally delete its files from disk (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		ID          string `path:"id"`
		DeleteFiles bool   `query:"delete_files"`
	}) (*struct{}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		err := s.library.DeleteSeries(ctx, in.ID, in.DeleteFiles)
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound("series not found")
		}
		if errors.Is(err, library.ErrValidation) || errors.Is(err, metadata.ErrProviderDisabled) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to delete series", err)
		}
		return nil, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "refresh-series",
		Method:      http.MethodPost,
		Path:        "/api/v1/series/{id}/refresh",
		Summary:     "Refresh series metadata from its primary provider (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*SeriesDetailOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		detail, err := s.library.RefreshSeries(ctx, in.ID)
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound("series not found")
		}
		if errors.Is(err, metadata.ErrProviderDisabled) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error502BadGateway(err.Error())
		}
		return &SeriesDetailOutput{Body: detail}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "scan-series",
		Method:      http.MethodPost,
		Path:        "/api/v1/series/{id}/scan",
		Summary:     "Scan a single series folder on disk (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*ScanOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.library.ScanSeries(ctx, in.ID)
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound("series not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("scan failed", err)
		}
		return &ScanOutput{Body: res}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "scan-library",
		Method:      http.MethodPost,
		Path:        "/api/v1/library/scan",
		Summary:     "Scan all series folders on disk (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, _ *struct{}) (*ScanOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.library.ScanAll(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("library scan failed", err)
		}
		return &ScanOutput{Body: res}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "discover-root-folder",
		Method:      http.MethodGet,
		Path:        "/api/v1/root-folders/{id}/discover",
		Summary:     "Discover unmapped series folders inside a root folder (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*DiscoverOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		folders, err := s.library.DiscoverUnmappedFolders(ctx, in.ID)
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound("root folder not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to discover folders", err)
		}
		out := &DiscoverOutput{}
		out.Body.Folders = folders
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "patch-issue",
		Method:      http.MethodPatch,
		Path:        "/api/v1/issues/{id}",
		Summary:     "Update issue monitoring state or type (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *PatchMonitorInput) (*IssueOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		iss, err := s.library.UpdateIssue(ctx, in.ID, library.UpdateIssueInput{
			Monitored: in.Body.Monitored,
			IssueType: in.Body.IssueType,
		})
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound("issue not found")
		}
		if errors.Is(err, library.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, library.ErrConflict) {
			return nil, huma.Error409Conflict(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to update issue", err)
		}
		return &IssueOutput{Body: iss}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "refresh-issue",
		Method:      http.MethodPost,
		Path:        "/api/v1/issues/{id}/refresh",
		Summary:     "Refresh enriched per-issue metadata from its primary provider (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*IssueOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		iss, err := s.library.RefreshIssue(ctx, in.ID)
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound("issue not found")
		}
		if errors.Is(err, library.ErrValidation) || errors.Is(err, metadata.ErrIssueDetailNotFound) || errors.Is(err, metadata.ErrProviderDisabled) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error502BadGateway(err.Error())
		}
		return &IssueOutput{Body: iss}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "bulk-monitor-issues",
		Method:      http.MethodPost,
		Path:        "/api/v1/issues/bulk-monitor",
		Summary:     "Update monitoring state for multiple issues at once (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		Body struct {
			IssueIDs  []string `json:"issue_ids"`
			Monitored bool     `json:"monitored"`
		}
	}) (*struct {
		Body struct {
			Updated int `json:"updated"`
		}
	}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		updated, err := s.library.BulkSetIssuesMonitored(ctx, in.Body.IssueIDs, in.Body.Monitored)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to update issues monitoring", err)
		}
		out := &struct {
			Body struct {
				Updated int `json:"updated"`
			}
		}{}
		out.Body.Updated = updated
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "delete-issue-file",
		Method:      http.MethodDelete,
		Path:        "/api/v1/issues/{id}/file",
		Summary:     "Delete on-disk file(s) attached to an issue and reset its status (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*IssueOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		iss, _, err := s.library.DeleteIssueFiles(ctx, in.ID)
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound("issue not found")
		}
		if errors.Is(err, library.ErrValidation) || errors.Is(err, metadata.ErrProviderDisabled) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to delete issue file", err)
		}
		return &IssueOutput{Body: iss}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "bulk-delete-issue-files",
		Method:      http.MethodPost,
		Path:        "/api/v1/issues/delete-files",
		Summary:     "Delete on-disk files for multiple selected issues at once (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		Body struct {
			IssueIDs []string `json:"issue_ids"`
		}
	}) (*struct {
		Body *library.BulkDeleteFilesResult
	}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.library.DeleteIssuesFiles(ctx, in.Body.IssueIDs)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to delete issue files", err)
		}
		return &struct {
			Body *library.BulkDeleteFilesResult
		}{Body: res}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "match-book-file",
		Method:      http.MethodPost,
		Path:        "/api/v1/book-files/{id}/match",
		Summary:     "Manually match an unmatched book file to an issue in the same series (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		ID   string `path:"id"`
		Body struct {
			IssueID         string `json:"issue_id" minLength:"1"`
			ReplaceExisting bool   `json:"replace_existing,omitempty"`
			RenameAndSync   bool   `json:"rename_and_sync,omitempty"`
		}
	}) (*struct {
		Body *library.MatchBookFileResult
	}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.library.MatchBookFile(ctx, in.ID, library.MatchBookFileInput{
			IssueID:         in.Body.IssueID,
			ReplaceExisting: in.Body.ReplaceExisting,
		})
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if errors.Is(err, library.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, library.ErrConflict) {
			return nil, huma.Error409Conflict(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to match book file", err)
		}
		if in.Body.RenameAndSync {
			rs, rsErr := s.files.RenameAndSyncBookFile(ctx, in.ID)
			if rsErr != nil {
				res.Warnings = append(res.Warnings, rsErr.Error())
			} else if rs != nil {
				res.Renamed = rs.Renamed
				res.ComicInfoSync = rs.ComicInfoSynced
				res.Warnings = append(res.Warnings, rs.Warnings...)
				if updatedBF, bfErr := s.library.GetBookFile(ctx, in.ID); bfErr == nil && updatedBF != nil {
					res.BookFile = *updatedBF
					if res.Issue.File != nil && res.Issue.File.ID == updatedBF.ID {
						bfCopy := *updatedBF
						res.Issue.File = &bfCopy
					}
					for i := range res.Issue.Files {
						if res.Issue.Files[i].ID == updatedBF.ID {
							res.Issue.Files[i] = *updatedBF
						}
					}
				}
			}
		}
		return &struct {
			Body *library.MatchBookFileResult
		}{Body: res}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "unmatch-book-file",
		Method:      http.MethodPost,
		Path:        "/api/v1/book-files/{id}/unmatch",
		Summary:     "Detach a matched book file from its issue without deleting it from disk (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*struct {
		Body *library.UnmatchBookFileResult
	}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.library.UnmatchBookFile(ctx, in.ID)
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound("book file not found")
		}
		if errors.Is(err, library.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to unmatch book file", err)
		}
		return &struct {
			Body *library.UnmatchBookFileResult
		}{Body: res}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "delete-unmatched-book-file",
		Method:      http.MethodDelete,
		Path:        "/api/v1/book-files/{id}",
		Summary:     "Delete an unmatched book file from disk (via Recycle Bin if enabled) (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*struct {
		Body struct {
			Deleted bool `json:"deleted"`
		}
	}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		err := s.library.DeleteUnmatchedBookFile(ctx, in.ID)
		if errors.Is(err, library.ErrNotFound) {
			return nil, huma.Error404NotFound("book file not found")
		}
		if errors.Is(err, library.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, library.ErrConflict) {
			return nil, huma.Error409Conflict(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to delete unmatched book file", err)
		}
		out := &struct {
			Body struct {
				Deleted bool `json:"deleted"`
			}
		}{}
		out.Body.Deleted = true
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "bulk-delete-unmatched-book-files",
		Method:      http.MethodPost,
		Path:        "/api/v1/book-files/delete",
		Summary:     "Delete multiple unmatched book files from disk (via Recycle Bin if enabled) (admin)",
		Tags:        []string{"Library"},
	}, func(ctx context.Context, in *struct {
		Body struct {
			BookFileIDs []string `json:"book_file_ids"`
		}
	}) (*struct {
		Body *library.BulkDeleteFilesResult
	}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		res, err := s.library.DeleteUnmatchedBookFiles(ctx, in.Body.BookFileIDs)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to delete unmatched book files", err)
		}
		return &struct {
			Body *library.BulkDeleteFilesResult
		}{Body: res}, nil
	})
}
