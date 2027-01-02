package library_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListAndGetSeriesExposeUnmatchedFiles(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "unmatched-list.db"))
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
	libSvc := library.NewService(db, metadata.NewManager(db, nil))

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES
			('ser-ast', ?, 'Asterix (1961)', 'Asterix', 'asterix', 'bd', 'continuing', 1, 1961, 'Dargaud', 'bedetheque', ?, ?),
			('ser-tin', ?, 'Tintin (1930)', 'Tintin', 'tintin', 'bd', 'ended', 1, 1930, 'Casterman', 'bedetheque', ?, ?)`,
		rf.ID, now, now, rf.ID, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, monitored, status, created_at, updated_at)
		VALUES
			('iss-32pub', 'ser-ast', '32 Pub', 32, 'La rentree gauloise', 'special', 1, 'downloaded', ?, ?)`,
		now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES
			('bf-matched', 'ser-ast', 'iss-32pub', 'Asterix - T32 Pub.cbz', 'cbz', 1200, ?),
			('bf-unm-1', 'ser-ast', NULL, 'Asterix 032 (2003).cbz', 'cbz', 900, ?),
			('bf-unm-2', 'ser-ast', NULL, 'Asterix Bonus.cbr', 'cbr', 500, ?)`,
		now, now, now)
	require.NoError(t, err)

	list, err := libSvc.ListSeries(ctx, library.ListFilter{})
	require.NoError(t, err)
	require.Len(t, list, 2)

	byID := make(map[string]library.Series, len(list))
	for _, s := range list {
		byID[s.ID] = s
	}
	assert.Equal(t, 2, byID["ser-ast"].UnmatchedFileCount)
	assert.Equal(t, 0, byID["ser-tin"].UnmatchedFileCount)

	detail, err := libSvc.GetSeries(ctx, "ser-ast")
	require.NoError(t, err)
	assert.Equal(t, 2, detail.UnmatchedFileCount)
	require.Len(t, detail.UnmatchedFiles, 2)
	assert.Equal(t, "Asterix 032 (2003).cbz", detail.UnmatchedFiles[0].RelativePath)
	assert.Equal(t, "Asterix Bonus.cbr", detail.UnmatchedFiles[1].RelativePath)

	tinDetail, err := libSvc.GetSeries(ctx, "ser-tin")
	require.NoError(t, err)
	assert.Equal(t, 0, tinDetail.UnmatchedFileCount)
	assert.NotNil(t, tinDetail.UnmatchedFiles, "unmatched_files should serialize as empty slice, not nil")
	assert.Empty(t, tinDetail.UnmatchedFiles)
}

func TestMatchUnmatchAndReplaceBookFileWithRecycleBin(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "match-unmatch.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	recycleDir := t.TempDir()
	seedDir := t.TempDir()

	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:      "BDs",
		Path:      rootDir,
		MediaType: "bd",
	})
	require.NoError(t, err)

	// Configure Recycle Bin.
	fileSvc := files.NewService(db)
	cfg, err := fileSvc.GetSettings(ctx)
	require.NoError(t, err)
	cfg.RecycleBinEnabled = true
	cfg.RecycleBinPath = recycleDir
	_, err = fileSvc.UpdateSettings(ctx, *cfg)
	require.NoError(t, err)

	now := time.Now().UTC()
	libSvc := library.NewService(db, metadata.NewManager(db, nil))

	seriesDir := filepath.Join(rootDir, "Asterix (1961)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	// Hardlinked existing file on issue 32 Pub.
	seedOld := filepath.Join(seedDir, "seed-32pub.cbz")
	require.NoError(t, os.WriteFile(seedOld, []byte("old-32pub-seed"), 0o644))
	existingFile := filepath.Join(seriesDir, "Asterix - T32 Pub.cbz")
	require.NoError(t, os.Link(seedOld, existingFile))

	unmatchedFile := filepath.Join(seriesDir, "Asterix 032 (2003).cbz")
	require.NoError(t, os.WriteFile(unmatchedFile, []byte("incoming-32-2003"), 0o644))

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES
			('ser-ast', ?, 'Asterix (1961)', 'Asterix', 'asterix', 'bd', 'continuing', 1, 1961, 'Dargaud', 'bedetheque', ?, ?),
			('ser-other', ?, 'Other (2020)', 'Other', 'other', 'bd', 'continuing', 1, 2020, 'Dargaud', 'bedetheque', ?, ?)`,
		rf.ID, now, now, rf.ID, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, monitored, status, created_at, updated_at)
		VALUES
			('iss-32pub', 'ser-ast', '32 Pub', 32, 'La rentree gauloise', 'special', 1, 'downloaded', ?, ?),
			('iss-hs1', 'ser-ast', 'HS1', 100, 'Marmite', 'special', 0, 'unmonitored', ?, ?),
			('iss-other', 'ser-other', '1', 1, 'Other 1', 'volume', 1, 'wanted', ?, ?)`,
		now, now, now, now, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, is_hardlinked, created_at)
		VALUES
			('bf-old', 'ser-ast', 'iss-32pub', 'Asterix - T32 Pub.cbz', 'cbz', 14, 1, ?),
			('bf-unm', 'ser-ast', NULL, 'Asterix 032 (2003).cbz', 'cbz', 16, 0, ?)`,
		now, now)
	require.NoError(t, err)

	// 1. Cross-series match must be rejected.
	_, err = libSvc.MatchBookFile(ctx, "bf-unm", library.MatchBookFileInput{IssueID: "iss-other"})
	assert.ErrorIs(t, err, library.ErrValidation)

	// 2. Conflict when target issue already has a file and replace_existing=false.
	_, err = libSvc.MatchBookFile(ctx, "bf-unm", library.MatchBookFileInput{IssueID: "iss-32pub", ReplaceExisting: false})
	assert.ErrorIs(t, err, library.ErrConflict)

	// 3. Replace existing file: old file moves to Recycle Bin, hardlinked seed untouched, new file attached.
	matchRes, err := libSvc.MatchBookFile(ctx, "bf-unm", library.MatchBookFileInput{IssueID: "iss-32pub", ReplaceExisting: true})
	require.NoError(t, err)
	assert.Equal(t, 1, matchRes.ReplacedCount)
	assert.Equal(t, "iss-32pub", matchRes.BookFile.IssueID)
	assert.Equal(t, "downloaded", matchRes.Issue.Status)
	_, err = os.Stat(existingFile)
	assert.True(t, os.IsNotExist(err), "old file should be removed from series folder")
	seedContent, err := os.ReadFile(seedOld)
	require.NoError(t, err)
	assert.Equal(t, "old-32pub-seed", string(seedContent), "hardlinked seed must remain intact")
	rbStats, err := fileSvc.GetRecycleBinStats(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, rbStats.FileCount, "replaced file should be in recycle bin")

	// 4. Unmatch detaches file without deleting it from disk and resets monitored issue to wanted.
	unmatchRes, err := libSvc.UnmatchBookFile(ctx, "bf-unm")
	require.NoError(t, err)
	assert.Empty(t, unmatchRes.BookFile.IssueID)
	require.NotNil(t, unmatchRes.Issue)
	assert.Equal(t, "wanted", unmatchRes.Issue.Status)
	_, err = os.Stat(unmatchedFile)
	assert.NoError(t, err, "unmatched file must stay on disk")

	// 5. Unmatch again is idempotent.
	unmatchAgain, err := libSvc.UnmatchBookFile(ctx, "bf-unm")
	require.NoError(t, err)
	assert.Empty(t, unmatchAgain.BookFile.IssueID)
	assert.Nil(t, unmatchAgain.Issue)

	// 6. Match to an empty unmonitored issue sets it to downloaded, then unmatch resets to unmonitored.
	matchHS, err := libSvc.MatchBookFile(ctx, "bf-unm", library.MatchBookFileInput{IssueID: "iss-hs1"})
	require.NoError(t, err)
	assert.Equal(t, "downloaded", matchHS.Issue.Status)
	assert.Equal(t, 0, matchHS.ReplacedCount)

	unmatchHS, err := libSvc.UnmatchBookFile(ctx, "bf-unm")
	require.NoError(t, err)
	require.NotNil(t, unmatchHS.Issue)
	assert.Equal(t, "unmonitored", unmatchHS.Issue.Status)
}

