package library_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func boolPtr(v bool) *bool { return &v }

func issueByNumber(t *testing.T, issues []library.Issue, num string) library.Issue {
	t.Helper()
	for _, iss := range issues {
		if iss.Number == num {
			return iss
		}
	}
	t.Fatalf("issue %q not found", num)
	return library.Issue{}
}

func TestMonitoringPolicyInheritanceAndRefresh(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "mon.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	rfSvc := rootfolder.NewService(db)
	// Root folder defaults to main_only (specials=false, omnibuses=false).
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                 "BD Franco-Belge",
		Path:                 rootDir,
		MediaType:            "bd",
		DefaultMonitorPolicy: "main_only",
	})
	require.NoError(t, err)

	stub := &stubProvider{
		details: &metadata.SeriesDetails{
			Provider:   "bedetheque",
			ExternalID: "12",
			Title:      "Thorgal",
			Publisher:  "Le Lombard",
			Status:     "continuing",
			StartYear:  1980,
			MediaType:  "bd",
			Issues: []metadata.IssueMetadata{
				{ExternalID: "1", Number: "1", SortOrder: 1, IssueType: "volume", Title: "La Magicienne trahie", ReleaseDate: "1980-01-01"},
				{ExternalID: "2", Number: "2", SortOrder: 2, IssueType: "volume", Title: "L'Île des mers gelées", ReleaseDate: "1980-10-01"},
				{ExternalID: "3", Number: "HS1", SortOrder: 1, IssueType: "special", Title: "Aux origines", ReleaseDate: "2012-11-01"},
				{ExternalID: "4", Number: "INT1", SortOrder: 1, IssueType: "omnibus", Title: "Intégrale 1", ReleaseDate: "2003-06-01"},
			},
		},
	}

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(stub)
	libSvc := library.NewService(db, metaMgr)

	// AddSeries without specifying policy -> inherits from Root Folder (main_only).
	detail, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		FolderName:   "Thorgal",
		Provider:     "bedetheque",
		ExternalID:   "12",
	})
	require.NoError(t, err)
	assert.True(t, detail.MonitorPolicyInherited)
	assert.Equal(t, "main_only", detail.MonitorPolicy)
	assert.False(t, detail.MonitorSpecials)
	assert.False(t, detail.MonitorOmnibuses)
	assert.True(t, detail.Monitored)
	assert.Equal(t, 2, detail.TotalCount)

	assert.True(t, issueByNumber(t, detail.Issues, "1").Monitored)
	assert.Equal(t, "wanted", issueByNumber(t, detail.Issues, "1").Status)
	assert.True(t, issueByNumber(t, detail.Issues, "2").Monitored)
	assert.False(t, issueByNumber(t, detail.Issues, "HS1").Monitored)
	assert.Equal(t, "unmonitored", issueByNumber(t, detail.Issues, "HS1").Status)
	assert.False(t, issueByNumber(t, detail.Issues, "INT1").Monitored)
	assert.Equal(t, "unmonitored", issueByNumber(t, detail.Issues, "INT1").Status)

	// RefreshSeries with new volume + new special + new omnibus: only volume is monitored!
	stub.details.Issues = append(stub.details.Issues,
		metadata.IssueMetadata{ExternalID: "5", Number: "3", SortOrder: 3, IssueType: "volume", Title: "Les Trois Vieillards"},
		metadata.IssueMetadata{ExternalID: "6", Number: "HS2", SortOrder: 2, IssueType: "special", Title: "Artbook"},
		metadata.IssueMetadata{ExternalID: "7", Number: "INT2", SortOrder: 2, IssueType: "omnibus", Title: "Intégrale 2"},
	)
	refreshed, err := libSvc.RefreshSeries(ctx, detail.ID)
	require.NoError(t, err)
	assert.True(t, issueByNumber(t, refreshed.Issues, "3").Monitored)
	assert.False(t, issueByNumber(t, refreshed.Issues, "HS2").Monitored)
	assert.False(t, issueByNumber(t, refreshed.Issues, "INT2").Monitored)

	// Update Root Folder to enable Specials (HS): inherited series picks it up dynamically on next refresh!
	_, err = rfSvc.Update(ctx, rf.ID, rootfolder.UpdateInput{
		Name:                    rf.Name,
		Path:                    rf.Path,
		MediaType:               rf.MediaType,
		DefaultMonitorPolicy:    "main_only",
		DefaultMonitorSpecials:  boolPtr(true),
		DefaultMonitorOmnibuses: boolPtr(false),
	})
	require.NoError(t, err)

	stub.details.Issues = append(stub.details.Issues,
		metadata.IssueMetadata{ExternalID: "8", Number: "HS3", SortOrder: 3, IssueType: "special", Title: "Special 3"},
		metadata.IssueMetadata{ExternalID: "9", Number: "INT3", SortOrder: 3, IssueType: "omnibus", Title: "Intégrale 3"},
	)
	refreshed2, err := libSvc.RefreshSeries(ctx, detail.ID)
	require.NoError(t, err)
	assert.True(t, refreshed2.MonitorPolicyInherited)
	assert.True(t, refreshed2.MonitorSpecials)
	assert.False(t, refreshed2.MonitorOmnibuses)
	assert.True(t, issueByNumber(t, refreshed2.Issues, "HS3").Monitored)
	assert.False(t, issueByNumber(t, refreshed2.Issues, "INT3").Monitored)
}

