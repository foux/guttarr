package api

import (
	"database/sql"
	"io/fs"
	"net/http"
	"strings"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/foux/guttarr/internal/auth"
	"github.com/foux/guttarr/internal/rootfolder"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// Options configures the HTTP API server.
type Options struct {
	DB        *sql.DB
	Version   string
	PublicURL string
	StaticFS  fs.FS
}

// Server wraps the Chi router and Huma OpenAPI instance.
type Server struct {
	router      chi.Router
	api         huma.API
	db          *sql.DB
	auth        *auth.Service
	rootFolders *rootfolder.Service
	version     string
	publicURL   string
}

// NewServer builds the HTTP server with all registered API routes and optional static SPA handler.
func NewServer(opts Options) *Server {
	router := chi.NewRouter()
	router.Use(middleware.RequestID)
	router.Use(middleware.RealIP)
	router.Use(middleware.Recoverer)

	version := opts.Version
	if version == "" {
		version = "dev"
	}

	s := &Server{
		router:      router,
		db:          opts.DB,
		auth:        auth.NewService(opts.DB),
		rootFolders: rootfolder.NewService(opts.DB),
		version:     version,
		publicURL:   strings.TrimRight(opts.PublicURL, "/"),
	}

	router.Use(s.authContextMiddleware)

	humaCfg := huma.DefaultConfig("Guttarr API", version)
	s.api = humachi.New(router, humaCfg)

	s.registerHealthRoutes()
	s.registerAuthRoutes()
	s.registerRootFolderRoutes()

	if opts.StaticFS != nil {
		s.mountSPA(opts.StaticFS)
	}

	return s
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	return s.router
}

func (s *Server) mountSPA(staticFS fs.FS) {
	fileServer := http.FileServer(http.FS(staticFS))

	s.router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}

		cleanPath := strings.TrimPrefix(r.URL.Path, "/")
		if cleanPath == "" {
			cleanPath = "index.html"
		}

		if f, err := staticFS.Open(cleanPath); err == nil {
			_ = f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}

		// SPA fallback to index.html for client-side routes.
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		fileServer.ServeHTTP(w, r2)
	})
}
