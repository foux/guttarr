package indexer_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sampleGetComicsSearchHTML = `<!DOCTYPE html>
<html lang="en-US">
<head><title>You searched for Absolute Batman &#8211; GetComics</title></head>
<body>
<main>
  <article id="post-414655" class="post type-post">
    <header class="post-header">
      <h1 class="post-title"><a href="BASE_URL/dc/absolute-batman-1-2024/">Absolute Batman #1 (2024)</a></h1>
      <time datetime="2026-12-29">2 days ago</time>
    </header>
    <p class="post-excerpt"><p style="text-align: center;"><strong>Year : </strong>2024 | <strong>Size :</strong> 54 MB</p>Synopsis text...</p>
  </article>
  <article id="post-414652" class="post type-post">
    <header class="post-header">
      <h1 class="post-title"><a href="BASE_URL/dc/absolute-batman-1-6-2025/">Absolute Batman #1-6 (2024&#8211;2025)</a></h1>
      <time datetime="2026-12-27">4 days ago</time>
    </header>
    <p class="post-excerpt">Year : 2025 | Size : 1.5 GB</p>
  </article>
  <article id="post-414649" class="post type-post">
    <header class="post-header">
      <h1 class="post-title"><a href="https://evil.example.com/phishing/">Absolute Batman #1 (2024) Evil</a></h1>
      <time datetime="2026-12-26">5 days ago</time>
    </header>
    <p class="post-excerpt">Year : 2024 | Size : 40 MB</p>
  </article>
</main>
</body>
</html>`

const sampleGetComicsPostHTML = `<!DOCTYPE html>
<html lang="en-US">
<body>
  <div class="post-contents">
    <div class="aio-pulse"><a class="aio-blue" href="https://getcomics.org/dls/pixeldrain-token" title="PIXELDRAIN">PIXELDRAIN</a></div>
    <div class="aio-pulse"><a class="aio-red" href="https://getcomics.org/dls/main-server-token" title="DOWNLOAD NOW">DOWNLOAD NOW</a></div>
    <div class="aio-pulse"><a class="aio-blue" href="https://1024terabox.com/s/abc" title="TERABOX">TERABOX</a></div>
    <div class="aio-pulse"><a class="aio-blue" href="https://vikingfile.com/f/xyz" title="VIKINGFILE">VIKINGFILE</a></div>
  </div>
</body>
</html>`

const sampleGetComicsMainServerHTML = `<!DOCTYPE html>
<html>
<body>
  <div class="aio-button-center">
    <a class="aio-red" href="/dlds/legacy-12345" title="Main Server">Main Server</a>
    <a class="aio-blue" href="https://mega.nz/file/abc" title="Mega">Mega</a>
  </div>
</body>
</html>`

const sampleGetComicsThirdPartyOnlyHTML = `<!DOCTYPE html>
<html>
<body>
  <div class="aio-button-center">
    <a class="aio-blue" href="https://getcomics.org/dls/pixeldrain-only" title="PIXELDRAIN">PIXELDRAIN</a>
    <a class="aio-blue" href="https://mega.nz/file/abc" title="MEGA">MEGA</a>
    <a class="aio-blue" href="https://mediafire.com/file/xyz" title="MEDIAFIRE">MEDIAFIRE</a>
  </div>
</body>
</html>`