func TestMonitoringPolicyFutureAndSeriesOverrideApplyExisting(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "future.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	seriesDir := filepath.Join(rootDir, "Blacksad")
	require.NoError(t, os.MkdirAll(seriesDir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Blacksad - T01.cbz"), []byte("cbz"), 0o640))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                 "BDs",
		Path:                 rootDir,
		MediaType:            "bd",
		DefaultMonitorPolicy: "all",
	})
	require.NoError(t, err)

	pastDate := time.Now().UTC().AddDate(-1, 0, 0).Format("2006-01-02")
	futureDate := time.Now().UTC().AddDate(0, 3, 0).Format("2006-01-02")
	futureMonth := time.Now().UTC().AddDate(0, 6, 0).Format("2006-01")

	stub := &stubProvider{
		details: &metadata.SeriesDetails{
			Provider:   "bedetheque",
			ExternalID: "2753",
			Title:      "Blacksad",
			MediaType:  "bd",
			Issues: []metadata.IssueMetadata{
				{ExternalID: "1", Number: "1", SortOrder: 1, IssueType: "volume", Title: "Past Downloaded", ReleaseDate: pastDate},
				{ExternalID: "2", Number: "2", SortOrder: 2, IssueType: "volume", Title: "Past Missing", ReleaseDate: pastDate},
				{ExternalID: "3", Number: "8", SortOrder: 8, IssueType: "volume", Title: "Future Volume", ReleaseDate: futureDate},
				{ExternalID: "4", Number: "HS1", SortOrder: 1, IssueType: "special", Title: "Future Special", ReleaseDate: futureMonth},
				{ExternalID: "5", Number: "INT1", SortOrder: 1, IssueType: "omnibus", Title: "Future Omnibus", ReleaseDate: futureDate},
			},
		},
	}

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(stub)
	libSvc := library.NewService(db, metaMgr)

	// Override Root Folder ("all") with "future" + specials=true, omnibuses=false.
	detail, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID:     rf.ID,
		FolderName:       "Blacksad",
		Provider:         "bedetheque",
		ExternalID:       "2753",
		MonitorPolicy:    "future",
		MonitorSpecials:  boolPtr(true),
		MonitorOmnibuses: boolPtr(false),
	})
	require.NoError(t, err)
	assert.False(t, detail.MonitorPolicyInherited)
	assert.Equal(t, "future", detail.MonitorPolicy)
	assert.True(t, detail.MonitorSpecials)
	assert.False(t, detail.MonitorOmnibuses)

	// T01 is downloaded (matched on disk), T02 is past -> unmonitored, T08 future -> wanted,
	// HS1 future & specials=true -> wanted, INT1 future & omnibuses=false -> unmonitored.
	assert.Equal(t, "downloaded", issueByNumber(t, detail.Issues, "1").Status)
	assert.False(t, issueByNumber(t, detail.Issues, "2").Monitored)
	assert.True(t, issueByNumber(t, detail.Issues, "8").Monitored)
	assert.True(t, issueByNumber(t, detail.Issues, "HS1").Monitored)
	assert.False(t, issueByNumber(t, detail.Issues, "INT1").Monitored)

	// RefreshSeries with a backfilled old issue + a new future issue:
	stub.details.Issues = append(stub.details.Issues,
		metadata.IssueMetadata{ExternalID: "6", Number: "3", SortOrder: 3, IssueType: "volume", Title: "Backfilled Old", ReleaseDate: "2005-01-01"},
		metadata.IssueMetadata{ExternalID: "7", Number: "9", SortOrder: 9, IssueType: "volume", Title: "Newly Announced", ReleaseDate: time.Now().UTC().AddDate(1, 0, 0).Format("2006-01-02")},
	)
	refreshed, err := libSvc.RefreshSeries(ctx, detail.ID)
	require.NoError(t, err)
	assert.False(t, issueByNumber(t, refreshed.Issues, "3").Monitored)
	assert.True(t, issueByNumber(t, refreshed.Issues, "9").Monitored)

	// UpdateSeriesMonitoring to "main_only" (specials=false, omnibuses=false) with ApplyToExisting=true:
	// Downloaded T01 stays downloaded, missing volumes become wanted, HS1 becomes unmonitored!
	updated, err := libSvc.UpdateSeriesMonitoring(ctx, detail.ID, library.UpdateSeriesMonitoringInput{
		MonitorPolicy:    "main_only",
		MonitorSpecials:  boolPtr(false),
		MonitorOmnibuses: boolPtr(false),
		ApplyToExisting:  true,
	})
	require.NoError(t, err)
	assert.False(t, updated.MonitorPolicyInherited)
	assert.Equal(t, "main_only", updated.MonitorPolicy)
	assert.Equal(t, "downloaded", issueByNumber(t, updated.Issues, "1").Status)
	assert.True(t, issueByNumber(t, updated.Issues, "2").Monitored)
	assert.Equal(t, "wanted", issueByNumber(t, updated.Issues, "2").Status)
	assert.False(t, issueByNumber(t, updated.Issues, "HS1").Monitored)
	assert.Equal(t, "unmonitored", issueByNumber(t, updated.Issues, "HS1").Status)
	assert.False(t, issueByNumber(t, updated.Issues, "INT1").Monitored)

	// Reset back to Inherit from Root Folder ("all") with ApplyToExisting=true:
	inherited, err := libSvc.UpdateSeriesMonitoring(ctx, detail.ID, library.UpdateSeriesMonitoringInput{
		Inherit:         boolPtr(true),
		ApplyToExisting: true,
	})
	require.NoError(t, err)
	assert.True(t, inherited.MonitorPolicyInherited)
	assert.Equal(t, "all", inherited.MonitorPolicy)
	assert.True(t, inherited.MonitorSpecials)
	assert.True(t, inherited.MonitorOmnibuses)
	assert.True(t, issueByNumber(t, inherited.Issues, "HS1").Monitored)
	assert.True(t, issueByNumber(t, inherited.Issues, "INT1").Monitored)
	assert.Equal(t, "downloaded", issueByNumber(t, inherited.Issues, "1").Status)
}

