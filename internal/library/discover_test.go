package library_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDiscoverUnmappedFoldersAndMylarNaming(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "discover.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	// Create two Mylar-style series folders.
	aldebaranDir := filepath.Join(rootDir, "Aldebaran (1994)")
	require.NoError(t, os.MkdirAll(aldebaranDir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(aldebaranDir, "Aldebaran 001 (1994).cbz"), []byte("cbz1"), 0o640))
	require.NoError(t, os.WriteFile(filepath.Join(aldebaranDir, "Aldebaran 002 (1995).cbz"), []byte("cbz2"), 0o640))
	require.NoError(t, os.WriteFile(filepath.Join(aldebaranDir, "cvinfo"), []byte("https://comicvine.gamespot.com/aldebaran/4050-54321/\n"), 0o640))

	alixDir := filepath.Join(rootDir, "Alix (1965)")
	require.NoError(t, os.MkdirAll(alixDir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(alixDir, "Alix 001 (1973).cbz"), []byte("cbz"), 0o640))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:      "BDs tous publics",
		Path:      rootDir,
		MediaType: "bd",
	})
	require.NoError(t, err)

	stub := &stubProvider{
		details: &metadata.SeriesDetails{
			Provider:   "bedetheque",
			ExternalID: "123",
			Title:      "Aldebaran",
			MediaType:  "bd",
			Issues: []metadata.IssueMetadata{
				{ExternalID: "1", Number: "1", SortOrder: 1, IssueType: "volume", Title: "La Catastrophe"},
				{ExternalID: "2", Number: "2", SortOrder: 2, IssueType: "volume", Title: "La Blonde"},
			},
		},
	}

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(stub)
	libSvc := library.NewService(db, metaMgr)

	// Discover both unmapped folders.
	folders, err := libSvc.DiscoverUnmappedFolders(ctx, rf.ID)
	require.NoError(t, err)
	require.Len(t, folders, 2)

	assert.Equal(t, "Aldebaran (1994)", folders[0].FolderName)
	assert.Equal(t, "Aldebaran", folders[0].ParsedTitle)
	assert.Equal(t, 1994, folders[0].ParsedYear)
	assert.Equal(t, 2, folders[0].FileCount)
	assert.Equal(t, "54321", folders[0].DetectedComicVineID)

	// Import Aldebaran keeping exact folder_name "Aldebaran (1994)" -> matches Mylar-named CBZ files!
	detail, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID:    rf.ID,
		FolderName:      folders[0].FolderName,
		Provider:        "bedetheque",
		ExternalID:      "123",
		MonitorStrategy: "all",
	})
	require.NoError(t, err)
	assert.Equal(t, 2, detail.HaveCount)
	assert.Equal(t, 2, detail.TotalCount)

	// Discover again -> Aldebaran is no longer unmapped; only Alix remains!
	remaining, err := libSvc.DiscoverUnmappedFolders(ctx, rf.ID)
	require.NoError(t, err)
	require.Len(t, remaining, 1)
	assert.Equal(t, "Alix (1965)", remaining[0].FolderName)
}
