package library_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeleteSeriesDefaultKeepsFilesAndDeleteFilesRemovesDirectory(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "del-series.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	seedDir := t.TempDir()
	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:      "Comics",
		Path:      rootDir,
		MediaType: "comic",
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	libSvc := library.NewService(db, metadata.NewManager(db, nil))

	// Series A: delete_files=false must keep directory and file on disk.
	dirA := filepath.Join(rootDir, "Series A (2020)")
	require.NoError(t, os.MkdirAll(dirA, 0o755))
	fileA := filepath.Join(dirA, "Series A - T01.cbz")
	require.NoError(t, os.WriteFile(fileA, []byte("cbz-a"), 0o644))
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-a', ?, 'Series A (2020)', 'Series A', 'series a', 'comic', 'continuing', 1, 2020, 'Marvel', 'comicvine', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)

	require.NoError(t, libSvc.DeleteSeries(ctx, "ser-a", false))
	_, statErr := os.Stat(fileA)
	assert.NoError(t, statErr, "delete_files=false must preserve files on disk")
	_, getErr := libSvc.GetSeries(ctx, "ser-a")
	assert.ErrorIs(t, getErr, library.ErrNotFound)

	// Series B: delete_files=true must remove series dir while leaving hardlinked seed untouched.
	dirB := filepath.Join(rootDir, "Series B (2021)")
	require.NoError(t, os.MkdirAll(dirB, 0o755))
	seedFile := filepath.Join(seedDir, "seed-b.cbz")
	require.NoError(t, os.WriteFile(seedFile, []byte("hardlinked-seed-content"), 0o644))
	fileB := filepath.Join(dirB, "Series B - T01.cbz")
	require.NoError(t, os.Link(seedFile, fileB))
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-b', ?, 'Series B (2021)', 'Series B', 'series b', 'comic', 'continuing', 1, 2021, 'Marvel', 'comicvine', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)

	require.NoError(t, libSvc.DeleteSeries(ctx, "ser-b", true))
	_, statErr = os.Stat(dirB)
	assert.True(t, os.IsNotExist(statErr), "series directory should be deleted from disk")
	seedData, err := os.ReadFile(seedFile)
	require.NoError(t, err)
	assert.Equal(t, "hardlinked-seed-content", string(seedData), "hardlinked torrent seed must remain untouched")
	_, getErr = libSvc.GetSeries(ctx, "ser-b")
	assert.ErrorIs(t, getErr, library.ErrNotFound)

	// Series C: directory does not exist on disk yet -> delete_files=true still succeeds cleanly.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-c', ?, 'Missing Folder (2022)', 'Series C', 'series c', 'comic', 'continuing', 1, 2022, 'Marvel', 'comicvine', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	require.NoError(t, libSvc.DeleteSeries(ctx, "ser-c", true))
}

func TestDeleteSeriesRejectsSymlinkAndPathEscape(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "del-series-sec.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	parentDir := t.TempDir()
	rootDir := filepath.Join(parentDir, "library")
	outsideDir := filepath.Join(parentDir, "outside-secret")
	require.NoError(t, os.MkdirAll(rootDir, 0o755))
	require.NoError(t, os.MkdirAll(outsideDir, 0o755))
	outsideFile := filepath.Join(outsideDir, "keep.txt")
	require.NoError(t, os.WriteFile(outsideFile, []byte("precious"), 0o644))

	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:      "Comics",
		Path:      rootDir,
		MediaType: "comic",
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	libSvc := library.NewService(db, metadata.NewManager(db, nil))

	// 1. Symlinked series directory inside root folder must be refused.
	symlinkDir := filepath.Join(rootDir, "SymlinkSeries")
	require.NoError(t, os.Symlink(outsideDir, symlinkDir))
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-sym', ?, 'SymlinkSeries', 'Sym', 'sym', 'comic', 'continuing', 1, 2020, 'Marvel', 'comicvine', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)

	err = libSvc.DeleteSeries(ctx, "ser-sym", true)
	assert.ErrorIs(t, err, library.ErrValidation)
	_, statErr := os.Stat(outsideFile)
	assert.NoError(t, statErr, "symlink target contents must not be touched")
	_, getErr := libSvc.GetSeries(ctx, "ser-sym")
	assert.NoError(t, getErr, "series DB row should remain when disk deletion is rejected")

	// 2. Root folder self-reference (".") and parent escape ("../outside-secret") must be refused.
	for _, bad := range []struct{ id, folder string }{
		{"ser-dot", "."},
		{"ser-esc", "../outside-secret"},
	} {
		_, err = db.ExecContext(ctx, `
			INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
			VALUES (?, ?, ?, 'Bad', 'bad', 'comic', 'continuing', 1, 2020, 'Marvel', 'comicvine', ?, ?)`,
			bad.id, rf.ID, bad.folder, now, now)
		require.NoError(t, err)

		err = libSvc.DeleteSeries(ctx, bad.id, true)
		assert.ErrorIs(t, err, library.ErrValidation, "bad folder_name %q must be rejected", bad.folder)
	}
	_, statErr = os.Stat(rootDir)
	assert.NoError(t, statErr, "root folder itself must never be deleted")
	_, statErr = os.Stat(outsideFile)
	assert.NoError(t, statErr, "outside directory must never be deleted")
}

