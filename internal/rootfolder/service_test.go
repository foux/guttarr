package rootfolder_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRootFolderCRUD(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "rf.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	svc := rootfolder.NewService(db)
	existingDir := t.TempDir()

	// Create valid root folder.
	created, err := svc.Create(ctx, rootfolder.CreateInput{
		Name:                    "BD Franco-Belge",
		Path:                    existingDir,
		MediaType:               "bd",
		DefaultMetadataProvider: "bedetheque",
		DefaultNamingTemplate:   "{Series Title} - T{Issue:00} - {Issue Title}.{Ext}",
	})
	require.NoError(t, err)
	assert.NotEmpty(t, created.ID)
	assert.Equal(t, "BD Franco-Belge", created.Name)
	assert.Equal(t, existingDir, created.Path)
	assert.True(t, created.Accessible)
	assert.Greater(t, created.FreeSpaceBytes, uint64(0))

	// Duplicate path rejected.
	_, err = svc.Create(ctx, rootfolder.CreateInput{
		Name:      "Duplicate",
		Path:      existingDir,
		MediaType: "comic",
	})
	require.ErrorIs(t, err, rootfolder.ErrConflict)

	// Invalid media type rejected.
	_, err = svc.Create(ctx, rootfolder.CreateInput{
		Name:      "Invalid",
		Path:      "/tmp/nonexistent-dir",
		MediaType: "videos",
	})
	require.ErrorIs(t, err, rootfolder.ErrValidation)

	// List returns the created folder.
	list, err := svc.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, created.ID, list[0].ID)

	// Update changes provider & template.
	updated, err := svc.Update(ctx, created.ID, rootfolder.UpdateInput{
		Name:                    "BDs",
		Path:                    existingDir,
		MediaType:               "bd",
		DefaultMetadataProvider: "comicvine",
		DefaultNamingTemplate:   "{Series Title} - T{Issue:00}.{Ext}",
	})
	require.NoError(t, err)
	assert.Equal(t, "BDs", updated.Name)
	assert.Equal(t, "comicvine", updated.DefaultMetadataProvider)

	// Delete removes the folder.
	err = svc.Delete(ctx, created.ID)
	require.NoError(t, err)

	list, err = svc.List(ctx)
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestRootFolderMonitoringPolicy(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "rf-policy.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	svc := rootfolder.NewService(db)
	dir1 := t.TempDir()
	dir2 := t.TempDir()

	// Omitting monitoring policy defaults to main_only with specials=false, omnibuses=false.
	rf1, err := svc.Create(ctx, rootfolder.CreateInput{
		Name:      "BD Default",
		Path:      dir1,
		MediaType: "bd",
	})
	require.NoError(t, err)
	assert.Equal(t, "main_only", rf1.DefaultMonitorPolicy)
	assert.False(t, rf1.DefaultMonitorSpecials)
	assert.False(t, rf1.DefaultMonitorOmnibuses)

	// Creating with "all" defaults specials & omnibuses to true when pointers are omitted.
	rf2, err := svc.Create(ctx, rootfolder.CreateInput{
		Name:                 "Comics All",
		Path:                 dir2,
		MediaType:            "comic",
		DefaultMonitorPolicy: "all",
	})
	require.NoError(t, err)
	assert.Equal(t, "all", rf2.DefaultMonitorPolicy)
	assert.True(t, rf2.DefaultMonitorSpecials)
	assert.True(t, rf2.DefaultMonitorOmnibuses)

	// Update to future with specials enabled and omnibuses disabled.
	yes, no := true, false
	updated, err := svc.Update(ctx, rf1.ID, rootfolder.UpdateInput{
		Name:                    "BD Default",
		Path:                    dir1,
		MediaType:               "bd",
		DefaultMonitorPolicy:    "future",
		DefaultMonitorSpecials:  &yes,
		DefaultMonitorOmnibuses: &no,
	})
	require.NoError(t, err)
	assert.Equal(t, "future", updated.DefaultMonitorPolicy)
	assert.True(t, updated.DefaultMonitorSpecials)
	assert.False(t, updated.DefaultMonitorOmnibuses)

	// Invalid policy returns ErrValidation.
	_, err = svc.Create(ctx, rootfolder.CreateInput{
		Name:                 "Bad Policy",
		Path:                 t.TempDir(),
		MediaType:            "bd",
		DefaultMonitorPolicy: "invalid_mode",
	})
	require.ErrorIs(t, err, rootfolder.ErrValidation)

	// Policy "none" forces specials and omnibuses to false.
	noneRF, err := svc.Update(ctx, rf2.ID, rootfolder.UpdateInput{
		Name:                    "Comics None",
		Path:                    dir2,
		MediaType:               "comic",
		DefaultMonitorPolicy:    "none",
		DefaultMonitorSpecials:  &yes,
		DefaultMonitorOmnibuses: &yes,
	})
	require.NoError(t, err)
	assert.Equal(t, "none", noneRF.DefaultMonitorPolicy)
	assert.False(t, noneRF.DefaultMonitorSpecials)
	assert.False(t, noneRF.DefaultMonitorOmnibuses)
}
