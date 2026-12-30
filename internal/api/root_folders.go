package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/filesystem"
	"github.com/guttarr/guttarr/internal/rootfolder"
)

type RootFoldersOutput struct {
	Body struct {
		RootFolders []rootfolder.RootFolder `json:"root_folders"`
	}
}

type RootFolderOutput struct {
	Body *rootfolder.RootFolder
}

type RootFolderCreateInput struct {
	Body struct {
		Name                    string `json:"name" minLength:"1"`
		Path                    string `json:"path" minLength:"1"`
		MediaType               string `json:"media_type" enum:"bd,comic,manga,mixed"`
		DefaultMetadataProvider string `json:"default_metadata_provider,omitempty"`
		DefaultNamingTemplate   string `json:"default_naming_template,omitempty"`
		DefaultMonitorPolicy    string `json:"default_monitor_policy,omitempty"`
		DefaultMonitorSpecials  *bool  `json:"default_monitor_specials,omitempty"`
		DefaultMonitorOmnibuses *bool  `json:"default_monitor_omnibuses,omitempty"`
	}
}

type RootFolderUpdateInput struct {
	ID   string `path:"id"`
	Body struct {
		Name                    string `json:"name" minLength:"1"`
		Path                    string `json:"path" minLength:"1"`
		MediaType               string `json:"media_type" enum:"bd,comic,manga,mixed"`
		DefaultMetadataProvider string `json:"default_metadata_provider,omitempty"`
		DefaultNamingTemplate   string `json:"default_naming_template,omitempty"`
		DefaultMonitorPolicy    string `json:"default_monitor_policy,omitempty"`
		DefaultMonitorSpecials  *bool  `json:"default_monitor_specials,omitempty"`
		DefaultMonitorOmnibuses *bool  `json:"default_monitor_omnibuses,omitempty"`
	}
}

func (s *Server) registerRootFolderRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "list-root-folders",
		Method:      http.MethodGet,
		Path:        "/api/v1/root-folders",
		Summary:     "List configured root folders (libraries)",
		Tags:        []string{"RootFolders"},
	}, func(ctx context.Context, _ *struct{}) (*RootFoldersOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		folders, err := s.rootFolders.List(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list root folders", err)
		}
		out := &RootFoldersOutput{}
		out.Body.RootFolders = folders
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "create-root-folder",
		Method:      http.MethodPost,
		Path:        "/api/v1/root-folders",
		Summary:     "Create a root folder (admin)",
		Tags:        []string{"RootFolders"},
	}, func(ctx context.Context, in *RootFolderCreateInput) (*RootFolderOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		validatedPath, valErr := s.fsBrowser.ValidateConfiguredPath(in.Body.Path)
		if valErr != nil {
			if errors.Is(valErr, filesystem.ErrForbidden) {
				return nil, huma.Error403Forbidden(valErr.Error())
			}
			return nil, huma.Error400BadRequest(valErr.Error())
		}
		rf, err := s.rootFolders.Create(ctx, rootfolder.CreateInput{
			Name:                    in.Body.Name,
			Path:                    validatedPath,
			MediaType:               in.Body.MediaType,
			DefaultMetadataProvider: in.Body.DefaultMetadataProvider,
			DefaultNamingTemplate:   in.Body.DefaultNamingTemplate,
			DefaultMonitorPolicy:    in.Body.DefaultMonitorPolicy,
			DefaultMonitorSpecials:  in.Body.DefaultMonitorSpecials,
			DefaultMonitorOmnibuses: in.Body.DefaultMonitorOmnibuses,
		})
		if errors.Is(err, rootfolder.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, rootfolder.ErrConflict) {
			return nil, huma.Error409Conflict(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to create root folder", err)
		}
		return &RootFolderOutput{Body: rf}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "update-root-folder",
		Method:      http.MethodPut,
		Path:        "/api/v1/root-folders/{id}",
		Summary:     "Update a root folder (admin)",
		Tags:        []string{"RootFolders"},
	}, func(ctx context.Context, in *RootFolderUpdateInput) (*RootFolderOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		validatedPath, valErr := s.fsBrowser.ValidateConfiguredPath(in.Body.Path)
		if valErr != nil {
			if errors.Is(valErr, filesystem.ErrForbidden) {
				return nil, huma.Error403Forbidden(valErr.Error())
			}
			return nil, huma.Error400BadRequest(valErr.Error())
		}
		rf, err := s.rootFolders.Update(ctx, in.ID, rootfolder.UpdateInput{
			Name:                    in.Body.Name,
			Path:                    validatedPath,
			MediaType:               in.Body.MediaType,
			DefaultMetadataProvider: in.Body.DefaultMetadataProvider,
			DefaultNamingTemplate:   in.Body.DefaultNamingTemplate,
			DefaultMonitorPolicy:    in.Body.DefaultMonitorPolicy,
			DefaultMonitorSpecials:  in.Body.DefaultMonitorSpecials,
			DefaultMonitorOmnibuses: in.Body.DefaultMonitorOmnibuses,
		})
		if errors.Is(err, rootfolder.ErrNotFound) {
			return nil, huma.Error404NotFound("root folder not found")
		}
		if errors.Is(err, rootfolder.ErrValidation) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, rootfolder.ErrConflict) {
			return nil, huma.Error409Conflict(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to update root folder", err)
		}
		return &RootFolderOutput{Body: rf}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "delete-root-folder",
		Method:      http.MethodDelete,
		Path:        "/api/v1/root-folders/{id}",
		Summary:     "Delete a root folder (admin)",
		Tags:        []string{"RootFolders"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*struct{}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		err := s.rootFolders.Delete(ctx, in.ID)
		if errors.Is(err, rootfolder.ErrNotFound) {
			return nil, huma.Error404NotFound("root folder not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to delete root folder", err)
		}
		return nil, nil
	})
}
