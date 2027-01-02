package downloader_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/secretbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAMuleDownloaderFullFlow(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "guttarr.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var hasGuttarrCat atomic.Bool
	var clearedHash atomic.Value
	var deletedHash atomic.Value
	var addedLink atomic.Value
	var addedCatIdx atomic.Uint32

	completedHash := "8b54a3c20fae9e4b9f7e0c2c8c01b6b1"
	activeHash := "11111111111111111111111111111111"
	waitingHash := "22222222222222222222222222222222"
	pausedHash := "33333333333333333333333333333333"
	errorHash := "44444444444444444444444444444444"
	lastRecv := time.Date(2027, 1, 2, 6, 0, 0, 0, time.UTC).Unix()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "jwt-1",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"amuleapi_version": "3.2.0",
				"daemon_version":   "3.2.0",
			})
		case r.URL.Path == "/api/v1/status":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ec_connected":         true,
				"search_all_supported": true,
				"ed2k":                 map[string]any{"state": "connected", "high_id": true},
				"kad":                  map[string]any{"state": "connected"},
			})
		case r.URL.Path == "/api/v1/categories" && r.Method == http.MethodGet:
			cats := []map[string]any{{"index": 0, "name": "Default", "save_path": "/incoming"}}
			if hasGuttarrCat.Load() {
				cats = append(cats, map[string]any{"index": 3, "name": "guttarr", "save_path": "/incoming"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"categories": cats, "total": len(cats)})
		case r.URL.Path == "/api/v1/categories" && r.Method == http.MethodPost:
			hasGuttarrCat.Store(true)
			w.WriteHeader(http.StatusAccepted)
		case r.URL.Path == "/api/v1/downloads" && r.Method == http.MethodPost:
			var body struct {
				Links         []string `json:"links"`
				CategoryIndex uint32   `json:"category_index"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			addedLink.Store(body.Links[0])
			addedCatIdx.Store(body.CategoryIndex)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{{"id": body.Links[0], "ok": true}},
			})
		case r.URL.Path == "/api/v1/downloads" && r.Method == http.MethodGet:
			assert.Equal(t, "all", r.URL.Query().Get("status"))
			assert.Equal(t, "3", r.URL.Query().Get("category_index"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"downloads": []map[string]any{
					{
						"hash":                   activeHash,
						"name":                   "Active.T01.cbz",
						"size_bytes":             1000,
						"speed_bytes_per_second": 250,
						"status":                 "downloading",
						"category_index":         3,
						"last_received_at":       lastRecv,
						"progress":               map[string]any{"percent": 42.5},
					},
					{
						"hash":                   waitingHash,
						"name":                   "Waiting.T02.cbz",
						"size_bytes":             2000,
						"speed_bytes_per_second": 0,
						"status":                 "waiting",
						"category_index":         3,
						"progress":               map[string]any{"percent": 0.0},
					},
					{
						"hash":           pausedHash,
						"name":           "Paused.T03.cbz",
						"size_bytes":     3000,
						"status":         "paused",
						"category_index": 3,
						"progress":       map[string]any{"percent": 10.0},
					},
					{
						"hash":           errorHash,
						"name":           "Error.T04.cbz",
						"size_bytes":     4000,
						"status":         "insufficient_disk",
						"category_index": 3,
						"progress":       map[string]any{"percent": 50.0},
					},
					{
						"hash":           completedHash,
						"name":           "Asterix.T01.cbz",
						"size_bytes":     5000,
						"status":         "completed",
						"category_index": 3,
						"progress":       map[string]any{"percent": 100.0},
					},
				},
			})
		case r.URL.Path == "/api/v1/downloads/"+completedHash && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ecid":      uint32(55),
				"hash":      completedHash,
				"name":      "Asterix.T01.cbz",
				"directory": "/incoming/custom",
				"status":    "completed",
			})
		case r.URL.Path == "/api/v1/downloads_clear_completed" && r.Method == http.MethodPost:
			var body map[string]string
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			clearedHash.Store(body["hash"])
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"id": body["hash"], "ok": true}}})
		case r.URL.Path == "/api/v1/downloads/"+completedHash && r.Method == http.MethodDelete:
			deletedHash.Store(completedHash)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := downloader.NewService(db, srv.Client())
	key, err := secretbox.ParseKey("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef")
	require.NoError(t, err)
	box, err := secretbox.New(key)
	require.NoError(t, err)
	svc.SetSecretBox(box)

	created, err := svc.CreateClient(ctx, downloader.ClientConfig{
		Name:       "aMule",
		ClientType: "amule",
		URL:        srv.URL,
		Password:   "supersecret",
		Category:   "guttarr",
		Priority:   3,
		Enabled:    true,
	})
	require.NoError(t, err)
	assert.Equal(t, "amule", created.ClientType)
	assert.Equal(t, "clear_completed", created.PostImportAction)
	assert.True(t, created.HasSecret)
	assert.Empty(t, created.Password)
	assert.False(t, created.RemoveCompleted)
	assert.Empty(t, created.PostImportCategory)

	// Invalid post_import_action is rejected.
	_, err = svc.CreateClient(ctx, downloader.ClientConfig{
		Name:             "Bad",
		ClientType:       "amule",
		URL:              srv.URL,
		PostImportAction: "nuke",
		Enabled:          true,
	})
	require.Error(t, err)

	// Test connectivity.
	msg, err := svc.TestClient(ctx, created.ID)
	require.NoError(t, err)
	assert.Contains(t, msg, "aMule 3.2.0")
	assert.Contains(t, msg, "HighID")

	// Queue before category exists must return empty list without creating category.
	items, err := svc.ListQueue(ctx)
	require.NoError(t, err)
	assert.Empty(t, items)
	assert.False(t, hasGuttarrCat.Load())

	// Invalid ed2k URL rejected.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Bad",
		Protocol:    "ed2k",
		DownloadURL: "http://not-ed2k.example.com/file.cbz",
	})
	require.Error(t, err)

	// Valid ed2k URL creates category and adds link.
	validLink := "ed2k://|file|Asterix.T01.cbz|5000|" + completedHash + "|/"
	clientName, err := svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Asterix T01",
		Indexer:     "eMule (aMule)",
		Protocol:    "ed2k",
		DownloadURL: validLink,
	})
	require.NoError(t, err)
	assert.Equal(t, "aMule", clientName)
	assert.Equal(t, validLink, addedLink.Load())
	assert.Equal(t, uint32(3), addedCatIdx.Load())

	// Verify download_history protocol was stored as ed2k.
	var histProto string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT protocol FROM download_history LIMIT 1").Scan(&histProto))
	assert.Equal(t, "ed2k", histProto)

	// Queue returns all mapped statuses and exact file-level SavePath for completed items.
	items, err = svc.ListQueue(ctx)
	require.NoError(t, err)
	require.Len(t, items, 5)
	byID := make(map[string]downloader.QueueItem, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	assert.Equal(t, "downloading", byID[activeHash].Status)
	assert.Equal(t, 42.5, byID[activeHash].ProgressPct)
	assert.Equal(t, "/incoming", byID[activeHash].SavePath)
	require.NotNil(t, byID[activeHash].AddedAt)
	assert.Equal(t, "downloading", byID[waitingHash].Status)
	assert.Equal(t, "paused", byID[pausedHash].Status)
	assert.Equal(t, "error", byID[errorHash].Status)
	assert.Contains(t, byID[errorHash].ErrorMessage, "insufficient_disk")
	assert.Equal(t, "completed", byID[completedHash].Status)
	assert.Equal(t, "/incoming/custom/Asterix.T01.cbz", byID[completedHash].SavePath)

	// PostImportAction: default clear_completed.
	res, err := svc.PostImportAction(ctx, created.ID, completedHash)
	require.NoError(t, err)
	assert.True(t, res.RemovedFromClient)
	assert.False(t, res.ShouldCleanLocal)
	assert.Equal(t, completedHash, clearedHash.Load())

	// Update to delete mode while leaving password blank (preserved).
	updated, err := svc.UpdateClient(ctx, created.ID, downloader.ClientConfig{
		Name:             "aMule",
		URL:              srv.URL,
		Category:         "guttarr",
		PostImportAction: "delete",
		Priority:         3,
		Enabled:          true,
	})
	require.NoError(t, err)
	assert.Equal(t, "delete", updated.PostImportAction)
	assert.True(t, updated.HasSecret)

	res, err = svc.PostImportAction(ctx, created.ID, completedHash)
	require.NoError(t, err)
	assert.True(t, res.RemovedFromClient)
	assert.False(t, res.ShouldCleanLocal)
	assert.Equal(t, completedHash, deletedHash.Load())

	// Update to keep mode -> no-op.
	_, err = svc.UpdateClient(ctx, created.ID, downloader.ClientConfig{
		Name:             "aMule",
		URL:              srv.URL,
		Category:         "guttarr",
		PostImportAction: "keep",
		Priority:         3,
		Enabled:          true,
	})
	require.NoError(t, err)
	res, err = svc.PostImportAction(ctx, created.ID, completedHash)
	require.NoError(t, err)
	assert.False(t, res.RemovedFromClient)
	assert.False(t, res.ShouldCleanLocal)
}

func TestAMuleExplicitDefaultCategoryFiltersIndexZero(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "guttarr.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var seenCatIdx atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case "/api/v1/categories":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"categories": []map[string]any{{"index": 0, "name": "Default", "save_path": "/incoming"}},
			})
		case "/api/v1/downloads":
			seenCatIdx.Store(r.URL.Query().Get("category_index"))
			_ = json.NewEncoder(w).Encode(map[string]any{"downloads": []map[string]any{}, "total": 0})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := downloader.NewService(db, srv.Client())
	_, err = svc.CreateClient(ctx, downloader.ClientConfig{
		Name:       "aMule Default",
		ClientType: "amule",
		URL:        srv.URL,
		Password:   "pw",
		Category:   "default",
		Priority:   1,
		Enabled:    true,
	})
	require.NoError(t, err)

	_, err = svc.ListQueue(ctx)
	require.NoError(t, err)
	assert.Equal(t, "0", seenCatIdx.Load())
}

func TestAMuleQueueLeavesCompletedUnresolvedWhenDetailLookupFails(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "guttarr.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	hashFail := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashFallback := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case r.URL.Path == "/api/v1/categories":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"categories": []map[string]any{{"index": 1, "name": "guttarr", "save_path": "/incoming"}},
			})
		case r.URL.Path == "/api/v1/downloads" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"downloads": []map[string]any{
					{
						"hash":           hashFail,
						"name":           "Failing.T01.cbz",
						"size_bytes":     1000,
						"status":         "completed",
						"category_index": 1,
						"progress":       map[string]any{"percent": 100.0},
					},
					{
						"hash":           hashFallback,
						"name":           "EmptyDir.T02.cbz",
						"size_bytes":     2000,
						"status":         "completed",
						"category_index": 1,
						"progress":       map[string]any{"percent": 100.0},
					},
				},
			})
		case r.URL.Path == "/api/v1/downloads/"+hashFail && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]string{"code": "unavailable", "message": "temporary 503"},
			})
		case r.URL.Path == "/api/v1/downloads/"+hashFallback && r.Method == http.MethodGet:
			// Succeeds with empty directory -> keeps category fallback.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ecid":      uint32(12),
				"hash":      hashFallback,
				"name":      "EmptyDir.T02.cbz",
				"directory": "",
				"status":    "completed",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := downloader.NewService(db, srv.Client())
	_, err = svc.CreateClient(ctx, downloader.ClientConfig{
		Name:       "aMule",
		ClientType: "amule",
		URL:        srv.URL,
		Password:   "pw",
		Category:   "guttarr",
		Priority:   1,
		Enabled:    true,
	})
	require.NoError(t, err)

	items, err := svc.ListQueue(ctx)
	require.NoError(t, err)
	require.Len(t, items, 2)
	byID := make(map[string]downloader.QueueItem, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	assert.Equal(t, "downloading", byID[hashFail].Status, "failed detail lookup must leave item unresolved until next poll")
	assert.Empty(t, byID[hashFail].SavePath, "failed detail lookup must never guess category path")
	assert.Equal(t, "completed", byID[hashFallback].Status)
	assert.Equal(t, "/incoming/EmptyDir.T02.cbz", byID[hashFallback].SavePath)
}
