package downloader_test

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/guttarr/guttarr/internal/downloader"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func makeTestCBZBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("page001.jpg")
	require.NoError(t, err)
	_, err = w.Write([]byte("\xff\xd8\xff\xe0fake-jpeg-data"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func makeTestZipPackBytes(t *testing.T, filenames ...string) []byte {
	t.Helper()
	cbz := makeTestCBZBytes(t)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range filenames {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = w.Write(cbz)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func waitForDirectStatus(t *testing.T, svc *downloader.Service, wantStatus string, timeout time.Duration) downloader.QueueItem {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		items, err := svc.ListQueue(context.Background())
		require.NoError(t, err)
		for _, it := range items {
			if it.ClientID == downloader.DirectClientID && it.Status == wantStatus {
				return it
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	items, _ := svc.ListQueue(context.Background())
	t.Fatalf("timed out waiting for direct download status %q; queue=%+v", wantStatus, items)
	return downloader.QueueItem{}
}

func TestDirectDownloadDisabledAndHostValidation(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "ddl_val.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	svc := downloader.NewService(db, nil)
	svc.SetDataDir(t.TempDir())

	// Disabled by default.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Absolute Batman #1 (2024)",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: "https://getcomics.org/dc/absolute-batman-1/",
	})
	require.ErrorIs(t, err, downloader.ErrDirectDownloadDisabled)

	// Enable GetComics and reject foreign host URL.
	_, err = db.ExecContext(ctx, "UPDATE getcomics_config SET enabled = 1, base_url = 'https://getcomics.org' WHERE id = 1")
	require.NoError(t, err)

	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Evil",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: "https://evil.example.com/file.cbz",
	})
	require.ErrorIs(t, err, downloader.ErrDirectDownloadURLNotAllowed)
}

func TestDirectDownloadCBZAndPostImportCleanup(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_cbz.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	cbzBytes := makeTestCBZBytes(t)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dc/absolute-batman-1/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body>
				<a class="aio-blue" href="` + srv.URL + `/dls/pixel" title="PIXELDRAIN">PIXELDRAIN</a>
				<a class="aio-red" href="` + srv.URL + `/dls/main-1" title="DOWNLOAD NOW">DOWNLOAD NOW</a>
			</body></html>`))
		case "/dls/main-1":
			http.Redirect(w, r, srv.URL+"/files/Absolute%20Batman%20%231%20%282024%29.cbz", http.StatusFound)
		case "/files/Absolute Batman #1 (2024).cbz":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(cbzBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dlDir := filepath.Join(tmp, "custom-ddl")
	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config
		SET enabled = 1, base_url = ?, download_dir = ?, remove_completed = 1, max_concurrent = 1
		WHERE id = 1`, srv.URL, dlDir)
	require.NoError(t, err)

	svc := downloader.NewService(db, srv.Client())
	svc.SetDataDir(tmp)
	svc.SetAllowPrivateDirectDownloadsForTest(true)
	svc.StartDirectManager(ctx)

	clientName, err := svc.GrabRelease(ctx, downloader.GrabInput{
		GUID:        "getcomics:414655",
		Title:       "Absolute Batman #1 (2024)",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/dc/absolute-batman-1/",
	})
	require.NoError(t, err)
	assert.Equal(t, downloader.DirectClientName, clientName)

	item := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	assert.Equal(t, "direct", item.ClientType)
	assert.Equal(t, float64(100), item.ProgressPct)
	assert.Equal(t, int64(len(cbzBytes)), item.SizeBytes)
	assert.True(t, filepath.IsAbs(item.SavePath))

	expectedFile := filepath.Join(item.SavePath, "Absolute Batman #1 (2024).cbz")
	_, statErr := os.Stat(expectedFile)
	require.NoError(t, statErr, "downloaded .cbz must exist inside save_path")

	// Verify download_history recorded protocol = 'ddl'.
	var histProto string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT protocol FROM download_history WHERE guid = 'getcomics:414655'").Scan(&histProto))
	assert.Equal(t, "ddl", histProto)

	// Post-import action with remove_completed = 1 deletes folder and removes queue row.
	res, err := svc.PostImportAction(ctx, downloader.DirectClientID, item.ID)
	require.NoError(t, err)
	assert.True(t, res.RemovedFromClient)
	assert.Contains(t, res.Description, "removed direct download")

	_, statErr = os.Stat(item.SavePath)
	assert.True(t, os.IsNotExist(statErr), "temporary direct download folder should be deleted after post-import")

	remaining, err := svc.ListQueue(ctx)
	require.NoError(t, err)
	assert.Empty(t, remaining)
}

func TestDirectDownloadZipPackExtractionAndImageZipRename(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_zip.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	packBytes := makeTestZipPackBytes(t, "Absolute Batman #1.cbz", "nested/Absolute Batman #2.cbz")
	imgZipBytes := makeTestCBZBytes(t) // ZIP containing only page001.jpg

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pack/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/pack.zip" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/dl/pack.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(packBytes)
		case "/imgzip/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/single.zip" title="MAIN SERVER">MAIN SERVER</a>`))
		case "/dl/single.zip":
			w.Header().Set("Content-Type", "application/zip")
			_, _ = w.Write(imgZipBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, base_url = ?, remove_completed = 0, max_concurrent = 2 WHERE id = 1`, srv.URL)
	require.NoError(t, err)

	svc := downloader.NewService(db, srv.Client())
	svc.SetDataDir(tmp)
	svc.SetAllowPrivateDirectDownloadsForTest(true)
	svc.StartDirectManager(ctx)

	// 1. Multi-issue ZIP pack -> extracts inner CBZs and deletes parent .zip.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Absolute Batman #1-2 (2024)",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/pack/",
	})
	require.NoError(t, err)

	packItem := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	_, err = os.Stat(filepath.Join(packItem.SavePath, "Absolute Batman #1.cbz"))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(packItem.SavePath, "Absolute Batman #2.cbz"))
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(packItem.SavePath, "pack.zip"))
	assert.True(t, os.IsNotExist(err), "parent pack .zip should be removed after extraction")

	// With remove_completed = 0, PostImportAction must keep files and queue entry.
	res, err := svc.PostImportAction(ctx, downloader.DirectClientID, packItem.ID)
	require.NoError(t, err)
	assert.False(t, res.RemovedFromClient)
	_, err = os.Stat(packItem.SavePath)
	require.NoError(t, err)

	// Manual removal cleans up.
	require.NoError(t, svc.RemoveDirectDownload(ctx, packItem.ID, true))
	_, err = os.Stat(packItem.SavePath)
	assert.True(t, os.IsNotExist(err))

	// 2. Image-only ZIP -> renamed to .cbz.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Single Issue Zip",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/imgzip/",
	})
	require.NoError(t, err)

	imgItem := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	_, err = os.Stat(filepath.Join(imgItem.SavePath, "single.cbz"))
	require.NoError(t, err, "image-only .zip should be renamed to .cbz")
}

