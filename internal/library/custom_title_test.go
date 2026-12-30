package library_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeriesCustomTitleLifecycleNamingAndComicInfo(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "custom-title.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.ExecContext(ctx, `
		UPDATE file_management_settings
		SET series_folder_template = '{Series Title} - {Publisher} ({Year})',
		    file_naming_template = '{Series Title} - T{Issue:00} - {Issue Title}.{Ext}'
		WHERE id = 1`)
	require.NoError(t, err)

	rootDir := t.TempDir()
	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  rootDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00} - {Issue Title}.{Ext}",
	})
	require.NoError(t, err)

	stub := &stubProvider{
		details: &metadata.SeriesDetails{
			Provider:    "bedetheque",
			ExternalID:  "9900",
			ExternalURL: "https://www.bedetheque.com/serie-9900.html",
			Title:       "Boule et Bill -02- (Édition actuelle)",
			Publisher:   "Dupuis",
			Status:      "continuing",
			StartYear:   1999,
			MediaType:   "bd",
			Issues: []metadata.IssueMetadata{
				{ExternalID: "1", Number: "46", SortOrder: 46, IssueType: "volume", Title: "Peinture à l'os", ReleaseDate: "2025-10-01"},
			},
		},
	}
	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(stub)
	libSvc := library.NewService(db, metaMgr)
	filesSvc := files.NewService(db)

	// 1. AddSeries with CustomTitle formats folder_name and sort_title using CustomTitle.
	added, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		Provider:     "bedetheque",
		ExternalID:   "9900",
		CustomTitle:  "Boule et Bill",
	})
	require.NoError(t, err)
	assert.Equal(t, "Boule et Bill", added.Title)
	assert.Equal(t, "Boule et Bill -02- (Édition actuelle)", added.ProviderTitle)
	assert.Equal(t, "Boule et Bill", added.CustomTitle)
	assert.Equal(t, "boule et bill", added.SortTitle)
	assert.Equal(t, "Boule et Bill - Dupuis (1999)", added.FolderName)

	// 2. RefreshSeries updates provider_title but preserves custom_title and sort_title.
	stub.details.Title = "Boule et Bill -02- (Nouvelle édition)"
	refreshed, err := libSvc.RefreshSeries(ctx, added.ID)
	require.NoError(t, err)
	assert.Equal(t, "Boule et Bill", refreshed.Title)
	assert.Equal(t, "Boule et Bill -02- (Nouvelle édition)", refreshed.ProviderTitle)
	assert.Equal(t, "Boule et Bill", refreshed.CustomTitle)
	assert.Equal(t, "boule et bill", refreshed.SortTitle)

	// 3. ListSeries query matches both custom_title and provider_title.
	byCustom, err := libSvc.ListSeries(ctx, library.ListFilter{Query: "Boule et Bill"})
	require.NoError(t, err)
	require.Len(t, byCustom, 1)
	byProvider, err := libSvc.ListSeries(ctx, library.ListFilter{Query: "Nouvelle édition"})
	require.NoError(t, err)
	require.Len(t, byProvider, 1)

	// 4. Files service (ComicInfo.xml + RenamePreview + FolderRenamePreview) uses custom_title.
	seriesDir := filepath.Join(rootDir, added.FolderName)
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "old-t46.cbz"), []byte{'P', 'K', 0x03, 0x04, 0, 0}, 0o644))
	_, err = libSvc.ScanSeries(ctx, added.ID)
	require.NoError(t, err)

	ciPrev, err := filesSvc.PreviewIssueComicInfo(ctx, added.Issues[0].ID, nil)
	require.NoError(t, err)
	assert.Equal(t, "Boule et Bill", ciPrev.ComicInfo.Series)
	assert.Contains(t, ciPrev.XML, "<Series>Boule et Bill</Series>")

	renPrev, err := filesSvc.PreviewRename(ctx, added.ID)
	require.NoError(t, err)
	require.Len(t, renPrev, 1)
	assert.Equal(t, "Boule et Bill - T46 - Peinture à l'os.cbz", renPrev[0].NewPath)

	// 5. Updating custom_title to empty resets Title back to ProviderTitle; >200 chars rejected.
	tooLong := strings.Repeat("a", 201)
	_, err = libSvc.UpdateSeriesMonitoring(ctx, added.ID, library.UpdateSeriesMonitoringInput{
		CustomTitle: &tooLong,
	})
	assert.ErrorIs(t, err, library.ErrValidation)

	empty := ""
	reset, err := libSvc.UpdateSeriesMonitoring(ctx, added.ID, library.UpdateSeriesMonitoringInput{
		CustomTitle: &empty,
	})
	require.NoError(t, err)
	assert.Equal(t, "Boule et Bill -02- (Nouvelle édition)", reset.Title)
	assert.Equal(t, "", reset.CustomTitle)
	fPrev, err := filesSvc.PreviewSeriesFolderRename(ctx, added.ID)
	require.NoError(t, err)
	assert.True(t, fPrev.NeedsRename)
	assert.Equal(t, "Boule et Bill -02- (Nouvelle édition) - Dupuis (1999)", fPrev.TargetFolder)

	// 6. AddSeries expands template tokens if FolderName override includes {Publisher}/{Year}.
	stub.details = &metadata.SeriesDetails{
		Provider:    "bedetheque",
		ExternalID:  "9901",
		ExternalURL: "https://www.bedetheque.com/serie-9901.html",
		Title:       "Garfield (1980)",
		Publisher:   "Dargaud",
		StartYear:   1980,
		Status:      "continuing",
		MediaType:   "bd",
		LanguageISO: "fr",
	}
	withTokens, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		Provider:     "bedetheque",
		ExternalID:   "9901",
		CustomTitle:  "Garfield",
		FolderName:   "Garfield Classic - {Publisher} ({Year})",
	})
	require.NoError(t, err)
	assert.Equal(t, "Garfield Classic - Dargaud (1980)", withTokens.FolderName)
}
