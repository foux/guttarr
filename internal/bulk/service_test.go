package bulk_test

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/bulk"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/jobs"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubBulkProvider struct {
	id         string
	issueCalls atomic.Int32
	delay      time.Duration
}

func (p *stubBulkProvider) ID() string          { return p.id }
func (p *stubBulkProvider) DisplayName() string { return "Stub " + p.id }
func (p *stubBulkProvider) TestConnection(context.Context, metadata.ProviderConfig) (*metadata.TestResult, error) {
	return &metadata.TestResult{OK: true}, nil
}
func (p *stubBulkProvider) SearchSeries(context.Context, metadata.ProviderConfig, string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (p *stubBulkProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, extID string) (*metadata.SeriesDetails, error) {
	return &metadata.SeriesDetails{
		Provider:    p.id,
		ExternalID:  extID,
		Title:       "Thorgal",
		Publisher:   "Le Lombard",
		StartYear:   1980,
		Status:      "continuing",
		MediaType:   "bd",
		LanguageISO: "fr",
		Issues: []metadata.IssueMetadata{
			{ExternalID: "101", Number: "1", SortOrder: 1, IssueType: "volume", Title: "La Magicienne trahie", ReleaseDate: "1980-01-01"},
			{ExternalID: "102", Number: "2", SortOrder: 2, IssueType: "volume", Title: "L'Île des mers gelées", ReleaseDate: "1980-10-01"},
			{ExternalID: "103", Number: "HS1", SortOrder: 1, IssueType: "special", Title: "Hors-Série", ReleaseDate: "2000-01-01"},
		},
	}, nil
}
func (p *stubBulkProvider) GetIssue(ctx context.Context, _ metadata.ProviderConfig, extID string) (*metadata.IssueMetadata, error) {
	if p.delay > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(p.delay):
		}
	}
	p.issueCalls.Add(1)
	return &metadata.IssueMetadata{
		ExternalID: extID,
		Summary:    "Enriched summary for " + extID,
		Writers:    "Jean Van Hamme",
		Artists:    "Grzegorz Rosinski",
	}, nil
}

