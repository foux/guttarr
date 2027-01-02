package files_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenameAndSyncBookFileCollisionGuards(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "rename-sync.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:      "BDs",
		Path:      rootDir,
		MediaType: "bd",
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	seriesDir := filepath.Join(rootDir, "Asterix")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-1', ?, 'Asterix', 'Asterix', 'asterix', 'bd', 'continuing', 1, 1961, 'Dargaud', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, monitored, status, created_at, updated_at)
		VALUES
			('iss-1', 'ser-1', '1', 1, 'Le Gaulois', 'volume', 1, 'downloaded', ?, ?),
			('iss-2', 'ser-1', '2', 2, 'La Serpe', 'volume', 1, 'downloaded', ?, ?)`,
		now, now, now, now)
	require.NoError(t, err)

	fileSvc := files.NewService(db)
	settings, err := fileSvc.GetSettings(ctx)
	require.NoError(t, err)
	tpl := files.SelectIssueNamingTemplate("volume", rf.DefaultNamingTemplate, settings.FileNamingTemplate, settings.OneShotNamingTemplate)
	target1 := files.FormatIssueFilename(
		tpl,
		files.SeriesNamingInfo{Title: "Asterix", StartYear: 1961, Publisher: "Dargaud"},
		files.IssueNamingInfo{Number: "1", Title: "Le Gaulois", IssueType: "volume"},
		"cbr",
	)
	target2 := files.FormatIssueFilename(
		tpl,
		files.SeriesNamingInfo{Title: "Asterix", StartYear: 1961, Publisher: "Dargaud"},
		files.IssueNamingInfo{Number: "2", Title: "La Serpe", IssueType: "volume"},
		"cbr",
	)

	// Case 1: Hardlink collision (two distinct directory entries pointing to the same inode).
	src1 := filepath.Join(seriesDir, "Raw 01.cbr")
	dst1 := filepath.Join(seriesDir, target1)
	require.NoError(t, os.WriteFile(src1, []byte("cbr-data"), 0o644))
	require.NoError(t, os.Link(src1, dst1))
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES ('bf-1', 'ser-1', 'iss-1', 'Raw 01.cbr', 'cbr', 8, ?)`, now)
	require.NoError(t, err)

	res1, err := fileSvc.RenameAndSyncBookFile(ctx, "bf-1")
	require.NoError(t, err)
	assert.False(t, res1.Renamed, "distinct hardlink destination must be treated as collision")
	assert.Equal(t, "Raw 01.cbr", res1.RelativePath)
	assert.NotEmpty(t, res1.Warnings)
	_, statErr := os.Stat(src1)
	assert.NoError(t, statErr)

	// Case 2: DB unique path collision (another book_files row already owns target2, even if missing on disk).
	src2 := filepath.Join(seriesDir, "Raw 02.cbr")
	require.NoError(t, os.WriteFile(src2, []byte("cbr-data-2"), 0o644))
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES
			('bf-2', 'ser-1', 'iss-2', 'Raw 02.cbr', 'cbr', 10, ?),
			('bf-stale', 'ser-1', NULL, ?, 'cbr', 10, ?)`, now, target2, now)
	require.NoError(t, err)

	res2, err := fileSvc.RenameAndSyncBookFile(ctx, "bf-2")
	require.NoError(t, err)
	assert.False(t, res2.Renamed, "stale DB row owning target path must prevent rename")
	assert.Equal(t, "Raw 02.cbr", res2.RelativePath)
	_, statErr = os.Stat(src2)
	assert.NoError(t, statErr, "source file must remain in place when DB collision is detected")
	_, dstStatErr := os.Stat(filepath.Join(seriesDir, target2))
	assert.True(t, os.IsNotExist(dstStatErr))
}
