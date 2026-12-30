package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupHealthTestServer(t *testing.T) (*api.Server, *http.Cookie) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "test.db")
	db, err := database.Open(context.Background(), dbPath)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	srv := api.NewServer(api.Options{
		DB:        db,
		Version:   "0.1.0-test",
		PublicURL: "https://guttarr.example.com",
	})

	body, _ := json.Marshal(map[string]string{
		"username": "admin",
		"password": "password1234",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var sessCookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "guttarr_session" {
			sessCookie = c
		}
	}
	require.NotNil(t, sessCookie)
	return srv, sessCookie
}

func TestHealthEndpoint(t *testing.T) {
	srv, sessCookie := setupHealthTestServer(t)

	// Unauthenticated request omits version.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)

	var unauthBody map[string]any
	err := json.Unmarshal(rec.Body.Bytes(), &unauthBody)
	require.NoError(t, err)
	assert.Equal(t, "ok", unauthBody["status"])
	assert.Equal(t, "ok", unauthBody["database"])
	_, hasVersion := unauthBody["version"]
	assert.False(t, hasVersion, "unauthenticated /api/v1/health must omit version")

	// Authenticated request includes version.
	authReq := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	authReq.AddCookie(sessCookie)
	authRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(authRec, authReq)

	require.Equal(t, http.StatusOK, authRec.Code)
	var authBody struct {
		Status   string `json:"status"`
		Database string `json:"database"`
		Version  string `json:"version"`
	}
	require.NoError(t, json.Unmarshal(authRec.Body.Bytes(), &authBody))
	assert.Equal(t, "ok", authBody.Status)
	assert.Equal(t, "ok", authBody.Database)
	assert.Equal(t, "0.1.0-test", authBody.Version)
}

func TestOpenAPISpecAndDocsProtection(t *testing.T) {
	srv, sessCookie := setupHealthTestServer(t)

	// External CDN /docs is disabled.
	docsReq := httptest.NewRequest(http.MethodGet, "/docs", nil)
	docsRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(docsRec, docsReq)
	assert.Equal(t, http.StatusNotFound, docsRec.Code)

	// Unauthenticated OpenAPI/schemas endpoints return 401.
	for _, path := range []string{"/openapi.json", "/openapi.yaml", "/schemas/HealthOutputBody.json"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusUnauthorized, rec.Code, path)
	}

	// Authenticated OpenAPI endpoint succeeds.
	authReq := httptest.NewRequest(http.MethodGet, "/openapi.json", nil)
	authReq.AddCookie(sessCookie)
	authRec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(authRec, authReq)

	require.Equal(t, http.StatusOK, authRec.Code)
	assert.Contains(t, authRec.Body.String(), `"openapi":"3.1`)
	assert.Contains(t, authRec.Body.String(), `/api/v1/health`)
}
