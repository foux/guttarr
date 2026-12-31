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
	assert.Equal(t, 1, cfg.MaxConcurrent)

	updated, err := svc.UpdateGetComicsConfig(ctx, indexer.GetComicsConfig{
		Enabled:         true,
		BaseURL:         "https://getcomics.org/",
		DownloadDir:     "/tmp/guttarr-ddl",
		RemoveCompleted: false,
		MaxConcurrent:   2,
	})
	require.NoError(t, err)
	assert.True(t, updated.Enabled)
	assert.Equal(t, "https://getcomics.org", updated.BaseURL)
	assert.Equal(t, "/tmp/guttarr-ddl", updated.DownloadDir)
	assert.False(t, updated.RemoveCompleted)
	assert.Equal(t, 2, updated.MaxConcurrent)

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
}

func TestIsAllowedGetComicsURL(t *testing.T) {
	assert.True(t, indexer.IsAllowedGetComicsURL("https://getcomics.org/dc/batman-1/", "https://getcomics.org"))
	assert.True(t, indexer.IsAllowedGetComicsURL("https://www.getcomics.org/dc/batman-1/", "https://getcomics.org"))
	assert.False(t, indexer.IsAllowedGetComicsURL("https://evil.example.com/dc/batman-1/", "https://getcomics.org"))
	assert.False(t, indexer.IsAllowedGetComicsURL("https://getcomics.org.evil.com/dc/batman-1/", "https://getcomics.org"))
	assert.False(t, indexer.IsAllowedGetComicsURL("http://127.0.0.1:8080/secret", "https://getcomics.org"))
}
