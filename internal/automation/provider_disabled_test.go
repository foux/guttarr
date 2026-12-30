package automation

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubDisabledTestProvider struct{}

func (stubDisabledTestProvider) ID() string          { return "bedetheque" }
func (stubDisabledTestProvider) DisplayName() string { return "Bedetheque" }
func (stubDisabledTestProvider) AuthType() string    { return metadata.AuthTypeNone }
func (stubDisabledTestProvider) SearchSeries(_ context.Context, _ metadata.ProviderConfig, _ string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (stubDisabledTestProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, extID string) (*metadata.SeriesDetails, error) {
	return &metadata.SeriesDetails{
		Provider:   "bedetheque",
		ExternalID: extID,
		Title:      "Blacksad",
		MediaType:  "bd",
		Issues: []metadata.IssueMetadata{
			{ExternalID: "1", Number: "1", SortOrder: 1, IssueType: "volume", Title: "Quelque part entre les ombres", ReleaseDate: "2000-11-01"},
		},
	}, nil
}
func (stubDisabledTestProvider) TestConnection(_ context.Context, _ metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true}, nil
}

func TestRunRefreshMetadataSkipsDisabledProvider(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "auto-disabled.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:      "BDs",
		Path:      t.TempDir(),
		MediaType: "bd",
	})
	require.NoError(t, err)

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.SetRateLimiter(nil)
	metaMgr.Register(stubDisabledTestProvider{})

	libSvc := library.NewService(db, metaMgr)
	_, err = libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		Provider:     "bedetheque",
		ExternalID:   "100",
	})
	require.NoError(t, err)

	// Disable the provider after the series was added.
	_, err = metaMgr.UpdateConfig(ctx, "bedetheque", metadata.UpdateConfigInput{Enabled: false})
	require.NoError(t, err)

	autoSvc := NewService(db, libSvc, nil, nil, nil, nil)
	msg, err := autoSvc.runRefreshMetadata(ctx)
	require.NoError(t, err)
	assert.Contains(t, msg, "0 series refreshed")
	assert.Contains(t, msg, "1 skipped (provider disabled)")
}
