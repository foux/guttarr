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

func TestScanSeriesMatchesAccentedTitleAndExplicitTomePrecedence(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "scan-unicode.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	seriesDir := filepath.Join(libDir, "Lefranc - Lombard (1954)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{Name: "BDs", Path: libDir, MediaType: "bd"})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-lefranc', ?, 'Lefranc - Lombard (1954)', 'Lefranc', 'lefranc', 'bd', 'continuing', 1, 1954, 'Lombard', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)

	issues := []struct {
		id, num, typ, title string
		order               float64
		mon                 int
		status              string
	}{
		{"iss-5", "5", "volume", "Hors-Série mortel", 5, 1, "wanted"},
		{"iss-12", "12", "volume", "L'Intégrale du chaos", 12, 1, "wanted"},
		{"iss-32", "32", "volume", "Les juges intègres", 32, 1, "wanted"},
		{"iss-int", "INT", "omnibus", "Lefranc", 100, 0, "unmonitored"},
		{"iss-int1", "INT1", "omnibus", "Lefranc - La trilogie Borg", 101, 0, "unmonitored"},
		{"iss-hs", "HS", "special", "Au Fil du Mékong", 200, 0, "unmonitored"},
		{"iss-hs2", "HS2", "special", "Images captives", 201, 0, "unmonitored"},
		{"iss-dec", "1.234", "volume", "Decimal Issue", 1.234, 1, "wanted"},
		{"iss-67", "67", "volume", "Compact Hash", 67, 1, "wanted"},
	}
	for _, iss := range issues {
		_, err = db.ExecContext(ctx, `
			INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
			VALUES (?, 'ser-lefranc', ?, ?, ?, ?, '2021-01-01', ?, ?, ?, ?)`,
			iss.id, iss.num, iss.order, iss.title, iss.typ, iss.mon, iss.status, now, now)
		require.NoError(t, err)
	}

	zipHeader := []byte{'P', 'K', 0x03, 0x04, 0x00, 0x00}
	wantByFile := map[string]string{
		"Lefranc - T32 - Les juges intègres.cbz":           "iss-32",
		"Lefranc - T12 - L'Intégrale du chaos.cbz":         "iss-12",
		"Lefranc - T05 - Hors-Série mortel.cbz":            "iss-5",
		"Lefranc - TINT - Lefranc (1983).cbz":              "iss-int",
		"Lefranc - Intégrale T01 - La trilogie Borg.cbz":   "iss-int1",
		"Lefranc - HS.2024.FR.cbz":                         "iss-hs",
		"Lefranc - THS2 - Images captives.cbz":             "iss-hs2",
		"Lefranc - T1.234 - Decimal Issue.cbz":             "iss-dec",
		"Lefranc#067 Vol.2.cbz":                            "iss-67",
	}
	for name := range wantByFile {
		require.NoError(t, os.WriteFile(filepath.Join(seriesDir, name), zipHeader, 0o644))
	}

	libSvc := library.NewService(db, metadata.NewManager(db, nil))
	res, err := libSvc.ScanSeries(ctx, "ser-lefranc")
	require.NoError(t, err)
	assert.Equal(t, len(wantByFile), res.FilesFound)
	assert.Equal(t, len(wantByFile), res.FilesMatched)

	for fileName, wantIssueID := range wantByFile {
		var gotIssueID string
		err := db.QueryRowContext(ctx,
			"SELECT COALESCE(issue_id, '') FROM book_files WHERE series_id = 'ser-lefranc' AND relative_path = ?",
			fileName,
		).Scan(&gotIssueID)
		require.NoError(t, err, "book_files row for %s", fileName)
		assert.Equal(t, wantIssueID, gotIssueID, "file %s matched wrong issue", fileName)
	}
}

