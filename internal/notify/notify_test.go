package notify_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/foux/guttarr/internal/database"
	"github.com/foux/guttarr/internal/notify"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNotificationChannelsDispatchAndTest(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "notify.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var discordHits, gotifyHits, webhookHits atomic.Int32
	var gotifyToken, webhookAuth string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/discord":
			var body map[string]any
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, "Guttarr", body["username"])
			discordHits.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case "/gotify/message":
			gotifyToken = r.URL.Query().Get("token")
			gotifyHits.Add(1)
			w.WriteHeader(http.StatusOK)
		case "/webhook":
			webhookAuth = r.Header.Get("Authorization")
			webhookHits.Add(1)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()

	svc := notify.NewService(db, srv.Client())

	d, err := svc.CreateChannel(ctx, notify.Channel{
		Name: "Discord", Provider: "discord", URL: srv.URL + "/discord",
		OnGrab: true, OnImport: true, Enabled: true,
	})
	require.NoError(t, err)

	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Gotify", Provider: "gotify", URL: srv.URL + "/gotify", Token: "app-secret",
		OnImport: true, Enabled: true,
	})
	require.NoError(t, err)

	_, err = svc.CreateChannel(ctx, notify.Channel{
		Name: "Webhook", Provider: "webhook", URL: srv.URL + "/webhook", Token: "bearer-tok",
		OnNewIssue: true, Enabled: true,
	})
	require.NoError(t, err)

	// TestChannel triggers Discord once.
	require.NoError(t, svc.TestChannel(ctx, d.ID))
	assert.Equal(t, int32(1), discordHits.Load())

	// Dispatch import -> Discord + Gotify, NOT Webhook.
	require.NoError(t, svc.Dispatch(ctx, notify.EventImport, "Imported", "Alix #45"))
	assert.Equal(t, int32(2), discordHits.Load())
	assert.Equal(t, int32(1), gotifyHits.Load())
	assert.Equal(t, "app-secret", gotifyToken)
	assert.Equal(t, int32(0), webhookHits.Load())

	// Dispatch new_issue -> Webhook only.
	require.NoError(t, svc.Dispatch(ctx, notify.EventNewIssue, "New Issue", "Alix #46"))
	assert.Equal(t, int32(1), webhookHits.Load())
	assert.Equal(t, "Bearer bearer-tok", webhookAuth)

	// Token is redacted on list.
	list, err := svc.ListChannels(ctx)
	require.NoError(t, err)
	require.Len(t, list, 3)
	for _, ch := range list {
		assert.Empty(t, ch.Token)
	}
}
