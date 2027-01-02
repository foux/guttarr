package amule_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/amule"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSessionLoginCacheAndSingleRetryOn401(t *testing.T) {
	var loginCalls atomic.Int32
	var statusCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/login":
			n := loginCalls.Add(1)
			assert.Equal(t, "true", r.URL.Query().Get("include_token"))
			var body map[string]string
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, "secret", body["password"])
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok-" + string(rune('0'+n)),
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case "/api/v1/status":
			call := statusCalls.Add(1)
			if call == 2 {
				// Simulate expired/revoked token once.
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"code": "unauthorized", "message": "expired"},
				})
				return
			}
			expected := "Bearer tok-1"
			if call >= 3 {
				expected = "Bearer tok-2"
			}
			assert.Equal(t, expected, r.Header.Get("Authorization"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ec_connected":         true,
				"search_all_supported": true,
				"ed2k":                 map[string]any{"state": "connected", "high_id": true},
				"kad":                  map[string]any{"state": "connected"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := amule.NewSessionManager(srv.Client())
	sess := mgr.Get("c1", srv.URL, "secret")

	st, err := sess.Status(context.Background())
	require.NoError(t, err)
	assert.True(t, st.ECConnected)
	assert.True(t, st.SearchAllSupported)
	assert.Equal(t, int32(1), loginCalls.Load())

	// Second call triggers 401 -> single re-login -> retry succeeds.
	st, err = sess.Status(context.Background())
	require.NoError(t, err)
	assert.True(t, st.ED2K.HighID)
	assert.Equal(t, int32(2), loginCalls.Load())
	assert.Equal(t, int32(3), statusCalls.Load())
}

func TestSession429DoesNotRetryLogin(t *testing.T) {
	var loginCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/login" {
			loginCalls.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]string{"code": "rate_limited", "message": "too many requests"},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	mgr := amule.NewSessionManager(srv.Client())
	sess := mgr.Get("c1", srv.URL, "wrong")
	_, err := sess.Status(context.Background())
	require.Error(t, err)
	var apiErr *amule.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
	assert.Equal(t, "rate_limited", apiErr.Code)
	assert.Equal(t, int32(1), loginCalls.Load())
}

func TestTestRejectsGuestRole(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/auth/login" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "guest-tok",
				"role":       "guest",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	mgr := amule.NewSessionManager(srv.Client())
	_, err := mgr.Get("c1", srv.URL, "guestpass").Test(context.Background())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "admin")
}

