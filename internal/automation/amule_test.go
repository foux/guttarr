package automation_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/automation"
	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/library"
	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/guttarr/guttarr/internal/rootfolder"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAutoImportAMuleClearCompletedAndDeleteModes(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "amule-auto.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	incomingDir := filepath.Join(tmp, "amule-incoming")
	require.NoError(t, os.MkdirAll(libDir, 0o755))
	require.NoError(t, os.MkdirAll(incomingDir, 0o755))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  libDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00}.{Ext}",
	})
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(libDir, "Alix"), 0o755))

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-alix', ?, 'Alix', 'Alix', 'alix', 'bd', 'bedetheque', 'continuing', 'Casterman', 1948, 1, ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-alix', '1', 1, 'volume', 'Tome 1', '1956-01-01', 1, 'wanted', ?, ?),
		       ('iss-2', 'ser-alix', '2', 2, 'volume', 'Tome 2', '1957-01-01', 1, 'wanted', ?, ?)`,
		now, now, now, now)
	require.NoError(t, err)

	hash1 := "11111111111111111111111111111111"
	hash2 := "22222222222222222222222222222222"
	file1 := filepath.Join(incomingDir, "Alix.T01.FR.cbz")
	file2 := filepath.Join(incomingDir, "Alix.T02.FR.cbz")
	createMinimalCBZ(t, file1)
	createMinimalCBZ(t, file2)

	var mu sync.Mutex
	activeHash := hash1
	activeName := "Alix.T01.FR.cbz"
	var cleared []string
	var deleted []string
	var searchCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		curHash := activeHash
		curName := activeName
		mu.Unlock()

		switch {
		case r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case r.URL.Path == "/api/v1/categories":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"categories": []map[string]any{
					{"index": 0, "name": "Default", "save_path": incomingDir},
					{"index": 2, "name": "guttarr", "save_path": incomingDir},
				},
			})
		case r.URL.Path == "/api/v1/downloads" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"downloads": []map[string]any{
					{
						"hash":           curHash,
						"name":           curName,
						"size_bytes":     1024,
						"status":         "completed",
						"category_index": 2,
						"progress":       map[string]any{"percent": 100.0},
					},
				},
			})
		case r.URL.Path == "/api/v1/downloads/"+curHash && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ecid":      uint32(99),
				"hash":      curHash,
				"name":      curName,
				"directory": incomingDir,
				"status":    "completed",
			})
		case r.URL.Path == "/api/v1/downloads_clear_completed" && r.Method == http.MethodPost:
			var body map[string]string
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			mu.Lock()
			cleared = append(cleared, body["hash"])
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"results": []map[string]any{{"id": body["hash"], "ok": true}}})
		case r.URL.Path == "/api/v1/downloads/"+hash2 && r.Method == http.MethodDelete:
			var body struct {
				ConfirmedTarget map[string]any `json:"confirmed_target"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, float64(99), body.ConfirmedTarget["ecid"])
			assert.Equal(t, "completed", body.ConfirmedTarget["status"])
			mu.Lock()
			deleted = append(deleted, hash2)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/v1/search":
			searchCalls.Add(1)
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"search_id": 1, "state": "running"})
		case r.Method == http.MethodDelete && len(r.URL.Path) > len("/api/v1/search/"):
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dlSvc := downloader.NewService(db, srv.Client())
	idxSvc := indexer.NewService(db, srv.Client())
	idxSvc.SetEMulePollIntervalForTest(10 * time.Millisecond)
	fileSvc := files.NewService(db, nil)
	metaMgr := metadata.NewManager(db, nil)
	libSvc := library.NewService(db, metaMgr)
	autoSvc := automation.NewService(db, libSvc, fileSvc, idxSvc, dlSvc, nil, nil)

	client, err := dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name:             "aMule",
		ClientType:       "amule",
		URL:              srv.URL,
		Password:         "pw",
		Category:         "guttarr",
		PostImportAction: "clear_completed",
		Priority:         1,
		Enabled:          true,
	})
	require.NoError(t, err)

	// Enable eMule search with include_in_auto_search = false -> search_wanted must skip it.
	_, err = idxSvc.UpdateEMuleConfig(ctx, indexer.EMuleConfig{
		Enabled:              true,
		ClientID:             client.ID,
		SearchType:           "global",
		SearchTimeoutSeconds: 5,
		MinCompleteSources:   1,
		AllowedExtensions:    "cbz",
		IncludeInAutoSearch:  false,
	})
	require.NoError(t, err)

	_, err = autoSvc.RunTaskNow(ctx, "search_wanted")
	require.NoError(t, err)
	assert.Equal(t, int32(0), searchCalls.Load(), "search_wanted must skip eMule when include_in_auto_search is false")

	// Auto-import #1 under clear_completed -> imports file, records protocol='ed2k', calls clear_completed, keeps Incoming file.
	_, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, []string{hash1}, cleared)
	_, statErr := os.Stat(file1)
	assert.NoError(t, statErr, "clear_completed must keep the file in Incoming for sharing")
	_, libErr := os.Stat(filepath.Join(libDir, "Alix", "Alix - T01.cbz"))
	assert.NoError(t, libErr)

	var histProto string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT protocol FROM download_history WHERE issue_id = 'iss-1' LIMIT 1").Scan(&histProto))
	assert.Equal(t, "ed2k", histProto)

	// Switch to delete mode and import #2 -> calls DELETE /api/v1/downloads/{hash} with confirmed_target,
	// and does NOT delete the file locally via Guttarr's NZB cleanup path.
	_, err = dlSvc.UpdateClient(ctx, client.ID, downloader.ClientConfig{
		Name:             "aMule",
		URL:              srv.URL,
		Category:         "guttarr",
		PostImportAction: "delete",
		Priority:         1,
		Enabled:          true,
	})
	require.NoError(t, err)
	mu.Lock()
	activeHash = hash2
	activeName = "Alix.T02.FR.cbz"
	mu.Unlock()

	_, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, []string{hash2}, deleted)
	_, statErr = os.Stat(file2)
	assert.NoError(t, statErr, "amule delete delegates removal to aMule API instead of Guttarr local NZB deletion")
	_, libErr = os.Stat(filepath.Join(libDir, "Alix", "Alix - T02.cbz"))
	assert.NoError(t, libErr)
}

