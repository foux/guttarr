package netutil_test

import (
	"net/netip"
	"testing"

	"github.com/guttarr/guttarr/internal/netutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateHTTPURL(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"https://example.com/api", "https://example.com/api"},
		{"  HTTP://prowlarr:9696/  ", "http://prowlarr:9696/"},
		{"http://127.0.0.1:8080/api?x=1", "http://127.0.0.1:8080/api?x=1"},
		{"https://[::1]:8443/path", "https://[::1]:8443/path"},
	}
	for _, tc := range valid {
		got, err := netutil.ValidateHTTPURL(tc.in)
		require.NoError(t, err, tc.in)
		assert.Equal(t, tc.want, got)
	}

	invalid := []string{
		"",
		"   ",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"ftp://example.com/file",
		"gopher://127.0.0.1:70/",
		"data:text/html,<script>alert(1)</script>",
		"https:///no-host",
		"http://",
		"https://example.com/\r\nX-Injected: 1",
		"https://example.com/\x00foo",
	}
	for _, raw := range invalid {
		_, err := netutil.ValidateHTTPURL(raw)
		require.Error(t, err, raw)
		assert.ErrorIs(t, err, netutil.ErrInvalidURL, raw)
	}

	// Parse errors must not echo the rejected URL (which may carry credentials or secrets).
	secretURL := "https://user:supersecret@example.com/%zz?apikey=TOPSECRET"
	_, err := netutil.ValidateHTTPURL(secretURL)
	require.ErrorIs(t, err, netutil.ErrInvalidURL)
	assert.NotContains(t, err.Error(), "supersecret")
	assert.NotContains(t, err.Error(), "TOPSECRET")

	_, err = netutil.ValidatePublicURL(secretURL)
	require.ErrorIs(t, err, netutil.ErrInvalidURL)
	assert.NotContains(t, err.Error(), "supersecret")
	assert.NotContains(t, err.Error(), "TOPSECRET")
}

func TestValidatePublicURL(t *testing.T) {
	got, err := netutil.ValidatePublicURL("https://guttarr.example.com/")
	require.NoError(t, err)
	assert.Equal(t, "https://guttarr.example.com", got)

	got, err = netutil.ValidatePublicURL("http://localhost:8787///")
	require.NoError(t, err)
	assert.Equal(t, "http://localhost:8787", got)

	invalid := []string{
		"ftp://guttarr.example.com",
		"https://user:pass@guttarr.example.com",
		"https://guttarr.example.com?foo=bar",
		"https://guttarr.example.com#frag",
		"https:///missing-host",
	}
	for _, raw := range invalid {
		_, err := netutil.ValidatePublicURL(raw)
		require.Error(t, err, raw)
		assert.ErrorIs(t, err, netutil.ErrInvalidURL, raw)
	}
}

func TestValidateDownloadURL(t *testing.T) {
	require.NoError(t, netutil.ValidateDownloadURL("https://indexer.example.com/dl/1.torrent"))
	require.NoError(t, netutil.ValidateDownloadURL("http://prowlarr:9696/1/download"))
	require.NoError(t, netutil.ValidateDownloadURL("magnet:?xt=urn:btih:abcdef"))

	for _, raw := range []string{"", "magnet:", "file:///etc/passwd", "javascript:alert(1)", "ftp://x/a", "http://x/\nfoo"} {
		err := netutil.ValidateDownloadURL(raw)
		require.Error(t, err, raw)
		assert.ErrorIs(t, err, netutil.ErrInvalidURL, raw)
	}
}

func TestValidateED2KURL(t *testing.T) {
	valid := []string{
		"ed2k://|file|Asterix%20T01.cbz|123456|0123456789abcdef0123456789abcdef|/",
		"ED2K://|file|Asterix.T01.cbz|999|0123456789ABCDEF0123456789ABCDEF|/",
		"ed2k://|file|Asterix%20T01.cbz|123456|0123456789abcdef0123456789abcdef|h=ABC123|/",
		"ed2k://|file|Asterix%20T01.cbz|123456|0123456789abcdef0123456789abcdef|sources,1.2.3.4:4662|/",
	}
	for _, raw := range valid {
		require.NoError(t, netutil.ValidateED2KURL(raw), raw)
	}

	invalid := []string{
		"",
		"   ",
		"ed2k://|file|Asterix.cbz|123|0123456789abcdef0123456789abcdef|/\n",
		"http://example.com/file.cbz",
		"magnet:?xt=urn:btih:abcdef",
		"ed2k://|server|1.2.3.4|4662|/",
		"ed2k://|file||123|0123456789abcdef0123456789abcdef|/",
		"ed2k://|file|Asterix.cbz|0|0123456789abcdef0123456789abcdef|/",
		"ed2k://|file|Asterix.cbz|-5|0123456789abcdef0123456789abcdef|/",
		"ed2k://|file|Asterix.cbz|abc|0123456789abcdef0123456789abcdef|/",
		"ed2k://|file|Asterix.cbz|123|short|/",
		"ed2k://|file|Asterix.cbz|123|0123456789abcdef0123456789abcdeg|/",
		"ed2k://|file|Asterix.cbz|123|0123456789abcdef0123456789abcdef|",
		"ed2k://|file|Asterix.cbz|123|0123456789abcdef0123456789abcdef",
	}
	for _, raw := range invalid {
		err := netutil.ValidateED2KURL(raw)
		require.Error(t, err, raw)
		assert.ErrorIs(t, err, netutil.ErrInvalidURL, raw)
	}
}

func TestIPClassification(t *testing.T) {
	nonPublic := []string{
		"127.0.0.1",
		"::1",
		"::ffff:127.0.0.1",
		"10.0.0.1",
		"172.16.5.4",
		"192.168.1.1",
		"100.64.0.1",
		"169.254.169.254",
		"::ffff:169.254.169.254",
		"fe80::1",
		"fc00::1",
		"fd12:3456::1",
		"0.0.0.0",
		"::",
		"224.0.0.1",
		"192.0.2.1",
		"198.51.100.1",
		"203.0.113.1",
		"198.18.0.1",
		"2001:db8::1",
	}
	for _, s := range nonPublic {
		addr := netip.MustParseAddr(s)
		assert.True(t, netutil.IsNonPublicIP(addr), "expected non-public: %s", s)
	}
	assert.True(t, netutil.IsNonPublicIP(netip.Addr{}))

	public := []string{
		"1.1.1.1",
		"8.8.8.8",
		"93.184.216.34",
		"2606:2800:220:1:248:1893:25c8:1946",
	}
	for _, s := range public {
		addr := netip.MustParseAddr(s)
		assert.False(t, netutil.IsNonPublicIP(addr), "expected public: %s", s)
		assert.False(t, netutil.IsLinkLocalIP(addr), "expected non-link-local: %s", s)
	}

	linkLocal := []string{"169.254.169.254", "::ffff:169.254.169.254", "fe80::1"}
	for _, s := range linkLocal {
		addr := netip.MustParseAddr(s)
		assert.True(t, netutil.IsLinkLocalIP(addr), "expected link-local: %s", s)
	}
}