func TestDeleteIssueFilesDeletesOnDiskAndResetsStatus(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "del-issue.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	seedDir := t.TempDir()
	seriesDir := filepath.Join(rootDir, "Hulk - Marvel (2014)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:      "Comics",
		Path:      rootDir,
		MediaType: "comic",
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-hulk', ?, 'Hulk - Marvel (2014)', 'Hulk', 'hulk', 'comic', 'ended', 1, 2014, 'Marvel', 'comicvine', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES
			('iss-1', 'ser-hulk', '1', 1, 'Issue 1', 'volume', '2014-04-16', 1, 'downloaded', ?, ?),
			('iss-2', 'ser-hulk', '2', 2, 'Issue 2', 'volume', '2014-05-07', 0, 'downloaded', ?, ?),
			('iss-3', 'ser-hulk', '3', 3, 'Issue 3', 'volume', '2014-05-21', 1, 'wanted', ?, ?),
			('iss-sym', 'ser-hulk', '4', 4, 'Issue 4', 'volume', '2014-06-18', 1, 'downloaded', ?, ?),
			('iss-esc', 'ser-hulk', '5', 5, 'Issue 5', 'volume', '2014-07-01', 1, 'downloaded', ?, ?)`,
		now, now, now, now, now, now, now, now, now, now)
	require.NoError(t, err)

	// Hardlinked file for iss-1.
	seed1 := filepath.Join(seedDir, "hulk-1.cbz")
	require.NoError(t, os.WriteFile(seed1, []byte("seed-1"), 0o644))
	file1 := filepath.Join(seriesDir, "Hulk - T01.cbz")
	require.NoError(t, os.Link(seed1, file1))

	// Regular file for iss-2 (unmonitored).
	file2 := filepath.Join(seriesDir, "Hulk - T02.cbz")
	require.NoError(t, os.WriteFile(file2, []byte("file-2"), 0o644))

	// Symlinked file for iss-sym.
	outsideFile := filepath.Join(seedDir, "outside.cbz")
	require.NoError(t, os.WriteFile(outsideFile, []byte("keep-me"), 0o644))
	symFile := filepath.Join(seriesDir, "Hulk - T04.cbz")
	require.NoError(t, os.Symlink(outsideFile, symFile))

	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES
			('bf-1', 'ser-hulk', 'iss-1', 'Hulk - T01.cbz', 'cbz', 6, ?),
			('bf-2', 'ser-hulk', 'iss-2', 'Hulk - T02.cbz', 'cbz', 6, ?),
			('bf-sym', 'ser-hulk', 'iss-sym', 'Hulk - T04.cbz', 'cbz', 7, ?),
			('bf-esc', 'ser-hulk', 'iss-esc', '../outside.cbz', 'cbz', 7, ?)`,
		now, now, now, now)
	require.NoError(t, err)

	libSvc := library.NewService(db, metadata.NewManager(db, nil))

	// 1. Delete monitored issue file -> file unlinked (seed intact), status -> wanted.
	iss1, deleted, err := libSvc.DeleteIssueFiles(ctx, "iss-1")
	require.NoError(t, err)
	assert.Equal(t, 1, deleted)
	assert.Equal(t, "wanted", iss1.Status)
	assert.Nil(t, iss1.File)
	_, statErr := os.Stat(file1)
	assert.True(t, os.IsNotExist(statErr))
	seedBytes, err := os.ReadFile(seed1)
	require.NoError(t, err)
	assert.Equal(t, "seed-1", string(seedBytes))

	// 2. Bulk delete: iss-2 (unmonitored, has file) + iss-3 (wanted, no file).
	bulkRes, err := libSvc.DeleteIssuesFiles(ctx, []string{"iss-2", "iss-3"})
	require.NoError(t, err)
	assert.Equal(t, 1, bulkRes.Deleted)
	assert.Equal(t, 1, bulkRes.Skipped)
	assert.Empty(t, bulkRes.Errors)
	_, statErr = os.Stat(file2)
	assert.True(t, os.IsNotExist(statErr))
	var status2 string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-2'").Scan(&status2))
	assert.Equal(t, "unmonitored", status2)

	// 3. Symlink and path traversal must be rejected without touching outside file.
	_, _, err = libSvc.DeleteIssueFiles(ctx, "iss-sym")
	assert.ErrorIs(t, err, library.ErrValidation)
	_, _, err = libSvc.DeleteIssueFiles(ctx, "iss-esc")
	assert.ErrorIs(t, err, library.ErrValidation)
	_, statErr = os.Stat(outsideFile)
	assert.NoError(t, statErr, "outside file must never be deleted")
}

