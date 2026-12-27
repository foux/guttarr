package rootfolder_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/foux/guttarr/internal/database"
	"github.com/foux/guttarr/internal/rootfolder"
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
