package downloader_test

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
