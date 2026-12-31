package files_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type oneShotStubProvider struct{}

func (oneShotStubProvider) ID() string          { return "bedetheque" }
func (oneShotStubProvider) DisplayName() string { return "Bedetheque" }
func (oneShotStubProvider) SearchSeries(_ context.Context, _ metadata.ProviderConfig, _ string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (oneShotStubProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, id string) (*metadata.SeriesDetails, error) {
	return &metadata.SeriesDetails{
		Provider:   "bedetheque",
		ExternalID: id,
		Title:      "Carbone & Silicium",
		Publisher:  "Ankama Éditions",
		Status:     "ended",
		StartYear:  2020,
		MediaType:  "bd",
		Issues: []metadata.IssueMetadata{
			{
				ExternalID:  "400760",
				Number:      "1",
				SortOrder:   1,
				IssueType:   "oneshot",
				Title:       "Carbone & Silicium",
				ReleaseDate: "2020-08-28",
				Writers:     "Mathieu Bablet",
			},
		},
	}, nil
}
func (oneShotStubProvider) TestConnection(_ context.Context, _ metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true}, nil
}

func TestSelectIssueNamingTemplateAndOneShotSettings(t *testing.T) {
	assert.Equal(t,
		"{Series Title} ({Year}).{Ext}",
		files.SelectIssueNamingTemplate("oneshot", "{Series Title} - T{Issue:00}.{Ext}", "{Series Title} - T{Issue:00} - {Issue Title}.{Ext}", ""),
	)
	assert.Equal(t,
		"{Series Title} - {Publisher} ({Year}).{Ext}",
		files.SelectIssueNamingTemplate("oneshot", "{Series Title} - T{Issue:00}.{Ext}", "", "{Series Title} - {Publisher} ({Year}).{Ext}"),
	)
	assert.Equal(t,
		"{Series Title} - T{Issue:00}.{Ext}",
		files.SelectIssueNamingTemplate("volume", "{Series Title} - T{Issue:00}.{Ext}", "{Series Title} #{Issue}.{Ext}", "{Series Title} ({Year}).{Ext}"),
	)

	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "oneshot-settings.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	svc := files.NewService(db)
	cfg, err := svc.GetSettings(ctx)
	require.NoError(t, err)
	assert.Equal(t, files.DefaultOneShotNamingTemplate, cfg.OneShotNamingTemplate)

	// Path traversal in oneshot_naming_template must be rejected.
	bad := *cfg
	bad.OneShotNamingTemplate = "../{Series Title}.{Ext}"
	_, err = svc.UpdateSettings(ctx, bad)
	assert.ErrorIs(t, err, files.ErrValidation)

	// Valid custom template persists.
	good := *cfg
	good.OneShotNamingTemplate = "{Series Title} ({Year}).{Ext}"
	updated, err := svc.UpdateSettings(ctx, good)
	require.NoError(t, err)
	assert.Equal(t, "{Series Title} ({Year}).{Ext}", updated.OneShotNamingTemplate)
}

func TestOneShotRenameAndComicInfoOmitsNumber(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "oneshot-files.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	seriesDir := filepath.Join(rootDir, "Carbone & Silicium (2020)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o750))
	createMinimalCBZ(t, filepath.Join(seriesDir, "Carbone & Silicium - T01 - Carbone & Silicium.cbz"))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  rootDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}",
	})
	require.NoError(t, err)

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(oneShotStubProvider{})
	libSvc := library.NewService(db, metaMgr)

	sr, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID:    rf.ID,
		FolderName:      "Carbone & Silicium (2020)",
		Provider:        "bedetheque",
		ExternalID:      "70690",
		MonitorStrategy: "all",
	})
	require.NoError(t, err)
	require.True(t, sr.IsOneShot)
	require.Equal(t, 1, sr.HaveCount)
	require.Len(t, sr.Issues, 1)

	fileSvc := files.NewService(db)

	// Rename preview uses oneshot_naming_template instead of the root folder's T{Issue:00} template.
	preview, err := fileSvc.PreviewRename(ctx, sr.ID)
	require.NoError(t, err)
	require.Len(t, preview, 1)
	assert.True(t, preview[0].NeedsRename)
	assert.Equal(t, "Carbone & Silicium (2020).cbz", preview[0].NewPath)

	// Apply rename + sync ComicInfo.xml.
	renameRes, err := fileSvc.ApplyRename(ctx, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, renameRes.Processed)
	targetPath := filepath.Join(seriesDir, "Carbone & Silicium (2020).cbz")
	assert.FileExists(t, targetPath)

	syncRes, err := fileSvc.SyncSeriesMetadata(ctx, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, 1, syncRes.Processed)

	// Embedded ComicInfo.xml must have Format=One-Shot, Count=1, clean Title & Series, and NO <Number>.
	ci, err := files.ReadComicInfoFromCBZ(targetPath)
	require.NoError(t, err)
	assert.Equal(t, "Carbone & Silicium", ci.Series)
	assert.Equal(t, "Carbone & Silicium", ci.Title)
	assert.Empty(t, ci.Number, "One-Shot ComicInfo.xml must omit <Number> so BookOrbit/Komga do not show Tome 1")
	assert.Equal(t, 1, ci.Count)
	assert.Equal(t, "One-Shot", ci.Format)

	// XML preview also omits <Number> and emits <Format>One-Shot</Format>.
	ciPreview, err := fileSvc.PreviewIssueComicInfo(ctx, sr.Issues[0].ID, nil)
	require.NoError(t, err)
	assert.Contains(t, ciPreview.XML, "<Format>One-Shot</Format>")
	assert.Contains(t, ciPreview.XML, "<Count>1</Count>")
	assert.NotContains(t, ciPreview.XML, "<Number>")
	assert.True(t, ciPreview.Synced)
}
