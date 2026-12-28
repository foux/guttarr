package downloader_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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

func TestQBittorrentMultipartTorrentUploadAndMagnetRedirect(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "qbit-multipart.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	fakeTorrentBytes := []byte("d8:announce19:http://tracker.test4:infod4:name8:test.cbzee")
	var uploadedTorrent []byte
	var uploadedCategory string
	var receivedMagnet string

	// Mock Prowlarr proxy server serving both raw .torrent bytes and a 302 -> magnet: redirect.
	prowlarrMux := http.NewServeMux()
	prowlarrMux.HandleFunc("/download/file.torrent", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/x-bittorrent")
		_, _ = w.Write(fakeTorrentBytes)
	})
	prowlarrMux.HandleFunc("/download/magnet", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "magnet:?xt=urn:btih:abcdef1234567890", http.StatusFound)
	})
	prowlarrSrv := httptest.NewServer(prowlarrMux)
	defer prowlarrSrv.Close()

	// Mock qBittorrent server accepting both multipart file uploads and URL form posts.
	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "ok"})
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/add", func(w http.ResponseWriter, r *http.Request) {
		ct := r.Header.Get("Content-Type")
		if strings.HasPrefix(ct, "multipart/form-data") {
			require.NoError(t, r.ParseMultipartForm(10<<20))
			uploadedCategory = r.FormValue("category")
			f, _, err := r.FormFile("torrents")
			require.NoError(t, err)
			defer func() { _ = f.Close() }()
			uploadedTorrent, err = io.ReadAll(f)
			require.NoError(t, err)
		} else {
			require.NoError(t, r.ParseForm())
			receivedMagnet = r.FormValue("urls")
		}
		_, _ = w.Write([]byte("Ok."))
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	svc := downloader.NewService(db, qbitSrv.Client())
	_, err = svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Username: "admin", Password: "secret", Category: "comics", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	// 1. HTTP .torrent URL -> fetched by Guttarr and uploaded as multipart bytes.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Les.Vieux.Fourneaux.T09.CBR",
		Protocol:    "torrent",
		DownloadURL: prowlarrSrv.URL + "/download/file.torrent",
	})
	require.NoError(t, err)
	assert.Equal(t, fakeTorrentBytes, uploadedTorrent)
	assert.Equal(t, "comics", uploadedCategory)

	// 2. HTTP URL redirecting to magnet: -> magnet URI sent to qBittorrent.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Les.Vieux.Fourneaux.T09.Magnet",
		Protocol:    "torrent",
		DownloadURL: prowlarrSrv.URL + "/download/magnet",
	})
	require.NoError(t, err)
	assert.Equal(t, "magnet:?xt=urn:btih:abcdef1234567890", receivedMagnet)
}

func TestQBittorrentStalledMappingAndSessionReuse(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "qbit-session.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	loginCalls := 0
	currentSID := "sid-1"
	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, _ *http.Request) {
		loginCalls++
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: currentSID, Path: "/"})
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/info", func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie("SID")
		if err != nil || c.Value != currentSID {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"hash": "h1", "name": "Active.T01.cbz", "state": "downloading", "progress": 0.4, "size": 1000, "dlspeed": 500000, "category": "guttarr"},
			{"hash": "h2", "name": "Young.Black.Jack.T01-T05", "state": "stalledDL", "progress": 0.0, "size": 4000, "dlspeed": 0, "category": "guttarr"},
			{"hash": "h3", "name": "Queued.T02.cbz", "state": "queuedDL", "progress": 0.0, "size": 2000, "dlspeed": 0, "category": "guttarr"},
			{"hash": "h4", "name": "Paused.T03.cbz", "state": "pausedDL", "progress": 0.2, "size": 2000, "dlspeed": 0, "category": "guttarr"},
			{"hash": "h5", "name": "Done.T04.cbz", "state": "stalledUP", "progress": 1.0, "size": 3000, "dlspeed": 0, "category": "guttarr"},
		})
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	svc := downloader.NewService(db, qbitSrv.Client())
	_, err = svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Username: "admin", Password: "secret", Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	// Poll 3 times: should reuse the cookie and login only once.
	var items []downloader.QueueItem
	for range 3 {
		items, err = svc.ListQueue(ctx)
		require.NoError(t, err)
	}
	assert.Equal(t, 1, loginCalls, "expected qBittorrent session cookie to be reused across polls")
	require.Len(t, items, 5)

	statusByID := make(map[string]string, len(items))
	for _, it := range items {
		statusByID[it.ID] = it.Status
	}
	assert.Equal(t, "downloading", statusByID["h1"])
	assert.Equal(t, "stalled", statusByID["h2"])
	assert.Equal(t, "queued", statusByID["h3"])
	assert.Equal(t, "paused", statusByID["h4"])
	assert.Equal(t, "completed", statusByID["h5"])

	// Simulate expired session cookie -> service must automatically re-login once and retry.
	currentSID = "sid-2"
	items, err = svc.ListQueue(ctx)
	require.NoError(t, err)
	assert.Len(t, items, 5)
	assert.Equal(t, 2, loginCalls, "expected automatic re-login after HTTP 403")
}

func TestListQueueWithStatusTracksClientFailures(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "queue-status.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/info":
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"hash": "ok1", "name": "Alix.T45.cbz", "state": "downloading", "progress": 0.5, "size": 1000, "dlspeed": 100, "category": "guttarr"},
			})
		}
	}))
	defer okSrv.Close()

	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer badSrv.Close()

	svc := downloader.NewService(db, okSrv.Client())
	_, err = svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "Healthy qBit", ClientType: "qbittorrent", URL: okSrv.URL,
		Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)
	badClient, err := svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "Broken qBit", ClientType: "qbittorrent", URL: badSrv.URL,
		Category: "guttarr", Priority: 2, Enabled: true,
	})
	require.NoError(t, err)

	rep, err := svc.ListQueueWithStatus(ctx)
	require.NoError(t, err)
	assert.Equal(t, 2, rep.QueriedCount)
	require.Len(t, rep.Items, 1)
	assert.Equal(t, "ok1", rep.Items[0].ID)
	require.Len(t, rep.FailedClients, 1)
	assert.Contains(t, rep.FailedClients, badClient.ID)
}
