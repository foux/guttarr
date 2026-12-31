package api

import (
	"context"
	"database/sql"
	"io/fs"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/guttarr/guttarr/internal/auth"
	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/bulk"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/filesystem"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/jobs"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/notify"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/guttarr/guttarr/internal/secretbox"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// Options configures the HTTP API server.
type Options struct {
	DB              *sql.DB
	Version         string
	PublicURL       string
	StaticFS        fs.FS
	MetadataManager *metadata.Manager
	BrowseRoots     []string
	DataDir         string
	TrustedProxies  []string
	SecretBox       *secretbox.Box
}

// Server wraps the Chi router and Huma OpenAPI instance.
type Server struct {
	router           chi.Router
	api              huma.API
	db               *sql.DB
	auth             *auth.Service
	rootFolders      *rootfolder.Service
	fsBrowser        *filesystem.Browser
	metadata         *metadata.Manager
	library          *library.Service
	files            *files.Service
	indexers         *indexer.Service
	downloaders      *downloader.Service
	notifier         *notify.Service
	automation       *automation.Service
	bulk             *bulk.Service
	jobs             *jobs.Tracker
	loginLimiter     *loginRateLimiter
	oidcFlows        *oidcFlowStore
	trustedProxies   []netip.Prefix
	activeSSEStreams atomic.Int32
	version          string
	publicURL        string
}

// NewServer builds the HTTP server with all registered API routes and optional static SPA handler.
func NewServer(opts Options) *Server {
	router := chi.NewRouter()
	router.Use(middleware.RequestID)
	router.Use(middleware.Recoverer)
	router.Use(securityHeadersMiddleware)

	version := opts.Version
	if version == "" {
		version = "dev"
	}

	metaMgr := opts.MetadataManager
	if metaMgr == nil {
		metaMgr = metadata.NewManager(opts.DB, nil)
	}
	jobTracker := jobs.NewTracker()

	libSvc := library.NewService(opts.DB, metaMgr)
	fileSvc := files.NewService(opts.DB, jobTracker)
	idxSvc := indexer.NewService(opts.DB, nil)
	dlSvc := downloader.NewService(opts.DB, nil)
	if strings.TrimSpace(opts.DataDir) != "" {
		fileSvc.SetDataDir(opts.DataDir)
		dlSvc.SetDataDir(opts.DataDir)
	}
	notSvc := notify.NewService(opts.DB, nil)
	notSvc.SetPublicURL(opts.PublicURL)
	autoSvc := automation.NewService(opts.DB, libSvc, fileSvc, idxSvc, dlSvc, notSvc, jobTracker)
	bulkSvc := bulk.NewService(opts.DB, libSvc, fileSvc, metaMgr, jobTracker)

	fsBrowser := filesystem.NewBrowser(opts.BrowseRoots)
	if strings.TrimSpace(opts.DataDir) != "" {
		fsBrowser.WithDeniedRoots(opts.DataDir)
	}

	authSvc := auth.NewService(opts.DB)
	if opts.SecretBox != nil {
		authSvc.SetSecretBox(opts.SecretBox)
		metaMgr.SetSecretBox(opts.SecretBox)
		idxSvc.SetSecretBox(opts.SecretBox)
		dlSvc.SetSecretBox(opts.SecretBox)
		notSvc.SetSecretBox(opts.SecretBox)
	}

	s := &Server{
		router:      router,
		db:          opts.DB,
		auth:        authSvc,
		rootFolders: rootfolder.NewService(opts.DB),
		fsBrowser:   fsBrowser,
		metadata:    metaMgr,
		library:     libSvc,
		files:       fileSvc,
		indexers:    idxSvc,
		downloaders: dlSvc,
		notifier:    notSvc,
		automation:  autoSvc,
		bulk:           bulkSvc,
		jobs:           jobTracker,
		loginLimiter:   newLoginRateLimiter(time.Minute, 20, 6),
		oidcFlows:      newOIDCFlowStore(),
		trustedProxies: parseTrustedProxyPrefixes(opts.TrustedProxies),
		version:        version,
		publicURL:      strings.TrimRight(opts.PublicURL, "/"),
	}

	router.Use(maxRequestBodyMiddleware)
	router.Use(s.authContextMiddleware)
	router.Use(protectOpenAPIMiddleware)
	router.Use(s.csrfProtectionMiddleware)

	humaCfg := huma.DefaultConfig("Guttarr API", version)
	humaCfg.DocsPath = ""
	s.api = humachi.New(router, humaCfg)

	s.registerHealthRoutes()
	s.registerAuthRoutes()
	s.registerRootFolderRoutes()
	s.registerFilesystemRoutes()
	s.registerProviderRoutes()
	s.registerLibraryRoutes()
	s.registerFileRoutes()
	s.registerReadingListRoutes()
	s.registerJobRoutes()
	s.registerIndexerRoutes()
	s.registerDownloaderRoutes()
	s.registerAutomationAndNotificationRoutes()
	s.registerBulkRoutes()

	if opts.StaticFS != nil {
		s.mountSPA(opts.StaticFS)
	}

	return s
}

// StartScheduler starts the background automation scheduler until ctx is canceled.
func (s *Server) StartScheduler(ctx context.Context) {
	s.automation.Start(ctx)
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
			st, statErr := f.Stat()
			_ = f.Close()
			if statErr == nil && !st.IsDir() {
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		// SPA fallback to index.html for client-side routes.
		r2 := r.Clone(r.Context())
		r2.URL.Path = "/"
		fileServer.ServeHTTP(w, r2)
	})
}
