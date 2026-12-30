package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/config"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/secretbox"
	"github.com/guttarr/guttarr/web"
)

// Version is injected at build time via -ldflags.
var Version = "dev"

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load configuration", "error", err)
		os.Exit(1)
	}

	logger := newLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	dbPath := filepath.Join(cfg.DataDir, "guttarr.db")
	db, err := database.Open(ctx, dbPath)
	if err != nil {
		logger.Error("failed to open database", "path", dbPath, "error", err)
		os.Exit(1)
	}
	defer func() { _ = db.Close() }()

	staticFS, err := web.DistFS()
	if err != nil {
		logger.Error("failed to load embedded web assets", "error", err)
		os.Exit(1)
	}

	absDataDir := cfg.DataDir
	if a, err := filepath.Abs(cfg.DataDir); err == nil {
		absDataDir = a
	}

	secretBox, err := secretbox.LoadOrCreate(absDataDir, cfg.SecretKey, cfg.SecretKeyFile, cfg.SecretKeyPrevious)
	if err != nil {
		logger.Error("failed to initialize secret encryption key", "error", err)
		os.Exit(1)
	}

	migrated, err := database.MigrateSecrets(ctx, db, secretBox)
	if err != nil {
		logger.Error("failed to migrate encrypted secrets", "error", err)
		os.Exit(1)
	}
	if migrated > 0 {
		logger.Info("encrypted stored third-party secrets at rest", "count", migrated)
	}

	srv := api.NewServer(api.Options{
		DB:             db,
		Version:        Version,
		PublicURL:      cfg.PublicURL,
		StaticFS:       staticFS,
		BrowseRoots:    cfg.BrowseRoots,
		DataDir:        absDataDir,
		TrustedProxies: cfg.TrustedProxies,
		SecretBox:      secretBox,
	})

	go srv.StartScheduler(ctx)

	httpServer := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}

	go func() {
		logger.Info("starting guttarr", "addr", cfg.Addr, "version", Version)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down guttarr")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		logger.Error("graceful shutdown failed", "error", err)
	}
}

func newLogger(level string) *slog.Logger {
	var slogLevel slog.Level
	switch level {
	case "debug":
		slogLevel = slog.LevelDebug
	case "warn":
		slogLevel = slog.LevelWarn
	case "error":
		slogLevel = slog.LevelError
	default:
		slogLevel = slog.LevelInfo
	}

	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slogLevel,
	}))
}