func TestDeleteUnmatchedBookFilesRespectsRecycleBinAndSecurity(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "del-unmatched.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	parentDir := t.TempDir()
	rootDir := filepath.Join(parentDir, "library")
	outsideDir := filepath.Join(parentDir, "outside")
	recycleDir := t.TempDir()
	seedDir := t.TempDir()
	require.NoError(t, os.MkdirAll(rootDir, 0o755))
	require.NoError(t, os.MkdirAll(outsideDir, 0o755))

	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:      "BDs",
		Path:      rootDir,
		MediaType: "bd",
	})
	require.NoError(t, err)

	fileSvc := files.NewService(db)
	cfg, err := fileSvc.GetSettings(ctx)
	require.NoError(t, err)
	cfg.RecycleBinEnabled = true
	cfg.RecycleBinPath = recycleDir
	_, err = fileSvc.UpdateSettings(ctx, *cfg)
	require.NoError(t, err)

	now := time.Now().UTC()
	libSvc := library.NewService(db, metadata.NewManager(db, nil))

	seriesDir := filepath.Join(rootDir, "Garfield (1980)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	outsideSecret := filepath.Join(outsideDir, "secret.cbz")
	require.NoError(t, os.WriteFile(outsideSecret, []byte("secret"), 0o644))
	symFile := filepath.Join(seriesDir, "symlink.cbz")
	require.NoError(t, os.Symlink(outsideSecret, symFile))

	seedFile := filepath.Join(seedDir, "garfield-seed.cbz")
	require.NoError(t, os.WriteFile(seedFile, []byte("garfield-seed"), 0o644))
	f1 := filepath.Join(seriesDir, "Garfield 028.cbz")
	f2 := filepath.Join(seriesDir, "Garfield 032.cbz")
	fMatched := filepath.Join(seriesDir, "Garfield - T01.cbz")
	require.NoError(t, os.Link(seedFile, f1))
	require.NoError(t, os.WriteFile(f2, []byte("g32"), 0o644))
	require.NoError(t, os.WriteFile(fMatched, []byte("g01"), 0o644))

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-gar', ?, 'Garfield (1980)', 'Garfield', 'garfield', 'bd', 'continuing', 1, 1980, 'Dargaud', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-gar', '1', 1, 'Tome 1', 'volume', 1, 'downloaded', ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES
			('bf-matched', 'ser-gar', 'iss-1', 'Garfield - T01.cbz', 'cbz', 3, ?),
			('bf-1', 'ser-gar', NULL, 'Garfield 028.cbz', 'cbz', 13, ?),
			('bf-2', 'ser-gar', NULL, 'Garfield 032.cbz', 'cbz', 3, ?),
			('bf-sym', 'ser-gar', NULL, 'symlink.cbz', 'cbz', 6, ?),
			('bf-esc', 'ser-gar', NULL, '../outside/secret.cbz', 'cbz', 6, ?)`,
		now, now, now, now, now)
	require.NoError(t, err)

	// 1. Refuses to delete a matched book_file.
	err = libSvc.DeleteUnmatchedBookFile(ctx, "bf-matched")
	assert.ErrorIs(t, err, library.ErrConflict)
	_, err = os.Stat(fMatched)
	assert.NoError(t, err)

	// 2. Refuses symlink and path traversal escape.
	err = libSvc.DeleteUnmatchedBookFile(ctx, "bf-sym")
	assert.ErrorIs(t, err, library.ErrValidation)
	err = libSvc.DeleteUnmatchedBookFile(ctx, "bf-esc")
	assert.ErrorIs(t, err, library.ErrValidation)
	_, err = os.Stat(outsideSecret)
	assert.NoError(t, err, "outside secret file must remain untouched")

	// 3. Bulk delete removes unmatched files (respecting Recycle Bin & hardlinked seeds) and reports errors cleanly.
	bulkRes, err := libSvc.DeleteUnmatchedBookFiles(ctx, []string{"bf-1", "bf-2", "bf-1", "bf-missing", "bf-matched"})
	require.NoError(t, err)
	assert.Equal(t, 2, bulkRes.Deleted)
	assert.Equal(t, 1, bulkRes.Skipped)
	assert.Len(t, bulkRes.Errors, 1)

	_, err = os.Stat(f1)
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(f2)
	assert.True(t, os.IsNotExist(err))
	seedData, err := os.ReadFile(seedFile)
	require.NoError(t, err)
	assert.Equal(t, "garfield-seed", string(seedData))

	rbStats, err := fileSvc.GetRecycleBinStats(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, rbStats.FileCount)
}

func TestUnmatchPersistsAcrossScanSeriesAndClearsOnMatch(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "unmatch-scan.db"))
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
	libSvc := library.NewService(db, metadata.NewManager(db, nil))

	seriesDir := filepath.Join(rootDir, "Example (2020)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))
	f1 := filepath.Join(seriesDir, "Example - T01.cbz")
	require.NoError(t, os.WriteFile(f1, []byte("PK\x03\x04dummy"), 0o644))

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-ex', ?, 'Example (2020)', 'Example', 'example', 'bd', 'continuing', 1, 2020, 'Dargaud', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-ex', '1', 1, 'Tome 1', 'volume', 1, 'wanted', ?, ?)`,
		now, now)
	require.NoError(t, err)

	// Initial scan auto-matches Example - T01.cbz to iss-1.
	res, err := libSvc.ScanSeries(ctx, "ser-ex")
	require.NoError(t, err)
	assert.Equal(t, 1, res.FilesMatched)

	detail, err := libSvc.GetSeries(ctx, "ser-ex")
	require.NoError(t, err)
	require.NotNil(t, detail.Issues[0].File)
	bfID := detail.Issues[0].File.ID

	// Manually unmatch the file.
	unmRes, err := libSvc.UnmatchBookFile(ctx, bfID)
	require.NoError(t, err)
	assert.Empty(t, unmRes.BookFile.IssueID)
	require.NotNil(t, unmRes.Issue)
	assert.Equal(t, "wanted", unmRes.Issue.Status)

	// Re-scanning must NOT auto-match the manually unmatched file again.
	res2, err := libSvc.ScanSeries(ctx, "ser-ex")
	require.NoError(t, err)
	assert.Equal(t, 1, res2.FilesFound)
	assert.Equal(t, 0, res2.FilesMatched)

	detailAfterScan, err := libSvc.GetSeries(ctx, "ser-ex")
	require.NoError(t, err)
	assert.Nil(t, detailAfterScan.Issues[0].File)
	assert.Equal(t, "wanted", detailAfterScan.Issues[0].Status)
	require.Len(t, detailAfterScan.UnmatchedFiles, 1)

	// Explicit match re-attaches it and clears manually_unmatched.
	_, err = libSvc.MatchBookFile(ctx, bfID, library.MatchBookFileInput{IssueID: "iss-1"})
	require.NoError(t, err)
	res3, err := libSvc.ScanSeries(ctx, "ser-ex")
	require.NoError(t, err)
	assert.Equal(t, 1, res3.FilesMatched)
}

