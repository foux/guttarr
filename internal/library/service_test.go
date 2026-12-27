package library_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/foux/guttarr/internal/database"
	"github.com/foux/guttarr/internal/library"
	"github.com/foux/guttarr/internal/metadata"
	"github.com/foux/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubProvider struct {
	details *metadata.SeriesDetails
}

func (p *stubProvider) ID() string          { return "bedetheque" }
func (p *stubProvider) DisplayName() string { return "Bedetheque" }
func (p *stubProvider) SearchSeries(_ context.Context, _ metadata.ProviderConfig, _ string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (p *stubProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, _ string) (*metadata.SeriesDetails, error) {
	return p.details, nil
}
func (p *stubProvider) TestConnection(_ context.Context, _ metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true}, nil
}

func TestAddSeriesScanDiskAndRefresh(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "lib.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	seriesDir := filepath.Join(rootDir, "Blacksad")
	require.NoError(t, os.MkdirAll(seriesDir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Blacksad - T01 - Quelque part.cbz"), []byte("zip-data"), 0o640))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Blacksad - HS1.cbr"), []byte("rar-data"), 0o640))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:      "BDs tous publics",
		Path:      rootDir,
		MediaType: "bd",
	})
	require.NoError(t, err)

	stub := &stubProvider{
		details: &metadata.SeriesDetails{
			Provider:    "bedetheque",
			ExternalID:  "2753",
			ExternalURL: "https://www.bedetheque.com/serie-2753-BD-Blacksad.html",
			Title:       "Blacksad",
			Publisher:   "Dargaud",
			Status:      "continuing",
			StartYear:   2000,
			MediaType:   "bd",
			Issues: []metadata.IssueMetadata{
				{ExternalID: "1001", Number: "1", SortOrder: 1, IssueType: "volume", Title: "Quelque part entre les ombres"},
				{ExternalID: "1002", Number: "2", SortOrder: 2, IssueType: "volume", Title: "Arctic-Nation"},
				{ExternalID: "1003", Number: "HS1", SortOrder: 1, IssueType: "special", Title: "L'Histoire des aquarelles"},
			},
		},
	}

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(stub)
	libSvc := library.NewService(db, metaMgr)

	// AddSeries fetches metadata, creates issues, and scans existing files on disk.
	detail, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID:    rf.ID,
		FolderName:      "Blacksad",
		Provider:        "bedetheque",
		ExternalID:      "2753",
		MonitorStrategy: "all",
	})
	require.NoError(t, err)
	assert.Equal(t, "Blacksad", detail.Title)
	assert.Equal(t, "bedetheque", detail.PrimaryMetadataProvider)
	assert.Equal(t, 3, detail.TotalCount)
	assert.Equal(t, 2, detail.HaveCount) // T01 + HS1 matched on disk!

	// Verify T01 has attached BookFile and T02 is still wanted.
	assert.Equal(t, "downloaded", detail.Issues[0].Status)
	require.NotNil(t, detail.Issues[0].File)
	assert.Equal(t, "cbz", detail.Issues[0].File.Format)
	assert.Equal(t, "wanted", detail.Issues[1].Status)

	// Toggle issue monitoring on T02 -> unmonitored.
	toggled, err := libSvc.SetIssueMonitored(ctx, detail.Issues[1].ID, false)
	require.NoError(t, err)
	assert.False(t, toggled.Monitored)
	assert.Equal(t, "unmonitored", toggled.Status)

	// Simulate a new volume released upstream and RefreshSeries.
	// Note: T02 was unmonitored above, so monitored-or-downloaded total is 3 (T01, HS1, T03).
	stub.details.Issues = append(stub.details.Issues, metadata.IssueMetadata{
		ExternalID: "1004", Number: "3", SortOrder: 3, IssueType: "volume", Title: "Âme Rouge",
	})
	refreshed, err := libSvc.RefreshSeries(ctx, detail.ID)
	require.NoError(t, err)
	assert.Len(t, refreshed.Issues, 4)
	assert.Equal(t, 3, refreshed.TotalCount)
	assert.Equal(t, 2, refreshed.HaveCount) // Existing matched files preserved!

	// ListSeries returns summary counts (monitored or downloaded only).
	list, err := libSvc.ListSeries(ctx, library.ListFilter{RootFolderID: rf.ID})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, 2, list[0].HaveCount)
	assert.Equal(t, 3, list[0].TotalCount)
}
