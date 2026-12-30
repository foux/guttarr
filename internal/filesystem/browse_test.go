package filesystem_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/filesystem"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupTestTree(t *testing.T) (string, string) {
	t.Helper()
	base := t.TempDir()
	// Resolve symlinks on TempDir (e.g. macOS /var -> /private/var or symlinked /tmp)
	resolvedBase, err := filepath.EvalSymlinks(base)
	require.NoError(t, err)

	allowed := filepath.Join(resolvedBase, "medias")
	outside := filepath.Join(resolvedBase, "secret")

	require.NoError(t, os.MkdirAll(filepath.Join(allowed, "BDs", "Tous-publics"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(allowed, "BDs", "adultes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(allowed, "Mangas"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(allowed, ".Recycle.Bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(allowed, "readme.txt"), []byte("hello"), 0o644))
	require.NoError(t, os.MkdirAll(outside, 0o755))

	// Valid symlink to a directory inside allowed
	require.NoError(t, os.Symlink(filepath.Join(allowed, "BDs", "Tous-publics"), filepath.Join(allowed, "LinkInside")))
	// Symlink to a directory outside allowed
	require.NoError(t, os.Symlink(outside, filepath.Join(allowed, "LinkOutside")))
	// Symlink to a regular file (should be ignored)
	require.NoError(t, os.Symlink(filepath.Join(allowed, "readme.txt"), filepath.Join(allowed, "LinkFile")))
	// Broken symlink (should be ignored)
	require.NoError(t, os.Symlink(filepath.Join(allowed, "does-not-exist"), filepath.Join(allowed, "LinkBroken")))

	return allowed, outside
}

func TestBrowserUnrestrictedListsSortedDirectoriesAndFiltersHidden(t *testing.T) {
	allowed, _ := setupTestTree(t)
	browser := filesystem.NewBrowser(nil)

	res, err := browser.Browse(allowed+"/", false)
	require.NoError(t, err)
	assert.Equal(t, allowed, res.Path)
	assert.Equal(t, filepath.Dir(allowed), res.Parent)
	assert.Greater(t, res.FreeSpaceBytes, uint64(0))

	names := make([]string, 0, len(res.Directories))
	for _, d := range res.Directories {
		names = append(names, d.Name)
		assert.Equal(t, filepath.Join(allowed, d.Name), d.Path)
	}
	assert.Equal(t, []string{"BDs", "LinkInside", "LinkOutside", "Mangas"}, names)

	// Hidden directories included when requested.
	resHidden, err := browser.Browse(allowed, true)
	require.NoError(t, err)
	hiddenNames := make([]string, 0, len(resHidden.Directories))
	for _, d := range resHidden.Directories {
		hiddenNames = append(hiddenNames, d.Name)
	}
	assert.Contains(t, hiddenNames, ".Recycle.Bin")
	assert.NotContains(t, hiddenNames, "readme.txt")
	assert.NotContains(t, hiddenNames, "LinkFile")
	assert.NotContains(t, hiddenNames, "LinkBroken")

	// Case-insensitive sorting check inside BDs
	resBDs, err := browser.Browse(filepath.Join(allowed, "BDs"), false)
	require.NoError(t, err)
	assert.Equal(t, allowed, resBDs.Parent)
	require.Len(t, resBDs.Directories, 2)
	assert.Equal(t, "adultes", resBDs.Directories[0].Name)
	assert.Equal(t, "Tous-publics", resBDs.Directories[1].Name)
}

func TestBrowserDefaultEmptyPathAndRootParent(t *testing.T) {
	browser := filesystem.NewBrowser(nil)

	res, err := browser.Browse("", false)
	require.NoError(t, err)
	assert.Equal(t, string(filepath.Separator), res.Path)
	assert.Empty(t, res.Parent)
}

func TestBrowserRejectsInvalidAndTraversalPaths(t *testing.T) {
	allowed, _ := setupTestTree(t)
	browser := filesystem.NewBrowser(nil)

	invalidPaths := []string{
		"relative/path",
		"./medias",
		"..",
		allowed + "/../secret",
		allowed + "/BDs/..",
		allowed + "/\x00evil",
		filepath.Join(allowed, "readme.txt"), // regular file, not a directory
	}

	for _, p := range invalidPaths {
		t.Run(p, func(t *testing.T) {
			_, err := browser.Browse(p, false)
			require.Error(t, err)
			assert.ErrorIs(t, err, filesystem.ErrInvalidPath)
		})
	}

	// Non-existent path returns ErrNotFound.
	_, err := browser.Browse(filepath.Join(allowed, "missing-dir"), false)
	require.Error(t, err)
	assert.ErrorIs(t, err, filesystem.ErrNotFound)
}

func TestBrowserAllowedRootsEnforcementAndSymlinkEscapePrevention(t *testing.T) {
	allowed, outside := setupTestTree(t)
	browser := filesystem.NewBrowser([]string{allowed})

	// Empty path defaults to the single allowed root with empty parent.
	res, err := browser.Browse("", false)
	require.NoError(t, err)
	assert.Equal(t, allowed, res.Path)
	assert.Empty(t, res.Parent)

	// Symlink escaping allowed roots must be hidden from directory listing.
	names := make([]string, 0, len(res.Directories))
	for _, d := range res.Directories {
		names = append(names, d.Name)
	}
	assert.Equal(t, []string{"BDs", "LinkInside", "Mangas"}, names)

	// Direct browse of a path outside allowed roots is forbidden.
	_, err = browser.Browse(outside, false)
	require.Error(t, err)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	// Direct browse of parent above allowed root is forbidden.
	_, err = browser.Browse(filepath.Dir(allowed), false)
	require.Error(t, err)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	// Direct browse of a symlink pointing outside allowed roots is forbidden.
	_, err = browser.Browse(filepath.Join(allowed, "LinkOutside"), false)
	require.Error(t, err)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	// Browsing inside allowed root works and exposes parent up to allowed root.
	sub, err := browser.Browse(filepath.Join(allowed, "BDs"), false)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(allowed, "BDs"), sub.Path)
	assert.Equal(t, allowed, sub.Parent)
}

