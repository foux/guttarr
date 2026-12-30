package files_test

import (
	"archive/zip"
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNamingTemplateValidationAndSafeRenameCollision(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "naming.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	svc := files.NewService(db)

	// Invalid series_folder_template with traversal or path separators must be rejected.
	for _, badFolder := range []string{"../escape", "sub/dir", `sub\dir`, "/etc/evil", "ok/../../bad"} {
		_, err := svc.UpdateSettings(ctx, files.FileManagementSettings{
			SeriesFolderTemplate: badFolder,
			FileNamingTemplate:   "{Series Title} - T{Issue:00}.{Ext}",
			AutoConvertMode:      "cbr_to_cbz",
		})
		require.ErrorIs(t, err, files.ErrValidation, "expected validation error for folder template %q", badFolder)
	}

	// Invalid file_naming_template with traversal or absolute paths must be rejected.
	for _, badFile := range []string{"../escape.{Ext}", "/etc/passwd", `..\..\evil.{Ext}`, "a/../b.{Ext}"} {
		_, err := svc.UpdateSettings(ctx, files.FileManagementSettings{
			SeriesFolderTemplate: "{Series Title}",
			FileNamingTemplate:   badFile,
			AutoConvertMode:      "cbr_to_cbz",
		})
		require.ErrorIs(t, err, files.ErrValidation, "expected validation error for file template %q", badFile)
	}

	// Valid templates succeed (including harmless consecutive dots inside a single directory name).
	_, err = svc.UpdateSettings(ctx, files.FileManagementSettings{
		SeriesFolderTemplate: "{Series Title} Vol..1 ({Year})",
		FileNamingTemplate:   "{Series Title} - T{Issue:00}.{Ext}",
		AutoConvertMode:      "cbr_to_cbz",
	})
	require.NoError(t, err)

	_, err = svc.UpdateSettings(ctx, files.FileManagementSettings{
		SeriesFolderTemplate: "{Series Title} ({Year})",
		FileNamingTemplate:   "{Series Title} - T{Issue:00}.{Ext}",
		AutoConvertMode:      "cbr_to_cbz",
	})
	require.NoError(t, err)

	// ApplyRename must refuse to silently overwrite an existing target file on disk.
	rootDir := t.TempDir()
	seriesDir := filepath.Join(rootDir, "Blacksad")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	existingTarget := filepath.Join(seriesDir, "Blacksad - T01.cbz")
	srcFile := filepath.Join(seriesDir, "raw_t01.cbz")
	require.NoError(t, os.WriteFile(existingTarget, []byte("precious-existing-content"), 0o644))
	require.NoError(t, os.WriteFile(srcFile, []byte("new-content"), 0o644))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, default_naming_template, created_at, updated_at)
		VALUES ('rf-1', 'BDs', ?, 'bd', 'bedetheque', '{Series Title} - T{Issue:00}.{Ext}', ?, ?)`,
		rootDir, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, monitored, created_at, updated_at)
		VALUES ('ser-1', 'rf-1', 'Blacksad', 'Blacksad', 'blacksad', 'bd', 'bedetheque', 'continuing', 1, ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-1', '1', 1, 'volume', 'Quelque part entre les ombres', 1, 'downloaded', ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, created_at)
		VALUES ('bf-1', 'ser-1', 'iss-1', 'raw_t01.cbz', 'cbz', 11, ?)`,
		now)
	require.NoError(t, err)

	res, err := svc.ApplyRename(ctx, "ser-1")
	require.NoError(t, err)
	assert.Equal(t, 0, res.Processed)
	require.NotEmpty(t, res.Errors)

	// Existing target file must NOT have been overwritten.
	data, err := os.ReadFile(existingTarget)
	require.NoError(t, err)
	assert.Equal(t, "precious-existing-content", string(data))

	// ApplyRename must also refuse to create subdirectories or move files through a symlink ancestor escaping seriesDir.
	outsideDir := t.TempDir()
	require.NoError(t, os.Symlink(outsideDir, filepath.Join(seriesDir, "escape")))
	_, err = db.ExecContext(ctx, `UPDATE root_folders SET default_naming_template = 'escape/nested/T{Issue:00}.{Ext}' WHERE id = 'rf-1'`)
	require.NoError(t, err)

	escapeRes, err := svc.ApplyRename(ctx, "ser-1")
	require.NoError(t, err)
	assert.Equal(t, 0, escapeRes.Processed)
	require.NotEmpty(t, escapeRes.Errors)
	_, statOutside := os.Stat(filepath.Join(outsideDir, "nested"))
	assert.True(t, os.IsNotExist(statOutside), "ApplyRename must never create dirs or write through symlink ancestors")
}

