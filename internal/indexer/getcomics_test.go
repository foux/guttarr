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

func TestResolveGetComicsDownloadParts(t *testing.T) {
	// 1. Real <hr />-separated multi-part post (Hellboy in Hell #1-9 + #10) with Mirror Download per section,
	//    Screenshots, Notes, and an unrelated sidebar Download Now link outside post-contents.
	hellboyHTML := `<!DOCTYPE html><html><body>
	<aside class="sidebar"><a href="https://getcomics.org/dls/sidebar-ad" title="Download Now">Download Now</a></aside>
	<section class="post-contents">
		<h2>Free Comics Download</h2>
		<p><strong>Hellboy in Hell #1 &#8211; 9</strong> | Size : 187 MB</p>
		<div class="aio-button-center"><a href="https://getcomics.org/dls/hih-1-9-main" title="Download Now">Download Now</a></div>
		<div class="aio-button-center"><a href="https://getcomics.org/dls/hih-1-9-mirror" title="Mirror Download">Mirror Download</a></div>
		<div class="aio-button-center"><a href="https://pixeldrain.com/u/HiHPart1" title="PIXELDRAIN">PIXELDRAIN</a></div>
		<div class="aio-button-center"><a href="https://mega.nz/file/abc1" title="MEGA">MEGA</a></div>
		<hr />
		<p><strong>Hellboy in Hell #10</strong> | Size : 27 MB</p>
		<div class="aio-button-center"><a href="https://getcomics.org/dls/hih-10-main" title="Download Now">Download Now</a></div>
		<div class="aio-button-center"><a href="https://getcomics.org/dls/hih-10-mirror" title="Mirror Download">Mirror Download</a></div>
		<div class="aio-button-center"><a href="https://pixeldrain.com/u/HiHPart2" title="PIXELDRAIN">PIXELDRAIN</a></div>
		<hr />
		<p><strong>Screenshots :</strong></p>
		<a href="https://imgur.com/QM2Ocyr">img</a>
		<hr />
		<ul><li><a href="https://getcomics.org/how-to-download/">how-to download page</a></li></ul>
	</section>
	</body></html>`

	parts, err := indexer.ResolveGetComicsDownloadParts(hellboyHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, parts, 2, "must resolve exactly 2 parts, ignoring mirrors, screenshots, notes, and sidebar")
	require.Len(t, parts[0].Candidates, 2)
	assert.Equal(t, indexer.GetComicsDownloadCandidate{URL: "https://getcomics.org/dls/hih-1-9-main", Host: "getcomics"}, parts[0].Candidates[0])
	assert.Equal(t, indexer.GetComicsDownloadCandidate{URL: "https://pixeldrain.com/u/HiHPart1", Host: "pixeldrain"}, parts[0].Candidates[1])
	require.Len(t, parts[1].Candidates, 2)
	assert.Equal(t, indexer.GetComicsDownloadCandidate{URL: "https://getcomics.org/dls/hih-10-main", Host: "getcomics"}, parts[1].Candidates[0])
	assert.Equal(t, indexer.GetComicsDownloadCandidate{URL: "https://pixeldrain.com/u/HiHPart2", Host: "pixeldrain"}, parts[1].Candidates[1])

	// With Pixeldrain disabled, each part has only its GetComics Main Server link.
	partsNoPD, err := indexer.ResolveGetComicsDownloadParts(hellboyHTML, "https://getcomics.org", false)
	require.NoError(t, err)
	require.Len(t, partsNoPD, 2)
	assert.Len(t, partsNoPD[0].Candidates, 1)
	assert.Len(t, partsNoPD[1].Candidates, 1)

	// 2. Real <ul><li> multi-part post (Batman Beyond #1-16, #17-30, #31-50) with Read Online button + mirrors.
	batmanBeyondHTML := `<!DOCTYPE html><html><body>
	<section class="post-contents">
		<div class="aio-button-center"><a href="https://readcomicsonline.ru/comic/batman-beyond" title="Read Online">Read Online</a></div>
		<ul>
			<li>Batman Beyond #1-16 (477 MB) :<br /><strong>
				<a href="https://getcomics.org/dls/bb-p1">Main Server</a> |
				<a href="https://getcomics.ufile.io/ln6p2ixs">UFile</a> |
				<a href="https://getcomics.org/dls/bb-p1-mega">Mega</a>
			</strong></li>
			<li>Batman Beyond #17-30 (453 MB) :<br /><strong>
				<a href="https://getcomics.org/dls/bb-p2">Main Server</a> |
				<a href="https://pixeldrain.com/u/BBPart2">Pixeldrain</a> |
				<a href="https://getcomics.org/dls/bb-p2-mediafire">Mediafire</a>
			</strong></li>
			<li>Batman Beyond #31-50 (555 MB) :<br /><strong>
				<a href="https://getcomics.org/dls/bb-p3">Main Server</a>
			</strong></li>
		</ul>
		<ul><li><a href="https://www.7-zip.org/download.html">7-Zip</a></li></ul>
	</section>
	</body></html>`

	bbParts, err := indexer.ResolveGetComicsDownloadParts(batmanBeyondHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, bbParts, 3)
	assert.Equal(t, "https://getcomics.org/dls/bb-p1", bbParts[0].Candidates[0].URL)
	assert.Equal(t, "https://getcomics.org/dls/bb-p2", bbParts[1].Candidates[0].URL)
	require.Len(t, bbParts[1].Candidates, 2)
	assert.Equal(t, "https://pixeldrain.com/u/BBPart2", bbParts[1].Candidates[1].URL)
	assert.Equal(t, "https://getcomics.org/dls/bb-p3", bbParts[2].Candidates[0].URL)

	// 3. Single-file post listing multiple providers in a bullet list (<li> with no descriptive part text)
	//    must stay 1 single part with Pixeldrain as fallback, NEVER 2 separate parts!
	mirrorBulletHTML := `<html><body><section class="post-contents"><ul>
		<li><a href="https://getcomics.org/dls/single-main" title="Download Now">Download Now</a></li>
		<li><a href="https://getcomics.org/dls/single-mirror" title="Mirror Download">Mirror Download</a></li>
		<li><a href="https://pixeldrain.com/u/SinglePD" title="Pixeldrain">Pixeldrain</a></li>
		<li><a href="https://mega.nz/file/single" title="Mega">Mega</a></li>
	</ul></section></body></html>`

	singleParts, err := indexer.ResolveGetComicsDownloadParts(mirrorBulletHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, singleParts, 1, "mirror bullet list for one file must produce 1 part, not 2")
	require.Len(t, singleParts[0].Candidates, 2)
	assert.Equal(t, "https://getcomics.org/dls/single-main", singleParts[0].Candidates[0].URL)
	assert.Equal(t, "https://pixeldrain.com/u/SinglePD", singleParts[0].Candidates[1].URL)

	// 4. Single-file post with Main Server + Main Server 2 + Pixeldrain -> 1 part (Main Server 2 is a mirror).
	ms2HTML := `<html><body><section class="post-contents">
		<a href="https://getcomics.org/dls/ms1" title="Main Server">Main Server</a>
		<a href="https://getcomics.org/dls/ms2" title="Main Server 2">Main Server 2</a>
		<a href="https://pixeldrain.com/u/MSPD1234" title="Pixeldrain">Pixeldrain</a>
	</section></body></html>`
	ms2Parts, err := indexer.ResolveGetComicsDownloadParts(ms2HTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, ms2Parts, 1)
	assert.Equal(t, "https://getcomics.org/dls/ms1", ms2Parts[0].Candidates[0].URL)

	// 5. Flat multi-part post with two distinct primary Download Now buttons without <hr /> -> 2 parts,
	//    and duplicate primary URLs are deduplicated.
	flatHTML := `<html><body><section class="post-contents">
		<p>Part 1</p>
		<a href="https://getcomics.org/dls/flat-1" title="Download Now">Download Now</a>
		<a href="https://pixeldrain.com/u/FlatPD1" title="Pixeldrain">Pixeldrain</a>
		<p>Part 2</p>
		<a href="https://getcomics.org/dls/flat-2" title="Download Now">Download Now</a>
		<a href="https://pixeldrain.com/u/FlatPD2" title="Pixeldrain">Pixeldrain</a>
		<hr />
		<a href="https://getcomics.org/dls/flat-1" title="Download Now">Download Now</a>
	</section></body></html>`
	flatParts, err := indexer.ResolveGetComicsDownloadParts(flatHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, flatParts, 2, "duplicate primary URL must be deduplicated")
	assert.Equal(t, "https://getcomics.org/dls/flat-1", flatParts[0].Candidates[0].URL)
	assert.Equal(t, "https://pixeldrain.com/u/FlatPD1", flatParts[0].Candidates[1].URL)
	assert.Equal(t, "https://getcomics.org/dls/flat-2", flatParts[1].Candidates[0].URL)
	assert.Equal(t, "https://pixeldrain.com/u/FlatPD2", flatParts[1].Candidates[1].URL)

	// 6. Single-file mirror list with provider-only non-link labels ("Main Server:", "Pixeldrain:")
	//    must stay 1 part with Pixeldrain as fallback, NEVER 2 parts!
	providerLabelListHTML := `<html><body><section class="post-contents"><ul>
		<li>Main Server: <a href="https://getcomics.org/dls/pl-main">Main Server</a></li>
		<li>Pixeldrain: <a href="https://pixeldrain.com/u/PLPart01">Pixeldrain</a></li>
		<li>Mega: <a href="https://mega.nz/file/plmega">Mega</a></li>
	</ul></section></body></html>`
	plParts, err := indexer.ResolveGetComicsDownloadParts(providerLabelListHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, plParts, 1, "provider-only labels in <li> must stay 1 single part")
	require.Len(t, plParts[0].Candidates, 2)
	assert.Equal(t, "https://getcomics.org/dls/pl-main", plParts[0].Candidates[0].URL)
	assert.Equal(t, "https://pixeldrain.com/u/PLPart01", plParts[0].Candidates[1].URL)

	// 7. Flat block where Pixeldrain precedes each primary button (no <hr /> or <p> between them)
	//    must preserve each Pixeldrain fallback on its corresponding part.
	pdFirstFlatHTML := `<html><body><section class="post-contents">
		<a href="https://pixeldrain.com/u/FlatPre1" title="Pixeldrain">Pixeldrain</a>
		<a href="https://getcomics.org/dls/flat-pre-1" title="Download Now">Download Now</a>
		<a href="https://pixeldrain.com/u/FlatPre2" title="Pixeldrain">Pixeldrain</a>
		<a href="https://getcomics.org/dls/flat-pre-2" title="Download Now">Download Now</a>
	</section></body></html>`
	pdFirstParts, err := indexer.ResolveGetComicsDownloadParts(pdFirstFlatHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, pdFirstParts, 2)
	assert.Equal(t, "https://getcomics.org/dls/flat-pre-1", pdFirstParts[0].Candidates[0].URL)
	require.Len(t, pdFirstParts[0].Candidates, 2)
	assert.Equal(t, "https://pixeldrain.com/u/FlatPre1", pdFirstParts[0].Candidates[1].URL)
	assert.Equal(t, "https://getcomics.org/dls/flat-pre-2", pdFirstParts[1].Candidates[0].URL)
	require.Len(t, pdFirstParts[1].Candidates, 2)
	assert.Equal(t, "https://pixeldrain.com/u/FlatPre2", pdFirstParts[1].Candidates[1].URL)

	// 8. Mixed supported + unsupported multi-part post must return ErrIncompleteMultiPart
	//    instead of silently omitting part 2 (while Read Online-only sections are ignored).
	mixedHTML := `<html><body><section class="post-contents"><ul>
		<li>Series #1-16: <a href="https://getcomics.org/dls/mix-p1">Main Server</a></li>
		<li>Series #17-30: <a href="https://pixeldrain.com/u/MixPart2">Pixeldrain</a></li>
	</ul></section></body></html>`
	_, err = indexer.ResolveGetComicsDownloadParts(mixedHTML, "https://getcomics.org", false)
	require.ErrorIs(t, err, indexer.ErrIncompleteMultiPart)
	assert.Contains(t, err.Error(), "PIXELDRAIN")

	// With Pixeldrain enabled, both parts resolve cleanly!
	mixedOK, err := indexer.ResolveGetComicsDownloadParts(mixedHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, mixedOK, 2)

	// 9. Post exceeding 30 distinct parts must return ErrIncompleteMultiPart rather than silently truncating.
	var over30 strings.Builder
	over30.WriteString(`<html><body><section class="post-contents"><ul>`)
	for i := 1; i <= 31; i++ {
		numStr := strings.Join([]string{string(rune('0' + (i / 10))), string(rune('0' + (i % 10)))}, "")
		over30.WriteString(`<li>Part ` + numStr + `: <a href="https://getcomics.org/dls/part-` + numStr + `">Main Server</a></li>`)
	}
	over30.WriteString(`</ul></section></body></html>`)
	_, err = indexer.ResolveGetComicsDownloadParts(over30.String(), "https://getcomics.org", true)
	require.ErrorIs(t, err, indexer.ErrIncompleteMultiPart)
	assert.Contains(t, err.Error(), "31")

	// 10. Bare provider list containing multiple priority-1 direct labels (Main Server + Direct Download + Pixeldrain)
	//     must stay 1 single part, NOT split into 2 required parts.
	bareMultiDirectHTML := `<html><body><section class="post-contents"><ul>
		<li><a href="https://getcomics.org/dls/bmd-main">Main Server</a></li>
		<li><a href="https://getcomics.org/dls/bmd-direct">Direct Download</a></li>
		<li><a href="https://pixeldrain.com/u/BMDPart1">Pixeldrain</a></li>
	</ul></section></body></html>`
	bmdParts, err := indexer.ResolveGetComicsDownloadParts(bareMultiDirectHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, bmdParts, 1, "bare provider list with Main Server + Direct Download must stay 1 part")
	require.Len(t, bmdParts[0].Candidates, 2)
	assert.Equal(t, "https://getcomics.org/dls/bmd-main", bmdParts[0].Candidates[0].URL)
	assert.Equal(t, "https://pixeldrain.com/u/BMDPart1", bmdParts[0].Candidates[1].URL)

	// 11. Mirror instructions, annotated provider labels, and size notes must NOT create a separate part or trigger ErrIncompleteMultiPart.
	mirrorInstructionHTML := `<html><body><section class="post-contents">
		<a href="https://getcomics.org/dls/mi-main">Main Server</a>
		<p>If the server is slow use a mirror</p>
		<a href="https://mega.nz/file/mi1">Mega</a>
	</section></body></html>`
	miParts, err := indexer.ResolveGetComicsDownloadParts(mirrorInstructionHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, miParts, 1)
	assert.Equal(t, "https://getcomics.org/dls/mi-main", miParts[0].Candidates[0].URL)

	annotatedListHTML := `<html><body><section class="post-contents"><ul>
		<li><a href="https://getcomics.org/dls/al-main">Main Server</a></li>
		<li>Mega (fast): <a href="https://mega.nz/file/al1">Mega</a></li>
	</ul></section></body></html>`
	alParts, err := indexer.ResolveGetComicsDownloadParts(annotatedListHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, alParts, 1)

	sizeNoteHTML := `<html><body><section class="post-contents">
		<a href="https://getcomics.org/dls/sn-main">Main Server</a>
		<p>Size: 50 MB <a href="https://mega.nz/file/sn1">Mega</a></p>
	</section></body></html>`
	snParts, err := indexer.ResolveGetComicsDownloadParts(sizeNoteHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, snParts, 1)

	// 12. Confirmed part headings separate parts even when Part 1 has only Pixeldrain or only Mega.
	pdPart1HTML := `<html><body><section class="post-contents">
		<p>Part 1</p>
		<a href="https://pixeldrain.com/u/OnlyPD01">Pixeldrain</a>
		<p>Part 2</p>
		<a href="https://getcomics.org/dls/pdpart2-main">Main Server</a>
	</section></body></html>`
	pdPart1Parts, err := indexer.ResolveGetComicsDownloadParts(pdPart1HTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, pdPart1Parts, 2, "Pixeldrain-only Part 1 + Main Server Part 2 must resolve as 2 parts")
	assert.Equal(t, "https://pixeldrain.com/u/OnlyPD01", pdPart1Parts[0].Candidates[0].URL)
	assert.Equal(t, "https://getcomics.org/dls/pdpart2-main", pdPart1Parts[1].Candidates[0].URL)

	megaPart1HTML := `<html><body><section class="post-contents">
		<p>Part 1</p>
		<a href="https://mega.nz/file/onlymega">Mega</a>
		<p>Part 2</p>
		<a href="https://getcomics.org/dls/mgpart2-main">Main Server</a>
	</section></body></html>`
	_, err = indexer.ResolveGetComicsDownloadParts(megaPart1HTML, "https://getcomics.org", true)
	require.ErrorIs(t, err, indexer.ErrIncompleteMultiPart)
	assert.Contains(t, err.Error(), "MEGA")

	// 13. Bold part labels (<strong> / <b>) outside <p> also act as section boundaries.
	boldPartHTML := `<html><body><section class="post-contents">
		<div><strong>Part 1</strong><a href="https://pixeldrain.com/u/BoldPD01">Pixeldrain</a></div>
		<div><strong>Part 2</strong><a href="https://getcomics.org/dls/boldpart2-main">Main Server</a></div>
	</section></body></html>`
	boldParts, err := indexer.ResolveGetComicsDownloadParts(boldPartHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, boldParts, 2, "bold Part 1 / Part 2 labels inside <div> must separate parts")
	assert.Equal(t, "https://pixeldrain.com/u/BoldPD01", boldParts[0].Candidates[0].URL)
	assert.Equal(t, "https://getcomics.org/dls/boldpart2-main", boldParts[1].Candidates[0].URL)

	// 14. Titled download list items without numeric markers (e.g. "Batman: Year One" + "Batman: The Long Halloween")
	//     must resolve as separate parts rather than being merged into a bare provider list.
	titledListHTML := `<html><body><section class="post-contents"><ul>
		<li>Batman: Year One: <a href="https://getcomics.org/dls/bat-yo">Main Server</a></li>
		<li>Batman: The Long Halloween: <a href="https://getcomics.org/dls/bat-tlh">Main Server</a></li>
	</ul></section></body></html>`
	titledParts, err := indexer.ResolveGetComicsDownloadParts(titledListHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, titledParts, 2, "distinct titled <li> items must resolve as 2 parts")
	assert.Equal(t, "https://getcomics.org/dls/bat-yo", titledParts[0].Candidates[0].URL)
	assert.Equal(t, "https://getcomics.org/dls/bat-tlh", titledParts[1].Candidates[0].URL)

	// 15. Numbered provider labels ("Main Server #1:", "Main Server #2:", "Pixeldrain:") must stay 1 single part.
	numberedProvidersHTML := `<html><body><section class="post-contents"><ul>
		<li>Main Server #1: <a href="https://getcomics.org/dls/np-a">Main Server</a></li>
		<li>Main Server #2: <a href="https://getcomics.org/dls/np-b">Main Server 2</a></li>
		<li>Pixeldrain: <a href="https://pixeldrain.com/u/File0001">Pixeldrain</a></li>
	</ul></section></body></html>`
	npParts, err := indexer.ResolveGetComicsDownloadParts(numberedProvidersHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, npParts, 1, "numbered provider labels Main Server #1/#2 + Pixeldrain must stay 1 part")
	require.Len(t, npParts[0].Candidates, 2)
	assert.Equal(t, "https://getcomics.org/dls/np-a", npParts[0].Candidates[0].URL)
	assert.Equal(t, "https://pixeldrain.com/u/File0001", npParts[0].Candidates[1].URL)

	// 16. Duplicate primary reappearing with a Pixeldrain fallback merges the fallback into the existing part.
	dupMergeHTML := `<html><body><section class="post-contents">
		<a href="https://getcomics.org/dls/dup-a" title="Download Now">Download Now</a>
		<hr />
		<a href="https://getcomics.org/dls/dup-a" title="Download Now">Download Now</a>
		<a href="https://pixeldrain.com/u/DupMerge1" title="Pixeldrain">Pixeldrain</a>
	</section></body></html>`
	dupParts, err := indexer.ResolveGetComicsDownloadParts(dupMergeHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, dupParts, 1)
	require.Len(t, dupParts[0].Candidates, 2)
	assert.Equal(t, "https://getcomics.org/dls/dup-a", dupParts[0].Candidates[0].URL)
	assert.Equal(t, "https://pixeldrain.com/u/DupMerge1", dupParts[0].Candidates[1].URL)

	// 17. Bold text nested inside a download anchor must NOT flush and split off Pixeldrain.
	boldInAnchorHTML := `<html><body><section class="post-contents">
		<a href="https://getcomics.org/dls/bia-a" title="Download Now"><strong>Download Part 1</strong></a>
		<a href="https://pixeldrain.com/u/BIAPart1">Pixeldrain</a>
	</section></body></html>`
	biaParts, err := indexer.ResolveGetComicsDownloadParts(boldInAnchorHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, biaParts, 1)
	require.Len(t, biaParts[0].Candidates, 2)

	// 18. Comic titles containing "How to" or "Torrent" with issue numbers must resolve as distinct parts.
	httydHTML := `<html><body><section class="post-contents"><ul>
		<li>How to Train Your Dragon #1: <a href="https://getcomics.org/dls/httyd-1">Main Server</a></li>
		<li>How to Train Your Dragon #2: <a href="https://getcomics.org/dls/httyd-2">Main Server</a></li>
	</ul></section></body></html>`
	httydParts, err := indexer.ResolveGetComicsDownloadParts(httydHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, httydParts, 2)

	torrentTitleHTML := `<html><body><section class="post-contents"><ul>
		<li>Torrent #1: <a href="https://getcomics.org/dls/tor-1">Main Server</a></li>
		<li>Torrent #2: <a href="https://getcomics.org/dls/tor-2">Main Server</a></li>
	</ul></section></body></html>`
	torParts, err := indexer.ResolveGetComicsDownloadParts(torrentTitleHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, torParts, 2)

	// 19. Issue markers inside <li><a> link text ("Batman #1 Download Now") resolve as distinct parts.
	linkMarkerListHTML := `<html><body><section class="post-contents"><ul>
		<li><a href="https://getcomics.org/dls/lm-1">Batman #1 Download Now</a></li>
		<li><a href="https://getcomics.org/dls/lm-2">Batman #2 Download Now</a></li>
	</ul></section></body></html>`
	lmParts, err := indexer.ResolveGetComicsDownloadParts(linkMarkerListHTML, "https://getcomics.org", true)
	require.NoError(t, err)
	require.Len(t, lmParts, 2)
	assert.Equal(t, "https://getcomics.org/dls/lm-1", lmParts[0].Candidates[0].URL)
	assert.Equal(t, "https://getcomics.org/dls/lm-2", lmParts[1].Candidates[0].URL)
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