func TestDirectDownloadErrorRetryAndCancelFIFO(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_err.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	cbzBytes := makeTestCBZBytes(t)
	var failFirst atomic.Bool
	failFirst.Store(true)
	blockCh := make(chan struct{})
	defer close(blockCh)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/flaky/":
			if failFirst.Load() {
				_, _ = w.Write([]byte(`<a href="https://mega.nz/file/1" title="MEGA">MEGA</a>`))
				return
			}
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/ok.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/ok.cbz":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(cbzBytes)
		case "/slow/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/slow.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/slow.cbz":
			w.Header().Set("Content-Type", "application/octet-stream")
			select {
			case <-r.Context().Done():
			case <-blockCh:
				_, _ = w.Write(cbzBytes)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, base_url = ?, remove_completed = 1, max_concurrent = 1 WHERE id = 1`, srv.URL)
	require.NoError(t, err)

	svc := downloader.NewService(db, srv.Client())
	svc.SetDataDir(tmp)
	svc.SetAllowPrivateDirectDownloadsForTest(true)
	svc.StartDirectManager(ctx)

	// 1. Third-party-only post fails with clear error, then succeeds on Retry.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Spawn #350",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/flaky/",
	})
	require.NoError(t, err)

	errItem := waitForDirectStatus(t, svc, "error", 5*time.Second)
	assert.Contains(t, errItem.ErrorMessage, "MEGA")

	failFirst.Store(false)
	require.NoError(t, svc.RetryDirectDownload(ctx, errItem.ID))
	okItem := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	assert.Equal(t, errItem.ID, okItem.ID)
	require.NoError(t, svc.RemoveDirectDownload(ctx, okItem.ID, true))

	// 2. Slow download + queued second download -> cancelling first starts second.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Slow Comic #1",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/slow/",
	})
	require.NoError(t, err)
	slowItem := waitForDirectStatus(t, svc, "downloading", 5*time.Second)

	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Queued Comic #2",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/flaky/",
	})
	require.NoError(t, err)

	require.NoError(t, svc.CancelDirectDownload(ctx, slowItem.ID))
	doneItem := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	assert.Equal(t, "Queued Comic #2", doneItem.Title)
}

func TestDirectDownloadBlocksPrivateRedirectByDefault(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_ssrf.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<a href="http://127.0.0.1:9999/secret.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, base_url = ?, max_concurrent = 1 WHERE id = 1`, srv.URL)
	require.NoError(t, err)

	// Default production mode: allowPrivateDirect = false!
	svc := downloader.NewService(db, nil)
	svc.SetDataDir(tmp)
	svc.StartDirectManager(ctx)

	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "SSRF Test",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/dc/ssrf/",
	})
	require.NoError(t, err)

	errItem := waitForDirectStatus(t, svc, "error", 5*time.Second)
	assert.Contains(t, errItem.ErrorMessage, "private or local")
}

