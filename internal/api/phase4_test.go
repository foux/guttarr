package api_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPhase4IndexersAndDownloadClientsAPI(t *testing.T) {
	srv := newTestServer(t)

	// Setup admin & capture session cookie.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"foux","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// Save Prowlarr config.
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/prowlarr", bytes.NewBufferString(`{"enabled":true,"url":"http://prowlarr:9696","api_key":"secret","categories":"7030,7020"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"has_api_key":true`)

	// Create qBittorrent download client.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/download-clients", bytes.NewBufferString(`{"name":"qBittorrent","client_type":"qbittorrent","url":"http://qbittorrent:8080","username":"admin","password":"secret","category":"guttarr","priority":1,"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"client_type":"qbittorrent"`)

	// List download clients.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/download-clients", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"qBittorrent"`)
}