func TestScanSeriesPreservesExistingSlotAssignment(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "scan-preserve.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	seriesDir := filepath.Join(libDir, "Lefranc")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{Name: "BDs", Path: libDir, MediaType: "bd"})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-1', ?, 'Lefranc', 'Lefranc', 'lefranc', 'bd', 'continuing', 1, 1954, 'Lombard', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES
			('iss-32', 'ser-1', '32', 32, 'Les juges intègres', 'volume', '2021-01-01', 1, 'downloaded', ?, ?),
			('iss-33', 'ser-1', '33', 33, 'Le scandale Arès', 'volume', '2022-01-01', 1, 'wanted', ?, ?),
			('iss-int', 'ser-1', 'INT', 100, 'Lefranc', 'omnibus', '1983-01-01', 0, 'unmonitored', ?, ?)`,
		now, now, now, now, now, now)
	require.NoError(t, err)

	// File 1: already assigned to iss-32 even though its filename looks like INT / ambiguous.
	manualFile := "Lefranc - INT - Custom Manual Import.cbz"
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, manualFile), []byte{'P', 'K', 0x03, 0x04, 1, 2, 3, 4}, 0o644))
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES ('bf-manual', 'ser-1', 'iss-32', ?, 'cbz', 4, ?)`, manualFile, now)
	require.NoError(t, err)

	// File 2: previously unmatched (issue_id IS NULL) should still be matched on scan.
	unmatchedFile := "Lefranc - T33 - Le scandale Arès.cbz"
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, unmatchedFile), []byte{'P', 'K', 0x03, 0x04, 1, 2}, 0o644))
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES ('bf-unmatched', 'ser-1', NULL, ?, 'cbz', 6, ?)`, unmatchedFile, now)
	require.NoError(t, err)

	libSvc := library.NewService(db, metadata.NewManager(db, nil))
	res, err := libSvc.ScanSeries(ctx, "ser-1")
	require.NoError(t, err)
	assert.Equal(t, 2, res.FilesFound)
	assert.Equal(t, 2, res.FilesMatched)

	var assignedIssueID string
	var updatedSize int64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT issue_id, size_bytes FROM book_files WHERE id = 'bf-manual'").Scan(&assignedIssueID, &updatedSize))
	assert.Equal(t, "iss-32", assignedIssueID, "ScanSeries must never reassign an already-assigned file")
	assert.Equal(t, int64(8), updatedSize, "ScanSeries should still refresh size_bytes for existing files")

	var intStatus string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-int'").Scan(&intStatus))
	assert.Equal(t, "unmonitored", intStatus, "INT must not be marked downloaded when existing file stays on iss-32")

	var newlyMatchedID string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COALESCE(issue_id, '') FROM book_files WHERE id = 'bf-unmatched'").Scan(&newlyMatchedID))
	assert.Equal(t, "iss-33", newlyMatchedID, "previously unmatched file should still be matched")
}

func TestScanSeriesReconcilesOrphanDownloadedStatusAndRemovedFiles(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "scan-reconcile.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	seriesDir := filepath.Join(libDir, "Lefranc")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{Name: "BDs", Path: libDir, MediaType: "bd"})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-2', ?, 'Lefranc', 'Lefranc', 'lefranc', 'bd', 'continuing', 1, 1954, 'Lombard', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES
			('iss-31', 'ser-2', '31', 31, 'La rançon', 'volume', '2020-01-01', 1, 'downloaded', ?, ?),
			('iss-32', 'ser-2', '32', 32, 'Les juges intègres', 'volume', '2021-01-01', 1, 'downloaded', ?, ?),
			('iss-int', 'ser-2', 'INT', 100, 'Lefranc', 'omnibus', '1983-01-01', 0, 'downloaded', ?, ?)`,
		now, now, now, now, now, now)
	require.NoError(t, err)

	// iss-31's file was removed from disk, iss-32's file is present, iss-int has no book_files row at all.
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES
			('bf-31', 'ser-2', 'iss-31', 'Lefranc - T31 - La rançon.cbz', 'cbz', 10, ?),
			('bf-32', 'ser-2', 'iss-32', 'Lefranc - T32 - Les juges intègres.cbz', 'cbz', 6, ?)`, now, now)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Lefranc - T32 - Les juges intègres.cbz"), []byte{'P', 'K', 0x03, 0x04, 0, 0}, 0o644))

	libSvc := library.NewService(db, metadata.NewManager(db, nil))
	res, err := libSvc.ScanSeries(ctx, "ser-2")
	require.NoError(t, err)
	assert.Equal(t, 1, res.FilesFound)
	assert.Equal(t, 1, res.FilesMatched)

	var remainingFiles int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM book_files WHERE series_id = 'ser-2'").Scan(&remainingFiles))
	assert.Equal(t, 1, remainingFiles, "deleted file row should be pruned")

	statuses := map[string]string{}
	for _, id := range []string{"iss-31", "iss-32", "iss-int"} {
		var st string
		require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = ?", id).Scan(&st))
		statuses[id] = st
	}
	assert.Equal(t, "wanted", statuses["iss-31"], "monitored issue whose file disappeared must return to wanted")
	assert.Equal(t, "downloaded", statuses["iss-32"], "issue with existing file must stay downloaded")
	assert.Equal(t, "unmonitored", statuses["iss-int"], "unmonitored orphan downloaded issue must return to unmonitored")
}
