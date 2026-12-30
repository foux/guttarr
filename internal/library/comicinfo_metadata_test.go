package library_test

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

type stubComicVineDetailProvider struct{}

func (stubComicVineDetailProvider) ID() string          { return "comicvine" }
func (stubComicVineDetailProvider) DisplayName() string { return "Comic Vine" }
func (stubComicVineDetailProvider) SearchSeries(_ context.Context, _ metadata.ProviderConfig, _ string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (stubComicVineDetailProvider) TestConnection(_ context.Context, _ metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true}, nil
}
func (stubComicVineDetailProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, id string) (*metadata.SeriesDetails, error) {
	return &metadata.SeriesDetails{
		Provider:    "comicvine",
		ExternalID:  id,
		ExternalURL: "https://comicvine.gamespot.com/saga/4050-" + id + "/",
		Title:       "Saga",
		Publisher:   "Image Comics",
		Status:      "continuing",
		StartYear:   2012,
		Synopsis:    "An epic space opera.",
		MediaType:   "comic",
		LanguageISO: "en",
		Tags:        "Space Opera",
		Issues: []metadata.IssueMetadata{
			{
				ExternalID:  "324191",
				ExternalURL: "https://comicvine.gamespot.com/saga-1/4000-324191/",
				Number:      "1",
				SortOrder:   1,
				IssueType:   "issue",
				Title:       "Chapter One",
				Summary:     "Short summary.",
				ReleaseDate: "2012-03-14",
			},
		},
	}, nil
}
func (stubComicVineDetailProvider) GetIssue(_ context.Context, _ metadata.ProviderConfig, extID string) (*metadata.IssueMetadata, error) {
	return &metadata.IssueMetadata{
		ExternalID:   extID,
		ExternalURL:  "https://comicvine.gamespot.com/saga-1/4000-" + extID + "/",
		Number:       "1",
		Title:        "Chapter One",
		Summary:      "Detailed issue summary from GetIssue.",
		Writers:      "Brian K. Vaughan",
		Artists:      "Fiona Staples",
		Inkers:       "Fiona Staples",
		Colorists:    "Fiona Staples",
		Letterers:    "Fonografiks",
		CoverArtists: "Fiona Staples",
		Editors:      "Eric Stephenson",
		Characters:   "Alana, Marko, Hazel",
		Teams:        "Landfall Coalition",
		Locations:    "Cleave",
		StoryArc:     "Saga Book One",
		Tags:         "First Issue",
	}, nil
}

func TestRefreshIssueAndLanguageOverridePreservedAcrossSeriesRefresh(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "lib-v21.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:      "Comics",
		Path:      t.TempDir(),
		MediaType: "comic",
	})
	require.NoError(t, err)

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.SetRateLimiter(nil)
	metaMgr.Register(stubComicVineDetailProvider{})
	_, err = metaMgr.UpdateConfig(ctx, "comicvine", metadata.UpdateConfigInput{Enabled: true})
	require.NoError(t, err)
	libSvc := library.NewService(db, metaMgr)

	sr, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		Provider:     "comicvine",
		ExternalID:   "49154",
	})
	require.NoError(t, err)
	assert.Empty(t, sr.LanguageISO, "should inherit provider default language when matching")
	assert.Equal(t, "en", sr.EffectiveLanguageISO)
	assert.Equal(t, "Space Opera", sr.Tags)
	require.Len(t, sr.Issues, 1)
	assert.Equal(t, "https://comicvine.gamespot.com/saga-1/4000-324191/", sr.Issues[0].ExternalURL)

	// Override LanguageISO to "fr".
	fr := "fr"
	sr, err = libSvc.UpdateSeriesMonitoring(ctx, sr.ID, library.UpdateSeriesMonitoringInput{LanguageISO: &fr})
	require.NoError(t, err)
	assert.Equal(t, "fr", sr.LanguageISO)
	assert.Equal(t, "fr", sr.EffectiveLanguageISO)

	// Enrich single issue via IssueDetailProvider (Comic Vine /issue/4000-324191/).
	enriched, err := libSvc.RefreshIssue(ctx, sr.Issues[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "Detailed issue summary from GetIssue.", enriched.Summary)
	assert.Equal(t, "Brian K. Vaughan", enriched.Writers)
	assert.Equal(t, "Fiona Staples", enriched.Colorists)
	assert.Equal(t, "Fonografiks", enriched.Letterers)
	assert.Equal(t, "Eric Stephenson", enriched.Editors)
	assert.Equal(t, "Alana, Marko, Hazel", enriched.Characters)
	assert.Equal(t, "Landfall Coalition", enriched.Teams)
	assert.Equal(t, "Cleave", enriched.Locations)
	assert.Equal(t, "Saga Book One", enriched.StoryArc)
	assert.Equal(t, "First Issue", enriched.Tags)

	// Refreshing series should NOT wipe enriched per-issue credits or custom series language override.
	refreshed, err := libSvc.RefreshSeries(ctx, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, "fr", refreshed.LanguageISO)
	require.Len(t, refreshed.Issues, 1)
	assert.Equal(t, "Brian K. Vaughan", refreshed.Issues[0].Writers)
	assert.Equal(t, "Alana, Marko, Hazel", refreshed.Issues[0].Characters)
	assert.Equal(t, "Saga Book One", refreshed.Issues[0].StoryArc)
}

