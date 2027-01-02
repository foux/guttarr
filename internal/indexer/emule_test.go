package indexer_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEMuleIndexerConfigAndSearch(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "guttarr.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var searchStarts atomic.Int32
	var searchDeletes atomic.Int32
	var lastSearchType atomic.Value
	var supportAll atomic.Bool
	supportAll.Store(false) // Exercise "all" -> "global" fallback first.
	var returnRunning atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
				"search_all_supported": supportAll.Load(),
				"ed2k":                 map[string]any{"state": "connected", "high_id": true},
				"kad":                  map[string]any{"state": "connected"},
			})
		case r.URL.Path == "/api/v1/search" && r.Method == http.MethodPost:
			n := searchStarts.Add(1)
			var req map[string]any
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			lastSearchType.Store(req["type"])
			assert.Equal(t, "archive", req["file_type"])
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"search_id": n, "state": "running"})
		case r.Method == http.MethodGet && len(r.URL.Path) > len("/api/v1/search/"):
			state := "finished"
			if returnRunning.Load() {
				state = "running"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"search_id": 1,
				"results": []map[string]any{
					{
						"hash":       "0123456789abcdef0123456789abcdef",
						"name":       "Asterix.T01.Asterix.le.Gaulois.FR.cbz",
						"size_bytes": 55000000,
						"sources":    map[string]int{"total": 20, "complete": 5},
					},
					{
						"hash":       "cccccccccccccccccccccccccccccccc",
						"name":       "Asterix.T02.KadOnly.cbz",
						"size_bytes": 42000000,
						"sources":    map[string]int{"total": 2, "complete": 0}, // Kad hit: kept via max(complete, total)
					},
					{
						"hash":       "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
						"name":       "Asterix.T01.ZeroSources.cbz",
						"size_bytes": 40000000,
						"sources":    map[string]int{"total": 0, "complete": 0}, // filtered by min_complete_sources=1
					},
					{
						"hash":       "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
						"name":       "Asterix.T01.Movie.avi",
						"size_bytes": 700000000,
						"sources":    map[string]int{"total": 50, "complete": 12}, // filtered by extension
					},
				},
				"progress": map[string]any{"state": state, "percent": 100},
			})
		case r.Method == http.MethodDelete && len(r.URL.Path) > len("/api/v1/search/"):
			searchDeletes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Seed enabled aMule download client.
	_, err = db.ExecContext(ctx, `
		INSERT INTO download_clients (id, name, client_type, url, password, category, priority, enabled)
		VALUES ('amule-1', 'aMule', 'amule', ?, 'pw', 'guttarr', 1, 1)`, srv.URL)
	require.NoError(t, err)

	svc := indexer.NewService(db, srv.Client())
	svc.SetEMulePollIntervalForTest(15 * time.Millisecond)

	// Default config is disabled and excluded from auto-search.
	cfg, err := svc.GetEMuleConfig(ctx)
	require.NoError(t, err)
	assert.False(t, cfg.Enabled)
	assert.False(t, cfg.IncludeInAutoSearch)
	assert.Equal(t, "all", cfg.SearchType)
	assert.Equal(t, "archive", cfg.FileType)
	assert.Equal(t, 12, cfg.SearchTimeoutSeconds)
	assert.Equal(t, 1, cfg.MinCompleteSources)

	// Validation rejects invalid search_type and file_type.
	_, err = svc.UpdateEMuleConfig(ctx, indexer.EMuleConfig{Enabled: true, SearchType: "bogus"})
	require.Error(t, err)
	_, err = svc.UpdateEMuleConfig(ctx, indexer.EMuleConfig{Enabled: true, SearchType: "all", FileType: "video"})
	require.Error(t, err)

	// Save valid config with extension normalization.
	saved, err := svc.UpdateEMuleConfig(ctx, indexer.EMuleConfig{
		Enabled:              true,
		ClientID:             "amule-1",
		SearchType:           "all",
		FileType:             "archive",
		SearchTimeoutSeconds: 5,
		MinCompleteSources:   1,
		AllowedExtensions:    ".CBZ, cbr , .PDF",
		IncludeInAutoSearch:  false,
	})
	require.NoError(t, err)
	assert.Equal(t, "cbz,cbr,pdf", saved.AllowedExtensions)

	// TestEMule reports connection & fallback capability cleanly.
	msg, err := svc.TestEMule(ctx)
	require.NoError(t, err)
	assert.Contains(t, msg, "aMule 3.2.0")
	assert.Contains(t, msg, "HighID")
	assert.Contains(t, msg, "fallback")

	// FetchRSSFeed must NEVER hit aMule.
	rels, err := svc.FetchRSSFeed(ctx)
	require.NoError(t, err)
	assert.Empty(t, rels)
	assert.Equal(t, int32(0), searchStarts.Load())

	// AutoSearch=true must skip eMule when include_in_auto_search is false.
	res, err := svc.SearchSmart(ctx, indexer.SearchOptions{Query: "Asterix 01", AutoSearch: true})
	require.NoError(t, err)
	assert.Empty(t, res.Releases)
	assert.Equal(t, int32(0), searchStarts.Load())

	// Interactive search falls back from "all" to "global", keeps Kad-only hits (complete=0, total=2),
	// filters extensions & 0-source hits, and cleans up search slot.
	res, err = svc.SearchSmart(ctx, indexer.SearchOptions{Query: "Asterix 01", Smart: true})
	require.NoError(t, err)
	assert.Equal(t, "global", lastSearchType.Load())
	assert.Equal(t, int32(1), searchStarts.Load(), "SearchSmart must issue only one query to eMule")
	assert.Equal(t, int32(1), searchDeletes.Load())
	require.Len(t, res.Releases, 2)
	assert.Equal(t, "ed2k:0123456789abcdef0123456789abcdef", res.Releases[0].GUID)
	assert.Equal(t, 5, res.Releases[0].Seeders)
	assert.Equal(t, 20, res.Releases[0].Peers)
	assert.Equal(t, "ed2k:cccccccccccccccccccccccccccccccc", res.Releases[1].GUID)
	assert.Equal(t, 0, res.Releases[1].Seeders)
	assert.Equal(t, 2, res.Releases[1].Peers)
	assert.Contains(t, res.Releases[0].DownloadURL, "ed2k://|file|")

	// Enable search_all_supported and verify "all" is used + partial hits returned on timeout with cleanup.
	supportAll.Store(true)
	returnRunning.Store(true)
	shortCtx, cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer cancel()
	res, err = svc.SearchSmart(shortCtx, indexer.SearchOptions{Query: "Asterix 01", Smart: false})
	require.NoError(t, err)
	assert.Equal(t, "all", lastSearchType.Load())
	assert.Equal(t, int32(2), searchStarts.Load())
	assert.Equal(t, int32(2), searchDeletes.Load(), "search slot must be deleted even when context times out")
	require.Len(t, res.Releases, 2)
}

