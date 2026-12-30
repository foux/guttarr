package library_test

import (
	"context"
	"errors"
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

type stubProvider struct {
	details *metadata.SeriesDetails
	err     error
}

func (p *stubProvider) ID() string          { return "bedetheque" }
func (p *stubProvider) DisplayName() string { return "Bedetheque" }
func (p *stubProvider) SearchSeries(_ context.Context, _ metadata.ProviderConfig, _ string) ([]metadata.SeriesSearchResult, error) {
	return nil, nil
}
func (p *stubProvider) GetSeries(_ context.Context, _ metadata.ProviderConfig, _ string) (*metadata.SeriesDetails, error) {
	if p.err != nil {
		return nil, p.err
	}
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

func TestRefreshSeriesResetsEnrichedAtWhenExternalIDChanges(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "lib.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(rootDir, "Spirou"), 0o750))

	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:      "BDs",
		Path:      rootDir,
		MediaType: "bd",
	})
	require.NoError(t, err)

	stub := &stubProvider{
		details: &metadata.SeriesDetails{
			Provider:    "bedetheque",
			ExternalID:  "9",
			ExternalURL: "https://www.bedetheque.com/serie-9-BD-___10000.html",
			Title:       "Spirou et Fantasio",
			MediaType:   "bd",
			Issues: []metadata.IssueMetadata{
				{
					ExternalID:  "550414",
					ExternalURL: "https://www.bedetheque.com/BD-Spirou-et-Fantasio-Tome-7-Le-Dictacteur-et-le-Champignon-550414.html",
					Number:      "7",
					SortOrder:   7,
					IssueType:   "volume",
					Title:       "Le Dictacteur et le Champignon",
					ReleaseDate: "2026-12-02",
				},
			},
		},
	}

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(stub)
	libSvc := library.NewService(db, metaMgr)

	detail, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID:    rf.ID,
		FolderName:      "Spirou",
		Provider:        "bedetheque",
		ExternalID:      "9",
		MonitorStrategy: "all",
	})
	require.NoError(t, err)
	require.Len(t, detail.Issues, 1)
	issueID := detail.Issues[0].ID

	// Simulate that the bad edition was already marked enriched.
	_, err = db.ExecContext(ctx, "UPDATE issues SET enriched_at = CURRENT_TIMESTAMP WHERE id = ?", issueID)
	require.NoError(t, err)

	// Now provider returns the canonical EO #18736 for volume 7.
	stub.details.Issues[0] = metadata.IssueMetadata{
		ExternalID:  "18736",
		ExternalURL: "https://www.bedetheque.com/BD-Spirou-et-Fantasio-Tome-7-Le-dictateur-et-le-champignon-18736.html",
		Number:      "7",
		SortOrder:   7,
		IssueType:   "volume",
		Title:       "Le dictateur et le champignon",
		ReleaseDate: "1956-01-01",
	}

	refreshed, err := libSvc.RefreshSeries(ctx, detail.ID)
	require.NoError(t, err)
	require.Len(t, refreshed.Issues, 1)
	assert.Equal(t, "Le dictateur et le champignon", refreshed.Issues[0].Title)
	assert.Equal(t, "1956-01-01", refreshed.Issues[0].ReleaseDate)
	assert.Nil(t, refreshed.Issues[0].EnrichedAt, "enriched_at should be cleared when issue external_id changes")

	var extID string
	require.NoError(t, db.QueryRowContext(ctx,
		"SELECT external_id FROM issue_external_ids WHERE issue_id = ? AND provider = 'bedetheque'", issueID,
	).Scan(&extID))
	assert.Equal(t, "18736", extID)
}

