package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateDownloadClientPreservesMappingsAndSecretsAPI(t *testing.T) {
	srv := newTestServer(t)

	// Setup admin session.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"foux","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// 1. Create qBittorrent client.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/download-clients", bytes.NewBufferString(`{"name":"qBittorrent","client_type":"qbittorrent","url":"http://qbittorrent:8080","username":"admin","password":"secret","category":"guttarr","priority":1,"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	var qbit struct {
		ID                 string `json:"id"`
		PostImportCategory string `json:"post_import_category"`
		RemoveCompleted    bool   `json:"remove_completed"`
		HasSecret          bool   `json:"has_secret"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &qbit))
	require.NotEmpty(t, qbit.ID)
	assert.Equal(t, "", qbit.PostImportCategory)
	assert.False(t, qbit.RemoveCompleted)
	assert.True(t, qbit.HasSecret)

	// Attach a remote path mapping to qBittorrent so we prove PUT preserves it (unlike delete+recreate).
	req = httptest.NewRequest(http.MethodPost, "/api/v1/automation/mappings", bytes.NewBufferString(`{"client_id":"`+qbit.ID+`","remote_path":"/downloads","local_path":"/datas/downloads"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusCreated, rec.Code)

	// 2. Edit qBittorrent via PUT with blank password and set post_import_category.
	req = httptest.NewRequest(http.MethodPut, "/api/v1/download-clients/"+qbit.ID, bytes.NewBufferString(`{"name":"qBittorrent Main","url":"http://qbittorrent:8080","username":"admin","category":"guttarr","post_import_category":"guttarr-imported","priority":1,"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"post_import_category":"guttarr-imported"`)
	assert.Contains(t, rec.Body.String(), `"has_secret":true`)

	// Verify mapping still exists!
	req = httptest.NewRequest(http.MethodGet, "/api/v1/automation/mappings", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"/datas/downloads"`)

	// 3. Create SABnzbd without specifying remove_completed -> defaults to true!
	req = httptest.NewRequest(http.MethodPost, "/api/v1/download-clients", bytes.NewBufferString(`{"name":"SABnzbd","client_type":"sabnzbd","url":"http://sabnzbd:8080","api_key":"sab-secret","category":"guttarr","priority":2,"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"remove_completed":true`)
}
