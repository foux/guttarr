package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMangaDexCoverProxy(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "cover-proxy.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	fakeJPG := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Contains(t, r.Header.Get("User-Agent"), "Guttarr/")
		if r.URL.Path == "/covers/b70113a5-32a3-44e8-a28f-0e88392808ba/22f544f1-32fc-4750-a1c4-2c851c876eb1.jpg" {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(fakeJPG)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer upstream.Close()

	prevBase := mangaDexCoverBaseURL
	mangaDexCoverBaseURL = upstream.URL
	t.Cleanup(func() { mangaDexCoverBaseURL = prevBase })

	srv := NewServer(Options{DB: db})
	admin, err := srv.auth.SetupAdmin(ctx, "admin", "secretpassword123")
	require.NoError(t, err)
	_, rawKey, err := srv.auth.CreateAPIKey(ctx, admin.ID, "test")
	require.NoError(t, err)

	// 1. Unauthenticated request -> 401
	req := httptest.NewRequest(http.MethodGet, "/api/v1/metadata/cover/mangadex/b70113a5-32a3-44e8-a28f-0e88392808ba/22f544f1-32fc-4750-a1c4-2c851c876eb1.jpg", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// 2. Authenticated valid request -> 200 with image bytes and cache headers
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metadata/cover/mangadex/b70113a5-32a3-44e8-a28f-0e88392808ba/22f544f1-32fc-4750-a1c4-2c851c876eb1.jpg", nil)
	req.Header.Set("X-Api-Key", rawKey)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "image/jpeg", rec.Header().Get("Content-Type"))
	assert.Equal(t, "private, max-age=86400", rec.Header().Get("Cache-Control"))
	assert.Equal(t, fakeJPG, rec.Body.Bytes())

	// 3. Invalid UUID or filename -> 400
	req = httptest.NewRequest(http.MethodGet, "/api/v1/metadata/cover/mangadex/not-a-uuid/cover.jpg", nil)
	req.Header.Set("X-Api-Key", rawKey)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}
