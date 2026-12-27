package config

import (
	"fmt"
	"os"
	"strings"
)

// Config holds the runtime configuration for Guttarr.
type Config struct {
	Addr      string
	DataDir   string
	LogLevel  string
	PublicURL string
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

	return cfg, nil
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
