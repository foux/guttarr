package downloader_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/foux/guttarr/internal/database"
	"github.com/foux/guttarr/internal/downloader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDownloadClientsTestGrabAndUnifiedQueue(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "dl.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Mock qBittorrent server.
	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "ok"})
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/app/version", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("v5.3.0"))
	})
	qbitMux.HandleFunc("/api/v2/torrents/add", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		assert.Equal(t, "guttarr", r.FormValue("category"))
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"hash": "abc", "name": "Alix.T45.CBZ", "state": "downloading", "progress": 0.65, "size": 140000000, "dlspeed": 4200000, "category": "guttarr"},
		})
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	// Mock SABnzbd server.
	sabSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("mode") {
		case "version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "4.5.1"})
		case "addurl":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": true})
		case "queue":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"queue": map[string]any{
					"slots": []map[string]any{
						{"nzo_id": "sab-1", "filename": "Saga.067.CBZ", "status": "Downloading", "percentage": "80", "mb": "95", "cat": "guttarr"},
					},
				},
			})
		}
	}))
	defer sabSrv.Close()

	// Mock NZBGet JSON-RPC server.
	nzbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		switch req.Method {
		case "version":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": "24.3"})
		case "listgroups":
			_ = json.NewEncoder(w).Encode(map[string]any{"result": []any{}})
		}
	}))
	defer nzbSrv.Close()

	svc := downloader.NewService(db, qbitSrv.Client())

	qbit, err := svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Username: "admin", Password: "secret", Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	sab, err := svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "SABnzbd", ClientType: "sabnzbd", URL: sabSrv.URL,
		APIKey: "sab-key", Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	nzb, err := svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "NZBGet", ClientType: "nzbget", URL: nzbSrv.URL,
		Username: "nzbget", Password: "secret", Category: "guttarr", Priority: 2, Enabled: true,
	})
	require.NoError(t, err)

	ver, err := svc.TestClient(ctx, qbit.ID)
	require.NoError(t, err)
	assert.Contains(t, ver, "v5.3.0")

	ver, err = svc.TestClient(ctx, sab.ID)
	require.NoError(t, err)
	assert.Contains(t, ver, "4.5.1")

	ver, err = svc.TestClient(ctx, nzb.ID)
	require.NoError(t, err)
	assert.Contains(t, ver, "24.3")

	// Grab torrent release -> dispatched to qBittorrent.
	clientName, err := svc.GrabRelease(ctx, downloader.GrabInput{
		Title: "Alix.T45.CBZ", Protocol: "torrent", DownloadURL: "magnet:?xt=urn:btih:1234",
	})
	require.NoError(t, err)
	assert.Equal(t, "qBittorrent", clientName)

	// Grab usenet release -> dispatched to highest-priority Usenet client (SABnzbd).
	clientName, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title: "Saga.067.CBZ", Protocol: "usenet", DownloadURL: "https://nzb.local/67.nzb",
	})
	require.NoError(t, err)
	assert.Equal(t, "SABnzbd", clientName)

	// Unified queue returns items from both qBittorrent & SABnzbd.
	queue, err := svc.ListQueue(ctx)
	require.NoError(t, err)
	require.Len(t, queue, 2)
}
