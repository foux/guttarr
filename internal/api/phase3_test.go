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

func TestPhase3FileSettingsAndCBLAPI(t *testing.T) {
	srv := newTestServer(t)

	// Setup admin & capture cookie.
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewBufferString(`{"username":"foux","password":"strong-password-123"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	cookie := rec.Result().Cookies()[0]

	// Update file management settings (including both series folder & file templates).
	settingsPayload := `{
		"series_folder_template": "{Series Title} ({Year})",
		"file_naming_template": "{Series Title} - T{Issue:00} - {Issue Title}.{Ext}",
		"use_hardlinks": true,
		"auto_convert_mode": "cbr_pdf_to_cbz",
		"embed_comicinfo": true,
		"auto_sync_comicinfo": true
	}`
	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings/file-management", bytes.NewBufferString(settingsPayload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"series_folder_template":"{Series Title} ({Year})"`)
	assert.Contains(t, rec.Body.String(), `"auto_convert_mode":"cbr_pdf_to_cbz"`)

	// Import a CBL reading list.
	cblBody, _ := json.Marshal(map[string]string{
		"xml":         `<ReadingList><Name>Test Event</Name><Books><Book Series="Aldébaran" Number="1" Year="1994"/></Books></ReadingList>`,
		"description": "Smoke test list",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/v1/reading-lists/import", bytes.NewReader(cblBody))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Guttarr-Request", "1")
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var rl struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &rl))
	assert.Equal(t, "Test Event", rl.Name)

	// Export CBL XML.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/reading-lists/"+rl.ID+"/export", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `<Name>Test Event</Name>`)
}