func TestDirectDownloadPixeldrainFallbackAndToggle(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_pixeldrain.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	cbzBytes := makeTestCBZBytes(t)
	var pdHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pd-only/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body>
				<a class="aio-blue" href="` + srv.URL + `/dls/pd-wrap" title="PIXELDRAIN">PIXELDRAIN</a>
				<a class="aio-blue" href="https://mega.nz/file/abc" title="MEGA">MEGA</a>
			</body></html>`))
		case "/main-broken/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body>
				<a class="aio-red" href="` + srv.URL + `/dls/main-dead" title="DOWNLOAD NOW">DOWNLOAD NOW</a>
				<a class="aio-blue" href="` + srv.URL + `/dls/pd-wrap" title="PIXELDRAIN">PIXELDRAIN</a>
			</body></html>`))
		case "/dls/main-dead":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("not found"))
		case "/dls/pd-wrap":
			http.Redirect(w, r, srv.URL+"/u/pfFGK7pH", http.StatusFound)
		case "/pd-rate-limit/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body>
				<a class="aio-blue" href="` + srv.URL + `/u/rateLim1" title="PIXELDRAIN">PIXELDRAIN</a>
			</body></html>`))
		case "/api/file/rateLim1":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"success":false,"value":"file_rate_limited","message":"Bandwidth limit exceeded"}`))
		case "/api/file/pfFGK7pH":
			pdHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.comicbook+zip")
			w.Header().Set("Content-Disposition", `attachment; filename="Ripcord (2026).cbz"`)
			_, _ = w.Write(cbzBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// 1. With pixeldrain_enabled = 0, Pixeldrain-only post fails cleanly.
	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, base_url = ?, pixeldrain_enabled = 0, max_concurrent = 1 WHERE id = 1`, srv.URL)
	require.NoError(t, err)

	svc := downloader.NewService(db, srv.Client())
	svc.SetDataDir(tmp)
	svc.SetAllowPrivateDirectDownloadsForTest(true)
	svc.StartDirectManager(ctx)

	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Ripcord (TPB) (2026)",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/pd-only/",
	})
	require.NoError(t, err)

	errItem := waitForDirectStatus(t, svc, "error", 5*time.Second)
	assert.Contains(t, errItem.ErrorMessage, "PIXELDRAIN")
	assert.Equal(t, int32(0), pdHits.Load())

	// 2. Enable Pixeldrain and Retry -> succeeds via /api/file/pfFGK7pH!
	_, err = db.ExecContext(ctx, "UPDATE getcomics_config SET pixeldrain_enabled = 1 WHERE id = 1")
	require.NoError(t, err)
	require.NoError(t, svc.RetryDirectDownload(ctx, errItem.ID))

	doneItem := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	assert.Equal(t, errItem.ID, doneItem.ID)
	assert.Equal(t, int32(1), pdHits.Load())
	_, err = os.Stat(filepath.Join(doneItem.SavePath, "Ripcord (2026).cbz"))
	require.NoError(t, err)
	require.NoError(t, svc.RemoveDirectDownload(ctx, doneItem.ID, true))

	// 3. When primary DOWNLOAD NOW returns 404, automatically falls back to Pixeldrain!
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Fallback Comic #1",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/main-broken/",
	})
	require.NoError(t, err)

	fbItem := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	assert.Equal(t, int32(2), pdHits.Load())
	_, err = os.Stat(filepath.Join(fbItem.SavePath, "Ripcord (2026).cbz"))
	require.NoError(t, err)
	require.NoError(t, svc.RemoveDirectDownload(ctx, fbItem.ID, true))

	// 4. Pixeldrain JSON error (e.g., 429 bandwidth limit) surfaces cleanly and schedules an automatic retry.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Rate Limited Comic #1",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/pd-rate-limit/",
	})
	require.NoError(t, err)

	rlItem := waitForDirectStatus(t, svc, "retrying", 5*time.Second)
	assert.Contains(t, rlItem.ErrorMessage, "HTTP 429")
	assert.Contains(t, rlItem.ErrorMessage, "Bandwidth limit exceeded")
}

func TestDirectDownloadAutoResumeOnRestartAndSpeedLimit(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_resume_speed.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// Build a ~96 KiB uncompressed valid CBZ payload so speed throttling is measurable without slowing tests.
	var bigBuf bytes.Buffer
	zw := zip.NewWriter(&bigBuf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "page001.jpg", Method: zip.Store})
	require.NoError(t, err)
	_, err = w.Write(bytes.Repeat([]byte("A"), 96*1024))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	bigCBZ := bigBuf.Bytes()
	require.GreaterOrEqual(t, len(bigCBZ), 96*1024)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/resume/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/big.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/dl/big.cbz":
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(bigCBZ)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Configure a 256 KB/s speed limit (~96 KiB payload should take >= ~200ms).
	rootDir := filepath.Join(tmp, "ddl-root")
	jobDir := filepath.Join(rootDir, "dl-interrupted")
	require.NoError(t, os.MkdirAll(jobDir, 0o755))
	stalePart := filepath.Join(jobDir, "stale.cbz.part")
	require.NoError(t, os.WriteFile(stalePart, []byte("partial"), 0o644))

	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config
		SET enabled = 1, base_url = ?, download_dir = ?, speed_limit_kbps = 256, max_concurrent = 1
		WHERE id = 1`, srv.URL, rootDir)
	require.NoError(t, err)

	// Simulate a row left in status='downloading' from before a container restart.
	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO direct_downloads (id, title, source_name, page_url, root_dir, dest_dir, status, downloaded_bytes, total_bytes, created_at, updated_at)
		VALUES ('dl-interrupted', 'Interrupted Comic #1', 'GetComics', ?, ?, ?, 'downloading', 12345, 98304, ?, ?)`,
		srv.URL+"/resume/", rootDir, jobDir, now, now)
	require.NoError(t, err)

	svc := downloader.NewService(db, srv.Client())
	svc.SetDataDir(tmp)
	svc.SetAllowPrivateDirectDownloadsForTest(true)

	start := time.Now()
	svc.StartDirectManager(ctx)

	// Must automatically requeue and complete without any manual Retry click!
	done := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	elapsed := time.Since(start)
	assert.Equal(t, "dl-interrupted", done.ID)
	_, err = os.Stat(stalePart)
	assert.True(t, os.IsNotExist(err), "stale .part file from interrupted download must be cleaned up")
	_, err = os.Stat(filepath.Join(done.SavePath, "big.cbz"))
	require.NoError(t, err)
	assert.GreaterOrEqual(t, elapsed, 200*time.Millisecond, "256 KB/s speed limit must throttle a ~96 KiB download")
}

func TestDirectDownloadRestartRecoveryRejectsSymlinkDest(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_symlink_recovery.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	rootDir := filepath.Join(tmp, "ddl-root")
	require.NoError(t, os.MkdirAll(rootDir, 0o755))
	outsideDir := filepath.Join(tmp, "outside-secret")
	require.NoError(t, os.MkdirAll(outsideDir, 0o755))
	sentinel := filepath.Join(outsideDir, "keep.txt")
	require.NoError(t, os.WriteFile(sentinel, []byte("untouched"), 0o644))

	symlinkDest := filepath.Join(rootDir, "dl-symlink")
	require.NoError(t, os.Symlink(outsideDir, symlinkDest))

	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, download_dir = ? WHERE id = 1`, rootDir)
	require.NoError(t, err)

	now := time.Now().UTC()
	_, err = db.ExecContext(ctx, `
		INSERT INTO direct_downloads (id, title, source_name, page_url, root_dir, dest_dir, status, created_at, updated_at)
		VALUES ('dl-symlink', 'Symlink Job #1', 'GetComics', 'https://getcomics.org/test/', ?, ?, 'downloading', ?, ?)`,
		rootDir, symlinkDest, now, now)
	require.NoError(t, err)

	svc := downloader.NewService(db, http.DefaultClient)
	svc.SetDataDir(tmp)
	svc.StartDirectManager(ctx)

	errItem := waitForDirectStatus(t, svc, "error", 3*time.Second)
	assert.Equal(t, "dl-symlink", errItem.ID)
	assert.Contains(t, errItem.ErrorMessage, "symlink")
	data, readErr := os.ReadFile(sentinel)
	require.NoError(t, readErr)
	assert.Equal(t, "untouched", string(data))
}