func TestUnmonitorClearsDownloadingStatus(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "unmon-dl.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	seriesDir := filepath.Join(rootDir, "Nevada")
	require.NoError(t, os.MkdirAll(seriesDir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(seriesDir, "Nevada - T01.cbz"), []byte("cbz"), 0o640))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                 "BDs",
		Path:                 rootDir,
		MediaType:            "bd",
		DefaultMonitorPolicy: "all",
	})
	require.NoError(t, err)

	stub := &stubProvider{
		details: &metadata.SeriesDetails{
			Provider:   "bedetheque",
			ExternalID: "999",
			Title:      "Nevada",
			MediaType:  "bd",
			Issues: []metadata.IssueMetadata{
				{ExternalID: "1", Number: "1", SortOrder: 1, IssueType: "volume", Title: "Tome 1"},
				{ExternalID: "2", Number: "2", SortOrder: 2, IssueType: "volume", Title: "Tome 2"},
				{ExternalID: "3", Number: "3", SortOrder: 3, IssueType: "volume", Title: "Tome 3"},
				{ExternalID: "4", Number: "4", SortOrder: 4, IssueType: "volume", Title: "Tome 4"},
				{ExternalID: "5", Number: "INT", SortOrder: 5, IssueType: "omnibus", Title: "Intégrale"},
			},
		},
	}

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(stub)
	libSvc := library.NewService(db, metaMgr)

	detail, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		FolderName:   "Nevada",
		Provider:     "bedetheque",
		ExternalID:   "999",
	})
	require.NoError(t, err)

	iss1 := issueByNumber(t, detail.Issues, "1")
	iss2 := issueByNumber(t, detail.Issues, "2")
	iss3 := issueByNumber(t, detail.Issues, "3")
	iss4 := issueByNumber(t, detail.Issues, "4")
	issINT := issueByNumber(t, detail.Issues, "INT")
	require.Equal(t, "downloaded", iss1.Status)

	// Mark T2, T3, T4, and INT as downloading.
	_, err = db.ExecContext(ctx, "UPDATE issues SET status = 'downloading' WHERE id IN (?, ?, ?, ?)",
		iss2.ID, iss3.ID, iss4.ID, issINT.ID)
	require.NoError(t, err)

	// 1. Single SetIssueMonitored(true) keeps downloading status intact.
	kept, err := libSvc.SetIssueMonitored(ctx, iss2.ID, true)
	require.NoError(t, err)
	assert.True(t, kept.Monitored)
	assert.Equal(t, "downloading", kept.Status)

	// 2. Single SetIssueMonitored(false) clears downloading -> unmonitored, while downloaded stays downloaded.
	cleared, err := libSvc.SetIssueMonitored(ctx, iss2.ID, false)
	require.NoError(t, err)
	assert.False(t, cleared.Monitored)
	assert.Equal(t, "unmonitored", cleared.Status)

	dlUnmon, err := libSvc.SetIssueMonitored(ctx, iss1.ID, false)
	require.NoError(t, err)
	assert.False(t, dlUnmon.Monitored)
	assert.Equal(t, "downloaded", dlUnmon.Status)

	// 3. BulkSetIssuesMonitored(false) clears downloading -> unmonitored (and preserves downloaded).
	n, err := libSvc.BulkSetIssuesMonitored(ctx, []string{iss1.ID, iss3.ID}, false)
	require.NoError(t, err)
	assert.Equal(t, 2, n)
	afterBulk, err := libSvc.GetSeries(ctx, detail.ID)
	require.NoError(t, err)
	assert.Equal(t, "downloaded", issueByNumber(t, afterBulk.Issues, "1").Status)
	assert.Equal(t, "unmonitored", issueByNumber(t, afterBulk.Issues, "3").Status)
	assert.False(t, issueByNumber(t, afterBulk.Issues, "3").Monitored)

	// 4. UpdateSeriesMonitoring with ApplyToExisting=true: main_only (omnibuses=false) clears INT downloading -> unmonitored,
	//    while keeping T4 (still monitored under main_only) as downloading.
	updated, err := libSvc.UpdateSeriesMonitoring(ctx, detail.ID, library.UpdateSeriesMonitoringInput{
		MonitorPolicy:    "main_only",
		MonitorSpecials:  boolPtr(false),
		MonitorOmnibuses: boolPtr(false),
		ApplyToExisting:  true,
	})
	require.NoError(t, err)
	assert.Equal(t, "unmonitored", issueByNumber(t, updated.Issues, "INT").Status)
	assert.False(t, issueByNumber(t, updated.Issues, "INT").Monitored)
	assert.Equal(t, "downloading", issueByNumber(t, updated.Issues, "4").Status)
	assert.True(t, issueByNumber(t, updated.Issues, "4").Monitored)
	assert.Equal(t, "downloaded", issueByNumber(t, updated.Issues, "1").Status)
}