func TestEMuleStopsPollingOn429(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "guttarr.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var statusCalls, resultCalls, deleteCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case r.URL.Path == "/api/v1/status":
			statusCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ec_connected":         true,
				"search_all_supported": true,
			})
		case r.URL.Path == "/api/v1/search" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"search_id": 9, "state": "running"})
		case r.Method == http.MethodGet && len(r.URL.Path) > len("/api/v1/search/"):
			resultCalls.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]string{"code": "rate_limited", "message": "slow down"},
			})
		case r.Method == http.MethodDelete && len(r.URL.Path) > len("/api/v1/search/"):
			deleteCalls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		INSERT INTO download_clients (id, name, client_type, url, password, category, priority, enabled)
		VALUES ('amule-1', 'aMule', 'amule', ?, 'pw', 'guttarr', 1, 1)`, srv.URL)
	require.NoError(t, err)

	svc := indexer.NewService(db, srv.Client())
	svc.SetEMulePollIntervalForTest(5 * time.Millisecond)
	_, err = svc.UpdateEMuleConfig(ctx, indexer.EMuleConfig{
		Enabled:              true,
		ClientID:             "amule-1",
		SearchType:           "all",
		FileType:             "archive",
		SearchTimeoutSeconds: 5,
		MinCompleteSources:   1,
		AllowedExtensions:    "cbz",
	})
	require.NoError(t, err)

	res, err := svc.SearchSmart(ctx, indexer.SearchOptions{Query: "Batman", Smart: false})
	require.NoError(t, err)
	assert.Empty(t, res.Releases)
	assert.Equal(t, int32(1), resultCalls.Load(), "must stop polling immediately after HTTP 429")
	assert.Equal(t, int32(1), deleteCalls.Load())
}

func TestEMuleNumberedSmartSearchSelectsSeriesWideQuery(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "guttarr.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO root_folders (id, name, path, media_type, default_metadata_provider, created_at)
		VALUES ('rf-1', 'BDs', '/tmp/bds', 'bd', 'bedetheque', ?)`, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, monitored, created_at, updated_at)
		VALUES ('ser-1', 'rf-1', 'Asterix', 'Asterix', 'asterix', 'bd', 'bedetheque', 'continuing', 1, ?, ?)`, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-1', '1', 1, 'volume', 'Asterix le Gaulois', 1, 'wanted', ?, ?)`, now, now)
	require.NoError(t, err)

	var searchStarts atomic.Int32
	var receivedQueries []string
	var qMu sync.Mutex

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case r.URL.Path == "/api/v1/status":
			_ = json.NewEncoder(w).Encode(map[string]any{"ec_connected": true, "search_all_supported": true})
		case r.URL.Path == "/api/v1/search" && r.Method == http.MethodPost:
			searchStarts.Add(1)
			var req struct {
				Query string `json:"query"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			qMu.Lock()
			receivedQueries = append(receivedQueries, req.Query)
			qMu.Unlock()
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"search_id": 1, "state": "running"})
		case r.Method == http.MethodGet && len(r.URL.Path) > len("/api/v1/search/"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"search_id": 1,
				"results":   []map[string]any{},
				"progress":  map[string]any{"state": "finished", "percent": 100},
			})
		case r.Method == http.MethodDelete && len(r.URL.Path) > len("/api/v1/search/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		INSERT INTO download_clients (id, name, client_type, url, password, category, priority, enabled)
		VALUES ('amule-1', 'aMule', 'amule', ?, 'pw', 'guttarr', 1, 1)`, srv.URL)
	require.NoError(t, err)

	svc := indexer.NewService(db, srv.Client())
	svc.SetEMulePollIntervalForTest(5 * time.Millisecond)
	_, err = svc.UpdateEMuleConfig(ctx, indexer.EMuleConfig{
		Enabled:              true,
		ClientID:             "amule-1",
		SearchType:           "all",
		FileType:             "archive",
		SearchTimeoutSeconds: 5,
		MinCompleteSources:   1,
		AllowedExtensions:    "cbz",
	})
	require.NoError(t, err)

	_, err = svc.SearchSmart(ctx, indexer.SearchOptions{
		SeriesID: "ser-1",
		IssueID:  "iss-1",
		Smart:    true,
	})
	require.NoError(t, err)
	assert.Equal(t, int32(1), searchStarts.Load(), "must still execute only one eMule query")
	qMu.Lock()
	defer qMu.Unlock()
	require.Equal(t, []string{"Asterix"}, receivedQueries, "numbered smart search must send the broad series-wide query to eMule")
}

