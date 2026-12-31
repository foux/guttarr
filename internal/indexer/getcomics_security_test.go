package indexer

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetComicsSearchBlocksPrivateRedirectAndProxyTarget(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "gc_ssrf.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var preRedirectHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		preRedirectHits.Add(1)
		http.Redirect(w, r, "http://127.0.0.1:9999/internal-secret", http.StatusFound)
	}))
	defer srv.Close()

	srvHostPort := srv.Listener.Addr().String()
	_, srvPort, err := net.SplitHostPort(srvHostPort)
	require.NoError(t, err)

	origLookup := getComicsLookupIP
	origDialer := getComicsBaseDialer
	origProxy := getComicsProxyFunc
	t.Cleanup(func() {
		getComicsLookupIP = origLookup
		getComicsBaseDialer = origDialer
		getComicsProxyFunc = origProxy
	})

	const fakePublicIP = "93.184.216.34"
	getComicsLookupIP = func(_ context.Context, host string) ([]net.IPAddr, error) {
		if host == "getcomics.test" {
			return []net.IPAddr{{IP: net.ParseIP(fakePublicIP)}}, nil
		}
		return origLookup(context.Background(), host)
	}
	getComicsBaseDialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr == net.JoinHostPort(fakePublicIP, srvPort) {
			return (&net.Dialer{}).DialContext(ctx, network, srvHostPort)
		}
		return origDialer(ctx, network, addr)
	}
	getComicsProxyFunc = func(_ *http.Request) (*url.URL, error) { return nil, nil }

	svc := NewService(db, nil)
	_, err = svc.UpdateGetComicsConfig(ctx, GetComicsConfig{
		Enabled:         true,
		BaseURL:         "http://getcomics.test:" + srvPort,
		RemoveCompleted: true,
		MaxConcurrent:   1,
	})
	require.NoError(t, err)

	// 1. Initial public host is reached, then its redirect to 127.0.0.1 is blocked.
	_, err = svc.TestGetComics(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "private or local")
	assert.Equal(t, int32(1), preRedirectHits.Load(), "pre-redirect handler must have been reached")

	// 2. With an explicit local proxy configured, a PUBLIC destination must reach the proxy,
	//    while a PRIVATE destination must be rejected with zero additional proxy hits.
	var proxyHits atomic.Int32
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxyHits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = w.Write([]byte(`<html><body></body></html>`))
	}))
	defer proxySrv.Close()
	proxyURL, err := url.Parse(proxySrv.URL)
	require.NoError(t, err)
	getComicsProxyFunc = func(_ *http.Request) (*url.URL, error) { return proxyURL, nil }

	// Public destination via local proxy succeeds and hits proxySrv.
	_, err = svc.TestGetComics(ctx)
	require.NoError(t, err)
	assert.Equal(t, int32(1), proxyHits.Load(), "public destination must reach configured local proxy")

	// Private destination via the same local proxy is blocked before contacting the proxy.
	_, err = svc.UpdateGetComicsConfig(ctx, GetComicsConfig{
		Enabled:         true,
		BaseURL:         "http://127.0.0.1:9999",
		RemoveCompleted: true,
		MaxConcurrent:   1,
	})
	require.NoError(t, err)

	_, err = svc.TestGetComics(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "private or local")
	assert.Equal(t, int32(1), proxyHits.Load(), "proxy must never receive requests for private targets")
}