func TestGetComicsConfigDefaultsAndValidation(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "gc_cfg.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	svc := indexer.NewService(db, nil)

	cfg, err := svc.GetGetComicsConfig(ctx)
	require.NoError(t, err)
	assert.False(t, cfg.Enabled, "GetComics must be disabled by default")
	assert.Equal(t, "https://getcomics.org", cfg.BaseURL)
	assert.Equal(t, "", cfg.DownloadDir)
	assert.True(t, cfg.RemoveCompleted, "remove_completed must be enabled by default")
	assert.True(t, cfg.PixeldrainEnabled, "pixeldrain_enabled must be enabled by default")
	assert.Equal(t, 0, cfg.SpeedLimitKBps, "speed_limit_kbps must default to 0 (unlimited)")
	assert.Equal(t, 1, cfg.MaxConcurrent)

	updated, err := svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:           true,
		BaseURL:           "https://getcomics.org/",
		DownloadDir:       "/tmp/guttarr-ddl",
		RemoveCompleted:   false,
		PixeldrainEnabled: false,
		SpeedLimitKBps:    5120,
		MaxConcurrent:     2,
	})
	require.NoError(t, err)
	assert.True(t, updated.Enabled)
	assert.Equal(t, "https://getcomics.org", updated.BaseURL)
	assert.Equal(t, "/tmp/guttarr-ddl", updated.DownloadDir)
	assert.False(t, updated.RemoveCompleted)
	assert.False(t, updated.PixeldrainEnabled)
	assert.Equal(t, 5120, updated.SpeedLimitKBps)
	assert.Equal(t, 2, updated.MaxConcurrent)

	// Negative speed limit rejected.
	_, err = svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:        true,
		BaseURL:        "https://getcomics.org",
		SpeedLimitKBps: -10,
	})
	require.Error(t, err)

	// Invalid base URL rejected.
	_, err = svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled: true,
		BaseURL: "javascript:alert(1)",
	})
	require.Error(t, err)

	// Relative download directory rejected.
	_, err = svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:     true,
		BaseURL:     "https://getcomics.org",
		DownloadDir: "relative/path",
	})
	require.Error(t, err)

	// MaxConcurrent is clamped to [1, 4].
	clamped, err := svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:         true,
		BaseURL:         "https://getcomics.org",
		RemoveCompleted: true,
		MaxConcurrent:   99,
	})
	require.NoError(t, err)
	assert.Equal(t, 4, clamped.MaxConcurrent)
}

func TestGetComicsSearchDisabledAndEnabled(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "gc_search.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var hits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		assert.Contains(t, r.Header.Get("User-Agent"), "Guttarr")
		body := strings.ReplaceAll(sampleGetComicsSearchHTML, "BASE_URL", srv.URL)
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	svc := indexer.NewService(db, srv.Client())
	svc.SetAllowPrivateGetComicsForTest(true)

	// While disabled, SearchSmart must never hit GetComics.
	_, err = svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:         false,
		BaseURL:         srv.URL,
		RemoveCompleted: true,
		MaxConcurrent:   1,
	})
	require.NoError(t, err)

	resDisabled, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		Query:       "Absolute Batman 1",
		IssueNumber: "1",
		Smart:       false,
	})
	require.NoError(t, err)
	assert.Empty(t, resDisabled.Releases)
	assert.Equal(t, int32(0), hits.Load())

	// Enable GetComics and search.
	_, err = svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:         true,
		BaseURL:         srv.URL,
		RemoveCompleted: true,
		MaxConcurrent:   1,
	})
	require.NoError(t, err)

	msg, err := svc.TestGetComics(ctx)
	require.NoError(t, err)
	assert.Contains(t, msg, "GetComics reachable")

	res, err := svc.SearchSmart(ctx, indexer.SearchOptions{
		Query:       "Absolute Batman 1",
		IssueNumber: "1",
		Smart:       false,
	})
	require.NoError(t, err)
	// Third article points to evil.example.com (different host) and must be ignored.
	require.Len(t, res.Releases, 2)

	first := res.Releases[0]
	assert.Equal(t, "getcomics:414655", first.GUID)
	assert.Equal(t, "Absolute Batman #1 (2024)", first.Title)
	assert.Equal(t, "GetComics", first.Indexer)
	assert.Equal(t, "ddl", first.Protocol)
	assert.Equal(t, srv.URL+"/dc/absolute-batman-1-2024/", first.DownloadURL)
	assert.Equal(t, srv.URL+"/dc/absolute-batman-1-2024/", first.InfoURL)
	assert.Equal(t, int64(54*1024*1024), first.SizeBytes)
	assert.Equal(t, "2026-12-29T00:00:00Z", first.PublishDate)
	assert.True(t, first.MatchesTarget)
	assert.Equal(t, "exact", first.MatchKind)
	assert.Equal(t, "EN", first.Parsed.Language)

	second := res.Releases[1]
	assert.Equal(t, "getcomics:414652", second.GUID)
	assert.True(t, second.Parsed.IsPack)
	assert.Equal(t, "pack", second.MatchKind)
	assert.Equal(t, int64(1610612736), second.SizeBytes) // 1.5 GB
	assert.Equal(t, "EN", second.Parsed.Language)
}

func TestGetComicsTestDetectsCloudflareChallenge(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "gc_cf.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("cf-mitigated", "challenge")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("<html><title>Just a moment...</title></html>"))
	}))
	defer srv.Close()

	svc := indexer.NewService(db, srv.Client())
	svc.SetAllowPrivateGetComicsForTest(true)
	_, err = svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:         true,
		BaseURL:         srv.URL,
		RemoveCompleted: true,
		MaxConcurrent:   1,
	})
	require.NoError(t, err)

	_, err = svc.TestGetComics(ctx)
	require.Error(t, err)
	assert.ErrorIs(t, err, indexer.ErrChallengeBlocked)
}