func TestAMuleDeleteRefusesProtectedLibraryPath(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "amule-guard.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	seriesDir := filepath.Join(libDir, "Alix")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  libDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00}.{Ext}",
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-alix', ?, 'Alix', 'Alix', 'alix', 'bd', 'bedetheque', 'continuing', 'Casterman', 1948, 1, ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-alix', '1', 1, 'volume', 'Tome 1', '1956-01-01', 1, 'wanted', ?, ?)`,
		now, now)
	require.NoError(t, err)

	// Incoming overlaps the protected library destination itself.
	file1 := filepath.Join(seriesDir, "Alix - T01.cbz")
	createMinimalCBZ(t, file1)
	hash1 := "11111111111111111111111111111111"

	var deleteCalls atomic.Int32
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
				"categories": []map[string]any{{"index": 2, "name": "guttarr", "save_path": seriesDir}},
			})
		case r.URL.Path == "/api/v1/downloads" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"downloads": []map[string]any{
					{
						"hash":           hash1,
						"name":           "Alix - T01.cbz",
						"size_bytes":     1024,
						"status":         "completed",
						"category_index": 2,
						"progress":       map[string]any{"percent": 100.0},
					},
				},
			})
		case r.URL.Path == "/api/v1/downloads/"+hash1 && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ecid":      uint32(99),
				"hash":      hash1,
				"name":      "Alix - T01.cbz",
				"directory": seriesDir,
				"status":    "completed",
			})
		case r.URL.Path == "/api/v1/downloads/"+hash1 && r.Method == http.MethodDelete:
			deleteCalls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dlSvc := downloader.NewService(db, srv.Client())
	fileSvc := files.NewService(db, nil)
	autoSvc := automation.NewService(db, nil, fileSvc, nil, dlSvc, nil, nil)

	_, err = dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name:             "aMule",
		ClientType:       "amule",
		URL:              srv.URL,
		Password:         "pw",
		Category:         "guttarr",
		PostImportAction: "delete",
		Priority:         1,
		Enabled:          true,
	})
	require.NoError(t, err)

	_, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, int32(0), deleteCalls.Load(), "must never invoke aMule DELETE when download path overlaps a protected library root")
	_, statErr := os.Stat(file1)
	assert.NoError(t, statErr)
}

func TestAMuleTransientDetailFailureDoesNotImportDecoyOrDeleteLibraryFile(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "amule-503-guard.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	libDir := filepath.Join(tmp, "library")
	seriesDir := filepath.Join(libDir, "Alix")
	catDir := filepath.Join(tmp, "incoming")
	require.NoError(t, os.MkdirAll(seriesDir, 0o755))
	require.NoError(t, os.MkdirAll(catDir, 0o755))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  libDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00}.{Ext}",
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-alix', ?, 'Alix', 'Alix', 'alix', 'bd', 'bedetheque', 'continuing', 'Casterman', 1948, 1, ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-alix', '1', 1, 'volume', 'Tome 1', '1956-01-01', 1, 'wanted', ?, ?)`,
		now, now)
	require.NoError(t, err)

	// Same-named decoy exists in category directory while the real download lives inside the protected library.
	decoyFile := filepath.Join(catDir, "Alix - T01.cbz")
	libFile := filepath.Join(seriesDir, "Alix - T01.cbz")
	createMinimalCBZ(t, decoyFile)
	createMinimalCBZ(t, libFile)
	hash1 := "22222222222222222222222222222222"

	var detailCalls atomic.Int32
	var deleteCalls atomic.Int32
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
				"categories": []map[string]any{{"index": 2, "name": "guttarr", "save_path": catDir}},
			})
		case r.URL.Path == "/api/v1/downloads" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"downloads": []map[string]any{
					{
						"hash":           hash1,
						"name":           "Alix - T01.cbz",
						"size_bytes":     1024,
						"status":         "completed",
						"category_index": 2,
						"progress":       map[string]any{"percent": 100.0},
					},
				},
			})
		case r.URL.Path == "/api/v1/downloads/"+hash1 && r.Method == http.MethodGet:
			if detailCalls.Add(1) == 1 {
				// First detail lookup fails transiently with 503.
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"code": "unavailable", "message": "temporary 503"},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ecid":      uint32(99),
				"hash":      hash1,
				"name":      "Alix - T01.cbz",
				"directory": seriesDir,
				"status":    "completed",
			})
		case r.URL.Path == "/api/v1/downloads/"+hash1 && r.Method == http.MethodDelete:
			deleteCalls.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dlSvc := downloader.NewService(db, srv.Client())
	fileSvc := files.NewService(db, nil)
	autoSvc := automation.NewService(db, nil, fileSvc, nil, dlSvc, nil, nil)

	_, err = dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name:             "aMule",
		ClientType:       "amule",
		URL:              srv.URL,
		Password:         "pw",
		Category:         "guttarr",
		PostImportAction: "delete",
		Priority:         1,
		Enabled:          true,
	})
	require.NoError(t, err)

	// Run 1 (detail returns 503): must neither import the decoy nor invoke DELETE.
	_, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, int32(0), deleteCalls.Load())
	var issueStatus string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT status FROM issues WHERE id = 'iss-1'").Scan(&issueStatus))
	assert.Equal(t, "wanted", issueStatus, "decoy file in category dir must not be imported when detail lookup failed")

	// Run 2 (detail recovers returning protected seriesDir): protected-library check blocks DELETE.
	_, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, int32(0), deleteCalls.Load())
	_, statErr := os.Stat(libFile)
	assert.NoError(t, statErr)
}