func TestFuturePolicyMonitorsNewlyDiscoveredDatelessVolumeOnRefresh(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "future-dateless.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                   "Mangas",
		Path:                   t.TempDir(),
		MediaType:              "manga",
		DefaultMonitorPolicy:   "future",
		DefaultMonitorSpecials: boolPtr(false),
	})
	require.NoError(t, err)

	stub := &stubProvider{
		details: &metadata.SeriesDetails{
			Provider:   "bedetheque",
			ExternalID: "md-1",
			Title:      "Dateless Manga",
			MediaType:  "manga",
			Status:     "continuing",
			Issues: []metadata.IssueMetadata{
				{ExternalID: "v1", Number: "1", SortOrder: 1, IssueType: "volume", ReleaseDate: ""},
				{ExternalID: "v2", Number: "2", SortOrder: 2, IssueType: "volume", ReleaseDate: ""},
			},
		},
	}

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.SetRateLimiter(nil)
	metaMgr.Register(stub)
	libSvc := library.NewService(db, metaMgr)

	// On AddSeries with policy=future, pre-existing dateless volumes are unmonitored.
	detail, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		Provider:     "bedetheque",
		ExternalID:   "md-1",
	})
	require.NoError(t, err)
	assert.False(t, issueByNumber(t, detail.Issues, "1").Monitored)
	assert.False(t, issueByNumber(t, detail.Issues, "2").Monitored)

	// On RefreshSeries, a brand-new dateless volume is automatically monitored ("wanted"),
	// while a brand-new dateless special stays unmonitored when MonitorSpecials=false.
	stub.details.Issues = append(stub.details.Issues,
		metadata.IssueMetadata{ExternalID: "v3", Number: "3", SortOrder: 3, IssueType: "volume", ReleaseDate: ""},
		metadata.IssueMetadata{ExternalID: "hs1", Number: "HS1", SortOrder: 4, IssueType: "special", ReleaseDate: ""},
	)
	refreshed, err := libSvc.RefreshSeries(ctx, detail.ID)
	require.NoError(t, err)
	assert.False(t, issueByNumber(t, refreshed.Issues, "1").Monitored)
	assert.True(t, issueByNumber(t, refreshed.Issues, "3").Monitored)
	assert.Equal(t, "wanted", issueByNumber(t, refreshed.Issues, "3").Status)
	assert.False(t, issueByNumber(t, refreshed.Issues, "HS1").Monitored)
	assert.Equal(t, "unmonitored", issueByNumber(t, refreshed.Issues, "HS1").Status)
}