func TestResolveGetComicsDownloadURL(t *testing.T) {
	// Prefers DOWNLOAD NOW over PIXELDRAIN even when PIXELDRAIN also uses /dls/ and appears earlier.
	got, err := indexer.ResolveGetComicsDownloadURL(sampleGetComicsPostHTML, "https://getcomics.org")
	require.NoError(t, err)
	assert.Equal(t, "https://getcomics.org/dls/main-server-token", got)

	// Supports legacy "Main Server" button with relative /dlds/ href.
	gotLegacy, err := indexer.ResolveGetComicsDownloadURL(sampleGetComicsMainServerHTML, "https://getcomics.org")
	require.NoError(t, err)
	assert.Equal(t, "https://getcomics.org/dlds/legacy-12345", gotLegacy)

	// Returns ErrNoDirectLink listing skipped third-party hosts when no main GetComics link exists.
	_, err = indexer.ResolveGetComicsDownloadURL(sampleGetComicsThirdPartyOnlyHTML, "https://getcomics.org")
	require.Error(t, err)
	assert.ErrorIs(t, err, indexer.ErrNoDirectLink)
	assert.Contains(t, err.Error(), "PIXELDRAIN")
	assert.Contains(t, err.Error(), "MEGA")

	// With Pixeldrain enabled, candidates include GetComics primary first and Pixeldrain second as fallback.
	cands, err := indexer.ResolveGetComicsDownloadCandidates(sampleGetComicsPostHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, cands, 2)
	assert.Equal(t, "getcomics", cands[0].Host)
	assert.Equal(t, "https://getcomics.org/dls/main-server-token", cands[0].URL)
	assert.Equal(t, "pixeldrain", cands[1].Host)
	assert.Equal(t, "https://getcomics.org/dls/pixeldrain-token", cands[1].URL)

	// Pixeldrain-only post succeeds when Pixeldrain is enabled and fails when disabled.
	pdOnly, err := indexer.ResolveGetComicsDownloadCandidates(sampleGetComicsThirdPartyOnlyHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, pdOnly, 1)
	assert.Equal(t, "pixeldrain", pdOnly[0].Host)
	assert.Equal(t, "https://getcomics.org/dls/pixeldrain-only", pdOnly[0].URL)

	_, err = indexer.ResolveGetComicsDownloadCandidates(sampleGetComicsThirdPartyOnlyHTML, "https://getcomics.org", false)
	require.ErrorIs(t, err, indexer.ErrNoDirectLink)
}

func TestNormalizePixeldrainURL(t *testing.T) {
	cases := []struct {
		in     string
		want   string
		wantOK bool
	}{
		{"https://pixeldrain.com/u/pfFGK7pH", "https://pixeldrain.com/api/file/pfFGK7pH?download", true},
		{"http://www.pixeldrain.com/d/pfFGK7pH/", "https://pixeldrain.com/api/file/pfFGK7pH?download", true},
		{"https://pixeldrain.com/api/file/pfFGK7pH", "https://pixeldrain.com/api/file/pfFGK7pH?download", true},
		{"https://pixeldrain.com/l/AbCd1234", "https://pixeldrain.com/api/list/AbCd1234/zip", true},
		{"https://pixeldrain.com/api/list/AbCd1234/zip", "https://pixeldrain.com/api/list/AbCd1234/zip", true},
		{"https://evil.pixeldrain.com.example/u/pfFGK7pH", "", false},
		{"https://pixeldrain.com/u/../../etc/passwd", "", false},
		{"https://pixeldrain.com/u/ab", "", false},
		{"javascript:alert(1)", "", false},
	}
	for _, tc := range cases {
		got, ok := indexer.NormalizePixeldrainURL(tc.in)
		assert.Equal(t, tc.wantOK, ok, "input=%q", tc.in)
		assert.Equal(t, tc.want, got, "input=%q", tc.in)
	}
}

