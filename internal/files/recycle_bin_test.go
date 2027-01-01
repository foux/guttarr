package files_test

import (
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

func TestRecycleBinMoveStatsCleanupAndEmpty(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "recycle.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	svc := files.NewService(db)
	binDir := filepath.Join(tmp, "recycle-bin")
	libDir := filepath.Join(tmp, "library")
	seriesDir := filepath.Join(libDir, "Batman (2016)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	// Register a root folder to verify validation rejects setting recycle_bin_path to/above root_folder.
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, created_at, updated_at)
		VALUES ('rf-1', 'Comics', ?, 'comic', 'comicvine', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, libDir)
	require.NoError(t, err)

	cfg, err := svc.GetSettings(ctx)
	require.NoError(t, err)
	assert.False(t, cfg.RecycleBinEnabled)
	assert.Equal(t, "", cfg.RecycleBinPath)
	assert.Equal(t, 7, cfg.RecycleBinCleanupDays)

	// Reject enabling recycle bin without a path.
	cfg.RecycleBinEnabled = true
	_, err = svc.UpdateSettings(ctx, *cfg)
	require.ErrorIs(t, err, files.ErrValidation)

	// Reject recycle bin enclosing a root folder.
	cfg.RecycleBinEnabled = true
	cfg.RecycleBinPath = tmp
	_, err = svc.UpdateSettings(ctx, *cfg)
	require.ErrorIs(t, err, files.ErrValidation)

	// Reject recycle bin equal to a root folder.
	cfg.RecycleBinPath = libDir
	_, err = svc.UpdateSettings(ctx, *cfg)
	require.ErrorIs(t, err, files.ErrValidation)

	// Valid sibling recycle bin path.
	cfg.RecycleBinEnabled = true
	cfg.RecycleBinPath = binDir
	cfg.RecycleBinCleanupDays = 7
	cfg, err = svc.UpdateSettings(ctx, *cfg)
	require.NoError(t, err)
	assert.True(t, cfg.RecycleBinEnabled)
	assert.Equal(t, binDir, cfg.RecycleBinPath)
	assert.Equal(t, 7, cfg.RecycleBinCleanupDays)

	// Move a file with an old 2020 mtime into recycle bin -> mtime must be refreshed to now!
	src1 := filepath.Join(seriesDir, "Batman #001.cbz")
	require.NoError(t, os.WriteFile(src1, []byte("comic-v1"), 0o644))
	oldTime := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	require.NoError(t, os.Chtimes(src1, oldTime, oldTime))

	recycled, dst1, err := files.MoveFileToRecycleBin(ctx, db, src1, "Batman (2016)", "Batman #001.cbz")
	require.NoError(t, err)
	assert.True(t, recycled)
	assert.Equal(t, filepath.Join(binDir, "Batman (2016)", "Batman #001.cbz"), dst1)
	_, err = os.Stat(src1)
	assert.True(t, os.IsNotExist(err))
	st1, err := os.Stat(dst1)
	require.NoError(t, err)
	assert.True(t, time.Since(st1.ModTime()) < time.Minute, "recycled file mtime must be updated to recycle time")

	// Recycling a second file with the same name must produce a collision-safe filename, not overwrite dst1.
	src2 := filepath.Join(seriesDir, "Batman #001.cbz")
	require.NoError(t, os.WriteFile(src2, []byte("comic-v2-longer"), 0o644))
	recycled, dst2, err := files.MoveFileToRecycleBin(ctx, db, src2, "Batman (2016)", "Batman #001.cbz")
	require.NoError(t, err)
	assert.True(t, recycled)
	assert.NotEqual(t, dst1, dst2)
	b1, _ := os.ReadFile(dst1)
	b2, _ := os.ReadFile(dst2)
	assert.Equal(t, "comic-v1", string(b1))
	assert.Equal(t, "comic-v2-longer", string(b2))

	// Stats report both files.
	stats, err := svc.GetRecycleBinStats(ctx)
	require.NoError(t, err)
	assert.True(t, stats.Enabled)
	assert.Equal(t, 2, stats.FileCount)
	assert.Equal(t, int64(len("comic-v1")+len("comic-v2-longer")), stats.TotalBytes)

	// Age dst1 past 7 days and run expired cleanup -> only dst1 removed, dst2 preserved!
	expiredTime := time.Now().UTC().Add(-8 * 24 * time.Hour)
	require.NoError(t, os.Chtimes(dst1, expiredTime, expiredTime))
	cleanRes, err := svc.CleanupExpiredRecycleBin(ctx, time.Now().UTC())
	require.NoError(t, err)
	assert.Equal(t, 1, cleanRes.RemovedFiles)
	_, err = os.Stat(dst1)
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(dst2)
	require.NoError(t, err)

	// Move a whole series directory into recycle bin.
	delSeriesDir := filepath.Join(libDir, "Saga (2012)")
	require.NoError(t, os.MkdirAll(delSeriesDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(delSeriesDir, "Saga #001.cbz"), []byte("saga-1"), 0o644))
	recycledDir, dstDir, err := files.MoveDirToRecycleBin(ctx, db, delSeriesDir, "Saga (2012)")
	require.NoError(t, err)
	assert.True(t, recycledDir)
	_, err = os.Stat(filepath.Join(dstDir, "Saga #001.cbz"))
	require.NoError(t, err)

	// EmptyRecycleBin clears all files & subdirs while preserving binDir itself.
	emptyRes, err := svc.EmptyRecycleBin(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, emptyRes.RemovedFiles)
	_, err = os.Stat(binDir)
	require.NoError(t, err)
	statsAfter, err := svc.GetRecycleBinStats(ctx)
	require.NoError(t, err)
	assert.Equal(t, 0, statsAfter.FileCount)
	assert.Equal(t, int64(0), statsAfter.TotalBytes)

	// Reject retention days above MaxRecycleBinCleanupDays (prevents time.Duration overflow).
	cfg.RecycleBinCleanupDays = 106752
	_, err = svc.UpdateSettings(ctx, *cfg)
	require.ErrorIs(t, err, files.ErrValidation)
	cfg.RecycleBinCleanupDays = 7

	// Reject recycle bin overlapping an existing series directory.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-1', 'rf-1', 'Batman (2016)', 'Batman', 'batman', 'comic', 'comicvine', CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
	cfg.RecycleBinPath = seriesDir
	_, err = svc.UpdateSettings(ctx, *cfg)
	require.ErrorIs(t, err, files.ErrValidation)
	cfg.RecycleBinPath = binDir

	// Colliding 240-byte filenames must be safely truncated and reserved without ENAMETOOLONG.
	longBuf := make([]byte, 236)
	for i := range longBuf {
		longBuf[i] = 'a'
	}
	longName := string(longBuf) + ".cbz"
	longSrc1 := filepath.Join(seriesDir, longName)
	require.NoError(t, os.WriteFile(longSrc1, []byte("long-1"), 0o644))
	_, longDst1, err := files.MoveFileToRecycleBin(ctx, db, longSrc1, "Batman (2016)", longName)
	require.NoError(t, err)
	require.NotEmpty(t, longDst1)

	longSrc2 := filepath.Join(seriesDir, longName)
	require.NoError(t, os.WriteFile(longSrc2, []byte("long-2"), 0o644))
	_, longDst2, err := files.MoveFileToRecycleBin(ctx, db, longSrc2, "Batman (2016)", longName)
	require.NoError(t, err)
	assert.NotEqual(t, longDst1, longDst2)

	// Reject a pre-populated unrelated folder (missing Guttarr marker).
	populatedDir := filepath.Join(tmp, "user-backups")
	require.NoError(t, os.MkdirAll(populatedDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(populatedDir, "important.txt"), []byte("keep"), 0o644))
	cfg.RecycleBinPath = populatedDir
	_, err = svc.UpdateSettings(ctx, *cfg)
	require.ErrorIs(t, err, files.ErrValidation)

	// Reject a folder enclosing DataDir.
	dataDir := filepath.Join(tmp, "app-root", "data")
	require.NoError(t, os.MkdirAll(dataDir, 0o755))
	svc.SetDataDir(dataDir)
	cfg.RecycleBinPath = filepath.Join(tmp, "app-root")
	_, err = svc.UpdateSettings(ctx, *cfg)
	require.ErrorIs(t, err, files.ErrValidation)

	// Marker file is preserved after EmptyRecycleBin and excluded from stats.
	_, err = os.Stat(filepath.Join(binDir, files.RecycleBinMarkerFile))
	require.NoError(t, err)
}

func TestRecycleBinDisablePreservesPath(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "guttarr.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	svc := files.NewService(db)
	binDir := filepath.Join(tmp, "trash")
	libDir := filepath.Join(tmp, "library", "Saga (2012)")
	require.NoError(t, os.MkdirAll(libDir, 0o755))

	// 1. Enable Recycle Bin with a folder path.
	cfg, err := svc.GetSettings(ctx)
	require.NoError(t, err)
	cfg.RecycleBinEnabled = true
	cfg.RecycleBinPath = binDir
	cfg.RecycleBinCleanupDays = 14
	cfg, err = svc.UpdateSettings(ctx, *cfg)
	require.NoError(t, err)
	assert.True(t, cfg.RecycleBinEnabled)
	assert.Equal(t, binDir, cfg.RecycleBinPath)

	// 2. Disable Recycle Bin and save -> path must be preserved, but bin is inactive.
	cfg.RecycleBinEnabled = false
	cfg, err = svc.UpdateSettings(ctx, *cfg)
	require.NoError(t, err)
	assert.False(t, cfg.RecycleBinEnabled)
	assert.Equal(t, binDir, cfg.RecycleBinPath)
	assert.Equal(t, 14, cfg.RecycleBinCleanupDays)

	activePath, days, err := files.LoadRecycleBinConfig(ctx, db)
	require.NoError(t, err)
	assert.Equal(t, "", activePath)
	assert.Equal(t, 14, days)

	stats, err := svc.GetRecycleBinStats(ctx)
	require.NoError(t, err)
	assert.False(t, stats.Enabled)
	assert.Equal(t, "", stats.Path)

	src := filepath.Join(libDir, "Saga #001.cbz")
	require.NoError(t, os.WriteFile(src, []byte("comic"), 0o644))
	recycled, _, err := files.MoveFileToRecycleBin(ctx, db, src, "Saga (2012)", "Saga #001.cbz")
	require.NoError(t, err)
	assert.False(t, recycled)

	// 3. Re-enable Recycle Bin without re-entering path -> uses preserved path again.
	cfg.RecycleBinEnabled = true
	cfg, err = svc.UpdateSettings(ctx, *cfg)
	require.NoError(t, err)
	assert.True(t, cfg.RecycleBinEnabled)
	assert.Equal(t, binDir, cfg.RecycleBinPath)

	recycled, dst, err := files.MoveFileToRecycleBin(ctx, db, src, "Saga (2012)", "Saga #001.cbz")
	require.NoError(t, err)
	assert.True(t, recycled)
	assert.Equal(t, filepath.Join(binDir, "Saga (2012)", "Saga #001.cbz"), dst)
}
