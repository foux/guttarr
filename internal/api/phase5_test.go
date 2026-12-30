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

func TestPhase5CalendarAutomationAndNotificationsAPI(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "phase5.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	srv := api.NewServer(api.Options{DB: db})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Setup admin user & session cookie.
	setupBody := `{"username":"admin","password":"strong-password-123"}`
	resp, err := http.Post(ts.URL+"/api/v1/auth/setup", "application/json", bytes.NewBufferString(setupBody))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	cookies := resp.Cookies()
	_ = resp.Body.Close()

	doReq := func(method, path string, body any) *http.Response {
		var r *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		} else {
			r = bytes.NewReader(nil)
		}
		req, err := http.NewRequestWithContext(ctx, method, ts.URL+path, r)
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Guttarr-Request", "1")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		return res
	}

	// 1. Calendar returns empty list cleanly.
	r := doReq(http.MethodGet, "/api/v1/calendar?start=2026-10-01&end=2026-10-31", nil)
	assert.Equal(t, http.StatusOK, r.StatusCode)
	_ = r.Body.Close()

	// 2. Scheduled tasks list returns the 4 seeded tasks (rss_sync first).
	r = doReq(http.MethodGet, "/api/v1/automation/tasks", nil)
	require.Equal(t, http.StatusOK, r.StatusCode)
	var tasksPayload struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	require.NoError(t, json.NewDecoder(r.Body).Decode(&tasksPayload))
	_ = r.Body.Close()
	require.Len(t, tasksPayload.Items, 4)
	assert.Equal(t, "rss_sync", tasksPayload.Items[0].ID)

	// 2b. RSS Sync settings CRUD + dry-run preview endpoint + 5-min floor enforcement.
	r = doReq(http.MethodPut, "/api/v1/automation/tasks/rss_sync", map[string]any{
		"enabled":          true,
		"interval_minutes": 2,
	})
	assert.Equal(t, http.StatusBadRequest, r.StatusCode)
	_ = r.Body.Close()

	r = doReq(http.MethodPut, "/api/v1/automation/rss/settings", map[string]any{
		"pack_policy": "any_wanted",
		"min_seeders": 0,
	})
	require.Equal(t, http.StatusOK, r.StatusCode)
	_ = r.Body.Close()

	r = doReq(http.MethodGet, "/api/v1/automation/rss/settings", nil)
	require.Equal(t, http.StatusOK, r.StatusCode)
	var rssCfg struct {
		PackPolicy string `json:"pack_policy"`
		MinSeeders int    `json:"min_seeders"`
	}
	require.NoError(t, json.NewDecoder(r.Body).Decode(&rssCfg))
	_ = r.Body.Close()
	assert.Equal(t, "any_wanted", rssCfg.PackPolicy)
	assert.Equal(t, 0, rssCfg.MinSeeders)

	r = doReq(http.MethodPost, "/api/v1/automation/rss/preview", map[string]any{
		"pack_policy": "skip",
		"min_seeders": 0,
	})
	require.Equal(t, http.StatusOK, r.StatusCode)
	_ = r.Body.Close()

	// 3. Update task interval + trigger Run Now.
	r = doReq(http.MethodPut, "/api/v1/automation/tasks/import_completed", map[string]any{
		"enabled":          true,
		"interval_minutes": 10,
	})
	assert.Equal(t, http.StatusOK, r.StatusCode)
	_ = r.Body.Close()

	r = doReq(http.MethodPost, "/api/v1/automation/tasks/import_completed/run", nil)
	assert.Equal(t, http.StatusOK, r.StatusCode)
	_ = r.Body.Close()

	// 4. Notification channel CRUD + Test against mock webhook.
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer hookSrv.Close()

	r = doReq(http.MethodPost, "/api/v1/notifications", map[string]any{
		"name":         "Discord",
		"provider":     "discord",
		"url":          hookSrv.URL,
		"on_grab":      true,
		"on_import":    true,
		"on_new_issue": true,
		"enabled":      true,
	})
	require.Equal(t, http.StatusCreated, r.StatusCode)
	var created struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.NewDecoder(r.Body).Decode(&created))
	_ = r.Body.Close()
	require.NotEmpty(t, created.ID)

	r = doReq(http.MethodPost, "/api/v1/notifications/"+created.ID+"/test", nil)
	require.Equal(t, http.StatusOK, r.StatusCode)
	var testRes struct {
		OK bool `json:"ok"`
	}
	require.NoError(t, json.NewDecoder(r.Body).Decode(&testRes))
	_ = r.Body.Close()
	assert.True(t, testRes.OK)

	r = doReq(http.MethodDelete, "/api/v1/notifications/"+created.ID, nil)
	assert.Equal(t, http.StatusNoContent, r.StatusCode)
	_ = r.Body.Close()
}