func TestBrowserMultipleAllowedRoots(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()
	resolved1, err := filepath.EvalSymlinks(root1)
	require.NoError(t, err)
	resolved2, err := filepath.EvalSymlinks(root2)
	require.NoError(t, err)

	browser := filesystem.NewBrowser([]string{root1, root2})

	// Empty path lists configured allowed roots.
	res, err := browser.Browse("", false)
	require.NoError(t, err)
	assert.Empty(t, res.Path)
	assert.Empty(t, res.Parent)
	require.Len(t, res.Directories, 2)
	assert.Equal(t, []string{resolved1, resolved2}, []string{res.Directories[0].Path, res.Directories[1].Path})
	assert.Equal(t, []string{resolved1, resolved2}, res.AllowedRoots)
}

func TestBrowserValidatePathEnforcesAllowedRoots(t *testing.T) {
	allowed, outside := setupTestTree(t)
	browser := filesystem.NewBrowser([]string{allowed})

	p, err := browser.ValidatePath(filepath.Join(allowed, "BDs"))
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(allowed, "BDs"), p)

	_, err = browser.ValidatePath(outside)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	_, err = browser.ValidatePath(filepath.Join(allowed, "LinkOutside"))
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	_, err = browser.ValidatePath(filepath.Join(allowed, "does-not-exist"))
	assert.ErrorIs(t, err, filesystem.ErrNotFound)

	_, err = browser.ValidatePath("relative/path")
	assert.ErrorIs(t, err, filesystem.ErrInvalidPath)
}

func TestBrowserValidateConfiguredPathAllowsFutureSubdirsButBlocksEscape(t *testing.T) {
	allowed, outside := setupTestTree(t)
	browser := filesystem.NewBrowser([]string{allowed})

	// Non-existent subdirectory inside allowed root is permitted for root folder / mapping configuration.
	futureDir := filepath.Join(allowed, "NewLibrary", "Sub")
	p, err := browser.ValidateConfiguredPath(futureDir)
	require.NoError(t, err)
	assert.Equal(t, futureDir, p)

	// Non-existent path outside allowed root is forbidden.
	_, err = browser.ValidateConfiguredPath(filepath.Join(outside, "Future"))
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	// Path traversing through a symlink ancestor pointing outside allowed root is forbidden.
	_, err = browser.ValidateConfiguredPath(filepath.Join(allowed, "LinkOutside", "Future"))
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	// Path traversing through a dangling symlink pointing outside allowed root is forbidden.
	danglingLink := filepath.Join(allowed, "DanglingOutside")
	require.NoError(t, os.Symlink(filepath.Join(outside, "DoesNotExistYet"), danglingLink))
	_, err = browser.ValidateConfiguredPath(filepath.Join(danglingLink, "Series"))
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	// Traversal segments are invalid.
	_, err = browser.ValidateConfiguredPath(allowed + "/BDs/../outside")
	assert.ErrorIs(t, err, filesystem.ErrInvalidPath)
}

func TestBrowserDeniedRootsBlocksDataDirEvenWithoutAllowedRoots(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	dataDir := filepath.Join(base, "config")
	mediaDir := filepath.Join(base, "medias")
	require.NoError(t, os.MkdirAll(dataDir, 0o755))
	require.NoError(t, os.MkdirAll(mediaDir, 0o755))
	linkToData := filepath.Join(mediaDir, "sneaky")
	require.NoError(t, os.Symlink(dataDir, linkToData))

	browser := filesystem.NewBrowser(nil).WithDeniedRoots(dataDir)

	_, err = browser.ValidateConfiguredPath(dataDir)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	_, err = browser.ValidateConfiguredPath(filepath.Join(dataDir, "subdir"))
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	_, err = browser.ValidateConfiguredPath(linkToData)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	p, err := browser.ValidateConfiguredPath(mediaDir)
	require.NoError(t, err)
	assert.Equal(t, mediaDir, p)

	_, err = browser.ValidatePath(dataDir)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	_, err = browser.ValidatePath(linkToData)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	_, err = browser.Browse(dataDir, false)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)

	res, err := browser.Browse(base, false)
	require.NoError(t, err)
	require.Len(t, res.Directories, 1)
	assert.Equal(t, "medias", res.Directories[0].Name)

	// deniedRoots takes precedence over allowedRoots even when dataDir sits inside an allowed root.
	combined := filesystem.NewBrowser([]string{base}).WithDeniedRoots(dataDir)
	_, err = combined.ValidateConfiguredPath(dataDir)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)
	_, err = combined.ValidatePath(dataDir)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)
	_, err = combined.Browse(dataDir, false)
	assert.ErrorIs(t, err, filesystem.ErrForbidden)
}
