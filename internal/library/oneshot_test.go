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

type mutableStubProvider struct {
	id      string
	details *metadata.SeriesDetails
}

func (p *mutableStubProvider) ID() string          { return p.id }
func (p *mutableStubProvider) DisplayName() string { return p.id }
func (p *mutableStubProvider) SearchSeries(_ context.Context, _ metadata.ProviderConfig, _ string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (p *mutableStubProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, _ string) (*metadata.SeriesDetails, error) {
	return p.details, nil
}
func (p *mutableStubProvider) TestConnection(_ context.Context, _ metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true}, nil
}

func TestOneShotScanRefreshAndManualOverride(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "oneshot-lib.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	seriesDir := filepath.Join(rootDir, "Carbone & Silicium (2020)")
	require.NoError(t, os.MkdirAll(seriesDir, 0o750))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:      "BDs",
		Path:      rootDir,
		MediaType: "bd",
	})
	require.NoError(t, err)

	// Start with legacy state: provider initially returned volume #1 (pre-oneshot support).
	stub := &mutableStubProvider{
		id: "bedetheque",
		details: &metadata.SeriesDetails{
			Provider:   "bedetheque",
			ExternalID: "70690",
			Title:      "One shot : Carbone & Silicium",
			Status:     "continuing",
			StartYear:  2020,
			MediaType:  "bd",
			Issues: []metadata.IssueMetadata{
				{ExternalID: "400760", Number: "1", SortOrder: 1, IssueType: "volume", Title: "Carbone & Silicium"},
			},
		},
	}
	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(stub)
	libSvc := library.NewService(db, metaMgr)

	// Place a legacy numbered file so it matches initially.
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Carbone & Silicium - T01.cbz"), []byte("zip"), 0o644))

	sr, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID:    rf.ID,
		FolderName:      "Carbone & Silicium (2020)",
		Provider:        "bedetheque",
		ExternalID:      "70690",
		MonitorStrategy: "all",
	})
	require.NoError(t, err)
	assert.False(t, sr.IsOneShot)
	require.Len(t, sr.Issues, 1)
	origIssueID := sr.Issues[0].ID
	require.NotNil(t, sr.Issues[0].File)

	// Now provider returns cleaned title, ended status, and issue_type = oneshot.
	stub.details = &metadata.SeriesDetails{
		Provider:   "bedetheque",
		ExternalID: "70690",
		Title:      "Carbone & Silicium",
		Status:     "ended",
		StartYear:  2020,
		MediaType:  "bd",
		Issues: []metadata.IssueMetadata{
			{ExternalID: "400760", Number: "1", SortOrder: 1, IssueType: "oneshot", Title: "Carbone & Silicium"},
		},
	}

	refreshed, err := libSvc.RefreshSeries(ctx, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, "Carbone & Silicium", refreshed.Title)
	assert.Equal(t, "ended", refreshed.Status)
	assert.True(t, refreshed.IsOneShot)
	require.Len(t, refreshed.Issues, 1, "RefreshSeries must upgrade volume -> oneshot in-place without duplicating")
	assert.Equal(t, origIssueID, refreshed.Issues[0].ID)
	assert.Equal(t, "oneshot", refreshed.Issues[0].IssueType)
	require.NotNil(t, refreshed.Issues[0].File, "attached book_file must be preserved")

	// ListSeries also reports IsOneShot = true.
	listed, err := libSvc.ListSeries(ctx, library.ListFilter{})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.True(t, listed[0].IsOneShot)

	// Rename file on disk to numberless one-shot filename and rescan: scanner must match it!
	require.NoError(t, os.Remove(filepath.Join(seriesDir, "Carbone & Silicium - T01.cbz")))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Carbone & Silicium (2020).cbz"), []byte("zip"), 0o644))
	// Unmatched specials, omnibuses, and conflicting bare numbers must NOT hijack the oneshot slot.
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Carbone & Silicium - HS1.cbz"), []byte("zip"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Carbone & Silicium Intégrale 01 (2020).cbz"), []byte("zip"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Carbone & Silicium HS T01 (2020).cbz"), []byte("zip"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Carbone & Silicium 02 (2020).cbz"), []byte("zip"), 0o644))

	scanRes, err := libSvc.ScanSeries(ctx, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, 5, scanRes.FilesFound)
	assert.Equal(t, 1, scanRes.FilesMatched, "only the clean numberless main file should match the oneshot")

	afterScan, err := libSvc.GetSeries(ctx, sr.ID)
	require.NoError(t, err)
	require.NotNil(t, afterScan.Issues[0].File)
	assert.Equal(t, "Carbone & Silicium (2020).cbz", afterScan.Issues[0].File.RelativePath)

	// Series title containing a digit ("District 14") must still match its numberless one-shot file.
	d14Dir := filepath.Join(rootDir, "District 14 (2011)")
	require.NoError(t, os.MkdirAll(d14Dir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(d14Dir, "District 14 (2011).cbz"), []byte("zip"), 0o644))
	d14Stub := &mutableStubProvider{
		id: "bedetheque",
		details: &metadata.SeriesDetails{
			Provider:   "bedetheque",
			ExternalID: "141414",
			Title:      "District 14",
			Status:     "ended",
			StartYear:  2011,
			MediaType:  "bd",
			Issues: []metadata.IssueMetadata{
				{ExternalID: "99914", Number: "1", SortOrder: 1, IssueType: "oneshot", Title: "District 14"},
			},
		},
	}
	metaMgr.Register(d14Stub)
	d14, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID:    rf.ID,
		FolderName:      "District 14 (2011)",
		Provider:        "bedetheque",
		ExternalID:      "141414",
		MonitorStrategy: "all",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, d14.HaveCount, "digits inside the series title must not block one-shot matching")
	metaMgr.Register(stub)

	// Manual override preservation: if provider returns a single "issue" (e.g. Comic Vine),
	// RefreshSeries must keep the oneshot classification.
	stub.details.Issues[0].IssueType = "issue"
	keptOneShot, err := libSvc.RefreshSeries(ctx, sr.ID)
	require.NoError(t, err)
	require.Len(t, keptOneShot.Issues, 1)
	assert.Equal(t, "oneshot", keptOneShot.Issues[0].IssueType)

	// If a sequel arrives (>1 regular issue), RefreshSeries migrates the oneshot to volume/issue.
	stub.details.Issues = []metadata.IssueMetadata{
		{ExternalID: "400760", Number: "1", SortOrder: 1, IssueType: "volume", Title: "Carbone & Silicium"},
		{ExternalID: "400761", Number: "2", SortOrder: 2, IssueType: "volume", Title: "Suite"},
	}
	sequel, err := libSvc.RefreshSeries(ctx, sr.ID)
	require.NoError(t, err)
	assert.False(t, sequel.IsOneShot)
	require.Len(t, sequel.Issues, 2)
	assert.Equal(t, "volume", sequel.Issues[0].IssueType)
	assert.Equal(t, origIssueID, sequel.Issues[0].ID)

	// UpdateIssue allows toggling issue_type manually and rejects invalid values.
	oneShotStr := "oneshot"
	updatedIss, err := libSvc.UpdateIssue(ctx, origIssueID, library.UpdateIssueInput{IssueType: &oneShotStr})
	require.NoError(t, err)
	assert.Equal(t, "oneshot", updatedIss.IssueType)

	badType := "invalid"
	_, err = libSvc.UpdateIssue(ctx, origIssueID, library.UpdateIssueInput{IssueType: &badType})
	assert.ErrorIs(t, err, library.ErrValidation)

	// Manually retyping a regular issue to "special" must NOT cause RefreshSeries to duplicate it.
	specialType := "special"
	_, err = libSvc.UpdateIssue(ctx, origIssueID, library.UpdateIssueInput{IssueType: &specialType})
	require.NoError(t, err)
	afterRetypeRefresh, err := libSvc.RefreshSeries(ctx, sr.ID)
	require.NoError(t, err)
	require.Len(t, afterRetypeRefresh.Issues, 2, "RefreshSeries must update retyped issue via external_id instead of inserting a duplicate")
	foundRetyped := false
	for _, it := range afterRetypeRefresh.Issues {
		if it.ID == origIssueID {
			foundRetyped = true
			assert.Equal(t, "special", it.IssueType)
			assert.NotNil(t, it.File, "attached file must stay on the manually retyped issue")
		}
	}
	assert.True(t, foundRetyped)
}
