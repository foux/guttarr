package files_test

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func createMinimalCBZ(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte("fake-jpeg-data"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}

func TestSeriesAndFileNamingTemplates(t *testing.T) {
	s := files.SeriesNamingInfo{Title: "Aldébaran", StartYear: 1994, Publisher: "Dargaud"}
	i := files.IssueNamingInfo{Number: "1", Title: "La catastrophe", ReleaseDate: "1994-11-07"}

	assert.Equal(t, "Aldébaran (1994)", files.FormatSeriesFolder("{Series Title} ({Year})", s))
	assert.Equal(t, "Aldébaran", files.FormatSeriesFolder("{Series Title} ({Year})", files.SeriesNamingInfo{Title: "Aldébaran"}))

	assert.Equal(
		t,
		"Aldébaran - T01 - La catastrophe (1994).cbz",
		files.FormatIssueFilename("{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}", s, i, "cbz"),
	)
	assert.Equal(
		t,
		"Aldébaran #001.cbz",
		files.FormatIssueFilename("{Series Title} #{Issue:000}.{Ext}", s, i, ".CBZ"),
	)
}

func TestHardlinkSafetyDuringComicInfoEmbedding(t *testing.T) {
	dir := t.TempDir()
	seedPath := filepath.Join(dir, "seed.cbz")
	libPath := filepath.Join(dir, "library.cbz")
	createMinimalCBZ(t, seedPath)

	// Hardlink import shares the same inode.
	usedHL, err := files.SafeImportFile(seedPath, libPath, true)
	require.NoError(t, err)
	assert.True(t, usedHL)

	seedStat, err := os.Stat(seedPath)
	require.NoError(t, err)
	libStatBefore, err := os.Stat(libPath)
	require.NoError(t, err)
	assert.Equal(t, seedStat.Sys().(*syscall.Stat_t).Ino, libStatBefore.Sys().(*syscall.Stat_t).Ino)

	// Embedding ComicInfo.xml MUST atomically swap to a new inode so the seed file is untouched!
	info := files.ComicInfo{Series: "Aldébaran", Number: "1", Title: "La catastrophe", Year: 1994, Publisher: "Dargaud"}
	require.NoError(t, files.EmbedComicInfoInCBZ(libPath, info))

	libStatAfter, err := os.Stat(libPath)
	require.NoError(t, err)
	assert.NotEqual(t, seedStat.Sys().(*syscall.Stat_t).Ino, libStatAfter.Sys().(*syscall.Stat_t).Ino)

	// Library CBZ now contains ComicInfo.xml, while seed CBZ remains untouched!
	readBack, err := files.ReadComicInfoFromCBZ(libPath)
	require.NoError(t, err)
	assert.Equal(t, "Aldébaran", readBack.Series)
	assert.Equal(t, "La catastrophe", readBack.Title)

	_, err = files.ReadComicInfoFromCBZ(seedPath)
	assert.ErrorIs(t, err, os.ErrNotExist)
}

type phase3StubProvider struct{}

func (phase3StubProvider) ID() string          { return "bedetheque" }
func (phase3StubProvider) DisplayName() string { return "Bedetheque" }
func (phase3StubProvider) SearchSeries(_ context.Context, _ metadata.ProviderConfig, _ string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (phase3StubProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, id string) (*metadata.SeriesDetails, error) {
	return &metadata.SeriesDetails{
		Provider:   "bedetheque",
		ExternalID: id,
		Title:      "Aldébaran",
		Publisher:  "Dargaud",
		Status:     "ended",
		StartYear:  1994,
		MediaType:  "bd",
		Issues: []metadata.IssueMetadata{
			{ExternalID: "1", Number: "1", SortOrder: 1, IssueType: "volume", Title: "La catastrophe", ReleaseDate: "1994-11-07", Writers: "Leo"},
		},
	}, nil
}
func (phase3StubProvider) TestConnection(_ context.Context, _ metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true}, nil
}

func TestRenameSyncMetadataAndCBL(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "phase3.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	seriesDir := filepath.Join(rootDir, "Aldebaran (1994)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o750))
	createMinimalCBZ(t, filepath.Join(seriesDir, "Aldebaran 001 (1994).cbz"))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  rootDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}",
	})
	require.NoError(t, err)

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(phase3StubProvider{})
	libSvc := library.NewService(db, metaMgr)

	sr, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID:    rf.ID,
		FolderName:      "Aldebaran (1994)",
		Provider:        "bedetheque",
		ExternalID:      "1805",
		MonitorStrategy: "all",
	})
	require.NoError(t, err)
	require.Equal(t, 1, sr.HaveCount)

	fileSvc := files.NewService(db)

	// Preview rename detects old filename and unsynced ComicInfo.xml.
	preview, err := fileSvc.PreviewRename(ctx, sr.ID)
	require.NoError(t, err)
	require.Len(t, preview, 1)
	assert.True(t, preview[0].NeedsRename)
	assert.False(t, preview[0].ComicInfoSynced)
	assert.Equal(t, "Aldébaran - T01 - La catastrophe (1994).cbz", preview[0].NewPath)

	// Apply rename on disk.
	renameRes, err := fileSvc.ApplyRename(ctx, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, renameRes.Processed)
	assert.FileExists(t, filepath.Join(seriesDir, "Aldébaran - T01 - La catastrophe (1994).cbz"))

	// Sync ComicInfo.xml.
	syncRes, err := fileSvc.SyncSeriesMetadata(ctx, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, syncRes.Processed)

	// Preview now reports synced & no rename needed.
	previewAfter, err := fileSvc.PreviewRename(ctx, sr.ID)
	require.NoError(t, err)
	assert.False(t, previewAfter[0].NeedsRename)
	assert.True(t, previewAfter[0].ComicInfoSynced)

	// Import & Export CBL Reading List.
	cblXML := []byte(`<?xml version="1.0"?>
<ReadingList>
  <Name>Les Mondes d'Aldébaran</Name>
  <Books>
    <Book Series="Aldébaran" Number="1" Year="1994" />
    <Book Series="Bételgeuse" Number="1" Year="2000" />
  </Books>
</ReadingList>`)

	rl, err := fileSvc.ImportCBL(ctx, cblXML, "Cycle complet")
	require.NoError(t, err)
	assert.Equal(t, "Les Mondes d'Aldébaran", rl.Name)
	assert.Equal(t, 2, rl.TotalCount)
	assert.Equal(t, 1, rl.OwnedCount)
	assert.Equal(t, "owned", rl.Entries[0].Status)
	assert.Equal(t, "unmatched", rl.Entries[1].Status)

	exported, err := files.MarshalCBL(rl)
	require.NoError(t, err)
	assert.Contains(t, string(exported), `Series="Aldébaran"`)
}
