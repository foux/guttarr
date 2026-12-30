package downloader_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateClientAndPostImportActions(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "dl-post-import.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// --- 1. Mock qBittorrent: first setCategory returns 409 (category missing) -> createCategory -> retry succeeds ---
	var qbitMu sync.Mutex
	var createdCat, movedHash, movedCat string
	categories := map[string]bool{"guttarr": true}
	qbitMux := http.NewServeMux()
	qbitMux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		if r.FormValue("username") != "admin" || r.FormValue("password") != "secret-pass" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("Fails."))
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: "valid-sid", Path: "/"})
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/createCategory", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		qbitMu.Lock()
		createdCat = r.FormValue("category")
		categories[createdCat] = true
		qbitMu.Unlock()
		_, _ = w.Write([]byte("Ok."))
	})
	qbitMux.HandleFunc("/api/v2/torrents/setCategory", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		cat := r.FormValue("category")
		qbitMu.Lock()
		exists := categories[cat]
		if exists {
			movedHash = r.FormValue("hashes")
			movedCat = cat
		}
		qbitMu.Unlock()
		if !exists {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte("Category does not exist"))
			return
		}
		_, _ = w.Write([]byte("Ok."))
	})
	qbitSrv := httptest.NewServer(qbitMux)
	defer qbitSrv.Close()

	// --- 2. Mock SABnzbd history delete ---
	var sabDeletedID, sabDelFiles string
	sabSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("apikey") != "sab-key-123" {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": false, "error": "invalid api key"})
			return
		}
		if q.Get("mode") == "history" && q.Get("name") == "delete" {
			sabDeletedID = q.Get("value")
			sabDelFiles = q.Get("del_files")
			_ = json.NewEncoder(w).Encode(map[string]any{"status": true})
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer sabSrv.Close()

	// --- 3. Mock NZBGet JSON-RPC HistoryFinalDelete ---
	var nzbMethod, nzbAction string
	var nzbDeletedID int
	nzbSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Method string `json:"method"`
			Params []any  `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		nzbMethod = req.Method
		if req.Method == "editqueue" && len(req.Params) >= 4 {
			nzbAction, _ = req.Params[0].(string)
			if ids, ok := req.Params[3].([]any); ok && len(ids) == 1 {
				if f, ok := ids[0].(float64); ok {
					nzbDeletedID = int(f)
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"version": "1.1", "result": true})
			return
		}
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer nzbSrv.Close()

	svc := downloader.NewService(db, qbitSrv.Client())

	// Create qBittorrent client without post_import_category initially.
	qbit, err := svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "qBittorrent", ClientType: "qbittorrent", URL: qbitSrv.URL,
		Username: "admin", Password: "secret-pass", Category: "guttarr",
		Priority: 1, Enabled: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "", qbit.PostImportCategory)
	assert.False(t, qbit.RemoveCompleted)
	assert.True(t, qbit.HasSecret)

	// No-op when post_import_category is empty.
	noopRes, err := svc.PostImportAction(ctx, qbit.ID, "abc123")
	require.NoError(t, err)
	assert.Equal(t, "", noopRes.MovedCategory)

	// Reject same post_import_category as category on update.
	_, err = svc.UpdateClient(ctx, qbit.ID, downloader.ClientConfig{
		Name: "qBittorrent", URL: qbitSrv.URL, Username: "admin",
		Category: "guttarr", PostImportCategory: "GUTTARR", Priority: 1, Enabled: true,
	})
	require.Error(t, err)

	// Update qBittorrent in place with blank password -> preserves existing password and sets post_import_category!
	updatedQBit, err := svc.UpdateClient(ctx, qbit.ID, downloader.ClientConfig{
		Name: "qBittorrent Main", URL: qbitSrv.URL, Username: "admin", Password: "",
		Category: "guttarr", PostImportCategory: "guttarr-imported", Priority: 1, Enabled: true,
	})
	require.NoError(t, err)
	assert.Equal(t, "qBittorrent Main", updatedQBit.Name)
	assert.Equal(t, "guttarr-imported", updatedQBit.PostImportCategory)
	assert.True(t, updatedQBit.HasSecret)

	// Trigger post-import move -> auto-creates "guttarr-imported" on 409 and moves torrent hash!
	qbitRes, err := svc.PostImportAction(ctx, qbit.ID, "deadbeef01")
	require.NoError(t, err)
	assert.Equal(t, "guttarr-imported", qbitRes.MovedCategory)
	assert.False(t, qbitRes.ShouldCleanLocal)
	assert.Equal(t, "guttarr-imported", createdCat)
	assert.Equal(t, "deadbeef01", movedHash)
	assert.Equal(t, "guttarr-imported", movedCat)

	// Create SABnzbd client with RemoveCompleted=true.
	sab, err := svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "SABnzbd", ClientType: "sabnzbd", URL: sabSrv.URL,
		APIKey: "sab-key-123", Category: "guttarr", RemoveCompleted: true,
		Priority: 2, Enabled: true,
	})
	require.NoError(t, err)
	assert.True(t, sab.RemoveCompleted)

	sabRes, err := svc.PostImportAction(ctx, sab.ID, "SABnzbd_nzo_xyz99")
	require.NoError(t, err)
	assert.True(t, sabRes.RemovedFromClient)
	assert.True(t, sabRes.ShouldCleanLocal)
	assert.Equal(t, "SABnzbd_nzo_xyz99", sabDeletedID)
	assert.Equal(t, "1", sabDelFiles)

	// Update SABnzbd with RemoveCompleted=false and blank APIKey -> preserves API key, PostImportAction becomes no-op.
	sabUpdated, err := svc.UpdateClient(ctx, sab.ID, downloader.ClientConfig{
		Name: "SABnzbd", URL: sabSrv.URL, APIKey: "",
		Category: "guttarr", RemoveCompleted: false, Priority: 2, Enabled: true,
	})
	require.NoError(t, err)
	assert.False(t, sabUpdated.RemoveCompleted)
	assert.True(t, sabUpdated.HasSecret)
	sabDeletedID = ""
	sabNoop, err := svc.PostImportAction(ctx, sab.ID, "SABnzbd_nzo_keep")
	require.NoError(t, err)
	assert.False(t, sabNoop.RemovedFromClient)
	assert.Equal(t, "", sabDeletedID)

	// Create NZBGet client with RemoveCompleted=true.
	nzb, err := svc.CreateClient(ctx, downloader.ClientConfig{
		Name: "NZBGet", ClientType: "nzbget", URL: nzbSrv.URL,
		Username: "nzbget", Password: "pw", Category: "guttarr", RemoveCompleted: true,
		Priority: 3, Enabled: true,
	})
	require.NoError(t, err)
	nzbRes, err := svc.PostImportAction(ctx, nzb.ID, "42")
	require.NoError(t, err)
	assert.True(t, nzbRes.RemovedFromClient)
	assert.True(t, nzbRes.ShouldCleanLocal)
	assert.Equal(t, "editqueue", nzbMethod)
	assert.Equal(t, "HistoryFinalDelete", nzbAction)
	assert.Equal(t, 42, nzbDeletedID)
}