func TestMatchBookFileRestoresReplacedFileOnDBFailure(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "match-rollback.db"))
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
	libSvc := library.NewService(db, metadata.NewManager(db, nil))

	seriesDir := filepath.Join(rootDir, "Rollback (2020)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))
	oldFile := filepath.Join(seriesDir, "Old.cbz")
	newFile := filepath.Join(seriesDir, "New.cbz")
	require.NoError(t, os.WriteFile(oldFile, []byte("precious-old-content"), 0o644))
	require.NoError(t, os.WriteFile(newFile, []byte("new-content"), 0o644))

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-rb', ?, 'Rollback (2020)', 'Rollback', 'rollback', 'bd', 'continuing', 1, 2020, 'Dargaud', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-rb', '1', 1, 'Tome 1', 'volume', 1, 'downloaded', ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES
			('bf-old', 'ser-rb', 'iss-1', 'Old.cbz', 'cbz', 20, ?),
			('bf-new', 'ser-rb', NULL, 'New.cbz', 'cbz', 11, ?)`,
		now, now)
	require.NoError(t, err)

	// Force a DB failure inside the replacement transaction after staging.
	_, err = db.ExecContext(ctx, `
		CREATE TRIGGER fail_match_update BEFORE UPDATE ON book_files
		BEGIN
			SELECT RAISE(ABORT, 'simulated db failure');
		END;`)
	require.NoError(t, err)

	_, err = libSvc.MatchBookFile(ctx, "bf-new", library.MatchBookFileInput{
		IssueID:         "iss-1",
		ReplaceExisting: true,
	})
	require.Error(t, err)

	// Old file MUST be restored intact on disk even with Recycle Bin disabled.
	gotOld, readErr := os.ReadFile(oldFile)
	require.NoError(t, readErr)
	assert.Equal(t, "precious-old-content", string(gotOld))
	_, newStatErr := os.Stat(newFile)
	assert.NoError(t, newStatErr)
}

func TestMatchBookFileRestoresAsUnmatchedWhenRecycleBinFails(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "match-rb-fail.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	recycleDir := t.TempDir()
	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:      "BDs",
		Path:      rootDir,
		MediaType: "bd",
	})
	require.NoError(t, err)

	fileSvc := files.NewService(db)
	cfg, err := fileSvc.GetSettings(ctx)
	require.NoError(t, err)
	cfg.RecycleBinEnabled = true
	cfg.RecycleBinPath = recycleDir
	_, err = fileSvc.UpdateSettings(ctx, *cfg)
	require.NoError(t, err)

	// Obstruct the series subfolder inside Recycle Bin with a regular file so MkdirAll fails.
	require.NoError(t, os.WriteFile(filepath.Join(recycleDir, "Blocked (2020)"), []byte("obstruction"), 0o644))

	now := time.Now().UTC()
	libSvc := library.NewService(db, metadata.NewManager(db, nil))

	seriesDir := filepath.Join(rootDir, "Blocked (2020)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))
	oldFile := filepath.Join(seriesDir, "Blocked - T01.cbz")
	newFile := filepath.Join(seriesDir, "Blocked 001 (2020).cbz")
	require.NoError(t, os.WriteFile(oldFile, []byte("PK\x03\x04old"), 0o644))
	require.NoError(t, os.WriteFile(newFile, []byte("PK\x03\x04new"), 0o644))

	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-blk', ?, 'Blocked (2020)', 'Blocked', 'blocked', 'bd', 'continuing', 1, 2020, 'Dargaud', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-blk', '1', 1, 'Tome 1', 'volume', 1, 'downloaded', ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES
			('bf-old', 'ser-blk', 'iss-1', 'Blocked - T01.cbz', 'cbz', 7, ?),
			('bf-new', 'ser-blk', NULL, 'Blocked 001 (2020).cbz', 'cbz', 7, ?)`,
		now, now)
	require.NoError(t, err)

	res, err := libSvc.MatchBookFile(ctx, "bf-new", library.MatchBookFileInput{
		IssueID:         "iss-1",
		ReplaceExisting: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "iss-1", res.BookFile.IssueID)
	require.NotEmpty(t, res.Warnings)
	assert.Contains(t, res.Warnings[0], "restored as unmatched")

	// Old file must be restored at its original path (no hidden stage file left behind)
	// and tracked as manually unmatched so it remains visible and survives ScanSeries.
	_, err = os.Stat(oldFile)
	assert.NoError(t, err)
	entries, err := os.ReadDir(seriesDir)
	require.NoError(t, err)
	assert.Len(t, entries, 2, "no hidden stage files should remain in series directory")

	detail, err := libSvc.GetSeries(ctx, "ser-blk")
	require.NoError(t, err)
	require.Len(t, detail.UnmatchedFiles, 1)
	assert.Equal(t, "Blocked - T01.cbz", detail.UnmatchedFiles[0].RelativePath)

	_, err = libSvc.ScanSeries(ctx, "ser-blk")
	require.NoError(t, err)
	detailAfterScan, err := libSvc.GetSeries(ctx, "ser-blk")
	require.NoError(t, err)
	require.Len(t, detailAfterScan.UnmatchedFiles, 1, "restored file must stay unmatched across ScanSeries")
	assert.Equal(t, "Blocked - T01.cbz", detailAfterScan.UnmatchedFiles[0].RelativePath)
}
