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

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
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
		case "get_cats":
			_ = json.NewEncoder(w).Encode(map[string]any{"categories": []string{"*", "guttarr"}})
		case "addurl":
			_ = json.NewEncoder(w).Encode(map[string]any{"status": true})
		case "queue":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"queue": map[string]any{
					"kbpersec": "1024.0",
					"slots": []map[string]any{
						{"nzo_id": "sab-1", "filename": "Saga.067.CBZ", "status": "Downloading", "percentage": "80", "mb": "95", "cat": "guttarr"},
					},
				},
			})
		case "history":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"history": map[string]any{"slots": []any{}},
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
		case "listgroups", "history":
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

func TestSABnzbdQueueAndHistoryMergingAndCategoryValidation(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "sab-history.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	categories := []string{"*", "movies", "series"}
	var apiKeyErr string

	sabSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mode := r.URL.Query().Get("mode")
		switch mode {
		case "version":
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "4.5.1"})
		case "get_cats":
			if apiKeyErr != "" {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": false, "error": apiKeyErr})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"categories": categories})
		case "queue":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"queue": map[string]any{
					"kbpersec": "2048.5",
					"slots": []map[string]any{
						{"nzo_id": "nzo-dl", "filename": "Active.BD.T01", "status": "Downloading", "percentage": "45", "mb": "100", "cat": "guttarr"},
						{"nzo_id": "nzo-paused", "filename": "Paused.BD.T02", "status": "Paused", "percentage": "10", "mb": "50", "cat": "Guttarr"},
						{"nzo_id": "nzo-queued", "filename": "Queued.BD.T03", "status": "Queued", "percentage": "0", "mb": "80", "cat": "guttarr"},
						{"nzo_id": "nzo-other-cat", "filename": "Some.Movie.2026", "status": "Downloading", "percentage": "50", "mb": "1000", "cat": "movies"},
						{"nzo_id": "nzo-default-cat", "filename": "Fallback.Default", "status": "Downloading", "percentage": "50", "mb": "20", "cat": "*"},
					},
				},
			})
		case "history":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"history": map[string]any{
					"slots": []map[string]any{
						// Duplicate nzo_id already in active queue -> must be deduplicated.
						{"nzo_id": "nzo-dl", "name": "Active.BD.T01", "category": "guttarr", "status": "Completed", "bytes": 104857600, "storage": "/downloads/guttarr/Active.BD.T01", "completed": 1735459885},
						// Completed history item -> must appear with SavePath, SizeBytes, AddedAt, ProgressPct=100.
						{"nzo_id": "nzo-done", "name": "Iron Man - Titanium! 01 (2010)", "category": "guttarr", "status": "Completed", "bytes": 52428800, "storage": "/datas/medias/Downloads/nzb/completed/guttarr/Iron Man - Titanium! 01 (2010)", "completed": 1735459885},
						// Still post-processing in history -> must remain downloading (not completed yet).
						{"nzo_id": "nzo-unpack", "name": "Unpacking.Comic.T04", "category": "guttarr", "status": "Extracting", "bytes": 40000000, "storage": "/datas/medias/Downloads/nzb/intermediate/Unpacking.Comic.T04", "completed": 0},
						// Failed history item -> status error.
						{"nzo_id": "nzo-fail", "name": "Damaged.Comic.T05", "category": "guttarr", "status": "Failed", "bytes": 30000000, "storage": "", "completed": 1735459800},
						// Other category / fallback '*' -> must be filtered out.
						{"nzo_id": "nzo-series", "name": "TV.Show.S01E01", "category": "series", "status": "Completed", "bytes": 900000000, "storage": "/downloads/series/TV.Show.S01E01", "completed": 1735459885},
						{"nzo_id": "nzo-star", "name": "Uncategorized.Job", "category": "*", "status": "Completed", "bytes": 12345, "storage": "/downloads/Uncategorized.Job", "completed": 1735459885},
					},
				},
			})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer sabSrv.Close()

	svc := downloader.NewService(db, sabSrv.Client())
	sab, err := svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "SABnzbd", ClientType: "sabnzbd", URL: sabSrv.URL,
		APIKey: "secret-key", Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	// 1. Missing category in SABnzbd must fail TestClient with actionable guidance.
	_, err = svc.TestClient(ctx, sab.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "guttarr")
	assert.Contains(t, err.Error(), "Categories")

	// 2. Invalid API key reported by get_cats must fail TestClient.
	apiKeyErr = "API Key Incorrect"
	_, err = svc.TestClient(ctx, sab.ID)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "API Key Incorrect")
	apiKeyErr = ""

	// 3. Once category exists (case-insensitive match), TestClient succeeds.
	categories = []string{"*", "movies", "Guttarr"}
	ver, err := svc.TestClient(ctx, sab.ID)
	require.NoError(t, err)
	assert.Equal(t, "SABnzbd v4.5.1", ver)

	// 4. Unified queue returns both active queue slots and history slots for category guttarr.
	items, err := svc.ListQueue(ctx)
	require.NoError(t, err)
	require.Len(t, items, 6, "expected 3 active queue items + 3 history items (deduplicated & filtered)")

	byID := make(map[string]downloader.QueueItem, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}

	assert.Equal(t, "downloading", byID["nzo-dl"].Status)
	assert.InDelta(t, 45.0, byID["nzo-dl"].ProgressPct, 0.01)
	assert.Greater(t, byID["nzo-dl"].SpeedBytes, int64(2000000))

	assert.Equal(t, "paused", byID["nzo-paused"].Status)
	assert.Equal(t, int64(0), byID["nzo-paused"].SpeedBytes)

	assert.Equal(t, "queued", byID["nzo-queued"].Status)

	done := byID["nzo-done"]
	assert.Equal(t, "completed", done.Status)
	assert.Equal(t, "Iron Man - Titanium! 01 (2010)", done.Title)
	assert.Equal(t, 100.0, done.ProgressPct)
	assert.Equal(t, int64(52428800), done.SizeBytes)
	assert.Equal(t, "/datas/medias/Downloads/nzb/completed/guttarr/Iron Man - Titanium! 01 (2010)", done.SavePath)
	require.NotNil(t, done.AddedAt)
	assert.Equal(t, int64(1735459885), done.AddedAt.Unix())

	unpack := byID["nzo-unpack"]
	assert.Equal(t, "downloading", unpack.Status)
	assert.Less(t, unpack.ProgressPct, 100.0)

	assert.Equal(t, "error", byID["nzo-fail"].Status)
	assert.NotContains(t, byID, "nzo-other-cat")
	assert.NotContains(t, byID, "nzo-default-cat")
	assert.NotContains(t, byID, "nzo-series")
	assert.NotContains(t, byID, "nzo-star")
}