func TestSymlinkRejectionInSafeImportAndConvert(t *testing.T) {
	dir := t.TempDir()
	validCBZ := filepath.Join(dir, "valid.cbz")
	createZIPWithEntries(t, validCBZ, map[string][]byte{"01.jpg": []byte{0xFF, 0xD8, 0xFF, 0xD9}})

	symlinkCBZ := filepath.Join(dir, "evil.cbz")
	require.NoError(t, os.Symlink(validCBZ, symlinkCBZ))

	// Regular-file control succeeds for both SafeImportFile and ConvertToCBZ.
	controlDst := filepath.Join(dir, "out", "control.cbz")
	_, err := files.SafeImportFile(validCBZ, controlDst, false)
	require.NoError(t, err)
	require.NoError(t, files.ConvertToCBZ(context.Background(), validCBZ, filepath.Join(dir, "out", "converted.cbz")))

	// Symlink to the exact same valid CBZ must be rejected specifically as a symlink.
	dst := filepath.Join(dir, "out", "imported.cbz")
	_, err = files.SafeImportFile(symlinkCBZ, dst, true)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "symlink")

	err = files.ConvertToCBZ(context.Background(), symlinkCBZ, dst)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "symlink")
}

func TestArchiveDecompressionQuotasZIPAndEmbed(t *testing.T) {
	origMaxEntries := files.MaxArchiveEntries
	origMaxEntryBytes := files.MaxArchiveEntryBytes
	origMaxTotalBytes := files.MaxArchiveTotalBytes
	files.MaxArchiveEntries = 5
	files.MaxArchiveEntryBytes = 4096
	files.MaxArchiveTotalBytes = 8192
	t.Cleanup(func() {
		files.MaxArchiveEntries = origMaxEntries
		files.MaxArchiveEntryBytes = origMaxEntryBytes
		files.MaxArchiveTotalBytes = origMaxTotalBytes
	})

	dir := t.TempDir()

	// 1. Entry count bomb (> 5 entries) rejected by ConvertToCBZ and EmbedComicInfoInCBZ.
	manyEntriesZIP := filepath.Join(dir, "many.cbz")
	createZIPWithEntries(t, manyEntriesZIP, map[string][]byte{
		"p1.jpg": []byte("a"),
		"p2.jpg": []byte("b"),
		"p3.jpg": []byte("c"),
		"p4.jpg": []byte("d"),
		"p5.jpg": []byte("e"),
		"p6.jpg": []byte("f"),
	})

	err := files.ConvertToCBZ(context.Background(), manyEntriesZIP, filepath.Join(dir, "out1.cbz"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "quota")

	err = files.EmbedComicInfoInCBZ(manyEntriesZIP, files.ComicInfo{Series: "Test"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "quota")

	// 2. Cumulative uncompressed byte bomb (> 8192 bytes across 3 entries of 3500 bytes each).
	bigTotalZIP := filepath.Join(dir, "bigtotal.cbz")
	chunk := bytes.Repeat([]byte("Z"), 3500)
	createZIPWithEntries(t, bigTotalZIP, map[string][]byte{
		"p1.jpg": chunk,
		"p2.jpg": chunk,
		"p3.jpg": chunk,
	})

	err = files.ConvertToCBZ(context.Background(), bigTotalZIP, filepath.Join(dir, "out2.cbz"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "quota")

	err = files.EmbedComicInfoInCBZ(bigTotalZIP, files.ComicInfo{Series: "Test"})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "quota")

	// 3. Single oversized entry (> 4096 bytes) rejected.
	bigEntryZIP := filepath.Join(dir, "bigentry.cbz")
	createZIPWithEntries(t, bigEntryZIP, map[string][]byte{
		"huge.jpg": bytes.Repeat([]byte("X"), 5000),
	})

	err = files.ConvertToCBZ(context.Background(), bigEntryZIP, filepath.Join(dir, "out3.cbz"))
	require.ErrorIs(t, err, files.ErrArchiveQuota)

	// 4. Exact byte quota followed by an empty 0-byte entry must succeed.
	exactPlusEmptyZIP := filepath.Join(dir, "exact_empty.cbz")
	createZIPWithEntries(t, exactPlusEmptyZIP, map[string][]byte{
		"a.jpg": bytes.Repeat([]byte("A"), 4096),
		"b.jpg": bytes.Repeat([]byte("B"), 4096),
		"c.txt": []byte{},
	})
	require.NoError(t, files.ConvertToCBZ(context.Background(), exactPlusEmptyZIP, filepath.Join(dir, "out4.cbz")))

	// 5. EmbedComicInfoInCBZ must account for the added ComicInfo.xml in MaxArchiveEntries
	// so embedding into a MaxArchiveEntries-page CBZ does not create an un-updatable (Max+1)-entry archive.
	atLimitNoMeta := filepath.Join(dir, "at_limit_no_meta.cbz")
	createZIPWithEntries(t, atLimitNoMeta, map[string][]byte{
		"p1.jpg": []byte("a"),
		"p2.jpg": []byte("b"),
		"p3.jpg": []byte("c"),
		"p4.jpg": []byte("d"),
		"p5.jpg": []byte("e"),
	})
	err = files.EmbedComicInfoInCBZ(atLimitNoMeta, files.ComicInfo{Series: "Test"})
	require.ErrorIs(t, err, files.ErrArchiveQuota)
}

func createZIPWithEntries(t *testing.T, dst string, entries map[string][]byte) {
	t.Helper()
	f, err := os.Create(dst)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	for name, data := range entries {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write(data)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}