func createMinimalCBZ(t *testing.T, path string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	f, err := os.Create(path)
	require.NoError(t, err)
	zw := zip.NewWriter(f)
	w, err := zw.Create("page01.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte("fake-jpeg"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, f.Close())
}

func waitJobDone(t *testing.T, tracker *jobs.Tracker, jobID string) jobs.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if j, ok := tracker.Get(jobID); ok && j.Status != "running" {
			return j
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for job %s", jobID)
	return jobs.Job{}
}

func TestBulkPreviewRunSyncComicInfoRenameAndEnrich(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "test.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.SetRateLimiter(nil)
	stub := &stubBulkProvider{id: "bedetheque"}
	metaMgr.Register(stub)

	tracker := jobs.NewTracker()
	rfSvc := rootfolder.NewService(db)
	libSvc := library.NewService(db, metaMgr)
	fileSvc := files.NewService(db, tracker)
	bulkSvc := bulk.NewService(db, libSvc, fileSvc, metaMgr, tracker)

	rootDir := filepath.Join(tmp, "BDs")
	require.NoError(t, os.MkdirAll(rootDir, 0o755))
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                    "BDs",
		Path:                    rootDir,
		MediaType:               "bd",
		DefaultMetadataProvider: "bedetheque",
	})
	require.NoError(t, err)

	// Create series folder with an old name and two CBZ files (tome 1 & tome 2).
	seriesDir := filepath.Join(rootDir, "Thorgal_OLD")
	createMinimalCBZ(t, filepath.Join(seriesDir, "Thorgal T01.cbz"))
	createMinimalCBZ(t, filepath.Join(seriesDir, "Thorgal T02.cbz"))

	sr, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		FolderName:   "Thorgal_OLD",
		Provider:     "bedetheque",
		ExternalID:   "777",
	})
	require.NoError(t, err)
	require.Len(t, sr.Issues, 3)

	// 1. LibraryStatus should flag 2 unenriched, 2 outdated ComicInfo, and 3 renames (1 folder + 2 files).
	statuses, err := bulkSvc.LibraryStatus(ctx)
	require.NoError(t, err)
	require.Len(t, statuses, 1)
	assert.Equal(t, 2, statuses[0].UnenrichedCount)
	assert.Equal(t, 2, statuses[0].OutdatedComicInfoCount)
	assert.True(t, statuses[0].FolderNeedsRename)
	assert.Equal(t, 3, statuses[0].NeedsRenameCount)

	// 2. Preview RefreshBooks with OnlyDownloaded=true should target 2 downloaded books and exclude HS1 (no file) from scope.
	prevBooks, err := bulkSvc.Preview(ctx, bulk.PreviewRequest{
		Action:    bulk.ActionRefreshBooks,
		SeriesIDs: []string{sr.ID},
		Options: bulk.Options{
			OnlyDownloaded:     true,
			SkipMode:           "never",
			SyncComicInfoAfter: true,
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 2, prevBooks.TotalEligible)
	assert.Equal(t, 0, prevBooks.TotalSkipped)
	require.Len(t, prevBooks.ProviderLoad, 1)
	assert.Equal(t, 2, prevBooks.ProviderLoad[0].Requests)

	// Exclude the second book via ExcludedKeys and run -> only 1 book enriched + its ComicInfo synced!
	excludeKey := prevBooks.Groups[0].Items[1].Key
	runBooks, err := bulkSvc.Run(ctx, bulk.RunRequest{
		Action:       bulk.ActionRefreshBooks,
		SeriesIDs:    []string{sr.ID},
		ExcludedKeys: []string{excludeKey},
		Options: bulk.Options{
			OnlyDownloaded:     true,
			SkipMode:           "never",
			SyncComicInfoAfter: true,
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, runBooks.Total)
	j1 := waitJobDone(t, tracker, runBooks.JobID)
	assert.Equal(t, "completed", j1.Status)
	assert.Equal(t, 1, j1.Processed)
	assert.Equal(t, int32(1), stub.issueCalls.Load())

	// Second preview with skip_mode=never should now auto-skip the enriched book!
	prevBooks2, err := bulkSvc.Preview(ctx, bulk.PreviewRequest{
		Action:    bulk.ActionRefreshBooks,
		SeriesIDs: []string{sr.ID},
		Options:   bulk.Options{OnlyDownloaded: true, SkipMode: "never"},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, prevBooks2.TotalEligible)
	assert.Equal(t, 1, prevBooks2.TotalSkipped)

	// 3. Bulk Sync ComicInfo should skip tome 1 (already synced by RefreshBooks) and only sync tome 2!
	prevCI, err := bulkSvc.Preview(ctx, bulk.PreviewRequest{
		Action:    bulk.ActionSyncComicInfo,
		SeriesIDs: []string{sr.ID},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, prevCI.TotalEligible)
	assert.Equal(t, 1, prevCI.TotalSkipped)

	runCI, err := bulkSvc.Run(ctx, bulk.RunRequest{
		Action:    bulk.ActionSyncComicInfo,
		SeriesIDs: []string{sr.ID},
	})
	require.NoError(t, err)
	j2 := waitJobDone(t, tracker, runCI.JobID)
	assert.Equal(t, "completed", j2.Status)
	assert.Equal(t, 1, j2.Processed)
	assert.Equal(t, 1, j2.Skipped)

	// 4. Bulk Rename (both series folder AND files)!
	prevRen, err := bulkSvc.Preview(ctx, bulk.PreviewRequest{
		Action:    bulk.ActionRename,
		SeriesIDs: []string{sr.ID},
	})
	require.NoError(t, err)
	assert.Equal(t, 3, prevRen.TotalEligible) // 1 folder + 2 files

	runRen, err := bulkSvc.Run(ctx, bulk.RunRequest{
		Action:    bulk.ActionRename,
		SeriesIDs: []string{sr.ID},
	})
	require.NoError(t, err)
	j3 := waitJobDone(t, tracker, runRen.JobID)
	assert.Equal(t, "completed", j3.Status)
	assert.Equal(t, 3, j3.Processed)

	// Verify folder and files were actually renamed on disk and in DB!
	updated, err := libSvc.GetSeries(ctx, sr.ID)
	require.NoError(t, err)
	assert.Equal(t, "Thorgal (1980)", updated.FolderName)
	_, err = os.Stat(filepath.Join(rootDir, "Thorgal (1980)", "Thorgal - T01 - La Magicienne trahie.cbz"))
	assert.NoError(t, err)
}

func TestBulkSingleJobLockAndCancellation(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "test.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.SetRateLimiter(nil)
	stub := &stubBulkProvider{id: "bedetheque", delay: 150 * time.Millisecond}
	metaMgr.Register(stub)

	tracker := jobs.NewTracker()
	rfSvc := rootfolder.NewService(db)
	libSvc := library.NewService(db, metaMgr)
	fileSvc := files.NewService(db, tracker)
	bulkSvc := bulk.NewService(db, libSvc, fileSvc, metaMgr, tracker)

	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                    "BDs",
		Path:                    filepath.Join(tmp, "BDs"),
		MediaType:               "bd",
		DefaultMetadataProvider: "bedetheque",
	})
	require.NoError(t, err)

	sr, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		Provider:     "bedetheque",
		ExternalID:   "888",
	})
	require.NoError(t, err)

	// Start slow bulk RefreshBooks job.
	run1, err := bulkSvc.Run(ctx, bulk.RunRequest{
		Action:    bulk.ActionRefreshBooks,
		SeriesIDs: []string{sr.ID},
		Options:   bulk.Options{OnlyDownloaded: false, SkipMode: "force"},
	})
	require.NoError(t, err)

	// Second concurrent bulk job must be rejected with ErrBulkJobRunning!
	_, err = bulkSvc.Run(ctx, bulk.RunRequest{
		Action:    bulk.ActionRefreshSeries,
		SeriesIDs: []string{sr.ID},
	})
	assert.ErrorIs(t, err, bulk.ErrBulkJobRunning)

	// Cancel running job via tracker.
	require.True(t, tracker.Cancel(run1.JobID))
	finalJob := waitJobDone(t, tracker, run1.JobID)
	assert.Equal(t, "cancelled", finalJob.Status)
	assert.Empty(t, bulkSvc.ActiveJobID())
}
