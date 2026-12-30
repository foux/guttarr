package library_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSeriesSearchAliasesPersistenceAndValidation(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "aliases.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rf, err := rootfolder.NewService(db).Create(ctx, rootfolder.CreateInput{
		Name:      "Mangas",
		Path:      t.TempDir(),
		MediaType: "manga",
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, status, monitored, start_year, publisher, primary_metadata_provider, created_at, updated_at)
		VALUES ('ser-aot', ?, 'Attaque des Titans', 'L''Attaque des Titans', 'attaque des titans', 'manga', 'ended', 1, 2013, 'Pika', 'bedetheque', ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)

	svc := library.NewService(db, metadata.NewManager(db, nil))

	// Initially empty slice (never nil).
	initial, err := svc.GetSeries(ctx, "ser-aot")
	require.NoError(t, err)
	assert.Empty(t, initial.SearchAliases)
	assert.NotNil(t, initial.SearchAliases)

	// Update normalizes whitespace, drops empties, and deduplicates case-insensitively.
	raw := []string{"  Shingeki no Kyojin  ", "", "Attack on Titan", "shingeki no kyojin", "SnK"}
	updated, err := svc.UpdateSeriesMonitoring(ctx, "ser-aot", library.UpdateSeriesMonitoringInput{
		SearchAliases: &raw,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"Shingeki no Kyojin", "Attack on Titan", "SnK"}, updated.SearchAliases)

	// Persisted in ListSeries as well.
	list, err := svc.ListSeries(ctx, library.ListFilter{RootFolderID: rf.ID})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, []string{"Shingeki no Kyojin", "Attack on Titan", "SnK"}, list[0].SearchAliases)

	// Updating another field without SearchAliases must preserve existing aliases.
	mon := false
	preserved, err := svc.UpdateSeriesMonitoring(ctx, "ser-aot", library.UpdateSeriesMonitoringInput{
		Monitored: &mon,
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"Shingeki no Kyojin", "Attack on Titan", "SnK"}, preserved.SearchAliases)

	// Validation: > 10 aliases rejected.
	tooMany := []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8", "a9", "a10", "a11"}
	_, err = svc.UpdateSeriesMonitoring(ctx, "ser-aot", library.UpdateSeriesMonitoringInput{
		SearchAliases: &tooMany,
	})
	assert.ErrorIs(t, err, library.ErrValidation)

	// Validation: overly long alias (> 120 runes) rejected.
	tooLong := []string{strings.Repeat("x", 121)}
	_, err = svc.UpdateSeriesMonitoring(ctx, "ser-aot", library.UpdateSeriesMonitoringInput{
		SearchAliases: &tooLong,
	})
	assert.ErrorIs(t, err, library.ErrValidation)

	// Clearing aliases with empty slice persists empty list.
	empty := []string{}
	cleared, err := svc.UpdateSeriesMonitoring(ctx, "ser-aot", library.UpdateSeriesMonitoringInput{
		SearchAliases: &empty,
	})
	require.NoError(t, err)
	assert.Empty(t, cleared.SearchAliases)
}
