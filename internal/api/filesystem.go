package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/filesystem"
)

type FilesystemBrowseInput struct {
	Path          string `query:"path" doc:"Absolute directory path to browse (defaults to / or configured browse root)"`
	IncludeHidden bool   `query:"include_hidden" doc:"Include hidden directories starting with '.'"`
}

type FilesystemBrowseOutput struct {
	Body *filesystem.BrowseResult
}

func (s *Server) registerFilesystemRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "browse-filesystem",
		Method:      http.MethodGet,
		Path:        "/api/v1/filesystem/browse",
		Summary:     "Browse server-side directories (admin)",
		Tags:        []string{"Filesystem"},
	}, func(ctx context.Context, in *FilesystemBrowseInput) (*FilesystemBrowseOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}

		res, err := s.fsBrowser.Browse(in.Path, in.IncludeHidden)
		if errors.Is(err, filesystem.ErrInvalidPath) {
			return nil, huma.Error400BadRequest(err.Error())
		}
		if errors.Is(err, filesystem.ErrForbidden) {
			return nil, huma.Error403Forbidden(err.Error())
		}
		if errors.Is(err, filesystem.ErrNotFound) {
			return nil, huma.Error404NotFound(err.Error())
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to browse filesystem", err)
		}

		return &FilesystemBrowseOutput{Body: res}, nil
	})
}