func TestDirectDownloadLiveSpeedLimitUpdateInFlight(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_live_speed.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	// ~128 KiB uncompressed CBZ: at 16 KB/s this would take ~8s if speed limit couldn't be lifted live.
	var bigBuf bytes.Buffer
	zw := zip.NewWriter(&bigBuf)
	w, err := zw.CreateHeader(&zip.FileHeader{Name: "page001.jpg", Method: zip.Store})
	require.NoError(t, err)
	_, err = w.Write(bytes.Repeat([]byte("B"), 128*1024))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	bigCBZ := bigBuf.Bytes()

	startedCh := make(chan struct{}, 1)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live-speed/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/live.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/dl/live.cbz":
			select {
			case startedCh <- struct{}{}:
			default:
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(bigCBZ)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, base_url = ?, speed_limit_kbps = 16, max_concurrent = 1 WHERE id = 1`, srv.URL)
	require.NoError(t, err)

	svc := downloader.NewService(db, srv.Client())
	svc.SetDataDir(tmp)
	svc.SetAllowPrivateDirectDownloadsForTest(true)
	svc.StartDirectManager(ctx)

	start := time.Now()
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		Title:       "Live Speed Comic #1",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/live-speed/",
	})
	require.NoError(t, err)

	select {
	case <-startedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for download request to start")
	}
	// Let the first throttled chunk sleep begin, then lift the speed limit live to unlimited (0).
	time.Sleep(100 * time.Millisecond)
	svc.SetDirectSpeedLimit(0)

	done := waitForDirectStatus(t, svc, "completed", 3*time.Second)
	assert.Equal(t, "completed", done.Status)
	assert.Less(t, time.Since(start), 2*time.Second, "lifting speed limit to 0 mid-download must wake and finish immediately")
}

func TestDirectDownloadAutoRetryTransientAndExhaustion(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_retries.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	cbzBytes := makeTestCBZBytes(t)
	var flakyHits, deadHits, permHits, retryNowHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/flaky/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/flaky.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/dl/flaky.cbz":
			n := flakyHits.Add(1)
			if n <= 2 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(cbzBytes)
		case "/dead/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/dead.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/dl/dead.cbz":
			deadHits.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		case "/perm/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/perm.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/dl/perm.cbz":
			permHits.Add(1)
			w.WriteHeader(http.StatusNotFound)
		case "/retrynow/":
			_, _ = w.Write([]byte(`<a href="` + srv.URL + `/dl/retrynow.cbz" title="DOWNLOAD NOW">DOWNLOAD NOW</a>`))
		case "/dl/retrynow.cbz":
			n := retryNowHits.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			_, _ = w.Write(cbzBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config SET enabled = 1, base_url = ?, max_concurrent = 1, max_retries = 3 WHERE id = 1`, srv.URL)
	require.NoError(t, err)

	svc := downloader.NewService(db, srv.Client())
	svc.SetDataDir(tmp)
	svc.SetAllowPrivateDirectDownloadsForTest(true)
	svc.SetDirectRetryBackoffsForTest([]time.Duration{25 * time.Millisecond, 25 * time.Millisecond})
	svc.StartDirectManager(ctx)

	// 1. Transient 502 twice, then 200 -> auto-retries and completes without manual click!
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		GUID:        "getcomics:flaky-1",
		Title:       "Flaky Comic #1",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/flaky/",
	})
	require.NoError(t, err)

	done := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	assert.Equal(t, int32(3), flakyHits.Load())
	require.NoError(t, svc.RemoveDirectDownload(ctx, done.ID, true))

	// 2. Always 503 with max_retries = 2 -> retries twice (3 attempts total), then errors and marks history failed.
	_, err = db.ExecContext(ctx, "UPDATE getcomics_config SET max_retries = 2 WHERE id = 1")
	require.NoError(t, err)
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		GUID:        "getcomics:dead-1",
		Title:       "Dead Server Comic #1",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/dead/",
	})
	require.NoError(t, err)

	deadItem := waitForDirectStatus(t, svc, "error", 5*time.Second)
	assert.Equal(t, int32(3), deadHits.Load())
	assert.Contains(t, deadItem.ErrorMessage, "failed after 2 automatic retries")
	require.Eventually(t, func() bool {
		var histStatus string
		var histAttempts int
		if qErr := db.QueryRowContext(ctx,
			"SELECT status, failed_attempts FROM download_history WHERE guid = 'getcomics:dead-1'").Scan(&histStatus, &histAttempts); qErr != nil {
			return false
		}
		return histStatus == "failed" && histAttempts == 3
	}, 2*time.Second, 20*time.Millisecond)
	require.NoError(t, svc.RemoveDirectDownload(ctx, deadItem.ID, true))

	// 3. Permanent HTTP 404 -> fails immediately without burning retries (1 hit total).
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		GUID:        "getcomics:perm-1",
		Title:       "Missing Comic #1",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/perm/",
	})
	require.NoError(t, err)

	permItem := waitForDirectStatus(t, svc, "error", 5*time.Second)
	assert.Equal(t, int32(1), permHits.Load())
	require.Eventually(t, func() bool {
		var histStatus string
		var histAttempts int
		if qErr := db.QueryRowContext(ctx,
			"SELECT status, failed_attempts FROM download_history WHERE guid = 'getcomics:perm-1'").Scan(&histStatus, &histAttempts); qErr != nil {
			return false
		}
		return histStatus == "failed" && histAttempts == 1
	}, 2*time.Second, 20*time.Millisecond)
	require.NoError(t, svc.RemoveDirectDownload(ctx, permItem.ID, true))

	// 4. "Retry Now" on a job waiting in backoff ('retrying' status) executes immediately.
	svc.SetDirectRetryBackoffsForTest([]time.Duration{30 * time.Second})
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		GUID:        "getcomics:retrynow-1",
		Title:       "Retry Now Comic #1",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/retrynow/",
	})
	require.NoError(t, err)

	retryingItem := waitForDirectStatus(t, svc, "retrying", 5*time.Second)
	assert.Equal(t, 1, retryingItem.RetryCount)
	assert.Equal(t, 2, retryingItem.MaxRetries)
	assert.NotNil(t, retryingItem.NextRetryAt)

	require.NoError(t, svc.RetryDirectDownload(ctx, retryingItem.ID))
	completedNow := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	assert.Equal(t, int32(2), retryNowHits.Load())
	assert.Equal(t, retryingItem.ID, completedNow.ID)
}

