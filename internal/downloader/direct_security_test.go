package downloader

import (
	"archive/zip"
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makePayloadCBZ(t *testing.T, marker string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("page001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte("\xff\xd8\xff\xe0" + marker))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func waitDirectStatusInternal(t *testing.T, svc *Service, want string, timeout time.Duration) QueueItem {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		items, err := svc.ListQueue(context.Background())
		require.NoError(t, err)
		for _, it := range items {
			if it.ClientID == DirectClientID && it.Status == want {
				return it
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	items, _ := svc.ListQueue(context.Background())
	t.Fatalf("timed out waiting for status %q; queue=%+v", want, items)
	return QueueItem{}
}

func TestDirectDownloadRedirectAndProxySSRFBlocking(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_ssrf_real.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var articleHits, preRedirectHits atomic.Int32
	var portStr string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dc/ssrf/":
			articleHits.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<a href="http://getcomics.test:` + portStr + `/dls/redirect-me" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/dls/redirect-me":
			preRedirectHits.Add(1)
			http.Redirect(w, r, "http://127.0.0.1:9999/secret.cbz", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	srvHostPort := srv.Listener.Addr().String()
	_, portStr, err = net.SplitHostPort(srvHostPort)
	require.NoError(t, err)

	origLookup := lookupIPAddr
	origDialer := directBaseDialer
	origProxy := directProxyFunc
	t.Cleanup(func() {
		lookupIPAddr = origLookup
		directBaseDialer = origDialer
		directProxyFunc = origProxy
	})

	const fakePublicIP = "93.184.216.34"
	lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
		if host == "getcomics.test" {
			return []net.IPAddr{{IP: net.ParseIP(fakePublicIP)}}, nil
		}
		return origLookup(ctx, host)
	}
	directBaseDialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == net.JoinHostPort(fakePublicIP, portStr) {
			return (&net.Dialer{}).DialContext(ctx, network, srvHostPort)
		}
		return origDialer(ctx, network, addr)
	}
	directProxyFunc = func(_ *http.Request) (*url.URL, error) { return nil, nil }

	baseURL := "http://getcomics.test:" + portStr
	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, base_url = ?, max_concurrent = 1 WHERE id = 1`, baseURL)
	require.NoError(t, err)

	// Production SSRF protection remains enabled (allowPrivateDirect == false).
	svc := NewService(db, nil)
	svc.SetDataDir(tmp)
	svc.StartDirectManager(ctx)

	_, err = svc.GrabRelease(ctx, GrabInput{
		Title:       "SSRF Redirect Exercise",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: baseURL + "/dc/ssrf/",
	})
	require.NoError(t, err)

	errItem := waitDirectStatusInternal(t, svc, "error", 5*time.Second)
	assert.Contains(t, errItem.ErrorMessage, "private or local")
	assert.Equal(t, int32(1), articleHits.Load(), "article handler must be reached")
	assert.Equal(t, int32(1), preRedirectHits.Load(), "pre-redirect handler must be reached before blocking private redirect")
	require.NoError(t, svc.RemoveDirectDownload(ctx, errItem.ID, true))

	// Now configure an explicit local HTTP proxy:
	// 1) A PUBLIC destination must successfully pass through the local proxy (proxyHits == 1).
	// 2) A PRIVATE destination must be rejected with NO additional proxy request (proxyHits stays 1).
	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("proxied-ok"))
	}))
	defer proxySrv.Close()
	proxyURL, err := url.Parse(proxySrv.URL)
	require.NoError(t, err)
	directProxyFunc = func(_ *http.Request) (*url.URL, error) { return proxyURL, nil }

	client := svc.newDirectHTTPClient(true)
	pubReq, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/public-ok", nil)
	require.NoError(t, err)
	pubResp, err := client.Do(pubReq)
	require.NoError(t, err)
	_ = pubResp.Body.Close()
	assert.Equal(t, int32(1), proxyHits.Load(), "public destination must reach configured local proxy")

	privReq, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:9999/secret.cbz", nil)
	require.NoError(t, err)
	_, err = client.Do(privReq)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "private or local")
	assert.Equal(t, int32(1), proxyHits.Load(), "proxy must never receive requests for private destinations")
}

func TestDirectDownloadUnnamedZipPackAndThreeWayCollision(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_unnamed_zip.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Build a ZIP pack with 3 nested files sharing the exact same basename "Issue.cbz".
	var packBuf bytes.Buffer
	zw := zip.NewWriter(&packBuf)
	for _, tc := range []struct {
		path   string
		marker string
	}{
		{"a/Issue.cbz", "PAYLOAD-ONE"},
		{"b/Issue.cbz", "PAYLOAD-TWO"},
		{"c/Issue.cbz", "PAYLOAD-THREE"},
	} {
		w, err := zw.Create(tc.path)
		require.NoError(t, err)
		_, err = w.Write(makePayloadCBZ(t, tc.marker))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	packBytes := packBuf.Bytes()

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dc/pack/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dls/opaque-token-no-ext" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/dls/opaque-token-no-ext":
			// No Content-Disposition and no file extension in URL path!
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(packBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, base_url = ?, remove_completed = 0, max_concurrent = 1 WHERE id = 1`, srv.URL)
	require.NoError(t, err)

	svc := NewService(db, srv.Client())
	svc.SetDataDir(tmp)
	svc.SetAllowPrivateDirectDownloadsForTest(true)
	svc.StartDirectManager(ctx)

	_, err = svc.GrabRelease(ctx, GrabInput{
		Title:       "Series #1-3 (2025)",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/dc/pack/",
	})
	require.NoError(t, err)

	done := waitDirectStatusInternal(t, svc, "completed", 5*time.Second)

	// All 3 distinct files must be extracted with unique names and preserved payloads.
	b1, err := os.ReadFile(filepath.Join(done.SavePath, "Issue.cbz"))
	require.NoError(t, err)
	b2, err := os.ReadFile(filepath.Join(done.SavePath, "Issue_2.cbz"))
	require.NoError(t, err)
	b3, err := os.ReadFile(filepath.Join(done.SavePath, "Issue_3.cbz"))
	require.NoError(t, err)
	assert.Contains(t, string(b1), "PAYLOAD-ONE")
	assert.Contains(t, string(b2), "PAYLOAD-TWO")
	assert.Contains(t, string(b3), "PAYLOAD-THREE")
}

func TestDirectDownloadBodyIdleTimeoutAndRootChangeCleanup(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_idle_root.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	origIdle := directBodyIdleTimeout
	directBodyIdleTimeout = 150 * time.Millisecond
	t.Cleanup(func() { directBodyIdleTimeout = origIdle })

	stallRelease := make(chan struct{})
	defer close(stallRelease)
	cbzBytes := makePayloadCBZ(t, "OK")

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dc/stall/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/stall.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/dl/stall.cbz":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", "100000")
			_, _ = w.Write([]byte{'P', 'K', 0x03, 0x04})
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			select {
			case <-r.Context().Done():
			case <-stallRelease:
			}
		case "/dc/ok/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/ok.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/dl/ok.cbz":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(cbzBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	rootA := filepath.Join(tmp, "root-a")
	rootB := filepath.Join(tmp, "root-b")
	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, base_url = ?, download_dir = ?, remove_completed = 1, max_concurrent = 1, max_retries = 0 WHERE id = 1`,
		srv.URL, rootA)
	require.NoError(t, err)

	svc := NewService(db, srv.Client())
	svc.SetDataDir(tmp)
	svc.SetAllowPrivateDirectDownloadsForTest(true)
	svc.StartDirectManager(ctx)

	// 1. Stalled body stream must fail via idle read deadline and free the single FIFO slot.
	_, err = svc.GrabRelease(ctx, GrabInput{
		Title:       "Stalled Comic",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/dc/stall/",
	})
	require.NoError(t, err)

	stalled := waitDirectStatusInternal(t, svc, "error", 3*time.Second)
	assert.Contains(t, stalled.ErrorMessage, "timeout")
	require.NoError(t, svc.RemoveDirectDownload(ctx, stalled.ID, true))

	// 2. Download into rootA, then change config download_dir to rootB: post-import cleanup must still succeed.
	_, err = svc.GrabRelease(ctx, GrabInput{
		Title:       "Root Switch Comic",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/dc/ok/",
	})
	require.NoError(t, err)

	done := waitDirectStatusInternal(t, svc, "completed", 5*time.Second)
	assert.True(t, filepath.Dir(done.SavePath) == rootA)

	_, err = db.ExecContext(ctx, "UPDATE getcomics_config SET download_dir = ? WHERE id = 1", rootB)
	require.NoError(t, err)

	res, err := svc.PostImportAction(ctx, DirectClientID, done.ID)
	require.NoError(t, err)
	assert.True(t, res.RemovedFromClient)
	_, statErr := os.Stat(done.SavePath)
	assert.True(t, os.IsNotExist(statErr), "original rootA job folder must still be cleaned up after changing download_dir")
}
