package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSPAFallbackServesDeepLinksAndKeepsAPI404(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "spa.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	staticFS := fstest.MapFS{
		"index.html":       &fstest.MapFile{Data: []byte("<!doctype html><div id=\"root\"></div>")},
		"assets/index.js":  &fstest.MapFile{Data: []byte("console.log('guttarr');")},
	}

	srv := api.NewServer(api.Options{DB: db, StaticFS: staticFS})

	// Deep links return index.html (200 OK).
	for _, p := range []string{"/", "/series", "/series/ser-123", "/activity", "/settings/providers"} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusOK, rec.Code, "path %s should serve SPA index.html", p)
		assert.Contains(t, rec.Body.String(), `<div id="root"></div>`, "path %s", p)
	}

	// Real static asset is served directly.
	req := httptest.NewRequest(http.MethodGet, "/assets/index.js", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "console.log('guttarr')")

	// Unknown /api/* routes still return 404 (not index.html).
	req = httptest.NewRequest(http.MethodGet, "/api/v1/nonexistent", nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusNotFound, rec.Code)
}
