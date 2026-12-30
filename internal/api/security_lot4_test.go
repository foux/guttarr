package api_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guttarr/guttarr/internal/api"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/secretbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSecurityLot4SecretsEncryptedAtRestViaAPI(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "lot4.db")
	db, err := database.Open(ctx, dbPath)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	key := make([]byte, 32)
	_, err = rand.Read(key)
	require.NoError(t, err)
	box, err := secretbox.New(key)
	require.NoError(t, err)

	srv := api.NewServer(api.Options{
		DB:        db,
		Version:   "0.4.0-lot4",
		PublicURL: "https://guttarr.example.com",
		SecretBox: box,
	})

	// Setup admin user.
	setupBody := []byte(`{"username":"admin","password":"password1234"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/setup", bytes.NewReader(setupBody))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var cookie *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == "guttarr_session" {
			cookie = c
		}
	}
	require.NotNil(t, cookie)

	doJSON := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Guttarr-Request", "1")
		r.AddCookie(cookie)
		rr := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rr, r)
		return rr
	}

	require.Equal(t, http.StatusOK, doJSON(http.MethodPut, "/api/v1/auth/oidc/config",
		`{"enabled":true,"issuer_url":"https://idp.example.com","client_id":"guttarr","client_secret":"OIDC_SECRET_42"}`).Code)
	require.Equal(t, http.StatusOK, doJSON(http.MethodPut, "/api/v1/providers/comicvine",
		`{"enabled":true,"base_url":"https://comicvine.gamespot.com/api","api_key":"CV_SECRET_42","rate_limit_rpm":20}`).Code)
	require.Equal(t, http.StatusOK, doJSON(http.MethodPut, "/api/v1/settings/prowlarr",
		`{"enabled":true,"url":"http://prowlarr:9696","api_key":"PROWLARR_SECRET_42"}`).Code)
	require.Equal(t, http.StatusOK, doJSON(http.MethodPost, "/api/v1/indexers",
		`{"name":"ManualIdx","protocol":"torznab","url":"https://idx.example.com/api","api_key":"INDEXER_SECRET_42"}`).Code)
	require.Equal(t, http.StatusOK, doJSON(http.MethodPost, "/api/v1/download-clients",
		`{"name":"QBit","client_type":"qbittorrent","url":"http://qbit:8080","username":"admin","password":"QBIT_PASSWORD_42","api_key":"QBIT_APIKEY_42","enabled":true}`).Code)

	createNotif := doJSON(http.MethodPost, "/api/v1/notifications",
		`{"name":"Discord","provider":"discord","url":"https://discord.com/api/webhooks/123456/DISCORD_WEBHOOK_SECRET_42","token":"NOTIF_TOKEN_42","enabled":true}`)
	require.Equal(t, http.StatusCreated, createNotif.Code)
	var createdChan struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	require.NoError(t, json.Unmarshal(createNotif.Body.Bytes(), &createdChan))
	assert.NotContains(t, createdChan.URL, "DISCORD_WEBHOOK_SECRET_42")

	// Updating notification channel with masked URL preserves encrypted secret without leaking plaintext.
	updateBody, _ := json.Marshal(map[string]any{
		"name":     "Discord Updated",
		"provider": "discord",
		"url":      createdChan.URL,
		"enabled":  true,
	})
	updateNotif := doJSON(http.MethodPut, "/api/v1/notifications/"+createdChan.ID, string(updateBody))
	require.Equal(t, http.StatusOK, updateNotif.Code)

	// Verify raw SQLite rows are all AES-256-GCM encrypted and decrypt cleanly.
	checks := []struct {
		query string
		want  string
	}{
		{"SELECT client_secret FROM oidc_config WHERE id = 1", "OIDC_SECRET_42"},
		{"SELECT api_key FROM metadata_providers WHERE id = 'comicvine'", "CV_SECRET_42"},
		{"SELECT api_key FROM prowlarr_config WHERE id = 1", "PROWLARR_SECRET_42"},
		{"SELECT api_key FROM indexers WHERE name = 'ManualIdx'", "INDEXER_SECRET_42"},
		{"SELECT password FROM download_clients WHERE name = 'QBit'", "QBIT_PASSWORD_42"},
		{"SELECT api_key FROM download_clients WHERE name = 'QBit'", "QBIT_APIKEY_42"},
		{"SELECT url FROM notification_channels WHERE name = 'Discord Updated'", "https://discord.com/api/webhooks/123456/DISCORD_WEBHOOK_SECRET_42"},
		{"SELECT token FROM notification_channels WHERE name = 'Discord Updated'", "NOTIF_TOKEN_42"},
	}
	for _, c := range checks {
		var raw string
		require.NoError(t, db.QueryRowContext(ctx, c.query).Scan(&raw), c.query)
		assert.True(t, strings.HasPrefix(raw, secretbox.Prefix), c.query)
		assert.NotContains(t, raw, c.want, c.query)
		dec, err := box.Decrypt(raw)
		require.NoError(t, err, c.query)
		assert.Equal(t, c.want, dec, c.query)
	}

	// Listing notifications still decrypts URL internally before masking.
	listNotif := doJSON(http.MethodGet, "/api/v1/notifications", "")
	require.Equal(t, http.StatusOK, listNotif.Code)
	assert.NotContains(t, listNotif.Body.String(), "DISCORD_WEBHOOK_SECRET_42")
	assert.NotContains(t, listNotif.Body.String(), secretbox.Prefix)
}