func TestAMulePendingCleanupRetainedAcrossTransientDetailFailure(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "amule-retry.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	incomingDir := filepath.Join(tmp, "incoming")
	libDir := filepath.Join(tmp, "library")
	require.NoError(t, os.MkdirAll(incomingDir, 0o755))
	require.NoError(t, os.MkdirAll(libDir, 0o755))

	rfSvc := rootfolder.NewService(db)
	rf, err := rfSvc.Create(ctx, rootfolder.CreateInput{
		Name:                  "BDs",
		Path:                  libDir,
		MediaType:             "bd",
		DefaultNamingTemplate: "{Series Title} - T{Issue:00}.{Ext}",
	})
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO series (id, root_folder_id, folder_name, title, sort_title, media_type, primary_metadata_provider, status, publisher, start_year, monitored, created_at, updated_at)
		VALUES ('ser-alix', ?, 'Alix', 'Alix', 'alix', 'bd', 'bedetheque', 'continuing', 'Casterman', 1948, 1, ?, ?)`,
		rf.ID, now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-1', 'ser-alix', '1', 1, 'volume', 'Tome 1', '1956-01-01', 1, 'wanted', ?, ?)`,
		now, now)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
		INSERT INTO issues (id, series_id, number, sort_order, issue_type, title, release_date, monitored, status, created_at, updated_at)
		VALUES ('iss-2', 'ser-alix', '2', 2, 'volume', 'Tome 2', '1957-01-01', 1, 'wanted', ?, ?)`,
		now, now)
	require.NoError(t, err)

	fileA := filepath.Join(incomingDir, "Alix.T01.FR.cbz")
	fileB := filepath.Join(incomingDir, "Alix.T02.FR.cbz")
	createMinimalCBZ(t, fileA)
	createMinimalCBZ(t, fileB)
	hashA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

	var failDetailA atomic.Bool
	var clearCallsA atomic.Int32
	var includeB atomic.Bool
	var clearedB atomic.Bool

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
				"categories": []map[string]any{{"index": 2, "name": "guttarr", "save_path": incomingDir}},
			})
		case r.URL.Path == "/api/v1/downloads" && r.Method == http.MethodGet:
			dls := []map[string]any{
				{
					"hash":           hashA,
					"name":           "Alix.T01.FR.cbz",
					"size_bytes":     1024,
					"status":         "completed",
					"category_index": 2,
					"progress":       map[string]any{"percent": 100.0},
				},
			}
			if includeB.Load() && !clearedB.Load() {
				dls = append(dls, map[string]any{
					"hash":           hashB,
					"name":           "Alix.T02.FR.cbz",
					"size_bytes":     1024,
					"status":         "completed",
					"category_index": 2,
					"progress":       map[string]any{"percent": 100.0},
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"downloads": dls})
		case r.URL.Path == "/api/v1/downloads/"+hashA && r.Method == http.MethodGet:
			if failDetailA.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"code": "unavailable", "message": "temporary 503"},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ecid":      uint32(10),
				"hash":      hashA,
				"name":      "Alix.T01.FR.cbz",
				"directory": incomingDir,
				"status":    "completed",
			})
		case r.URL.Path == "/api/v1/downloads/"+hashB && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ecid":      uint32(11),
				"hash":      hashB,
				"name":      "Alix.T02.FR.cbz",
				"directory": incomingDir,
				"status":    "completed",
			})
		case r.URL.Path == "/api/v1/downloads_clear_completed" && r.Method == http.MethodPost:
			var body map[string]string
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			if body["hash"] == hashA {
				if clearCallsA.Add(1) == 1 {
					w.WriteHeader(http.StatusInternalServerError)
					_ = json.NewEncoder(w).Encode(map[string]any{
						"error": map[string]string{"code": "internal", "message": "temporary failure"},
					})
					return
				}
			} else if body["hash"] == hashB {
				clearedB.Store(true)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{{"id": body["hash"], "ok": true}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dlSvc := downloader.NewService(db, srv.Client())
	fileSvc := files.NewService(db, nil)
	autoSvc := automation.NewService(db, nil, fileSvc, nil, dlSvc, nil, nil)

	_, err = dlSvc.CreateClient(ctx, downloader.ClientConfig{
		Name:             "aMule",
		ClientType:       "amule",
		URL:              srv.URL,
		Password:         "pw",
		Category:         "guttarr",
		PostImportAction: "clear_completed",
		Priority:         1,
		Enabled:          true,
	})
	require.NoError(t, err)

	// Run 1: A imports, clear_completed fails once -> queued in pendingPostImports.
	_, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, int32(1), clearCallsA.Load())

	// Run 2: A's detail lookup returns 503 while B completes and triggers retryPendingPostImports.
	// A is still in liveQueueKeys so its pending cleanup must be retained (not discarded).
	failDetailA.Store(true)
	includeB.Store(true)
	_, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, int32(1), clearCallsA.Load(), "must not retry A while its path is unresolved")

	// Run 3: A's detail lookup recovers -> pending clear_completed is retried and succeeds.
	failDetailA.Store(false)
	_, err = autoSvc.RunTaskNow(ctx, "import_completed")
	require.NoError(t, err)
	assert.Equal(t, int32(2), clearCallsA.Load(), "must retain and retry A's pending clear_completed after recovery")
}