func TestNZBGetQueueAndHistoryMerging(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "nzbget-history.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	nzbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Method {
		case "listgroups":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": []map[string]any{
					{"NZBID": 10, "NZBName": "Active.Manga.T01", "Category": "guttarr", "Status": "DOWNLOADING", "FileSizeMB": 100, "RemainingSizeMB": 40, "DestDir": "/downloads/inter/Active.Manga.T01"},
					{"NZBID": 11, "NZBName": "Paused.Manga.T02", "Category": "guttarr", "Status": "PAUSED", "FileSizeMB": 50, "RemainingSizeMB": 50, "DestDir": "/downloads/inter/Paused.Manga.T02"},
					{"NZBID": 12, "NZBName": "Other.Cat", "Category": "movies", "Status": "DOWNLOADING", "FileSizeMB": 500, "RemainingSizeMB": 100, "DestDir": "/downloads/movies/Other"},
				},
			})
		case "history":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"result": []map[string]any{
					// Duplicate NZBID already in listgroups -> deduplicated.
					{"NZBID": 10, "Name": "Active.Manga.T01", "Category": "guttarr", "Kind": "NZB", "Status": "SUCCESS/ALL", "FileSizeMB": 100, "DestDir": "/downloads/done/Active.Manga.T01", "HistoryTime": 1735459900},
					// Completed with FinalDir preferred over DestDir.
					{"NZBID": 20, "Name": "Completed.BD.T03", "Category": "guttarr", "Kind": "NZB", "Status": "SUCCESS/ALL", "FileSizeMB": 80, "FileSizeLo": 83886080, "FileSizeHi": 0, "DestDir": "/downloads/inter/Completed.BD.T03", "FinalDir": "/downloads/completed/guttarr/Completed.BD.T03", "HistoryTime": 1735459950},
					// Failed item -> status error.
					{"NZBID": 21, "Name": "Broken.BD.T04", "Category": "guttarr", "Kind": "NZB", "Status": "FAILURE/UNPACK", "FileSizeMB": 60, "DestDir": "/downloads/inter/Broken.BD.T04", "HistoryTime": 1735459920},
					// Deleted or non-NZB entries -> skipped.
					{"NZBID": 22, "Name": "Deleted.BD.T05", "Category": "guttarr", "Kind": "NZB", "Status": "DELETED/MANUAL", "FileSizeMB": 60, "HistoryTime": 1735459910},
					{"NZBID": 23, "Name": "URL.Entry", "Category": "guttarr", "Kind": "URL", "Status": "FAILURE/FETCH", "FileSizeMB": 0, "HistoryTime": 1735459905},
					// Other category -> filtered out.
					{"NZBID": 24, "Name": "Other.Movie", "Category": "movies", "Kind": "NZB", "Status": "SUCCESS/ALL", "FileSizeMB": 1000, "FinalDir": "/downloads/movies/Other.Movie", "HistoryTime": 1735459960},
				},
			})
		}
	}))
	defer nzbSrv.Close()

	svc := downloader.NewService(db, nzbSrv.Client())
	_, err = svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "NZBGet", ClientType: "nzbget", URL: nzbSrv.URL,
		Username: "nzbget", Password: "secret", Category: "guttarr", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)

	items, err := svc.ListQueue(ctx)
	require.NoError(t, err)
	require.Len(t, items, 4)

	byID := make(map[string]downloader.QueueItem, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}

	assert.Equal(t, "downloading", byID["10"].Status)
	assert.InDelta(t, 60.0, byID["10"].ProgressPct, 0.01)
	assert.Equal(t, "paused", byID["11"].Status)

	done := byID["20"]
	assert.Equal(t, "completed", done.Status)
	assert.Equal(t, 100.0, done.ProgressPct)
	assert.Equal(t, int64(83886080), done.SizeBytes)
	assert.Equal(t, "/downloads/completed/guttarr/Completed.BD.T03", done.SavePath)
	require.NotNil(t, done.AddedAt)
	assert.Equal(t, int64(1735459950), done.AddedAt.Unix())

	assert.Equal(t, "error", byID["21"].Status)
	assert.NotContains(t, byID, "12")
	assert.NotContains(t, byID, "22")
	assert.NotContains(t, byID, "23")
	assert.NotContains(t, byID, "24")
}
