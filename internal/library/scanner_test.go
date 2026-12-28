package library_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/foux/guttarr/internal/database"
	"github.com/foux/guttarr/internal/library"
	"github.com/foux/guttarr/internal/metadata"
	"github.com/foux/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestScanSeriesDetectsMisnamedRARArchiveAsCBR(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "scan.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	seriesDir := filepath.Join(libDir, "Worlds End Harem (2018)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{Name: "Mangas", Path: libDir, MediaType: "manga"})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-weh', ?, 'Worlds End Harem (2018)', 'World''s End Harem', 'worlds end harem', 'manga', 'ended', 1, 2018, 'Delcourt', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-13', 'ser-weh', '13', 13, 'Volume 13', 'volume', '2023-01-01', 1, 'downloaded', ?, ?)`, now, now)
	require.NoError(t, err)

	// Simulate an existing book_files row previously recorded as 'cbz' based on extension,
	// while the file on disk actually has RAR5 magic bytes.
	misnamedPath := filepath.Join(seriesDir, "World's End Harem - T13 - Volume 13 (2023).cbz")
	require.NoError(t, os.WriteFile(misnamedPath, []byte{'R', 'a', 'r', '!', 0x1a, 0x07, 0x01, 0x00, 0x00}, 0o644))
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES ('bf-13', 'ser-weh', 'iss-13', 'World''s End Harem - T13 - Volume 13 (2023).cbz', 'cbz', 9, ?)`, now)
	require.NoError(t, err)

	libSvc := library.NewService(db, metadata.NewManager(db, nil))
	res, err := libSvc.ScanSeries(ctx, "ser-weh")
	require.NoError(t, err)
	assert.Equal(t, 1, res.FilesFound)
	assert.Equal(t, 1, res.FilesMatched)

	// ScanSeries must update book_files.format to 'cbr' so Convert to CBZ detects and fixes it!
	var formatInDB string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT format FROM book_files WHERE id = 'bf-13'").Scan(&formatInDB))
	assert.Equal(t, "cbr", formatInDB)
}