func TestEMuleSearchTimeoutIncludesSemaphoreWait(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "guttarr.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	firstInResults := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	var releaseOnce sync.Once
	var searchStarts atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case r.URL.Path == "/api/v1/search" && r.Method == http.MethodPost:
			n := searchStarts.Add(1)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"search_id": n, "state": "running"})
		case r.Method == http.MethodGet && len(r.URL.Path) > len("/api/v1/search/"):
			select {
			case firstInResults <- struct{}{}:
			default:
			}
			<-releaseFirst
			_ = json.NewEncoder(w).Encode(map[string]any{
				"search_id": 1,
				"results":   []map[string]any{},
				"progress":  map[string]any{"state": "finished", "percent": 100},
			})
		case r.Method == http.MethodDelete && len(r.URL.Path) > len("/api/v1/search/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		INSERT INTO download_clients (id, name, client_type, url, password, category, priority, enabled)
		VALUES ('amule-1', 'aMule', 'amule', ?, 'pw', 'guttarr', 1, 1)`, srv.URL)
	require.NoError(t, err)

	svc := indexer.NewService(db, srv.Client())
	svc.SetEMulePollIntervalForTest(10 * time.Millisecond)
	// Minimum allowed SearchTimeoutSeconds is 5; use 5s on first search, and verify a second
	// queued search respects a short deadline without hanging until the first finishes.
	_, err = svc.UpdateEMuleConfig(ctx, indexer.EMuleConfig{
		Enabled:              true,
		ClientID:             "amule-1",
		SearchType:           "global",
		FileType:             "archive",
		SearchTimeoutSeconds: 5,
		MinCompleteSources:   1,
		AllowedExtensions:    "cbz",
	})
	require.NoError(t, err)

	var wg sync.WaitGroup
	defer func() {
		releaseOnce.Do(func() { close(releaseFirst) })
		wg.Wait()
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = svc.SearchSmart(ctx, indexer.SearchOptions{Query: "First", Smart: false})
	}()
	select {
	case <-firstInResults:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for first search to reach results handler")
	}

	// Update timeout to 5s (minimum valid) — wait: also verify Status respects searchCtx deadline
	// by blocking on semaphore with a 150ms parent context AND checking no second StartSearch runs.
	secondCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := svc.SearchSmart(secondCtx, indexer.SearchOptions{Query: "Second", Smart: false})
	elapsed := time.Since(start)
	require.NoError(t, err)
	assert.Empty(t, res.Releases)
	assert.Less(t, elapsed, time.Second)
	assert.Equal(t, int32(1), searchStarts.Load(), "timed-out queued search must not start a second aMule search")
}