func TestEnsureCategoryAndAddLinks(t *testing.T) {
	var created atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case r.URL.Path == "/api/v1/categories" && r.Method == http.MethodGet:
			cats := []map[string]any{
				{"index": 0, "name": "Default", "save_path": "/incoming"},
			}
			if created.Load() {
				cats = append(cats, map[string]any{"index": 2, "name": "guttarr", "save_path": "/incoming"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"categories": cats, "total": len(cats)})
		case r.URL.Path == "/api/v1/categories" && r.Method == http.MethodPost:
			var body map[string]any
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, "guttarr", body["name"])
			_, hasSavePath := body["save_path"]
			assert.False(t, hasSavePath, "save_path should be omitted so aMule uses IncomingDir")
			created.Store(true)
			w.WriteHeader(http.StatusAccepted)
		case r.URL.Path == "/api/v1/downloads" && r.Method == http.MethodPost:
			var body struct {
				Links         []string `json:"links"`
				CategoryIndex uint32   `json:"category_index"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, uint32(2), body.CategoryIndex)
			if len(body.Links) == 1 && body.Links[0] == "ed2k://|file|dup.cbz|10|0123456789abcdef0123456789abcdef|/" {
				w.WriteHeader(http.StatusMultiStatus)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"results": []map[string]any{
						{
							"id":    body.Links[0],
							"ok":    false,
							"error": map[string]string{"code": "already_shared", "message": "already shared"},
						},
					},
				})
				return
			}
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{
					{"id": body.Links[0], "ok": true},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sess := amule.NewSessionManager(srv.Client()).Get("c1", srv.URL, "pw")
	cat, err := sess.EnsureCategory(context.Background(), "guttarr")
	require.NoError(t, err)
	assert.Equal(t, uint32(2), cat.Index)
	assert.Equal(t, "guttarr", cat.Name)

	err = sess.AddLinks(context.Background(), []string{"ed2k://|file|ok.cbz|10|0123456789abcdef0123456789abcdef|/"}, cat.Index)
	require.NoError(t, err)

	err = sess.AddLinks(context.Background(), []string{"ed2k://|file|dup.cbz|10|0123456789abcdef0123456789abcdef|/"}, cat.Index)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "already_shared")
}

func TestClearAndDeleteCompleted(t *testing.T) {
	hash := "8b54a3c20fae9e4b9f7e0c2c8c01b6b1"
	var deletedPayload map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case r.URL.Path == "/api/v1/downloads_clear_completed" && r.Method == http.MethodPost:
			var body map[string]string
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			if body["hash"] == "missing" {
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]string{"code": "not_found", "message": "gone"},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"results": []map[string]any{{"id": body["hash"], "ok": true}},
			})
		case r.URL.Path == "/api/v1/downloads/"+hash && r.Method == http.MethodGet:
			// Omit ecid to test fallback to /api/v1/shared/{hash}.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"hash":      hash,
				"name":      "Asterix.T01.cbz",
				"directory": "/incoming",
				"status":    "completed",
			})
		case r.URL.Path == "/api/v1/shared/"+hash && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ecid":      uint32(77),
				"hash":      hash,
				"name":      "Asterix.T01.cbz",
				"directory": "/incoming",
			})
		case r.URL.Path == "/api/v1/downloads/"+hash && r.Method == http.MethodDelete:
			require.NoError(t, json.NewDecoder(r.Body).Decode(&deletedPayload))
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/v1/downloads/missing" && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": map[string]string{"code": "not_found", "message": "gone"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sess := amule.NewSessionManager(srv.Client()).Get("c1", srv.URL, "pw")
	require.NoError(t, sess.ClearCompleted(context.Background(), hash))
	require.NoError(t, sess.ClearCompleted(context.Background(), "missing"))

	require.NoError(t, sess.DeleteCompleted(context.Background(), hash))
	require.NotNil(t, deletedPayload)
	ct, ok := deletedPayload["confirmed_target"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(77), ct["ecid"])
	assert.Equal(t, "Asterix.T01.cbz", ct["name"])
	assert.Equal(t, "/incoming", ct["directory"])
	assert.Equal(t, "completed", ct["status"])

	require.NoError(t, sess.DeleteCompleted(context.Background(), "missing"))
}

func TestSearchLifecycleAndBuildED2KLink(t *testing.T) {
	var deleted atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case r.URL.Path == "/api/v1/search" && r.Method == http.MethodPost:
			var body map[string]any
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			assert.Equal(t, "archive", body["file_type"])
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"search_id": 42, "state": "running"})
		case r.URL.Path == "/api/v1/search/42/results" && r.Method == http.MethodGet:
			assert.Equal(t, "300", r.URL.Query().Get("limit"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"search_id": 42,
				"results": []map[string]any{
					{
						"hash":       "8b54a3c20fae9e4b9f7e0c2c8c01b6b1",
						"name":       "Asterix T01.cbz",
						"size_bytes": 123456,
						"sources":    map[string]int{"total": 20, "complete": 8},
					},
				},
				"progress": map[string]any{"state": "finished", "type": "global", "percent": 100},
			})
		case r.URL.Path == "/api/v1/search/42" && r.Method == http.MethodDelete:
			deleted.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sess := amule.NewSessionManager(srv.Client()).Get("c1", srv.URL, "pw")
	info, err := sess.StartSearch(context.Background(), amule.SearchRequest{Query: "Asterix", Type: "global", FileType: "archive", MinSourceCount: 1})
	require.NoError(t, err)
	assert.Equal(t, uint64(42), info.SearchID)

	res, err := sess.GetSearchResults(context.Background(), info.SearchID)
	require.NoError(t, err)
	require.Len(t, res.Results, 1)
	assert.Equal(t, 8, res.Results[0].Sources.Complete)
	assert.Equal(t, "finished", res.Progress.State)

	require.NoError(t, sess.DeleteSearch(context.Background(), info.SearchID))
	assert.True(t, deleted.Load())

	link := amule.BuildED2KLink("Asterix T01|Spec.cbz", 123456, "8b54a3c20fae9e4b9f7e0c2c8c01b6b1")
	assert.Equal(t, "ed2k://|file|Asterix%20T01%7CSpec.cbz|123456|8B54A3C20FAE9E4B9F7E0C2C8C01B6B1|/", link)
}

func TestListDownloadsLimitAndTruncation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/login":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"token":      "tok",
				"role":       "admin",
				"expires_at": time.Now().Add(time.Hour).Unix(),
			})
		case "/api/v1/downloads":
			assert.Equal(t, "10000", r.URL.Query().Get("limit"))
			_ = json.NewEncoder(w).Encode(map[string]any{
				"downloads": []map[string]any{
					{"hash": "8b54a3c20fae9e4b9f7e0c2c8c01b6b1", "name": "a.cbz", "status": "downloading"},
				},
				"total": 2,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	sess := amule.NewSessionManager(srv.Client()).Get("c1", srv.URL, "pw")
	_, err := sess.ListDownloads(context.Background(), "all", nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "truncated")
}