func TestDeleteSeriesRejectsOverlappingRootFolderOrNestedSeries(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "del-overlap.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	parentDir := t.TempDir()
	nestedRoot := filepath.Join(parentDir, "SeriesA")
	nestedSeriesDir := filepath.Join(nestedRoot, "SeriesB")
	require.NoError(t, os.MkdirAll(nestedSeriesDir, 0o755))
	nestedFile := filepath.Join(nestedSeriesDir, "B - T01.cbz")
	require.NoError(t, os.WriteFile(nestedFile, []byte("nested-b"), 0o644))

	rfSvc := rootfolder.NewService(db)
	rfParent, err := rfSvc.Create(ctx, rootfolder.CreateInput{Name: "Parent", Path: parentDir, MediaType: "comic"})
	require.NoError(t, err)
	rfNested, err := rfSvc.Create(ctx, rootfolder.CreateInput{Name: "Nested", Path: nestedRoot, MediaType: "comic"})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES
			('ser-a', ?, 'SeriesA', 'Series A', 'series a', 'comic', 'continuing', 1, 2020, 'Marvel', 'comicvine', ?, ?),
			('ser-b', ?, 'SeriesB', 'Series B', 'series b', 'comic', 'continuing', 1, 2021, 'Marvel', 'comicvine', ?, ?)`,
		rfParent.ID, now, now, rfNested.ID, now, now)
	require.NoError(t, err)

	libSvc := library.NewService(db, metadata.NewManager(db, nil))
	err = libSvc.DeleteSeries(ctx, "ser-a", true)
	assert.ErrorIs(t, err, library.ErrValidation)

	// Nested series directory and file must remain untouched.
	_, statErr := os.Stat(nestedFile)
	assert.NoError(t, statErr, "nested series file must not be deleted")
}

func TestDeleteIssueFilesPreservesDownloadingFilelessIssueAndGetSeriesExposesAllFiles(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "del-multi.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	seriesDir := filepath.Join(rootDir, "Hulk (2014)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))
	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{Name: "Comics", Path: rootDir, MediaType: "comic"})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-m', ?, 'Hulk (2014)', 'Hulk', 'hulk', 'comic', 'ended', 1, 2014, 'Marvel', 'comicvine', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES
			('iss-multi', 'ser-m', '1', 1, 'Issue 1', 'volume', '2014-04-16', 1, 'downloaded', ?, ?),
			('iss-dl', 'ser-m', '2', 2, 'Issue 2', 'volume', '2014-05-07', 1, 'downloading', ?, ?)`,
		now, now, now, now)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Hulk - T01.cbz"), []byte("12345"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Hulk - T01.pdf"), []byte("1234567"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Extras.cbz"), []byte("123"), 0o644))
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES
			('bf-cbz', 'ser-m', 'iss-multi', 'Hulk - T01.cbz', 'cbz', 5, ?),
			('bf-pdf', 'ser-m', 'iss-multi', 'Hulk - T01.pdf', 'pdf', 7, ?),
			('bf-unassigned', 'ser-m', NULL, 'Extras.cbz', 'cbz', 3, ?)`,
		now, now, now)
	require.NoError(t, err)

	libSvc := library.NewService(db, metadata.NewManager(db, nil))

	// GetSeries must expose all attached files on iss-multi and total tracked files/bytes including unassigned files.
	detail, err := libSvc.GetSeries(ctx, "ser-m")
	require.NoError(t, err)
	assert.Equal(t, 3, detail.TrackedFileCount)
	assert.Equal(t, int64(15), detail.TrackedFileBytes)
	require.Len(t, detail.Issues[0].Files, 2)

	// Batch deleting iss-dl (fileless, downloading) must skip it and keep status = 'downloading'.
	bulkRes, err := libSvc.DeleteIssuesFiles(ctx, []string{"iss-dl"})
	require.NoError(t, err)
	assert.Equal(t, 0, bulkRes.Deleted)
	assert.Equal(t, 1, bulkRes.Skipped)
	var dlStatus string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-dl'").Scan(&dlStatus))
	assert.Equal(t, "downloading", dlStatus, "fileless downloading issue must not be reset to wanted")
}
