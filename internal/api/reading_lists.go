package api

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/go-chi/chi/v5"
)

type ReadingListsOutput struct {
	Body struct {
		ReadingLists []files.ReadingListSummary `json:"reading_lists"`
	}
}

type ReadingListDetailOutput struct {
	Body *files.ReadingListDetail
}

type ImportCBLInput struct {
	Body struct {
		XML         string `json:"xml" minLength:"1"`
		Description string `json:"description,omitempty"`
	}
}

func (s *Server) registerReadingListRoutes() {
	huma.Register(s.api, huma.Operation{
		OperationID: "list-reading-lists",
		Method:      http.MethodGet,
		Path:        "/api/v1/reading-lists",
		Summary:     "List imported CBL reading lists",
		Tags:        []string{"ReadingLists"},
	}, func(ctx context.Context, _ *struct{}) (*ReadingListsOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		lists, err := s.files.ListReadingLists(ctx)
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to list reading lists", err)
		}
		out := &ReadingListsOutput{}
		out.Body.ReadingLists = lists
		return out, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "import-reading-list",
		Method:      http.MethodPost,
		Path:        "/api/v1/reading-lists/import",
		Summary:     "Import a ComicBookLover (.cbl) reading list XML (admin)",
		Tags:        []string{"ReadingLists"},
	}, func(ctx context.Context, in *ImportCBLInput) (*ReadingListDetailOutput, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		detail, err := s.files.ImportCBL(ctx, []byte(in.Body.XML), in.Body.Description)
		if err != nil {
			return nil, huma.Error400BadRequest(err.Error())
		}
		return &ReadingListDetailOutput{Body: detail}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "get-reading-list",
		Method:      http.MethodGet,
		Path:        "/api/v1/reading-lists/{id}",
		Summary:     "Get a reading list and its ordered entries",
		Tags:        []string{"ReadingLists"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*ReadingListDetailOutput, error) {
		if _, err := requireAuth(ctx); err != nil {
			return nil, err
		}
		detail, err := s.files.GetReadingList(ctx, in.ID)
		if errors.Is(err, files.ErrNotFound) {
			return nil, huma.Error404NotFound("reading list not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to load reading list", err)
		}
		return &ReadingListDetailOutput{Body: detail}, nil
	})

	huma.Register(s.api, huma.Operation{
		OperationID: "delete-reading-list",
		Method:      http.MethodDelete,
		Path:        "/api/v1/reading-lists/{id}",
		Summary:     "Delete a reading list (admin)",
		Tags:        []string{"ReadingLists"},
	}, func(ctx context.Context, in *struct {
		ID string `path:"id"`
	}) (*struct{}, error) {
		if _, err := requireAdmin(ctx); err != nil {
			return nil, err
		}
		err := s.files.DeleteReadingList(ctx, in.ID)
		if errors.Is(err, files.ErrNotFound) {
			return nil, huma.Error404NotFound("reading list not found")
		}
		if err != nil {
			return nil, huma.Error500InternalServerError("failed to delete reading list", err)
		}
		return nil, nil
	})

	// Raw XML download endpoint for .cbl export.
	s.router.Get("/api/v1/reading-lists/{id}/export", func(w http.ResponseWriter, r *http.Request) {
		if userFromContext(r.Context()) == nil {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		id := chi.URLParam(r, "id")
		detail, err := s.files.GetReadingList(r.Context(), id)
		if errors.Is(err, files.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "failed to load reading list", http.StatusInternalServerError)
			return
		}
		xmlBytes, err := files.MarshalCBL(detail)
		if err != nil {
			http.Error(w, "failed to encode cbl", http.StatusInternalServerError)
			return
		}
		safeName := sanitizeCBLFilename(detail.Name)
		disposition := mime.FormatMediaType("attachment", map[string]string{"filename": safeName + ".cbl"})
		if disposition == "" {
			disposition = `attachment; filename="reading_list.cbl"`
		}
		w.Header().Set("Content-Type", "application/xml; charset=utf-8")
		w.Header().Set("Content-Disposition", disposition)
		_, _ = w.Write(xmlBytes)
	})
}

func sanitizeCBLFilename(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	for _, r := range strings.TrimSpace(name) {
		switch {
		case r < 0x20 || r == 0x7f:
			continue
		case r == ' ' || r == '/' || r == '\\' || r == '"' || r == '\'' || r == ':' || r == '*' || r == '?' || r == '<' || r == '>' || r == '|':
			b.WriteByte('_')
		default:
			b.WriteRune(r)
		}
	}
	cleaned := strings.Trim(b.String(), "._ ")
	if cleaned == "" {
		return "reading_list"
	}
	return cleaned
}
