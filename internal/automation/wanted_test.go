package automation_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListWantedFiltersAndCounts(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "wanted.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rfSvc := rootfolder.NewService(db)
	rfBD, err := rfSvc.Create(ctx, rootfolder.CreateInput{Name: "BDs", Path: tmp, MediaType: "bd"})
	require.NoError(t, err)
	rfManga, err := rfSvc.Create(ctx, rootfolder.CreateInput{Name: "Shōnen", Path: filepath.Join(tmp, "m"), MediaType: "manga"})
	require.NoError(t, err)

	now := time.Now().UTC()
	pastRecent := now.AddDate(0, 0, -5).Format("2006-01-02")
	pastOlder := now.AddDate(0, -6, 0).Format("2006-01-02")
	futureDate := now.AddDate(0, 2, 0).Format("2006-01-02")

	// Seed 2 monitored series + 1 unmonitored series.
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES
		  ('ser-alix', ?, 'Alix', 'Alix', 'alix', 'bd', 'continuing', 1, 1956, 'Casterman', 'bedetheque', ?, ?),
		  ('ser-op', ?, 'One Piece', 'One Piece', 'one piece', 'manga', 'continuing', 1, 1997, 'Glénat', 'bedetheque', ?, ?),
		  ('ser-unmon', ?, 'Ignored', 'Ignored', 'ignored', 'bd', 'ended', 0, 1990, 'Dupuis', 'bedetheque', ?, ?)`,
		rfBD.ID, now, now, rfManga.ID, now, now, rfBD.ID, now, now,
	)
	require.NoError(t, err)

	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, title, issue_type, release_date, monitored, status, created_at, updated_at)
		VALUES
		  ('alix-44', 'ser-alix', '44', 44, 'Owned issue', 'volume', ?, 1, 'downloaded', ?, ?),
		  ('alix-45', 'ser-alix', '45', 45, 'Le secret de César', 'volume', ?, 1, 'wanted', ?, ?),
		  ('alix-hs1', 'ser-alix', 'HS1', 1001, 'Hors Série', 'special', ?, 0, 'unmonitored', ?, ?),
		  ('op-114', 'ser-op', '114', 114, 'Tome 114', 'volume', ?, 1, 'downloading', ?, ?),
		  ('op-115', 'ser-op', '115', 115, 'Tome 115', 'volume', ?, 1, 'wanted', ?, ?),
		  ('ign-1', 'ser-unmon', '1', 1, 'Should not appear', 'volume', ?, 1, 'wanted', ?, ?)`,
		pastOlder, now, now,
		pastOlder, now, now,
		pastOlder, now, now,
		pastRecent, now, now,
		futureDate, now, now,
		pastRecent, now, now,
	)
	require.NoError(t, err)

	// Mark alix-44 as having a file on disk so it is excluded from Wanted.
	_, err = db.ExecContext(ctx, `
		INSERT INTO book_files (id, series_id, issue_id, relative_path, format, size_bytes, is_hardlinked, created_at)
		VALUES ('bf-44', 'ser-alix', 'alix-44', 'Alix - T44.cbz', 'cbz', 1000, 0, ?)`, now)
	require.NoError(t, err)

	svc := automation.NewService(db, nil, nil, nil, nil, nil)

	// 1. Default filter (released): returns op-114 (newest) then alix-45 (older); counts reflect 2 released + 1 upcoming = 3 total.
	res, err := svc.ListWanted(ctx, automation.WantedFilter{})
	require.NoError(t, err)
	assert.Equal(t, 2, res.Counts.Released)
	assert.Equal(t, 1, res.Counts.Upcoming)
	assert.Equal(t, 3, res.Counts.Total)
	assert.Equal(t, 2, res.Counts.SeriesCount)
	require.Len(t, res.Items, 2)
	assert.Equal(t, "op-114", res.Items[0].IssueID)
	assert.Equal(t, "downloading", res.Items[0].Status)
	assert.Equal(t, "alix-45", res.Items[1].IssueID)

	// 2. Upcoming tab returns only op-115.
	upRes, err := svc.ListWanted(ctx, automation.WantedFilter{ReleaseFilter: "upcoming"})
	require.NoError(t, err)
	require.Len(t, upRes.Items, 1)
	assert.Equal(t, "op-115", upRes.Items[0].IssueID)
	assert.True(t, upRes.Items[0].Upcoming)

	// 3. Media type + search + series_asc sorting.
	bdRes, err := svc.ListWanted(ctx, automation.WantedFilter{
		ReleaseFilter: "all",
		MediaType:     "bd",
		Search:        "césar",
	})
	require.NoError(t, err)
	require.Len(t, bdRes.Items, 1)
	assert.Equal(t, "alix-45", bdRes.Items[0].IssueID)
}
