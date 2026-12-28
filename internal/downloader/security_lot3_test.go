package downloader

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestFetchTorrentOrMagnetSizeAndBencodeValidation(t *testing.T) {
	validTorrent := []byte("d8:announce19:http://tracker.test4:infod4:name8:test.cbzee")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/valid.torrent":
			_, _ = w.Write(validTorrent)
		case "/html":
			_, _ = w.Write([]byte("<html><body>login required</body></html>"))
		case "/json":
			_, _ = w.Write([]byte(`{"error":"not a torrent"}`))
		case "/missing-info":
			_, _ = w.Write([]byte("d8:announce19:http://tracker.teste"))
		case "/trailing":
			_, _ = w.Write(append(append([]byte{}, validTorrent...), []byte("junk")...))
		case "/huge":
			_, _ = w.Write(bytes.Repeat([]byte("a"), maxTorrentBytes+100))
		case "/magnet":
			http.Redirect(w, r, "magnet:?xt=urn:btih:0123456789abcdef", http.StatusFound)
		}
	}))
	defer srv.Close()

	// Valid bencode torrent succeeds.
	got, magnet, err := fetchTorrentOrMagnet(context.Background(), srv.Client(), srv.URL+"/valid.torrent")
	require.NoError(t, err)
	assert.Empty(t, magnet)
	assert.Equal(t, validTorrent, got)

	// Valid magnet redirect succeeds.
	got, magnet, err = fetchTorrentOrMagnet(context.Background(), srv.Client(), srv.URL+"/magnet")
	require.NoError(t, err)
	assert.Nil(t, got)
	assert.Equal(t, "magnet:?xt=urn:btih:0123456789abcdef", magnet)

	// Invalid payloads are rejected.
	for _, path := range []string{"/html", "/json", "/missing-info", "/trailing"} {
		_, _, err := fetchTorrentOrMagnet(context.Background(), srv.Client(), srv.URL+path)
		require.Error(t, err, path)
		assert.Contains(t, err.Error(), "valid torrent", path)
	}

	// Oversized payload is rejected.
	_, _, err = fetchTorrentOrMagnet(context.Background(), srv.Client(), srv.URL+"/huge")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "maximum allowed size")
}

func TestFetchTorrentOrMagnetBlocksSSRFRedirects(t *testing.T) {
	origLookup := lookupIPAddr
	defer func() { lookupIPAddr = origLookup }()

	lookupIPAddr = func(_ context.Context, host string) ([]net.IPAddr, error) {
		switch host {
		case "public.example.com":
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		case "private.internal":
			return []net.IPAddr{{IP: net.ParseIP("10.0.0.5")}}, nil
		default:
			return []net.IPAddr{{IP: net.ParseIP("198.51.100.1")}}, nil
		}
	}

	cases := []struct {
		name     string
		startURL string
		location string
		wantErr  string
	}{
		{
			name:     "public to loopback",
			startURL: "https://public.example.com/start.torrent",
			location: "http://127.0.0.1:8080/internal",
			wantErr:  "private or local",
		},
		{
			name:     "public to RFC1918",
			startURL: "https://public.example.com/start.torrent",
			location: "http://10.0.0.1/secret",
			wantErr:  "private or local",
		},
		{
			name:     "public to cloud metadata link-local",
			startURL: "https://public.example.com/start.torrent",
			location: "http://169.254.169.254/latest/meta-data/",
			wantErr:  "link-local",
		},
		{
			name:     "private indexer to cloud metadata link-local",
			startURL: "http://private.internal:9696/1/download",
			location: "http://169.254.169.254/latest/meta-data/",
			wantErr:  "link-local",
		},
		{
			name:     "public to file scheme",
			startURL: "https://public.example.com/start.torrent",
			location: "file:///etc/passwd",
			wantErr:  "unsupported scheme",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{
				Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
					rec := httptest.NewRecorder()
					rec.Header().Set("Location", tc.location)
					rec.WriteHeader(http.StatusFound)
					return rec.Result(), nil
				}),
			}
			_, _, err := fetchTorrentOrMagnet(context.Background(), client, tc.startURL)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.wantErr)
		})
	}
}

func TestSafeTorrentDialContextPinsResolvedIPAndBlocksRebind(t *testing.T) {
	origLookup := lookupIPAddr
	defer func() { lookupIPAddr = origLookup }()

	var lookupCalls int
	lookupIPAddr = func(_ context.Context, host string) ([]net.IPAddr, error) {
		lookupCalls++
		if lookupCalls == 1 {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}

	var dialedAddrs []string
	var sawPublic atomic.Bool
	dial := safeTorrentDialContext(func(_ context.Context, _, addr string) (net.Conn, error) {
		dialedAddrs = append(dialedAddrs, addr)
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}, &sawPublic)

	// Hop 1 resolves to public IP and dials that exact literal IP (no second DNS lookup).
	conn, err := dial(context.Background(), "tcp", "rebind.example.com:80")
	require.NoError(t, err)
	_ = conn.Close()
	assert.Equal(t, []string{"93.184.216.34:80"}, dialedAddrs)
	assert.True(t, sawPublic.Load())

	// Hop 2 rebinds to loopback and is blocked BEFORE baseDial is invoked.
	_, err = dial(context.Background(), "tcp", "rebind.example.com:80")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "private or local")
	assert.Len(t, dialedAddrs, 1)
}

func TestFetchTorrentOrMagnetBoundsInitialDNSLookupByTimeout(t *testing.T) {
	origLookup := lookupIPAddr
	defer func() { lookupIPAddr = origLookup }()

	lookupIPAddr = func(ctx context.Context, _ string) ([]net.IPAddr, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}
	}

	client := &http.Client{
		Timeout: 30 * time.Millisecond,
		Transport: roundTripFunc(func(_ *http.Request) (*http.Response, error) {
			t.Fatal("transport should not be called when DNS lookup times out")
			return nil, nil
		}),
	}
	start := time.Now()
	_, _, err := fetchTorrentOrMagnet(context.Background(), client, "https://slow-dns.example.com/file.torrent")
	elapsed := time.Since(start)
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, elapsed, 500*time.Millisecond)
}

func TestQBittorrentRejectsOversizedControlResponses(t *testing.T) {
	oversizedFail := append(bytes.Repeat([]byte(" "), maxSmallControlRespBytes+1), []byte("Fails.")...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(oversizedFail)
	}))
	defer srv.Close()

	cfg := ClientConfig{
		URL:      srv.URL,
		Username: "admin",
		Password: "secret",
		Category: "comics",
	}

	err := qbitLogin(context.Background(), srv.Client(), cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "maximum allowed size")

	_, err = addQBittorrentURL(context.Background(), srv.Client(), cfg, "magnet:?xt=urn:btih:1234")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "maximum allowed size")

	_, err = uploadTorrentBytesToQBit(context.Background(), srv.Client(), cfg, []byte("d4:infod4:name1:xee"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "maximum allowed size")
}