func TestDirectDownloadMultiPartPostWithPerPartPixeldrainFallbackAndCollisionDedup(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := database.Open(ctx, filepath.Join(tmp, "ddl_multipart.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	part1Zip := makeTestZipPackBytes(t, "Hellboy in Hell 001.cbz", "Hellboy in Hell 002.cbz")
	part2CBZ := makeTestCBZBytes(t)
	var part1Hits, part2MainHits, part2PDHits, mirrorHits atomic.Int32

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/other-comics/hellboy-hell-1-10/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body><section class="post-contents">
				<p><strong>Hellboy in Hell #1-9</strong></p>
				<div class="aio-button-center"><a href="` + srv.URL + `/dls/p1-main" title="Download Now">Download Now</a></div>
				<div class="aio-button-center"><a href="` + srv.URL + `/dls/p1-mirror" title="Mirror Download">Mirror Download</a></div>
				<div class="aio-button-center"><a href="` + srv.URL + `/u/Part1PD" title="PIXELDRAIN">PIXELDRAIN</a></div>
				<hr />
				<p><strong>Hellboy in Hell #10</strong></p>
				<div class="aio-button-center"><a href="` + srv.URL + `/dls/p2-main" title="Download Now">Download Now</a></div>
				<div class="aio-button-center"><a href="` + srv.URL + `/dls/p2-mirror" title="Mirror Download">Mirror Download</a></div>
				<div class="aio-button-center"><a href="` + srv.URL + `/u/Part2PD" title="PIXELDRAIN">PIXELDRAIN</a></div>
				<hr />
				<p><strong>Screenshots :</strong></p>
			</section></body></html>`))
		case "/dls/p1-main":
			part1Hits.Add(1)
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="Hellboy-1-9.zip"`)
			_, _ = w.Write(part1Zip)
		case "/dls/p1-mirror", "/dls/p2-mirror":
			mirrorHits.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		case "/dls/p2-main":
			part2MainHits.Add(1)
			w.WriteHeader(http.StatusBadGateway)
		case "/api/file/Part2PD":
			part2PDHits.Add(1)
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="Hellboy in Hell 010.cbz"`)
			_, _ = w.Write(part2CBZ)
		case "/collision/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body><section class="post-contents">
				<a href="` + srv.URL + `/dls/col-1" title="Download Now">Download Now</a>
				<hr />
				<a href="` + srv.URL + `/dls/col-2" title="Download Now">Download Now</a>
			</section></body></html>`))
		case "/dls/col-1", "/dls/col-2":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="download.cbz"`)
			_, _ = w.Write(part2CBZ)
		case "/longcollision/":
			w.Header().Set("Content-Type", "text/html; charset=UTF-8")
			_, _ = w.Write([]byte(`<html><body><section class="post-contents">
				<a href="` + srv.URL + `/dls/long-1" title="Download Now">Download Now</a>
				<hr />
				<a href="` + srv.URL + `/dls/long-2" title="Download Now">Download Now</a>
			</section></body></html>`))
		case "/dls/long-1", "/dls/long-2":
			longZip := makeTestZipPackBytes(t, strings.Repeat("x", 251)+".cbz")
			w.Header().Set("Content-Type", "application/zip")
			w.Header().Set("Content-Disposition", `attachment; filename="longpack.zip"`)
			_, _ = w.Write(longZip)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	_, err = db.ExecContext(ctx, `
		UPDATE getcomics_config
		SET enabled = 1, base_url = ?, pixeldrain_enabled = 1, remove_completed = 1, max_concurrent = 1, max_retries = 0
		WHERE id = 1`, srv.URL)
	require.NoError(t, err)

	svc := downloader.NewService(db, srv.Client())
	svc.SetDataDir(tmp)
	svc.SetAllowPrivateDirectDownloadsForTest(true)
	svc.StartDirectManager(ctx)

	// 1. Multi-part post: Part 1 from Main Server (ZIP pack) + Part 2 failing Main Server -> Pixeldrain fallback
	//    without wiping or re-downloading Part 1.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		GUID:        "getcomics:hih-multi",
		Title:       "Hellboy in Hell #1-10 (2012-2016)",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/other-comics/hellboy-hell-1-10/",
	})
	require.NoError(t, err)

	item := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	assert.Equal(t, float64(100), item.ProgressPct)
	assert.Equal(t, int64(len(part1Zip)+len(part2CBZ)), item.SizeBytes)
	assert.Equal(t, int32(1), part1Hits.Load(), "Part 1 must be downloaded exactly once")
	assert.Equal(t, int32(1), part2MainHits.Load(), "Part 2 primary must be tried once")
	assert.Equal(t, int32(1), part2PDHits.Load(), "Part 2 must fall back to its own Pixeldrain link")
	assert.Equal(t, int32(0), mirrorHits.Load(), "Mirror Download buttons must never be downloaded as parts")

	entries, err := os.ReadDir(item.SavePath)
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	assert.ElementsMatch(t, []string{
		"Hellboy in Hell 001.cbz",
		"Hellboy in Hell 002.cbz",
		"Hellboy in Hell 010.cbz",
	}, names, "save_path must contain all extracted files from both parts with no .part-* leftovers")

	require.NoError(t, svc.RemoveDirectDownload(ctx, item.ID, true))

	// 2. Identical generic filenames across two parts must be deduplicated instead of overwriting.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		GUID:        "getcomics:col-multi",
		Title:       "Generic Pack #1-2",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/collision/",
	})
	require.NoError(t, err)

	colItem := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	colEntries, err := os.ReadDir(colItem.SavePath)
	require.NoError(t, err)
	colNames := make([]string, 0, len(colEntries))
	for _, e := range colEntries {
		colNames = append(colNames, e.Name())
	}
	assert.ElementsMatch(t, []string{"download.cbz", "download_2.cbz"}, colNames)
	require.NoError(t, svc.RemoveDirectDownload(ctx, colItem.ID, true))

	// 3. 255-byte filename collision across two parts truncates stem cleanly for "_2" suffix instead of ENAMETOOLONG.
	_, err = svc.GrabRelease(ctx, downloader.GrabInput{
		GUID:        "getcomics:longcol-multi",
		Title:       "Long Filename Pack #1-2",
		Indexer:     "GetComics",
		Protocol:    "ddl",
		DownloadURL: srv.URL + "/longcollision/",
	})
	require.NoError(t, err)

	longItem := waitForDirectStatus(t, svc, "completed", 5*time.Second)
	longEntries, err := os.ReadDir(longItem.SavePath)
	require.NoError(t, err)
	require.Len(t, longEntries, 2)
	for _, e := range longEntries {
		assert.LessOrEqual(t, len(e.Name()), 255)
		assert.True(t, strings.HasSuffix(e.Name(), ".cbz"))
	}
}
