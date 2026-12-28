package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config holds the runtime configuration for Guttarr.
type Config struct {
	Addr        string
	DataDir     string
	LogLevel    string
	PublicURL   string
	BrowseRoots []string
}

// Load reads configuration from environment variables with sensible defaults.
func Load() (Config, error) {
	cfg := Config{
		Addr:      envOrDefault("GUTTARR_ADDR", ":8787"),
		DataDir:   envOrDefault("GUTTARR_DATA_DIR", "./data"),
		LogLevel:  strings.ToLower(envOrDefault("GUTTARR_LOG_LEVEL", "info")),
		PublicURL: strings.TrimRight(envOrDefault("GUTTARR_PUBLIC_URL", ""), "/"),
	}

	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("invalid log level %q: must be one of debug, info, warn, error", cfg.LogLevel)
	}

	if rawRoots := strings.TrimSpace(os.Getenv("GUTTARR_BROWSE_ROOTS")); rawRoots != "" {
		parts := strings.Split(rawRoots, ",")
		roots := make([]string, 0, len(parts))
		for _, p := range parts {
			trimmed := strings.TrimSpace(p)
			if trimmed == "" {
				continue
			}
			if !filepath.IsAbs(trimmed) {
				return Config{}, fmt.Errorf("invalid browse root %q: must be an absolute path", trimmed)
			}
			roots = append(roots, filepath.Clean(trimmed))
		}
		cfg.BrowseRoots = roots
	}

	return cfg, nil
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