type stubBedethequeCreatorRefreshProvider struct{}

func (stubBedethequeCreatorRefreshProvider) ID() string          { return "bedetheque" }
func (stubBedethequeCreatorRefreshProvider) DisplayName() string { return "Bedetheque" }
func (stubBedethequeCreatorRefreshProvider) SearchSeries(_ context.Context, _ metadata.ProviderConfig, _ string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (stubBedethequeCreatorRefreshProvider) TestConnection(_ context.Context, _ metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true}, nil
}
func (stubBedethequeCreatorRefreshProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, id string) (*metadata.SeriesDetails, error) {
	return &metadata.SeriesDetails{
		Provider:    "bedetheque",
		ExternalID:  id,
		Title:       "Alix",
		Publisher:   "Lombard",
		Status:      "continuing",
		MediaType:   "bd",
		LanguageISO: "fr",
		Issues: []metadata.IssueMetadata{
			{
				ExternalID: "27141",
				Number:     "1",
				SortOrder:  1,
				IssueType:  "volume",
				Title:      "Alix l'intrépide",
				Writers:    "Jacques Martin",
				Artists:    "Jacques Martin",
				// Colorists and CoverArtists intentionally empty (e.g. <Quadrichromie> stripped).
			},
		},
	}, nil
}
func (stubBedethequeCreatorRefreshProvider) GetIssue(_ context.Context, _ metadata.ProviderConfig, extID string) (*metadata.IssueMetadata, error) {
	return &metadata.IssueMetadata{
		ExternalID: extID,
		Writers:    "Jacques Martin",
		Artists:    "Jacques Martin",
	}, nil
}

func TestRefreshClearsStaleCreatorRolesWhenProviderSuppliesCreators(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "lib-creators.db"))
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
	metaMgr.Register(stubBedethequeCreatorRefreshProvider{})
	libSvc := library.NewService(db, metaMgr)

	sr, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		Provider:     "bedetheque",
		ExternalID:   "186",
	})
	require.NoError(t, err)
	require.Len(t, sr.Issues, 1)

	// Simulate legacy stale/polluted creator roles from an older scrape before the fix.
	_, err = db.ExecContext(ctx, `
		UPDATE issues
		SET writers = 'Martin, Jacques',
		    artists = 'Martin, Jacques',
		    colorists = 'Martin, Jacques',
		    cover_artists = 'Jailloux, Marc'
		WHERE id = ?`, sr.Issues[0].ID)
	require.NoError(t, err)

	refreshed, err := libSvc.RefreshSeries(ctx, sr.ID)
	require.NoError(t, err)
	require.Len(t, refreshed.Issues, 1)
	assert.Equal(t, "Jacques Martin", refreshed.Issues[0].Writers)
	assert.Equal(t, "Jacques Martin", refreshed.Issues[0].Artists)
	assert.Empty(t, refreshed.Issues[0].Colorists, "stale colorists must be cleared when series refresh returns authoritative creators")
	assert.Empty(t, refreshed.Issues[0].CoverArtists, "stale cover_artists must be cleared when series refresh returns authoritative creators")

	// Also verify RefreshIssue clears stale creator roles.
	_, err = db.ExecContext(ctx, `UPDATE issues SET colorists = 'Martin, Jacques', cover_artists = 'Jailloux, Marc' WHERE id = ?`, sr.Issues[0].ID)
	require.NoError(t, err)

	enriched, err := libSvc.RefreshIssue(ctx, sr.Issues[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "Jacques Martin", enriched.Writers)
	assert.Empty(t, enriched.Colorists, "stale colorists must be cleared on RefreshIssue")
	assert.Empty(t, enriched.CoverArtists, "stale cover_artists must be cleared on RefreshIssue")
}