func TestAddSeriesUsesSeriesFolderTemplateWhenOmitted(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "lib-naming.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	_, err = db.ExecContext(ctx, `
		UPDATE file_management_settings
		SET series_folder_template = '{Series Title} - {Publisher} ({Year})'
		WHERE id = 1`)
	require.NoError(t, err)

	rootDir := t.TempDir()
	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:      "Comics",
		Path:      rootDir,
		MediaType: "comic",
	})
	require.NoError(t, err)

	stub := &stubProvider{
		details: &metadata.SeriesDetails{
			Provider:    "bedetheque",
			ExternalID:  "99901",
			ExternalURL: "https://example.local/iron-man",
			Title:       "Iron Man: Titanium!",
			Publisher:   "Marvel",
			Status:      "ended",
			StartYear:   2010,
			MediaType:   "comic",
		},
	}
	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(stub)
	libSvc := library.NewService(db, metaMgr)

	// 1. Omitted FolderName -> formatted using file_management_settings.series_folder_template.
	detail, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		Provider:     "bedetheque",
		ExternalID:   "99901",
	})
	require.NoError(t, err)
	assert.Equal(t, "Iron Man Titanium! - Marvel (2010)", detail.FolderName)

	// Must already match PreviewSeriesFolderRename so Bulk Rename reports no rename needed.
	preview, err := files.NewService(db).PreviewSeriesFolderRename(ctx, detail.ID)
	require.NoError(t, err)
	assert.False(t, preview.NeedsRename, "newly added series should already match series_folder_template")

	// 2. Explicit FolderName (e.g. Import Library or custom override) -> preserved as-is.
	stub.details = &metadata.SeriesDetails{
		Provider:    "bedetheque",
		ExternalID:  "99902",
		ExternalURL: "https://example.local/hulk",
		Title:       "Hulk",
		Publisher:   "Marvel",
		Status:      "ended",
		StartYear:   2014,
		MediaType:   "comic",
	}
	custom, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID: rf.ID,
		FolderName:   "Custom Existing Folder",
		Provider:     "bedetheque",
		ExternalID:   "99902",
	})
	require.NoError(t, err)
	assert.Equal(t, "Custom Existing Folder", custom.FolderName)
}

func TestRefreshSeriesPreservesMetadataOnEmptyFieldsAndNotFound(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "lib-refresh-guard.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(rootDir, "L'incal"), 0o750))

	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:      "BDs",
		Path:      rootDir,
		MediaType: "bd",
	})
	require.NoError(t, err)

	stub := &stubProvider{
		details: &metadata.SeriesDetails{
			Provider:    "bedetheque",
			ExternalID:  "15",
			ExternalURL: "https://www.bedetheque.com/serie-15-BD-___10000.html",
			Title:       "L'incal",
			Publisher:   "Les Humanoïdes Associés",
			Status:      "ended",
			StartYear:   1981,
			Synopsis:    "Une aventure de John Difool.",
			MediaType:   "bd",
			Issues: []metadata.IssueMetadata{
				{
					ExternalID:  "13464",
					Number:      "1",
					SortOrder:   1,
					IssueType:   "volume",
					Title:       "L'Incal Noir",
					ReleaseDate: "1981-05-01",
				},
			},
		},
	}

	metaMgr := metadata.NewManager(db, nil)
	metaMgr.Register(stub)
	libSvc := library.NewService(db, metaMgr)

	added, err := libSvc.AddSeries(ctx, library.AddSeriesInput{
		RootFolderID:    rf.ID,
		FolderName:      "L'incal",
		Provider:        "bedetheque",
		ExternalID:      "15",
		MonitorStrategy: "all",
	})
	require.NoError(t, err)
	assert.Equal(t, "L'incal", added.Title)
	assert.Equal(t, "Les Humanoïdes Associés", added.Publisher)
	assert.Equal(t, "ended", added.Status)
	assert.Equal(t, 1981, added.StartYear)

	// 1. Upstream provider reports ErrSeriesNotFound -> RefreshSeries fails cleanly and leaves DB untouched.
	stub.err = metadata.ErrSeriesNotFound
	_, err = libSvc.RefreshSeries(ctx, added.ID)
	require.Error(t, err)
	assert.True(t, errors.Is(err, metadata.ErrSeriesNotFound))

	afterErr, err := libSvc.GetSeries(ctx, added.ID)
	require.NoError(t, err)
	assert.Equal(t, "L'incal", afterErr.Title)
	assert.Equal(t, "Les Humanoïdes Associés", afterErr.Publisher)
	assert.Equal(t, "ended", afterErr.Status)
	assert.Equal(t, 1981, afterErr.StartYear)

	// 2. Provider returns degraded/empty fields -> RefreshSeries preserves existing non-empty values.
	stub.err = nil
	stub.details = &metadata.SeriesDetails{
		Provider:   "bedetheque",
		ExternalID: "15",
		Title:      "",
		Publisher:  "",
		Status:     "",
		StartYear:  0,
		Issues: []metadata.IssueMetadata{
			{
				ExternalID: "13464",
				Number:     "1",
				SortOrder:  1,
				IssueType:  "volume",
				Title:      "",
			},
		},
	}

	refreshed, err := libSvc.RefreshSeries(ctx, added.ID)
	require.NoError(t, err)
	assert.Equal(t, "L'incal", refreshed.Title)
	assert.Equal(t, added.SortTitle, refreshed.SortTitle)
	assert.Equal(t, "Les Humanoïdes Associés", refreshed.Publisher)
	assert.Equal(t, "ended", refreshed.Status)
	assert.Equal(t, 1981, refreshed.StartYear)
	require.Len(t, refreshed.Issues, 1)
	assert.Equal(t, "L'Incal Noir", refreshed.Issues[0].Title)
}
