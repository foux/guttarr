package api_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAMuleClientAndEMuleSettingsAPI(t *testing.T) {
	amuleSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(map[string]any{"daemon_version": "3.2.0"})
		case r.URL.Path == "/api/v1/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ec_connected":         true,
				"search_all_supported": true,
				"ed2k":                 map[string]any{"state": "connected", "high_id": true},
				"kad":                  map[string]any{"state": "connected"},
			})
		case r.URL.Path == "/api/v1/categories" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"categories": []map[string]any{
					{"index": 0, "name": "Default", "save_path": "/incoming"},
					{"index": 1, "name": "guttarr", "save_path": "/incoming"},
				},
			})
		case r.URL.Path == "/api/v1/downloads" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{{"id": "ok", "ok": true}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer amuleSrv.Close()

	srv := newTestServer(t)

	// Unauthenticated access to /api/v1/settings/emule is rejected.
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings/emule", nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Setup admin session.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"foux","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// Create aMule client -> defaults to post_import_action=clear_completed and remove_completed=false.
	payload := `{"name":"aMule","client_type":"amule","url":"` + amuleSrv.URL + `","password":"secret","category":"guttarr","priority":3,"enabled":true}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/download-clients", bytes.NewBufferString(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var client struct {
		ID               string `json:"id"`
		ClientType       string `json:"client_type"`
		PostImportAction string `json:"post_import_action"`
		RemoveCompleted  bool   `json:"remove_completed"`
		HasSecret        bool   `json:"has_secret"`
		Password         string `json:"password"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &client))
	assert.Equal(t, "amule", client.ClientType)
	assert.Equal(t, "clear_completed", client.PostImportAction)
	assert.False(t, client.RemoveCompleted)
	assert.True(t, client.HasSecret)
	assert.Empty(t, client.Password)

	// GET default eMule settings.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/settings/emule", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"enabled":false`)
	assert.Contains(t, rec.Body.String(), `"file_type":"archive"`)
	assert.Contains(t, rec.Body.String(), `"include_in_auto_search":false`)

	// PUT eMule settings (explicit empty file_type clears filter).
	emuleBody := `{"enabled":true,"client_id":"` + client.ID + `","search_type":"all","file_type":"","search_timeout_seconds":15,"min_complete_sources":2,"allowed_extensions":"cbz,cbr","include_in_auto_search":true}`
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/emule", bytes.NewBufferString(emuleBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"enabled":true`)
	assert.Contains(t, rec.Body.String(), `"file_type":""`)
	assert.Contains(t, rec.Body.String(), `"include_in_auto_search":true`)
	assert.Contains(t, rec.Body.String(), `"search_timeout_seconds":15`)

	// Omitting client_id preserves the saved selection; explicit "" switches back to Auto.
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/emule", bytes.NewBufferString(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"client_id":"`+client.ID+`"`)

	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/emule", bytes.NewBufferString(`{"enabled":true,"client_id":""}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"client_id":""`)

	// POST /api/v1/settings/emule/test.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/settings/emule/test", nil)
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "aMule 3.2.0")

	// POST /api/v1/releases/grab with protocol=ed2k.
	grabBody := `{"title":"Asterix T01","indexer":"eMule (aMule)","protocol":"ed2k","download_url":"ed2k://|file|Asterix.T01.cbz|1000|0123456789abcdef0123456789abcdef|/"}`
	req = httptest.NewRequest(http.MethodPost, "/api/v1/releases/grab", bytes.NewBufferString(grabBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Sent to aMule")
}