func TestIsAllowedGetComicsURL(t *testing.T) {
	assert.True(t, indexer.IsAllowedGetComicsURL("https://getcomics.org/dc/batman-1/", "https://getcomics.org"))
	assert.True(t, indexer.IsAllowedGetComicsURL("https://www.getcomics.org/dc/batman-1/", "https://getcomics.org"))
	assert.False(t, indexer.IsAllowedGetComicsURL("https://evil.example.com/dc/batman-1/", "https://getcomics.org"))
	assert.False(t, indexer.IsAllowedGetComicsURL("https://getcomics.org.evil.com/dc/batman-1/", "https://getcomics.org"))
	assert.False(t, indexer.IsAllowedGetComicsURL("http://127.0.0.1:8080/secret", "https://getcomics.org"))
}

const sampleGetComicsRSSXML = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0">
  <channel>
    <title>GetComics</title>
    <item>
      <title>Absolute Batman #25 (2026)</title>
      <link>BASE_URL/dc/absolute-batman-25-2026/</link>
      <pubDate>Wed, 30 Dec 2026 22:11:29 +0000</pubDate>
      <guid isPermaLink="false">https://getcomics.org/?p=414824</guid>
      <description><![CDATA[<p>GetComics.info ~</p><p style="text-align: center;"><strong>Year : </strong>2026 &#124; <strong>Size :</strong> 54 MB</p><p>Synopsis here</p>]]></description>
    </item>
    <item>
      <title>2026.12.30 Weekly Pack</title>
      <link>BASE_URL/other-comics/2026-12-30-weekly-pack/</link>
      <pubDate>Wed, 30 Dec 2026 21:58:50 +0000</pubDate>
      <guid isPermaLink="false">https://getcomics.org/?p=414806</guid>
      <description><![CDATA[<p><strong>Year : </strong>2026 | <strong>Size :</strong> - MB</p>]]></description>
    </item>
    <item>
      <title>Foreign Phishing Item #1 (2026)</title>
      <link>https://evil.example.com/fake/</link>
      <pubDate>Wed, 30 Dec 2026 21:00:00 +0000</pubDate>
      <guid isPermaLink="false">https://evil.example.com/?p=999</guid>
      <description><![CDATA[Year : 2026 | Size : 10 MB]]></description>
    </item>
  </channel>
</rss>`

func TestFetchRSSFeedIncludesGetComicsWhenEnabled(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "gc_rss.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	var hits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		assert.Equal(t, "/feed/", r.URL.Path)
		w.Header().Set("Content-Type", "application/rss+xml; charset=UTF-8")
		_, _ = w.Write([]byte(strings.ReplaceAll(sampleGetComicsRSSXML, "BASE_URL", srv.URL)))
	}))
	defer srv.Close()

	svc := indexer.NewService(db, srv.Client())
	svc.SetAllowPrivateGetComicsForTest(true)

	// Disabled by default -> zero requests and empty feed.
	_, err = svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:         false,
		BaseURL:         srv.URL,
		RemoveCompleted: true,
		MaxConcurrent:   1,
	})
	require.NoError(t, err)
	disabledFeed, err := svc.FetchRSSFeed(ctx)
	require.NoError(t, err)
	assert.Empty(t, disabledFeed)
	assert.Equal(t, int32(0), hits.Load())

	// Enabled -> fetches /feed/, normalizes WordPress ?p= GUID to getcomics:<id>, extracts size, drops foreign links.
	_, err = svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:         true,
		BaseURL:         srv.URL,
		RemoveCompleted: true,
		MaxConcurrent:   1,
	})
	require.NoError(t, err)

	feed, err := svc.FetchRSSFeed(ctx)
	require.NoError(t, err)
	assert.Equal(t, int32(1), hits.Load())
	require.Len(t, feed, 2)

	assert.Equal(t, "getcomics:414824", feed[0].GUID)
	assert.Equal(t, "Absolute Batman #25 (2026)", feed[0].Title)
	assert.Equal(t, "GetComics", feed[0].Indexer)
	assert.Equal(t, "ddl", feed[0].Protocol)
	assert.Equal(t, srv.URL+"/dc/absolute-batman-25-2026/", feed[0].DownloadURL)
	assert.Equal(t, int64(54*1024*1024), feed[0].SizeBytes)
	assert.Equal(t, "2026-12-30T22:11:29Z", feed[0].PublishDate)
	assert.Equal(t, "EN", feed[0].Parsed.Language)
	assert.Equal(t, "25", feed[0].Parsed.IssueNumber)

	// "- MB" size gracefully yields 0 bytes.
	assert.Equal(t, "getcomics:414806", feed[1].GUID)
	assert.Equal(t, int64(0), feed[1].SizeBytes)
}
