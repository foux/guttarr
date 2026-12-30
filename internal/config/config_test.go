package config_test

import (
	"testing"

	"github.com/guttarr/guttarr/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("GUTTARR_ADDR", "")
	t.Setenv("GUTTARR_DATA_DIR", "")
	t.Setenv("GUTTARR_LOG_LEVEL", "")

	cfg, err := config.Load()
	require.NoError(t, err)

	assert.Equal(t, ":8787", cfg.Addr)
	assert.Equal(t, "./data", cfg.DataDir)
	assert.Equal(t, "info", cfg.LogLevel)
}

func TestLoadFromEnv(t *testing.T) {
	t.Setenv("GUTTARR_ADDR", "127.0.0.1:9090")
	t.Setenv("GUTTARR_DATA_DIR", "/tmp/guttarr-test")
	t.Setenv("GUTTARR_LOG_LEVEL", "debug")

	cfg, err := config.Load()
	require.NoError(t, err)

	assert.Equal(t, "127.0.0.1:9090", cfg.Addr)
	assert.Equal(t, "/tmp/guttarr-test", cfg.DataDir)
	assert.Equal(t, "debug", cfg.LogLevel)
}

func TestLoadInvalidLogLevel(t *testing.T) {
	t.Setenv("GUTTARR_LOG_LEVEL", "verbose")

	_, err := config.Load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "log level")
}

func TestLoadBrowseRoots(t *testing.T) {
	t.Setenv("GUTTARR_BROWSE_ROOTS", " /datas/medias , /mnt/books/ , ")

	cfg, err := config.Load()
	require.NoError(t, err)
	assert.Equal(t, []string{"/datas/medias", "/mnt/books"}, cfg.BrowseRoots)
}

func TestLoadInvalidBrowseRoots(t *testing.T) {
	t.Setenv("GUTTARR_BROWSE_ROOTS", "relative/path")

	_, err := config.Load()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "browse root")
}

func TestLoadPublicURLValidation(t *testing.T) {
	t.Setenv("GUTTARR_PUBLIC_URL", "https://guttarr.example.com/")

	cfg, err := config.Load()
	require.NoError(t, err)
	assert.Equal(t, "https://guttarr.example.com", cfg.PublicURL)

	for _, bad := range []string{
		"ftp://guttarr.example.com",
		"https://user:pass@guttarr.example.com",
		"https://guttarr.example.com?a=1",
		"https:///missing-host",
	} {
		t.Setenv("GUTTARR_PUBLIC_URL", bad)
		_, err := config.Load()
		require.Error(t, err, bad)
		assert.Contains(t, err.Error(), "GUTTARR_PUBLIC_URL")
		assert.NotContains(t, err.Error(), "pass")
		assert.NotContains(t, err.Error(), bad)
	}
}

func TestLoadSecretKeyFields(t *testing.T) {
	t.Setenv("GUTTARR_SECRET_KEY", "  abc123  ")
	t.Setenv("GUTTARR_SECRET_KEY_FILE", " /run/secrets/key ")
	t.Setenv("GUTTARR_SECRET_KEY_PREVIOUS", " prev456 ")

	cfg, err := config.Load()
	require.NoError(t, err)
	assert.Equal(t, "abc123", cfg.SecretKey)
	assert.Equal(t, "/run/secrets/key", cfg.SecretKeyFile)
	assert.Equal(t, "prev456", cfg.SecretKeyPrevious)
}
