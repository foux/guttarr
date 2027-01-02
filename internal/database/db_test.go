package database_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAndMigrate(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "guttarr.db")

	db, err := database.Open(context.Background(), dbPath)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Verify SQLite WAL mode is enabled.
	var journalMode string
	err = db.QueryRow("PRAGMA journal_mode;").Scan(&journalMode)
	require.NoError(t, err)
	assert.Equal(t, "wal", journalMode)

	// Verify foreign keys are enabled.
	var foreignKeys int
	err = db.QueryRow("PRAGMA foreign_keys;").Scan(&foreignKeys)
	require.NoError(t, err)
	assert.Equal(t, 1, foreignKeys)

	// Verify initial migration created the app_settings table.
	var tableName string
	err = db.QueryRow(
		"SELECT name FROM sqlite_master WHERE type='table' AND name='app_settings';",
	).Scan(&tableName)
	require.NoError(t, err)
	assert.Equal(t, "app_settings", tableName)
}

func TestMigration00027EMuleSupport(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "guttarr.db")

	db, err := database.Open(ctx, dbPath)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Verify emule_config singleton exists with expected defaults.
	var enabled, timeout, minSources, includeAuto int
	var searchType, exts string
	err = db.QueryRowContext(ctx, `
		SELECT enabled, search_type, search_timeout_seconds, min_complete_sources, allowed_extensions, include_in_auto_search
		FROM emule_config WHERE id = 1`).Scan(&enabled, &searchType, &timeout, &minSources, &exts, &includeAuto)
	require.NoError(t, err)
	assert.Equal(t, 0, enabled)
	assert.Equal(t, "all", searchType)
	assert.Equal(t, 12, timeout)
	assert.Equal(t, 1, minSources)
	assert.Equal(t, "cbz,cbr,cb7,pdf,zip,rar,7z,epub", exts)
	assert.Equal(t, 0, includeAuto)

	// Verify amule client_type, post_import_action, and ed2k protocol are allowed.
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_clients (id, name, client_type, url, category, post_import_action, priority, enabled)
		VALUES ('client-amule', 'aMule', 'amule', 'http://amule:4711', 'guttarr', 'clear_completed', 3, 1)`)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO remote_path_mappings (id, client_id, remote_path, local_path, created_at)
		VALUES ('map-1', 'client-amule', '/remote', '/local', CURRENT_TIMESTAMP)`)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO download_history (id, release_title, indexer_name, protocol, client_id, status, guid, failed_attempts)
		VALUES ('hist-1', 'Asterix T01.cbz', 'eMule (aMule)', 'ed2k', 'client-amule', 'grabbed', 'ed2k:0123', 0)`)
	require.NoError(t, err)

	// Verify foreign key integrity passes with zero violations.
	rows, err := db.QueryContext(ctx, "PRAGMA foreign_key_check;")
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	assert.False(t, rows.Next(), "expected zero foreign key violations")
}
