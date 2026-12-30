package database_test

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/secretbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	_, err := rand.Read(k)
	require.NoError(t, err)
	return k
}

func TestOpenEnforces0600Permissions(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "guttarr.db")
	db, err := database.Open(ctx, dbPath)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		st, err := os.Stat(p)
		if os.IsNotExist(err) && p != dbPath {
			continue
		}
		require.NoError(t, err, p)
		assert.Equal(t, os.FileMode(0o600), st.Mode().Perm(), p)
	}
}

func TestMigrateSecretsEncryptsIdempotentlyAndRotates(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "migrate.db")
	db, err := database.Open(ctx, dbPath)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `UPDATE oidc_config SET client_secret = 'oidc-secret' WHERE id = 1`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE metadata_providers SET api_key = 'cv-secret' WHERE id = 'comicvine'`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE prowlarr_config SET api_key = 'prow-secret' WHERE id = 1`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO indexers (id, name, protocol, url, api_key, categories, enabled, prowlarr_id, created_at, updated_at) VALUES ('ix1', 'Idx', 'torznab', 'https://idx.example.com', 'idx-secret', '7030', 1, 0, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO download_clients (id, name, client_type, url, username, password, api_key, category, priority, enabled, created_at, updated_at) VALUES ('dl1', 'QBit', 'qbittorrent', 'http://qbit:8080', 'admin', 'dl-pass', 'dl-key', 'comics', 1, 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO notification_channels (id, name, provider, url, token, on_grab, on_import, on_new_issue, on_error, enabled, created_at) VALUES ('nc1', 'Discord', 'discord', 'https://discord.com/api/webhooks/123/secret-tok', 'notif-tok', 1, 1, 1, 1, 1, ?)`, now)
	require.NoError(t, err)

	key1 := testKey(t)
	box1, err := secretbox.New(key1)
	require.NoError(t, err)

	n, err := database.MigrateSecrets(ctx, db, box1)
	require.NoError(t, err)
	assert.Equal(t, 8, n)

	checks := []struct {
		query string
		want  string
	}{
		{"SELECT client_secret FROM oidc_config WHERE id = 1", "oidc-secret"},
		{"SELECT api_key FROM metadata_providers WHERE id = 'comicvine'", "cv-secret"},
		{"SELECT api_key FROM prowlarr_config WHERE id = 1", "prow-secret"},
		{"SELECT api_key FROM indexers WHERE id = 'ix1'", "idx-secret"},
		{"SELECT password FROM download_clients WHERE id = 'dl1'", "dl-pass"},
		{"SELECT api_key FROM download_clients WHERE id = 'dl1'", "dl-key"},
		{"SELECT url FROM notification_channels WHERE id = 'nc1'", "https://discord.com/api/webhooks/123/secret-tok"},
		{"SELECT token FROM notification_channels WHERE id = 'nc1'", "notif-tok"},
	}
	for _, c := range checks {
		var raw string
		require.NoError(t, db.QueryRowContext(ctx, c.query).Scan(&raw), c.query)
		assert.True(t, strings.HasPrefix(raw, secretbox.Prefix), c.query)
		assert.NotContains(t, raw, c.want, c.query)
		dec, err := box1.Decrypt(raw)
		require.NoError(t, err, c.query)
		assert.Equal(t, c.want, dec, c.query)
	}

	// Second run is idempotent.
	n, err = database.MigrateSecrets(ctx, db, box1)
	require.NoError(t, err)
	assert.Equal(t, 0, n)

	// Wrong key fails cleanly without modifying rows.
	key2 := testKey(t)
	boxWrong, err := secretbox.New(key2)
	require.NoError(t, err)
	_, err = database.MigrateSecrets(ctx, db, boxWrong)
	require.ErrorIs(t, err, secretbox.ErrDecryptFailed)

	// Rotation with fallback key re-encrypts all 8 values under key2.
	boxRot, err := secretbox.New(key2, key1)
	require.NoError(t, err)
	n, err = database.MigrateSecrets(ctx, db, boxRot)
	require.NoError(t, err)
	assert.Equal(t, 8, n)

	// Pure key2 box now decrypts all 8 values cleanly.
	for _, c := range checks {
		var raw string
		require.NoError(t, db.QueryRowContext(ctx, c.query).Scan(&raw), c.query)
		dec, err := boxWrong.Decrypt(raw)
		require.NoError(t, err, c.query)
		assert.Equal(t, c.want, dec, c.query)
	}
}

func TestMigrateSecretsHandlesLegacyPrefixAndScrubsOverflowPages(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "scrub.db")
	db, err := database.Open(ctx, dbPath)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// 1. Legacy plaintext literally starting with "enc:v1:" must migrate cleanly verbatim.
	legacyPrefixed := "enc:v1:legacy-password"
	// 2. Oversized secret (>10 KiB) occupies SQLite overflow pages and WAL frames.
	largeMarker := "OVERFLOW_PLAINTEXT_MARKER_987654321"
	largeSecret := largeMarker + strings.Repeat("Z", 10*1024)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `UPDATE oidc_config SET client_secret = ? WHERE id = 1`, legacyPrefixed)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO download_clients (id, name, client_type, url, username, password, api_key, category, priority, enabled, created_at, updated_at) VALUES ('dl1', 'QBit', 'qbittorrent', 'http://qbit:8080', 'admin', ?, '', 'comics', 1, 1, ?, ?)`, largeSecret, now, now)
	require.NoError(t, err)

	key := testKey(t)
	box, err := secretbox.New(key)
	require.NoError(t, err)

	n, err := database.MigrateSecrets(ctx, db, box)
	require.NoError(t, err)
	assert.Equal(t, 2, n)

	var rawOIDC, rawPass string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT client_secret FROM oidc_config WHERE id = 1`).Scan(&rawOIDC))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT password FROM download_clients WHERE id = 'dl1'`).Scan(&rawPass))

	decOIDC, err := box.DecryptStrict(rawOIDC)
	require.NoError(t, err)
	assert.Equal(t, legacyPrefixed, decOIDC)

	decPass, err := box.DecryptStrict(rawPass)
	require.NoError(t, err)
	assert.Equal(t, largeSecret, decPass)

	// Verify residual plaintext marker is absent from both main DB file and WAL file.
	dbBytes, err := os.ReadFile(dbPath)
	require.NoError(t, err)
	assert.NotContains(t, string(dbBytes), largeMarker)
	assert.NotContains(t, string(dbBytes), legacyPrefixed)

	if walBytes, err := os.ReadFile(dbPath + "-wal"); err == nil {
		assert.NotContains(t, string(walBytes), largeMarker)
		assert.NotContains(t, string(walBytes), legacyPrefixed)
	}

	// Post-migration, any unencrypted or corrupted secret fails closed.
	_, err = db.ExecContext(ctx, `UPDATE oidc_config SET client_secret = 'enc:v1:corrupted!' WHERE id = 1`)
	require.NoError(t, err)
	_, err = database.MigrateSecrets(ctx, db, box)
	require.ErrorIs(t, err, secretbox.ErrDecryptFailed)
}
