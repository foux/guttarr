package config

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/guttarr/guttarr/internal/netutil"
)

// Config holds the runtime configuration for Guttarr.
type Config struct {
	Addr              string
	DataDir           string
	LogLevel          string
	PublicURL         string
	BrowseRoots       []string
	TrustedProxies    []string
	SecretKey         string
	SecretKeyFile     string
	SecretKeyPrevious string
}

// Load reads configuration from environment variables with sensible defaults.
func Load() (Config, error) {
	cfg := Config{
		Addr:              envOrDefault("GUTTARR_ADDR", ":8787"),
		DataDir:           envOrDefault("GUTTARR_DATA_DIR", "./data"),
		LogLevel:          strings.ToLower(envOrDefault("GUTTARR_LOG_LEVEL", "info")),
		PublicURL:         strings.TrimRight(envOrDefault("GUTTARR_PUBLIC_URL", ""), "/"),
		SecretKey:         strings.TrimSpace(os.Getenv("GUTTARR_SECRET_KEY")),
		SecretKeyFile:     strings.TrimSpace(os.Getenv("GUTTARR_SECRET_KEY_FILE")),
		SecretKeyPrevious: strings.TrimSpace(os.Getenv("GUTTARR_SECRET_KEY_PREVIOUS")),
	}

	switch cfg.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return Config{}, fmt.Errorf("invalid log level %q: must be one of debug, info, warn, error", cfg.LogLevel)
	}

	if cfg.PublicURL != "" {
		validatedPublic, err := netutil.ValidatePublicURL(cfg.PublicURL)
		if err != nil {
			return Config{}, fmt.Errorf("invalid GUTTARR_PUBLIC_URL: %w", err)
		}
		cfg.PublicURL = validatedPublic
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

	if rawProxies := strings.TrimSpace(os.Getenv("GUTTARR_TRUSTED_PROXIES")); rawProxies != "" {
		parts := strings.Split(rawProxies, ",")
		proxies := make([]string, 0, len(parts))
		for _, p := range parts {
			trimmed := strings.TrimSpace(p)
			if trimmed == "" {
				continue
			}
			if strings.Contains(trimmed, "/") {
				if _, err := netip.ParsePrefix(trimmed); err != nil {
					return Config{}, fmt.Errorf("invalid trusted proxy CIDR %q: %w", trimmed, err)
				}
			} else {
				if _, err := netip.ParseAddr(trimmed); err != nil {
					return Config{}, fmt.Errorf("invalid trusted proxy IP %q: %w", trimmed, err)
				}
			}
			proxies = append(proxies, trimmed)
		}
		cfg.TrustedProxies = proxies
	}

	return cfg, nil
}

func envOrDefault(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
