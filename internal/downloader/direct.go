package downloader

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/guttarr/guttarr/internal/files"
	"github.com/guttarr/guttarr/internal/indexer"
	"github.com/guttarr/guttarr/internal/netutil"
	"github.com/guttarr/guttarr/internal/redact"
)

const (
	// DirectClientID is the virtual client ID used by the built-in direct downloader.
	DirectClientID = "builtin-direct"
	// DirectClientName is the human-readable client name shown in Activity & Queue.
	DirectClientName = "Direct Download"

	maxDirectPageBytes       = 8 << 20   // 8 MiB max article HTML page
	maxDirectDownloadBytes   = 4 << 30   // 4 GiB max single archive download
	maxDirectZipExtractBytes = 4 << 30   // 4 GiB max total extracted bytes from a .zip pack
	maxDirectZipEntries      = 500       // max files extracted from a .zip pack
	directMaxRedirects       = 10
)

var (
	// ErrDirectDownloadNotFound indicates a direct download record does not exist.
	ErrDirectDownloadNotFound = errors.New("direct download not found")
	// ErrDirectDownloadDisabled indicates GetComics direct download source is disabled.
	ErrDirectDownloadDisabled = errors.New("GetComics direct download source is disabled")
	// ErrDirectDownloadURLNotAllowed indicates the requested direct download URL does not match the configured GetComics host.
	ErrDirectDownloadURLNotAllowed = errors.New("direct download URL does not match configured GetComics host")

	directBodyIdleTimeout = 60 * time.Second
	directRetryBackoffs   = []time.Duration{30 * time.Second, 2 * time.Minute, 5 * time.Minute}
	directProxyFunc       = http.ProxyFromEnvironment
	directBaseDialer      = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, network, addr)
	}
)

type idleTimeoutConn struct {
	net.Conn
	idleTimeout time.Duration
}

func (c *idleTimeoutConn) Read(b []byte) (int, error) {
	if c.idleTimeout > 0 {
		_ = c.SetReadDeadline(time.Now().Add(c.idleTimeout))
	}
	return c.Conn.Read(b)
}

type directLiveProgress struct {
	downloaded int64
	total      int64
	speed      int64
	partIndex  int
	partCount  int
	partDone   int64
	partTotal  int64
}

type directActiveHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
}

type directManager struct {
	mu             sync.Mutex
	retryMu        sync.Mutex
	configSyncMu   sync.Mutex
	baseCtx        context.Context
	active         map[string]directActiveHandle
	liveProgress   map[string]directLiveProgress
	speedLimitKBps int
	speedNotify    chan struct{}
	retryTimer     *time.Timer
	retryWakeAt    time.Time
	retryBackoffs  []time.Duration
	onChange       func()
}

func newDirectManager() *directManager {
	return &directManager{
		active:       make(map[string]directActiveHandle),
		liveProgress: make(map[string]directLiveProgress),
		speedNotify:  make(chan struct{}),
	}
}

func (m *directManager) currentSpeedLimit() (int, <-chan struct{}) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.speedNotify == nil {
		m.speedNotify = make(chan struct{})
	}
	return m.speedLimitKBps, m.speedNotify
}

func (m *directManager) setSpeedLimit(kbps int) {
	if kbps < 0 {
		kbps = 0
	}
	m.mu.Lock()
	if m.speedLimitKBps != kbps {
		m.speedLimitKBps = kbps
		if m.speedNotify != nil {
			close(m.speedNotify)
		}
		m.speedNotify = make(chan struct{})
	}
	m.mu.Unlock()
}

// SetDirectSpeedLimit updates the live direct download speed cap (KB/s, 0 = unlimited)
// and wakes any active throttled transfers immediately so the new limit takes effect in-flight.
func (s *Service) SetDirectSpeedLimit(kbps int) {
	s.direct.setSpeedLimit(kbps)
}

// WithDirectConfigLock serializes GetComics config updates with direct-downloader config sync
// so a concurrent queue dispatch or overlapping save cannot overwrite a freshly saved live speed limit.
func (s *Service) WithDirectConfigLock(fn func() error) error {
	s.direct.configSyncMu.Lock()
	defer s.direct.configSyncMu.Unlock()
	return fn()
}

type directSourceConfig struct {
	enabled           bool
	baseURL           string
	downloadDir       string
	removeCompleted   bool
	pixeldrainEnabled bool
	speedLimitKBps    int
	maxConcurrent     int
	maxRetries        int
}

func (s *Service) loadDirectSourceConfig(ctx context.Context) (*directSourceConfig, error) {
	var cfg directSourceConfig
	var enabled, rem, pd int
	err := s.db.QueryRowContext(ctx, `
		SELECT enabled, base_url, download_dir, remove_completed, pixeldrain_enabled, speed_limit_kbps, max_concurrent, COALESCE(max_retries, 3)
		FROM getcomics_config WHERE id = 1`,
	).Scan(&enabled, &cfg.baseURL, &cfg.downloadDir, &rem, &pd, &cfg.speedLimitKBps, &cfg.maxConcurrent, &cfg.maxRetries)
	if errors.Is(err, sql.ErrNoRows) {
		return &directSourceConfig{
			enabled:           false,
			baseURL:           indexer.DefaultGetComicsBaseURL,
			removeCompleted:   true,
			pixeldrainEnabled: true,
			speedLimitKBps:    0,
			maxConcurrent:     1,
			maxRetries:        3,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	cfg.enabled = enabled == 1
	cfg.removeCompleted = rem == 1
	cfg.pixeldrainEnabled = pd == 1
	if cfg.speedLimitKBps < 0 {
		cfg.speedLimitKBps = 0
	}
	if strings.TrimSpace(cfg.baseURL) == "" {
		cfg.baseURL = indexer.DefaultGetComicsBaseURL
	}
	if cfg.maxConcurrent < 1 {
		cfg.maxConcurrent = 1
	} else if cfg.maxConcurrent > 4 {
		cfg.maxConcurrent = 4
	}
	if cfg.maxRetries < 0 {
		cfg.maxRetries = 0
	} else if cfg.maxRetries > 10 {
		cfg.maxRetries = 10
	}
	return &cfg, nil
}

// SetDirectRetryBackoffsForTest overrides the automatic retry backoff schedule for unit tests.
func (s *Service) SetDirectRetryBackoffsForTest(backoffs []time.Duration) {
	s.direct.mu.Lock()
	s.direct.retryBackoffs = append([]time.Duration(nil), backoffs...)
	s.direct.mu.Unlock()
}

func (s *Service) directRetryDelay(attempt int) time.Duration {
	s.direct.mu.Lock()
	sched := s.direct.retryBackoffs
	s.direct.mu.Unlock()
	if len(sched) == 0 {
		sched = directRetryBackoffs
	}
	if attempt < 1 {
		attempt = 1
	}
	idx := attempt - 1
	if idx >= len(sched) {
		idx = len(sched) - 1
	}
	if sched[idx] <= 0 {
		return time.Millisecond
	}
	return sched[idx]
}

func (s *Service) armDirectRetryWakeup(wakeAt time.Time) {
	delay := time.Until(wakeAt)
	if delay < 10*time.Millisecond {
		delay = 10 * time.Millisecond
	}
	s.direct.mu.Lock()
	if s.direct.retryTimer != nil && !s.direct.retryWakeAt.IsZero() && !wakeAt.Before(s.direct.retryWakeAt) {
		s.direct.mu.Unlock()
		return
	}
	if s.direct.retryTimer != nil {
		s.direct.retryTimer.Stop()
	}
	s.direct.retryWakeAt = wakeAt
	s.direct.retryTimer = time.AfterFunc(delay, func() {
		s.direct.mu.Lock()
		s.direct.retryTimer = nil
		s.direct.retryWakeAt = time.Time{}
		s.direct.mu.Unlock()
		if s.directBaseContext().Err() != nil {
			return
		}
		s.dispatchDirectQueue()
		s.notifyDirectChange()
	})
	s.direct.mu.Unlock()
}

type directHTTPStatusError struct {
	status int
	msg    string
}

func (e *directHTTPStatusError) Error() string {
	return e.msg
}

func isRetryableDirectError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) ||
		errors.Is(err, indexer.ErrNoDirectLink) ||
		errors.Is(err, indexer.ErrIncompleteMultiPart) ||
		errors.Is(err, indexer.ErrChallengeBlocked) {
		return false
	}
	var httpErr *directHTTPStatusError
	if errors.As(err, &httpErr) {
		return httpErr.status == http.StatusRequestTimeout ||
			httpErr.status == http.StatusTooManyRequests ||
			httpErr.status >= 500
	}
	msg := strings.ToLower(err.Error())
	permanentMarkers := []string{
		"not a valid comic archive",
		"symlink",
		"exceeds maximum allowed",
		"exceeded maximum allowed",
		"exceeds maximum entry limit",
		"escapes destination",
		"neither comic archives",
		"did not resolve to a supported pixeldrain",
		"unsafe download filename",
		"outside direct download root",
		"blocked redirect",
		"blocked connection",
		"blocked request",
		"invalid redirect url",
		"too many redirects",
	}
	for _, m := range permanentMarkers {
		if strings.Contains(msg, m) {
			return false
		}
	}
	return true
}

// SetDataDir configures the base data directory used for default direct-download storage.
func (s *Service) SetDataDir(dir string) {
	s.directMu.Lock()
	s.dataDir = strings.TrimSpace(dir)
	s.directMu.Unlock()
}

// SetAllowPrivateDirectDownloadsForTest allows local/private HTTP targets in unit tests.
// Never call this in production code.
func (s *Service) SetAllowPrivateDirectDownloadsForTest(allow bool) {
	s.directMu.Lock()
	s.allowPrivateDirect = allow
	s.directMu.Unlock()
}

// SetDirectChangeHook registers a callback invoked whenever direct download state changes.
func (s *Service) SetDirectChangeHook(fn func()) {
	s.direct.mu.Lock()
	s.direct.onChange = fn
	s.direct.mu.Unlock()
}

func (s *Service) notifyDirectChange() {
	s.direct.mu.Lock()
	fn := s.direct.onChange
	s.direct.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (s *Service) defaultDirectRootDir() string {
	s.directMu.Lock()
	dd := s.dataDir
	s.directMu.Unlock()
	if dd != "" {
		return filepath.Join(dd, "downloads", "direct")
	}
	return filepath.Join(os.TempDir(), "guttarr-direct")
}

func (s *Service) effectiveDirectRootDir(cfg *directSourceConfig) string {
	if cfg != nil && strings.TrimSpace(cfg.downloadDir) != "" {
		return filepath.Clean(strings.TrimSpace(cfg.downloadDir))
	}
	return s.defaultDirectRootDir()
}

// StartDirectManager initializes the background direct download manager, requeues any
// downloads interrupted by a previous shutdown/restart (cleaning up stale partial files),
// and starts queued downloads automatically.
func (s *Service) StartDirectManager(ctx context.Context) {
	s.direct.mu.Lock()
	s.direct.baseCtx = ctx
	s.direct.mu.Unlock()

	type interruptedRow struct {
		id, destDir, rootDir string
	}
	var interrupted []interruptedRow
	if rows, err := s.db.QueryContext(ctx, `
		SELECT id, dest_dir, root_dir FROM direct_downloads WHERE status = 'downloading'`); err == nil {
		for rows.Next() {
			var r interruptedRow
			if scanErr := rows.Scan(&r.id, &r.destDir, &r.rootDir); scanErr == nil {
				interrupted = append(interrupted, r)
			}
		}
		_ = rows.Close()
	}

	now := time.Now().UTC()
	for _, r := range interrupted {
		if rmErr := s.safeRemoveDirectDir(ctx, r.destDir, r.rootDir); rmErr != nil {
			slog.Warn("failed to clean interrupted direct download dir on restart", "id", r.id, "error", rmErr)
			_, _ = s.db.ExecContext(ctx, `
				UPDATE direct_downloads
				SET status = 'error',
				    speed_bytes = 0,
				    error_message = ?,
				    updated_at = ?
				WHERE id = ? AND status = 'downloading'`,
				fmt.Sprintf("failed to clean interrupted download directory: %v", redact.Error(rmErr)), now, r.id)
			continue
		}
		_, _ = s.db.ExecContext(ctx, `
			UPDATE direct_downloads
			SET status = 'queued',
			    resolved_url = '',
			    save_path = '',
			    total_bytes = 0,
			    downloaded_bytes = 0,
			    speed_bytes = 0,
			    error_message = '',
			    updated_at = ?
			WHERE id = ? AND status = 'downloading'`, now, r.id)
	}

	s.dispatchDirectQueue()
	if len(interrupted) > 0 {
		s.notifyDirectChange()
	}
}

func (s *Service) directBaseContext() context.Context {
	s.direct.mu.Lock()
	ctx := s.direct.baseCtx
	s.direct.mu.Unlock()
	if ctx != nil {
		return ctx
	}
	return context.Background()
}

func (s *Service) grabDirectRelease(ctx context.Context, in GrabInput) (string, error) {
	cfg, err := s.loadDirectSourceConfig(ctx)
	if err != nil {
		return "", err
	}
	if !cfg.enabled {
		return "", ErrDirectDownloadDisabled
	}
	if !indexer.IsAllowedGetComicsURL(in.DownloadURL, cfg.baseURL) {
		return "", ErrDirectDownloadURLNotAllowed
	}

	rootDir := s.effectiveDirectRootDir(cfg)
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return "", fmt.Errorf("create direct download directory: %w", err)
	}

	dlID := uuid.NewString()
	destDir := filepath.Join(rootDir, dlID)
	if err := files.EnsurePathConfined(rootDir, destDir, false); err != nil {
		return "", fmt.Errorf("invalid direct download path: %w", err)
	}

	sourceName := strings.TrimSpace(in.Indexer)
	if sourceName == "" {
		sourceName = "GetComics"
	}

	var seriesArg, issueArg any
	if strings.TrimSpace(in.SeriesID) != "" {
		seriesArg = strings.TrimSpace(in.SeriesID)
	}
	if strings.TrimSpace(in.IssueID) != "" {
		issueArg = strings.TrimSpace(in.IssueID)
	}

	now := time.Now().UTC()
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO direct_downloads (id, series_id, issue_id, guid, title, source_name, page_url, root_dir, dest_dir, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'queued', ?, ?)`,
		dlID, seriesArg, issueArg, strings.TrimSpace(in.GUID), strings.TrimSpace(in.Title),
		sourceName, strings.TrimSpace(in.DownloadURL), filepath.Clean(rootDir), destDir, now, now,
	)
	if err != nil {
		return "", err
	}

	_, _ = s.db.ExecContext(ctx, `
		INSERT INTO download_history (id, series_id, issue_id, guid, release_title, indexer_name, protocol, client_id, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, 'ddl', NULL, 'grabbed', ?)`,
		uuid.NewString(), seriesArg, issueArg, strings.TrimSpace(in.GUID), strings.TrimSpace(in.Title), sourceName, now,
	)

	seenIssues := make(map[string]bool)
	markDownloading := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seenIssues[id] {
			return
		}
		seenIssues[id] = true
		_, _ = s.db.ExecContext(ctx, "UPDATE issues SET status = 'downloading', updated_at = ? WHERE id = ?", now, id)
	}
	markDownloading(in.IssueID)
	for _, id := range in.IssueIDs {
		markDownloading(id)
	}

	s.dispatchDirectQueue()
	s.notifyDirectChange()
	return DirectClientName, nil
}

func (s *Service) dispatchDirectQueue() {
	baseCtx := s.directBaseContext()
	if baseCtx.Err() != nil {
		return
	}

	s.direct.configSyncMu.Lock()
	cfg, err := s.loadDirectSourceConfig(baseCtx)
	if err == nil {
		s.direct.setSpeedLimit(cfg.speedLimitKBps)
	}
	s.direct.configSyncMu.Unlock()
	if err != nil {
		return
	}
	maxConc := cfg.maxConcurrent

	s.direct.mu.Lock()
	activeCount := len(s.direct.active)
	s.direct.mu.Unlock()
	if activeCount >= maxConc {
		return
	}

	now := time.Now().UTC()
	slots := maxConc - activeCount
	rows, err := s.db.QueryContext(baseCtx, `
		SELECT id, guid, title, page_url, root_dir, dest_dir, retry_count, next_retry_at
		FROM direct_downloads
		WHERE status = 'queued'
		ORDER BY created_at ASC`)
	if err != nil {
		return
	}
	type queuedJob struct {
		id, guid, title, pageURL, rootDir, destDir string
		retryCount                                 int
	}
	var toStart []queuedJob
	var earliestFuture time.Time
	for rows.Next() {
		var j queuedJob
		var nextRetry sql.NullTime
		if scanErr := rows.Scan(&j.id, &j.guid, &j.title, &j.pageURL, &j.rootDir, &j.destDir, &j.retryCount, &nextRetry); scanErr == nil {
			if nextRetry.Valid && nextRetry.Time.After(now) {
				if earliestFuture.IsZero() || nextRetry.Time.Before(earliestFuture) {
					earliestFuture = nextRetry.Time
				}
				continue
			}
			if len(toStart) < slots {
				toStart = append(toStart, j)
			}
		}
	}
	_ = rows.Close()

	if !earliestFuture.IsZero() {
		s.armDirectRetryWakeup(earliestFuture)
	}

	requeueDispatch := false
	for _, job := range toStart {
		s.direct.mu.Lock()
		if len(s.direct.active) >= maxConc {
			s.direct.mu.Unlock()
			break
		}
		if _, exists := s.direct.active[job.id]; exists {
			s.direct.mu.Unlock()
			continue
		}
		jobCtx, cancel := context.WithCancel(baseCtx)
		doneCh := make(chan struct{})
		s.direct.active[job.id] = directActiveHandle{cancel: cancel, done: doneCh}
		s.direct.liveProgress[job.id] = directLiveProgress{}
		s.direct.mu.Unlock()

		s.direct.retryMu.Lock()
		var curStatus string
		var curRetry int
		var curNext sql.NullTime
		qErr := s.db.QueryRowContext(baseCtx,
			"SELECT status, retry_count, next_retry_at FROM direct_downloads WHERE id = ?", job.id,
		).Scan(&curStatus, &curRetry, &curNext)
		claimNow := time.Now().UTC()
		claimed := false
		var execErr error
		if qErr == nil && curStatus == "queued" && curRetry == job.retryCount && (!curNext.Valid || !curNext.Time.After(claimNow)) {
			var res sql.Result
			res, execErr = s.db.ExecContext(baseCtx, `
				UPDATE direct_downloads SET status = 'downloading', next_retry_at = NULL, error_message = '', updated_at = ?
				WHERE id = ? AND status = 'queued' AND retry_count = ?`, claimNow, job.id, job.retryCount)
			if execErr == nil {
				if n, raErr := res.RowsAffected(); raErr == nil && n == 1 {
					claimed = true
				}
			}
		}
		s.direct.retryMu.Unlock()
		if !claimed {
			cancel()
			close(doneCh)
			s.direct.mu.Lock()
			delete(s.direct.active, job.id)
			delete(s.direct.liveProgress, job.id)
			s.direct.mu.Unlock()
			if qErr == nil && execErr == nil {
				// Row was cancelled/modified concurrently; re-dispatch once to pick up the next queued job.
				requeueDispatch = true
			}
			continue
		}

		go s.runDirectDownload(jobCtx, doneCh, job.id, job.guid, job.title, job.pageURL, job.rootDir, job.destDir, job.retryCount, cfg)
	}
	if requeueDispatch {
		go s.dispatchDirectQueue()
	}
}

func canonicalDirectProxyAddr(u *url.URL) string {
	if u == nil {
		return ""
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if strings.EqualFold(u.Scheme, "https") {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port)
}

func (s *Service) newDirectHTTPClient(streaming bool) *http.Client {
	s.directMu.Lock()
	allowPrivate := s.allowPrivateDirect
	s.directMu.Unlock()

	idleTimeout := directBodyIdleTimeout
	var allowedProxies sync.Map
	tr := &http.Transport{
		Proxy: func(req *http.Request) (*url.URL, error) {
			if !allowPrivate {
				if _, _, err := resolveAndValidateHost(req.Context(), req.URL.Hostname(), true); err != nil {
					return nil, err
				}
			}
			proxyURL, err := directProxyFunc(req)
			if err != nil {
				return nil, err
			}
			if proxyURL != nil {
				allowedProxies.Store(canonicalDirectProxyAddr(proxyURL), struct{}{})
			}
			return proxyURL, nil
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          10,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			wrap := func(conn net.Conn) net.Conn {
				if streaming && idleTimeout > 0 {
					return &idleTimeoutConn{Conn: conn, idleTimeout: idleTimeout}
				}
				return conn
			}
			if allowPrivate {
				conn, err := directBaseDialer(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				return wrap(conn), nil
			}
			if _, isConfiguredProxy := allowedProxies.Load(addr); isConfiguredProxy {
				conn, err := directBaseDialer(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				return wrap(conn), nil
			}
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, _, err := resolveAndValidateHost(ctx, host, true)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, ip := range ips {
				conn, dialErr := directBaseDialer(ctx, network, net.JoinHostPort(ip.String(), port))
				if dialErr == nil {
					return wrap(conn), nil
				}
				lastErr = dialErr
			}
			return nil, lastErr
		},
	}

	timeout := 30 * time.Second
	if streaming {
		// Rely on ResponseHeaderTimeout + per-Read idle deadline + cancellable context for large comic packs.
		timeout = 0
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= directMaxRedirects {
				return errors.New("too many redirects")
			}
			if _, valErr := netutil.ValidateHTTPURL(req.URL.String()); valErr != nil {
				return fmt.Errorf("invalid redirect URL: %w", valErr)
			}
			if !allowPrivate {
				if _, _, hostErr := resolveAndValidateHost(req.Context(), req.URL.Hostname(), true); hostErr != nil {
					return hostErr
				}
			}
			req.Header.Set("User-Agent", indexer.GetComicsUserAgent)
			return nil
		},
	}
}

type directSpeedLimiter struct {
	mgr      *directManager
	lastKBps int
	rate     float64 // bytes per second
	burst    float64 // max burst bytes
	tokens   float64
	last     time.Time
}

func newDirectSpeedLimiter(mgr *directManager) *directSpeedLimiter {
	return &directSpeedLimiter{
		mgr:  mgr,
		last: time.Now(),
	}
}

func directReadChunkSize(kbps int) int {
	const maxBuf = 64 * 1024
	if kbps <= 0 || kbps >= 256 {
		return maxBuf
	}
	chunk := (kbps * 1024) / 4
	if chunk < 4096 {
		chunk = 4096
	}
	if chunk > maxBuf {
		chunk = maxBuf
	}
	return chunk
}

func (l *directSpeedLimiter) currentReadChunkSize() int {
	if l == nil || l.mgr == nil {
		return 64 * 1024
	}
	kbps, _ := l.mgr.currentSpeedLimit()
	return directReadChunkSize(kbps)
}

func (l *directSpeedLimiter) wait(ctx context.Context, n int) error {
	if l == nil || l.mgr == nil || n <= 0 {
		return nil
	}
	kbps, notifyCh := l.mgr.currentSpeedLimit()
	if kbps <= 0 {
		l.lastKBps = 0
		l.rate = 0
		l.tokens = 0
		l.last = time.Now()
		return nil
	}
	now := time.Now()
	if kbps != l.lastKBps {
		l.lastKBps = kbps
		l.rate = float64(kbps) * 1024
		l.burst = l.rate / 4
		if l.burst < 4096 {
			l.burst = 4096
		}
		if l.burst > 64*1024 {
			l.burst = 64 * 1024
		}
		l.tokens = 0
		l.last = now
	} else {
		elapsed := now.Sub(l.last).Seconds()
		l.last = now
		if elapsed > 0 {
			l.tokens += elapsed * l.rate
			if l.tokens > l.burst {
				l.tokens = l.burst
			}
		}
	}
	l.tokens -= float64(n)
	if l.tokens >= 0 {
		return nil
	}
	waitDur := time.Duration((-l.tokens / l.rate) * float64(time.Second))
	if waitDur <= 0 {
		return nil
	}
	timer := time.NewTimer(waitDur)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-notifyCh:
		// Speed limit changed mid-transfer; wake immediately so the new cap applies on the next chunk.
		l.last = time.Now()
		l.tokens = 0
		return nil
	case <-timer.C:
		l.last = time.Now()
		l.tokens = 0
		return nil
	}
}

func (s *Service) resolvePixeldrainDownloadURL(ctx context.Context, rawURL, pageURL string) (string, error) {
	s.directMu.Lock()
	allowPrivate := s.allowPrivateDirect
	s.directMu.Unlock()

	if apiURL, ok := indexer.NormalizePixeldrainURLWithHostPolicy(rawURL, allowPrivate); ok {
		return apiURL, nil
	}

	// Follow GetComics /dls/... wrapper redirects step-by-step without fetching the Pixeldrain HTML page.
	client := s.newDirectHTTPClient(false)
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}

	curURL := rawURL
	for hop := 0; hop < directMaxRedirects; hop++ {
		if _, valErr := netutil.ValidateHTTPURL(curURL); valErr != nil {
			return "", fmt.Errorf("invalid Pixeldrain redirect URL: %w", valErr)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, curURL, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", indexer.GetComicsUserAgent)
		req.Header.Set("Referer", pageURL)

		resp, err := client.Do(req)
		if err != nil {
			return "", fmt.Errorf("resolve Pixeldrain link: %w", redact.Error(err))
		}
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		status := resp.StatusCode
		var snippet string
		if status >= 400 || status < 300 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			snippet = string(b)
		}
		_ = resp.Body.Close()

		if indexer.DetectChallengeResponse(resp, snippet) {
			return "", indexer.ErrChallengeBlocked
		}
		if status >= 300 && status < 400 && loc != "" {
			baseParsed, parseErr := url.Parse(curURL)
			if parseErr != nil {
				return "", parseErr
			}
			nextParsed, parseErr := baseParsed.Parse(loc)
			if parseErr != nil {
				return "", parseErr
			}
			nextURL := nextParsed.String()
			if apiURL, ok := indexer.NormalizePixeldrainURLWithHostPolicy(nextURL, allowPrivate); ok {
				return apiURL, nil
			}
			curURL = nextURL
			continue
		}
		if status >= 400 {
			return "", &directHTTPStatusError{status: status, msg: fmt.Sprintf("Pixeldrain redirect returned HTTP %d", status)}
		}
		return "", errors.New("Pixeldrain link did not resolve to a supported Pixeldrain file or list URL")
	}
	return "", errors.New("too many redirects while resolving Pixeldrain link")
}

func formatPixeldrainHTTPError(status int, body []byte) error {
	var payload struct {
		Value   string `json:"value"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &payload) == nil {
		msg := strings.TrimSpace(payload.Message)
		if msg == "" {
			msg = strings.TrimSpace(payload.Value)
		}
		if msg != "" {
			return &directHTTPStatusError{status: status, msg: fmt.Sprintf("Pixeldrain returned HTTP %d: %s", status, msg)}
		}
	}
	return &directHTTPStatusError{status: status, msg: fmt.Sprintf("Pixeldrain returned HTTP %d", status)}
}

func (s *Service) streamDirectCandidate(
	ctx context.Context,
	id, title, pageURL, partDir string,
	cand indexer.GetComicsDownloadCandidate,
	partIdx, partCount int,
	baseTotalBytes, baseDownBytes int64,
	maxZipEntries int,
	maxZipBytes int64,
) (int64, int64, error) {
	resolvedURL := cand.URL
	if cand.Host == "pixeldrain" {
		var err error
		resolvedURL, err = s.resolvePixeldrainDownloadURL(ctx, cand.URL, pageURL)
		if err != nil {
			return 0, 0, err
		}
	}

	_, _ = s.db.ExecContext(ctx, `
		UPDATE direct_downloads SET resolved_url = ?, updated_at = ? WHERE id = ?`,
		resolvedURL, time.Now().UTC(), id,
	)

	dlClient := s.newDirectHTTPClient(true)
	dlReq, err := http.NewRequestWithContext(ctx, http.MethodGet, resolvedURL, nil)
	if err != nil {
		return 0, 0, err
	}
	dlReq.Header.Set("User-Agent", indexer.GetComicsUserAgent)
	if cand.Host != "pixeldrain" {
		dlReq.Header.Set("Referer", pageURL)
	}

	dlResp, err := dlClient.Do(dlReq)
	if err != nil {
		return 0, 0, fmt.Errorf("download archive: %w", redact.Error(err))
	}
	defer func() { _ = dlResp.Body.Close() }()

	ct := strings.ToLower(strings.TrimSpace(dlResp.Header.Get("Content-Type")))
	if indexer.DetectChallengeResponse(dlResp, "") {
		return 0, 0, indexer.ErrChallengeBlocked
	}
	if dlResp.StatusCode >= 400 {
		if cand.Host == "pixeldrain" {
			snippet, _ := io.ReadAll(io.LimitReader(dlResp.Body, 4096))
			return 0, 0, formatPixeldrainHTTPError(dlResp.StatusCode, snippet)
		}
		return 0, 0, &directHTTPStatusError{
			status: dlResp.StatusCode,
			msg:    fmt.Sprintf("download server returned HTTP %d", dlResp.StatusCode),
		}
	}
	if strings.Contains(ct, "text/html") {
		snippet, _ := io.ReadAll(io.LimitReader(dlResp.Body, 4096))
		if indexer.DetectChallengeResponse(dlResp, string(snippet)) {
			return 0, 0, indexer.ErrChallengeBlocked
		}
		return 0, 0, errors.New("remote server returned HTML instead of a comic archive")
	}
	if cand.Host == "pixeldrain" && strings.Contains(ct, "application/json") {
		snippet, _ := io.ReadAll(io.LimitReader(dlResp.Body, 4096))
		return 0, 0, formatPixeldrainHTTPError(dlResp.StatusCode, snippet)
	}
	if dlResp.ContentLength > maxDirectDownloadBytes {
		return 0, 0, fmt.Errorf("archive size (%d bytes) exceeds maximum allowed limit", dlResp.ContentLength)
	}

	if st, statErr := os.Lstat(partDir); statErr == nil && st.Mode()&os.ModeSymlink != 0 {
		return 0, 0, errors.New("refusing to write into symlinked direct download directory")
	}
	if err := os.MkdirAll(partDir, 0o755); err != nil {
		return 0, 0, fmt.Errorf("create download directory: %w", err)
	}

	filename := deriveDirectFilename(dlResp, title)
	finalPath := filepath.Join(partDir, filename)
	if err := files.EnsurePathConfined(partDir, finalPath, false); err != nil {
		return 0, 0, fmt.Errorf("unsafe download filename: %w", err)
	}
	partPath := finalPath + ".part"

	outFile, err := os.OpenFile(partPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, 0, fmt.Errorf("create temporary file: %w", err)
	}

	totalBytes := dlResp.ContentLength
	if totalBytes < 0 {
		totalBytes = 0
	}

	limiter := newDirectSpeedLimiter(s.direct)

	var (
		downloaded  int64
		windowBytes int64
		windowStart = time.Now()
		lastDBFlush = time.Now()
		headerBuf   = make([]byte, 0, 16)
		buf         = make([]byte, 64*1024)
		copyErr     error
	)

	s.direct.mu.Lock()
	s.direct.liveProgress[id] = directLiveProgress{
		downloaded: baseDownBytes,
		total:      baseTotalBytes + totalBytes,
		partIndex:  partIdx,
		partCount:  partCount,
		partTotal:  totalBytes,
	}
	s.direct.mu.Unlock()
	if baseTotalBytes+totalBytes > 0 {
		_, _ = s.db.ExecContext(ctx, "UPDATE direct_downloads SET total_bytes = ?, updated_at = ? WHERE id = ?", baseTotalBytes+totalBytes, time.Now().UTC(), id)
	}

	for {
		if ctx.Err() != nil {
			copyErr = ctx.Err()
			break
		}
		readLen := limiter.currentReadChunkSize()
		n, rErr := dlResp.Body.Read(buf[:readLen])
		if n > 0 {
			if downloaded+int64(n) > maxDirectDownloadBytes {
				copyErr = errors.New("downloaded archive exceeded maximum allowed size limit")
				break
			}
			if len(headerBuf) < 16 {
				need := 16 - len(headerBuf)
				if n < need {
					need = n
				}
				headerBuf = append(headerBuf, buf[:need]...)
			}
			if _, wErr := outFile.Write(buf[:n]); wErr != nil {
				copyErr = wErr
				break
			}
			if waitErr := limiter.wait(ctx, n); waitErr != nil {
				copyErr = waitErr
				break
			}
			downloaded += int64(n)
			windowBytes += int64(n)

			now := time.Now()
			elapsed := now.Sub(windowStart)
			var speed int64
			if elapsed >= 500*time.Millisecond {
				speed = int64(float64(windowBytes) / elapsed.Seconds())
				windowBytes = 0
				windowStart = now
			} else {
				s.direct.mu.Lock()
				speed = s.direct.liveProgress[id].speed
				s.direct.mu.Unlock()
			}

			cumTotal := baseTotalBytes + totalBytes
			if totalBytes == 0 {
				cumTotal = baseTotalBytes + downloaded
			}
			s.direct.mu.Lock()
			s.direct.liveProgress[id] = directLiveProgress{
				downloaded: baseDownBytes + downloaded,
				total:      cumTotal,
				speed:      speed,
				partIndex:  partIdx,
				partCount:  partCount,
				partDone:   downloaded,
				partTotal:  totalBytes,
			}
			s.direct.mu.Unlock()

			if now.Sub(lastDBFlush) >= time.Second {
				lastDBFlush = now
				_, _ = s.db.ExecContext(ctx, `
					UPDATE direct_downloads
					SET downloaded_bytes = ?, speed_bytes = ?, updated_at = ?
					WHERE id = ?`,
					baseDownBytes+downloaded, speed, now.UTC(), id,
				)
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			copyErr = rErr
			break
		}
	}

	closeErr := outFile.Close()
	if copyErr != nil {
		_ = os.Remove(partPath)
		return 0, 0, fmt.Errorf("stream archive: %w", copyErr)
	}
	if closeErr != nil {
		_ = os.Remove(partPath)
		return 0, 0, fmt.Errorf("close archive: %w", closeErr)
	}

	// Validate magic bytes so HTML error pages or corrupt payloads are rejected before import.
	magicKind := detectArchiveMagic(headerBuf)
	if magicKind == "" {
		_ = os.Remove(partPath)
		return 0, 0, errors.New("downloaded file is not a valid comic archive (expected CBZ/CBR/PDF/ZIP)")
	}

	ext := strings.ToLower(filepath.Ext(finalPath))
	if ext != ".cbz" && ext != ".cbr" && ext != ".pdf" && ext != ".zip" {
		switch magicKind {
		case "zip":
			finalPath += ".zip"
		case "rar":
			finalPath += ".cbr"
		case "pdf":
			finalPath += ".pdf"
		case "7z":
			finalPath += ".cbr"
		}
	}

	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(partPath)
		return 0, 0, fmt.Errorf("finalize downloaded file: %w", err)
	}

	// Inspect ZIP archives (both explicit .zip and unnamed ZIP downloads) to extract
	// multi-issue packs or rename image-only ZIPs to .cbz.
	if magicKind == "zip" && (strings.EqualFold(filepath.Ext(finalPath), ".zip") || !strings.EqualFold(filepath.Ext(finalPath), ".cbz")) {
		if err := normalizeDownloadedZip(ctx, finalPath, partDir, maxZipEntries, maxZipBytes); err != nil {
			_ = os.Remove(finalPath)
			return 0, 0, err
		}
	}

	if totalBytes == 0 {
		totalBytes = downloaded
	}
	return totalBytes, downloaded, nil
}

const maxDirectFilenameBytes = 255

func truncateFilenameStemUTF8(stem string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(stem) <= maxBytes {
		return stem
	}
	n := 0
	for n < len(stem) {
		_, size := utf8.DecodeRuneInString(stem[n:])
		if n+size > maxBytes {
			break
		}
		n += size
	}
	return stem[:n]
}

// promoteStagedDirectFiles moves validated comic archives from a per-part staging directory into destDir,
// enforcing confinement, symlink rejection, cumulative entry/byte quotas, collision-safe UTF-8-aware naming,
// and atomic rollback of targets created by this invocation if any subsequent file fails.
func promoteStagedDirectFiles(partDir, destDir string, remainingEntries int, remainingBytes int64) (int, int64, error) {
	entries, err := os.ReadDir(partDir)
	if err != nil {
		return 0, 0, fmt.Errorf("read staged direct download directory: %w", err)
	}
	var (
		addedFiles      int
		addedBytes      int64
		promotedTargets []string
	)
	rollback := func() {
		for _, p := range promotedTargets {
			_ = os.Remove(p)
		}
	}

	for _, entry := range entries {
		src := filepath.Join(partDir, entry.Name())
		st, statErr := os.Lstat(src)
		if statErr != nil {
			rollback()
			return 0, 0, statErr
		}
		if st.Mode()&os.ModeSymlink != 0 {
			rollback()
			return 0, 0, errors.New("refusing to move symlinked file from direct download")
		}
		if st.IsDir() {
			continue
		}
		if addedFiles+1 > remainingEntries {
			rollback()
			return 0, 0, fmt.Errorf("direct download exceeds maximum entry limit (%d)", maxDirectZipEntries)
		}
		if addedBytes+st.Size() > remainingBytes {
			rollback()
			return 0, 0, errors.New("direct download extracted size exceeds maximum allowed limit")
		}

		base := sanitizeDirectFilename(entry.Name())
		if base == "" {
			rollback()
			return 0, 0, errors.New("unsafe download filename")
		}
		ext := filepath.Ext(base)
		stem := strings.TrimSuffix(base, ext)
		if len(base) > maxDirectFilenameBytes {
			truncStem := truncateFilenameStemUTF8(stem, maxDirectFilenameBytes-len(ext))
			if truncStem == "" {
				truncStem = "file"
			}
			base = truncStem + ext
			stem = truncStem
		}
		candidate := base
		if _, lstatErr := os.Lstat(filepath.Join(destDir, candidate)); lstatErr == nil {
			for suffix := 2; ; suffix++ {
				sfx := fmt.Sprintf("_%d", suffix)
				truncStem := truncateFilenameStemUTF8(stem, maxDirectFilenameBytes-len(ext)-len(sfx))
				if truncStem == "" {
					truncStem = "file"
				}
				candidate = truncStem + sfx + ext
				if _, err := os.Lstat(filepath.Join(destDir, candidate)); os.IsNotExist(err) {
					break
				} else if err != nil {
					rollback()
					return 0, 0, err
				}
			}
		} else if !os.IsNotExist(lstatErr) {
			rollback()
			return 0, 0, lstatErr
		}
		target := filepath.Join(destDir, candidate)
		if err := files.EnsurePathConfined(destDir, target, false); err != nil {
			rollback()
			return 0, 0, fmt.Errorf("unsafe download filename: %w", err)
		}
		if err := os.Rename(src, target); err != nil {
			rollback()
			return 0, 0, fmt.Errorf("promote staged comic archive: %w", err)
		}
		promotedTargets = append(promotedTargets, target)
		addedFiles++
		addedBytes += st.Size()
	}
	_ = os.RemoveAll(partDir)
	return addedFiles, addedBytes, nil
}

func (s *Service) runDirectDownload(ctx context.Context, doneCh chan struct{}, id, guid, title, pageURL, rootDir, destDir string, retryCount int, cfg *directSourceConfig) {
	defer func() {
		s.direct.mu.Lock()
		delete(s.direct.active, id)
		delete(s.direct.liveProgress, id)
		s.direct.mu.Unlock()
		close(doneCh)
		s.notifyDirectChange()
		s.dispatchDirectQueue()
	}()

	fail := func(err error, forceRetryable bool) {
		if ctx.Err() != nil {
			// Cancelled or shutting down; CancelDirectDownload handles user cancel and StartDirectManager requeues restarts.
			return
		}
		cleanErr := redact.Error(err)
		msg := cleanErr.Error()
		now := time.Now().UTC()

		maxRetries := cfg.maxRetries
		if freshCfg, cfgErr := s.loadDirectSourceConfig(context.Background()); cfgErr == nil && freshCfg != nil {
			maxRetries = freshCfg.maxRetries
		}

		if (forceRetryable || isRetryableDirectError(err)) && retryCount < maxRetries {
			if rmErr := s.safeRemoveDirectDir(context.Background(), destDir, rootDir); rmErr == nil {
				nextAttempt := retryCount + 1
				delay := s.directRetryDelay(nextAttempt)
				nextAt := now.Add(delay)
				slog.Warn("direct download transient failure, scheduling automatic retry",
					"id", id, "title", title, "attempt", nextAttempt, "max_retries", maxRetries, "delay", delay, "error", msg)
				_, _ = s.db.ExecContext(context.Background(), `
					UPDATE direct_downloads
					SET status = 'queued',
					    retry_count = ?,
					    next_retry_at = ?,
					    resolved_url = '',
					    save_path = '',
					    total_bytes = 0,
					    downloaded_bytes = 0,
					    speed_bytes = 0,
					    error_message = ?,
					    updated_at = ?
					WHERE id = ? AND status = 'downloading'`,
					nextAttempt, nextAt, msg, now, id,
				)
				return
			} else {
				msg = fmt.Sprintf("%s (cleanup before retry failed: %v)", msg, redact.Error(rmErr))
			}
		}

		if retryCount > 0 {
			msg = fmt.Sprintf("%s (failed after %d automatic retries)", msg, retryCount)
		}
		slog.Warn("direct download failed", "id", id, "title", title, "retries", retryCount, "error", msg)
		_, _ = s.db.ExecContext(context.Background(), `
			UPDATE direct_downloads
			SET status = 'error', next_retry_at = NULL, speed_bytes = 0, error_message = ?, updated_at = ?
			WHERE id = ? AND status = 'downloading'`,
			msg, now, id,
		)

		// Record the failure on the matching download_history entry (matching strictly by GUID when present,
		// falling back to release_title only when GUID is empty) so failed grabs are tracked accurately
		// while storing total attempts to prevent infinite re-grab loops.
		attempts := 1 + retryCount
		trimmedGUID := strings.TrimSpace(guid)
		if trimmedGUID != "" {
			_, _ = s.db.ExecContext(context.Background(), `
				UPDATE download_history
				SET status = 'failed', failed_attempts = ?
				WHERE id = (
					SELECT id FROM download_history
					WHERE status = 'grabbed' AND protocol = 'ddl' AND guid = ?
					ORDER BY created_at DESC, rowid DESC
					LIMIT 1
				)`,
				attempts, trimmedGUID,
			)
		} else {
			_, _ = s.db.ExecContext(context.Background(), `
				UPDATE download_history
				SET status = 'failed', failed_attempts = ?
				WHERE id = (
					SELECT id FROM download_history
					WHERE status = 'grabbed' AND protocol = 'ddl' AND release_title = ?
					ORDER BY created_at DESC, rowid DESC
					LIMIT 1
				)`,
				attempts, strings.TrimSpace(title),
			)
		}
	}

	// Step 1: Fetch article HTML and resolve ordered download candidates (GetComics primary, optional Pixeldrain fallback).
	pageClient := s.newDirectHTTPClient(false)
	pageReq, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		fail(err, false)
		return
	}
	pageReq.Header.Set("User-Agent", indexer.GetComicsUserAgent)
	pageReq.Header.Set("Accept", "text/html,application/xhtml+xml")

	pageResp, err := pageClient.Do(pageReq)
	if err != nil {
		fail(fmt.Errorf("fetch GetComics page: %w", redact.Error(err)), false)
		return
	}
	pageBytes, readErr := io.ReadAll(io.LimitReader(pageResp.Body, maxDirectPageBytes))
	_ = pageResp.Body.Close()
	if readErr != nil {
		fail(fmt.Errorf("read GetComics page: %w", readErr), false)
		return
	}
	pageHTML := string(pageBytes)
	if indexer.DetectChallengeResponse(pageResp, pageHTML) {
		fail(indexer.ErrChallengeBlocked, false)
		return
	}
	if pageResp.StatusCode >= 400 {
		fail(&directHTTPStatusError{
			status: pageResp.StatusCode,
			msg:    fmt.Sprintf("GetComics page returned HTTP %d", pageResp.StatusCode),
		}, false)
		return
	}

	parts, err := indexer.ResolveGetComicsDownloadParts(pageHTML, cfg.baseURL, cfg.pixeldrainEnabled)
	if err != nil {
		fail(err, false)
		return
	}

	// Validate and prepare destDir upfront before staging per-part subdirectories.
	if err := files.EnsurePathConfined(rootDir, destDir, false); err != nil {
		fail(fmt.Errorf("invalid direct download path: %w", err), false)
		return
	}
	if st, statErr := os.Lstat(destDir); statErr == nil && st.Mode()&os.ModeSymlink != 0 {
		fail(errors.New("refusing to write into symlinked direct download directory"), false)
		return
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		fail(fmt.Errorf("create download directory: %w", err), false)
		return
	}

	// Step 2: Download all resolved parts sequentially into isolated per-part staging folders,
	// trying each part's own fallback candidates (GetComics primary -> Pixeldrain) without
	// discarding previously completed parts, then promoting validated archives into destDir.
	partCount := len(parts)
	var (
		totalBytes     int64
		downloaded     int64
		extractedFiles int
		extractedBytes int64
		lastErr        error
		anyRetryable   bool
	)
	for partIdx, part := range parts {
		if ctx.Err() != nil {
			return
		}
		partDir := filepath.Join(destDir, fmt.Sprintf(".part-%02d", partIdx+1))
		if err := files.EnsurePathConfined(destDir, partDir, false); err != nil {
			lastErr = fmt.Errorf("invalid staging directory: %w", err)
			anyRetryable = false
			break
		}

		var partTotal, partDown int64
		lastErr = nil
		partAnyRetryable := false
		for ci, cand := range part.Candidates {
			if ctx.Err() != nil {
				return
			}
			remEntries := maxDirectZipEntries - extractedFiles
			remBytes := maxDirectZipExtractBytes - extractedBytes
			if remEntries <= 0 {
				lastErr = fmt.Errorf("direct download exceeds maximum entry limit (%d)", maxDirectZipEntries)
				partAnyRetryable = false
				break
			}
			if remBytes <= 0 {
				lastErr = errors.New("direct download extracted size exceeds maximum allowed limit")
				partAnyRetryable = false
				break
			}
			partTotal, partDown, lastErr = s.streamDirectCandidate(
				ctx, id, title, pageURL, partDir, cand,
				partIdx+1, partCount, totalBytes, downloaded,
				remEntries, remBytes,
			)
			if lastErr == nil {
				var addedF int
				var addedB int64
				addedF, addedB, lastErr = promoteStagedDirectFiles(partDir, destDir, remEntries, remBytes)
				if lastErr == nil {
					extractedFiles += addedF
					extractedBytes += addedB
					break
				}
			}
			if ctx.Err() != nil {
				return
			}
			if isRetryableDirectError(lastErr) {
				partAnyRetryable = true
			}
			if ci+1 < len(part.Candidates) {
				slog.Warn("direct download candidate failed, trying fallback",
					"id", id, "title", title, "part", partIdx+1, "parts", partCount,
					"failed_host", cand.Host, "next_host", part.Candidates[ci+1].Host, "error", redact.Error(lastErr))
				if rmErr := s.safeRemoveDirectDir(ctx, partDir, destDir); rmErr != nil {
					slog.Warn("failed to clean staging dir before fallback candidate", "id", id, "part", partIdx+1, "error", rmErr)
					lastErr = fmt.Errorf("clean partial download directory before fallback: %w", rmErr)
					partAnyRetryable = false
					break
				}
				s.direct.mu.Lock()
				s.direct.liveProgress[id] = directLiveProgress{
					downloaded: downloaded,
					total:      totalBytes,
					partIndex:  partIdx + 1,
					partCount:  partCount,
				}
				s.direct.mu.Unlock()
				_, _ = s.db.ExecContext(ctx, `
					UPDATE direct_downloads SET downloaded_bytes = ?, total_bytes = ?, speed_bytes = 0, updated_at = ?
					WHERE id = ?`, downloaded, totalBytes, time.Now().UTC(), id)
			}
		}
		if lastErr != nil {
			anyRetryable = partAnyRetryable
			break
		}
		totalBytes += partTotal
		downloaded += partDown
		_, _ = s.db.ExecContext(ctx, `
			UPDATE direct_downloads SET downloaded_bytes = ?, total_bytes = ?, updated_at = ?
			WHERE id = ?`, downloaded, totalBytes, time.Now().UTC(), id)
	}
	if lastErr != nil {
		fail(lastErr, anyRetryable)
		return
	}

	now := time.Now().UTC()
	_, err = s.db.ExecContext(context.Background(), `
		UPDATE direct_downloads
		SET status = 'completed',
		    save_path = ?,
		    total_bytes = ?,
		    downloaded_bytes = ?,
		    speed_bytes = 0,
		    error_message = '',
		    completed_at = ?,
		    updated_at = ?
		WHERE id = ? AND status = 'downloading'`,
		destDir, totalBytes, downloaded, now, now, id,
	)
	if err != nil {
		slog.Warn("failed to mark direct download completed", "id", id, "error", err)
	}
}

func detectArchiveMagic(b []byte) string {
	switch {
	case len(b) >= 4 && bytes.Equal(b[:4], []byte{'P', 'K', 0x03, 0x04}):
		return "zip"
	case len(b) >= 4 && bytes.Equal(b[:4], []byte{'P', 'K', 0x05, 0x06}):
		return "zip"
	case len(b) >= 4 && bytes.Equal(b[:4], []byte{'R', 'a', 'r', '!'}):
		return "rar"
	case len(b) >= 6 && bytes.Equal(b[:6], []byte{'7', 'z', 0xbc, 0xaf, 0x27, 0x1c}):
		return "7z"
	case len(b) >= 5 && bytes.Equal(b[:5], []byte("%PDF-")):
		return "pdf"
	default:
		return ""
	}
}

func capDirectFilename(fn string, maxBytes int) string {
	if len(fn) <= maxBytes {
		return fn
	}
	ext := filepath.Ext(fn)
	if len(ext) > 12 {
		ext = ""
	}
	stem := strings.TrimSuffix(fn, ext)
	trunc := truncateFilenameStemUTF8(stem, maxBytes-len(ext))
	if trunc == "" {
		trunc = "download"
	}
	return trunc + ext
}

func deriveDirectFilename(resp *http.Response, fallbackTitle string) string {
	// Reserve headroom for ".part" and any inferred extension (e.g. ".cbz") so partPath never hits ENAMETOOLONG.
	const maxStagedName = maxDirectFilenameBytes - 10
	// 1. Prefer Content-Disposition filename.
	if cd := strings.TrimSpace(resp.Header.Get("Content-Disposition")); cd != "" {
		if _, params, err := mime.ParseMediaType(cd); err == nil {
			if fn := sanitizeDirectFilename(params["filename"]); fn != "" {
				return capDirectFilename(fn, maxStagedName)
			}
		}
	}
	// 2. Final URL path segment (URL-decoded).
	if resp.Request != nil && resp.Request.URL != nil {
		rawBase := filepath.Base(resp.Request.URL.Path)
		if decoded, err := url.PathUnescape(rawBase); err == nil {
			rawBase = decoded
		}
		if fn := sanitizeDirectFilename(rawBase); fn != "" && strings.Contains(fn, ".") {
			return capDirectFilename(fn, maxStagedName)
		}
	}
	// 3. Fallback from release title without forcing an extension so magic-byte detection
	//    can inspect unnamed ZIP packs before choosing between extraction and .cbz.
	base := sanitizeDirectFilename(fallbackTitle)
	if base == "" {
		base = "download"
	}
	return capDirectFilename(base, maxStagedName)
}

func sanitizeDirectFilename(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	raw = strings.ReplaceAll(raw, "\\", "/")
	raw = filepath.Base(raw)
	raw = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' || r == 0 {
			return -1
		}
		return r
	}, raw)
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == "." || raw == ".." {
		return ""
	}
	return raw
}

func isComicArchiveExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".cbz", ".cbr", ".pdf":
		return true
	default:
		return false
	}
}

func isComicImageExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif", ".bmp", ".avif":
		return true
	default:
		return false
	}
}

// normalizeDownloadedZip inspects a downloaded .zip file:
//   - If it contains nested comic archives (.cbz/.cbr/.pdf), it safely extracts them into destDir
//     (enforcing confinement and decompression quotas) and removes the parent .zip.
//   - Otherwise, if it contains comic page images, it renames the .zip to .cbz.
func normalizeDownloadedZip(ctx context.Context, zipPath, destDir string, maxEntries int, maxExtractBytes int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if maxEntries <= 0 {
		return fmt.Errorf("zip pack exceeds maximum entry limit (%d)", maxDirectZipEntries)
	}
	if maxExtractBytes <= 0 {
		return errors.New("zip pack extracted size exceeds maximum allowed limit")
	}
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open downloaded zip: %w", err)
	}

	var comicEntries []*zip.File
	hasImages := false
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		base := filepath.Base(strings.ReplaceAll(f.Name, "\\", "/"))
		if strings.HasPrefix(base, ".") || strings.Contains(f.Name, "__MACOSX") {
			continue
		}
		if isComicArchiveExt(base) {
			comicEntries = append(comicEntries, f)
		} else if isComicImageExt(base) {
			hasImages = true
		}
	}

	if len(comicEntries) > 0 {
		if len(comicEntries) > maxEntries {
			_ = zr.Close()
			return fmt.Errorf("zip pack exceeds maximum entry limit (%d)", maxDirectZipEntries)
		}
		var totalWritten int64
		usedNames := make(map[string]bool)
		for _, f := range comicEntries {
			if err := ctx.Err(); err != nil {
				_ = zr.Close()
				return err
			}
			base := sanitizeDirectFilename(f.Name)
			if base == "" {
				continue
			}
			candidate := base
			if usedNames[strings.ToLower(candidate)] {
				ext := filepath.Ext(base)
				stem := strings.TrimSuffix(base, ext)
				for suffix := 2; ; suffix++ {
					candidate = fmt.Sprintf("%s_%d%s", stem, suffix, ext)
					if !usedNames[strings.ToLower(candidate)] {
						break
					}
				}
			}
			usedNames[strings.ToLower(candidate)] = true
			base = candidate

			target := filepath.Join(destDir, base)
			if err := files.EnsurePathConfined(destDir, target, false); err != nil {
				_ = zr.Close()
				return fmt.Errorf("zip pack entry escapes destination: %w", err)
			}

			rc, err := f.Open()
			if err != nil {
				_ = zr.Close()
				return fmt.Errorf("read zip pack entry %q: %w", base, err)
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				_ = rc.Close()
				_ = zr.Close()
				return fmt.Errorf("create extracted archive %q: %w", base, err)
			}
			remaining := maxExtractBytes - totalWritten
			n, copyErr := io.Copy(out, io.LimitReader(rc, remaining+1))
			_ = rc.Close()
			closeErr := out.Close()
			if copyErr != nil || closeErr != nil {
				_ = os.Remove(target)
				_ = zr.Close()
				if copyErr != nil {
					return fmt.Errorf("extract zip pack entry %q: %w", base, copyErr)
				}
				return fmt.Errorf("close extracted archive %q: %w", base, closeErr)
			}
			totalWritten += n
			if totalWritten > maxExtractBytes {
				_ = os.Remove(target)
				_ = zr.Close()
				return errors.New("zip pack extracted size exceeds maximum allowed limit")
			}
		}
		_ = zr.Close()
		_ = os.Remove(zipPath)
		return nil
	}

	_ = zr.Close()
	if hasImages {
		cbzPath := strings.TrimSuffix(zipPath, filepath.Ext(zipPath)) + ".cbz"
		return os.Rename(zipPath, cbzPath)
	}
	return errors.New("downloaded .zip contains neither comic archives (.cbz/.cbr/.pdf) nor comic page images")
}

// listDirectQueueItems returns live queue items for the built-in direct downloader
// and reports whether the direct downloader should be counted as an active queried client.
func (s *Service) listDirectQueueItems(ctx context.Context) ([]QueueItem, bool, error) {
	cfg, cfgErr := s.loadDirectSourceConfig(ctx)
	enabled := cfgErr == nil && cfg != nil && cfg.enabled
	maxRetries := 3
	if cfgErr == nil && cfg != nil {
		maxRetries = cfg.maxRetries
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, title, status, total_bytes, downloaded_bytes, speed_bytes, save_path, error_message, retry_count, next_retry_at, created_at
		FROM direct_downloads
		WHERE status IN ('queued', 'downloading', 'completed', 'error')
		ORDER BY created_at DESC`)
	if err != nil {
		return nil, enabled, err
	}

	type dlRow struct {
		id, title, status, savePath, errMsg string
		total, downloaded, speed            int64
		retryCount                          int
		nextRetryAt                         sql.NullTime
		createdAt                           time.Time
	}
	var list []dlRow
	for rows.Next() {
		var r dlRow
		if scanErr := rows.Scan(&r.id, &r.title, &r.status, &r.total, &r.downloaded, &r.speed, &r.savePath, &r.errMsg, &r.retryCount, &r.nextRetryAt, &r.createdAt); scanErr == nil {
			list = append(list, r)
		}
	}
	rowsErr := rows.Err()
	_ = rows.Close()
	if rowsErr != nil {
		return nil, enabled, rowsErr
	}

	s.direct.mu.Lock()
	liveSnap := make(map[string]directLiveProgress, len(s.direct.liveProgress))
	for k, v := range s.direct.liveProgress {
		liveSnap[k] = v
	}
	s.direct.mu.Unlock()

	now := time.Now().UTC()
	items := make([]QueueItem, 0, len(list))
	for _, r := range list {
		total := r.total
		dl := r.downloaded
		speed := r.speed
		var live directLiveProgress
		var hasLive bool
		if lp, ok := liveSnap[r.id]; ok && r.status == "downloading" {
			live = lp
			hasLive = true
			if lp.total > 0 {
				total = lp.total
			}
			if lp.downloaded > dl {
				dl = lp.downloaded
			}
			speed = lp.speed
		}

		status := r.status
		var nextRetry *time.Time
		if status == "queued" && r.nextRetryAt.Valid && r.nextRetryAt.Time.After(now) {
			status = "retrying"
			t := r.nextRetryAt.Time
			nextRetry = &t
		}

		var pct float64
		switch status {
		case "completed":
			pct = 100
		case "downloading":
			if hasLive && live.partCount > 1 && live.partIndex >= 1 {
				partFrac := 0.0
				if live.partTotal > 0 {
					partFrac = float64(live.partDone) / float64(live.partTotal)
					if partFrac > 1 {
						partFrac = 1
					}
				}
				pct = (float64(live.partIndex-1) + partFrac) / float64(live.partCount) * 100
				if pct > 100 {
					pct = 100
				}
			} else if total > 0 {
				pct = float64(dl) / float64(total) * 100
				if pct > 100 {
					pct = 100
				}
			}
		}

		size := total
		if size == 0 {
			size = dl
		}
		var eta int64
		if status == "downloading" && speed > 0 && total > dl && (!hasLive || live.partCount <= 1 || live.partIndex == live.partCount) {
			eta = (total - dl) / speed
		}

		var reportedMaxRetries int
		if status == "retrying" || r.retryCount > 0 {
			reportedMaxRetries = maxRetries
		}

		added := r.createdAt
		items = append(items, QueueItem{
			ID:           r.id,
			ClientID:     DirectClientID,
			ClientName:   DirectClientName,
			ClientType:   "direct",
			Title:        r.title,
			Status:       status,
			ProgressPct:  pct,
			SizeBytes:    size,
			SpeedBytes:   speed,
			ETASeconds:   eta,
			SavePath:     r.savePath,
			Category:     "direct",
			ErrorMessage: r.errMsg,
			RetryCount:   r.retryCount,
			MaxRetries:   reportedMaxRetries,
			NextRetryAt:  nextRetry,
			AddedAt:      &added,
		})
	}

	return items, enabled || len(items) > 0, nil
}

// CancelDirectDownload cancels an active or queued direct download, waits for its worker to stop,
// deletes its temporary files, removes it from the queue, and starts the next queued download.
func (s *Service) CancelDirectDownload(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	foundOnce := false
	for {
		s.direct.retryMu.Lock()
		var rootDir, destDir string
		err := s.db.QueryRowContext(ctx, "SELECT root_dir, dest_dir FROM direct_downloads WHERE id = ?", id).Scan(&rootDir, &destDir)
		if errors.Is(err, sql.ErrNoRows) {
			s.direct.retryMu.Unlock()
			if !foundOnce {
				return ErrDirectDownloadNotFound
			}
			break
		}
		if err != nil {
			s.direct.retryMu.Unlock()
			return err
		}
		foundOnce = true

		s.direct.mu.Lock()
		handle, hasHandle := s.direct.active[id]
		s.direct.mu.Unlock()
		if hasHandle {
			s.direct.retryMu.Unlock()
			handle.cancel()
			select {
			case <-handle.done:
			case <-ctx.Done():
				return ctx.Err()
			}
			continue
		}

		if rmErr := s.safeRemoveDirectDir(ctx, destDir, rootDir); rmErr != nil {
			s.direct.retryMu.Unlock()
			return rmErr
		}
		if _, err := s.db.ExecContext(ctx, "DELETE FROM direct_downloads WHERE id = ?", id); err != nil {
			s.direct.retryMu.Unlock()
			return err
		}
		s.direct.retryMu.Unlock()
		break
	}

	s.notifyDirectChange()
	s.dispatchDirectQueue()
	return nil
}

// RetryDirectDownload re-queues a failed or backoff-waiting direct download immediately,
// resetting its automatic retry counter.
func (s *Service) RetryDirectDownload(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)

	s.direct.retryMu.Lock()
	var status, rootDir, destDir, guid, title string
	var nextRetryAt sql.NullTime
	err := s.db.QueryRowContext(ctx, "SELECT status, root_dir, dest_dir, guid, title, next_retry_at FROM direct_downloads WHERE id = ?", id).Scan(&status, &rootDir, &destDir, &guid, &title, &nextRetryAt)
	if errors.Is(err, sql.ErrNoRows) {
		s.direct.retryMu.Unlock()
		return ErrDirectDownloadNotFound
	}
	if err != nil {
		s.direct.retryMu.Unlock()
		return err
	}
	canRetry := status == "error" || status == "cancelled" || (status == "queued" && nextRetryAt.Valid)
	if !canRetry {
		s.direct.retryMu.Unlock()
		return fmt.Errorf("cannot retry direct download in status %q", status)
	}

	if rmErr := s.safeRemoveDirectDir(ctx, destDir, rootDir); rmErr != nil {
		s.direct.retryMu.Unlock()
		return fmt.Errorf("clean previous download directory: %w", rmErr)
	}

	res, err := s.db.ExecContext(ctx, `
		UPDATE direct_downloads
		SET status = 'queued',
		    retry_count = 0,
		    next_retry_at = NULL,
		    resolved_url = '',
		    save_path = '',
		    total_bytes = 0,
		    downloaded_bytes = 0,
		    speed_bytes = 0,
		    error_message = '',
		    completed_at = NULL,
		    updated_at = ?
		WHERE id = ? AND (status IN ('error', 'cancelled') OR (status = 'queued' AND next_retry_at IS NOT NULL))`, time.Now().UTC(), id)
	if err == nil && status == "error" {
		// Restore the failed download_history row back to 'grabbed' so auto-import keeps explicit series/issue mapping.
		trimmedGUID := strings.TrimSpace(guid)
		if trimmedGUID != "" {
			_, _ = s.db.ExecContext(ctx, `
				UPDATE download_history
				SET status = 'grabbed', failed_attempts = 0
				WHERE id = (
					SELECT id FROM download_history
					WHERE status = 'failed' AND protocol = 'ddl' AND guid = ?
					ORDER BY created_at DESC, rowid DESC
					LIMIT 1
				)`, trimmedGUID)
		} else {
			_, _ = s.db.ExecContext(ctx, `
				UPDATE download_history
				SET status = 'grabbed', failed_attempts = 0
				WHERE id = (
					SELECT id FROM download_history
					WHERE status = 'failed' AND protocol = 'ddl' AND release_title = ?
					ORDER BY created_at DESC, rowid DESC
					LIMIT 1
				)`, strings.TrimSpace(title))
		}
	}
	s.direct.retryMu.Unlock()
	if err != nil {
		return err
	}
	if n, raErr := res.RowsAffected(); raErr != nil || n != 1 {
		return errors.New("direct download state changed before retry could be queued")
	}

	s.dispatchDirectQueue()
	s.notifyDirectChange()
	return nil
}

// RemoveDirectDownload removes a non-active direct download entry from the queue
// and optionally deletes its temporary download directory from disk.
// When file deletion is required, disk cleanup runs before deleting the DB row so failures remain retryable.
func (s *Service) RemoveDirectDownload(ctx context.Context, id string, deleteFiles bool) error {
	id = strings.TrimSpace(id)
	var status, rootDir, destDir string
	err := s.db.QueryRowContext(ctx, "SELECT status, root_dir, dest_dir FROM direct_downloads WHERE id = ?", id).Scan(&status, &rootDir, &destDir)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrDirectDownloadNotFound
	}
	if err != nil {
		return err
	}
	if status == "downloading" || status == "queued" {
		return s.CancelDirectDownload(ctx, id)
	}

	if deleteFiles || status == "error" || status == "cancelled" {
		if rmErr := s.safeRemoveDirectDir(ctx, destDir, rootDir); rmErr != nil {
			return rmErr
		}
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM direct_downloads WHERE id = ?", id); err != nil {
		return err
	}
	s.notifyDirectChange()
	return nil
}

func (s *Service) postImportDirectAction(ctx context.Context, downloadID string) (*PostImportActionResult, error) {
	cfg, err := s.loadDirectSourceConfig(ctx)
	if err != nil {
		return nil, err
	}
	res := &PostImportActionResult{ClientType: "direct"}
	if !cfg.removeCompleted {
		return res, nil
	}

	var rootDir, destDir string
	err = s.db.QueryRowContext(ctx, "SELECT root_dir, dest_dir FROM direct_downloads WHERE id = ?", downloadID).Scan(&rootDir, &destDir)
	if errors.Is(err, sql.ErrNoRows) {
		return res, nil
	}
	if err != nil {
		return nil, err
	}

	if rmErr := s.safeRemoveDirectDir(ctx, destDir, rootDir); rmErr != nil {
		return nil, rmErr
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM direct_downloads WHERE id = ?", downloadID); err != nil {
		return nil, err
	}

	res.RemovedFromClient = true
	res.Description = "removed direct download and deleted temporary folder"
	s.notifyDirectChange()
	return res, nil
}

func (s *Service) safeRemoveDirectDir(ctx context.Context, destDir, jobRootDir string) error {
	destDir = strings.TrimSpace(destDir)
	if destDir == "" {
		return nil
	}
	cleanDest := filepath.Clean(destDir)
	st, err := os.Lstat(cleanDest)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.Mode()&os.ModeSymlink != 0 {
		return errors.New("refusing to delete symlinked direct download directory")
	}

	// Verify destDir is strictly inside the job's original trusted root (or the current/default root).
	cfg, _ := s.loadDirectSourceConfig(ctx)
	allowedRoots := []string{s.defaultDirectRootDir()}
	if r := strings.TrimSpace(jobRootDir); r != "" && filepath.IsAbs(r) {
		allowedRoots = append(allowedRoots, filepath.Clean(r))
	}
	if cfg != nil && strings.TrimSpace(cfg.downloadDir) != "" {
		allowedRoots = append(allowedRoots, filepath.Clean(strings.TrimSpace(cfg.downloadDir)))
	}
	confined := false
	for _, root := range allowedRoots {
		cleanRoot := filepath.Clean(root)
		if cleanDest == cleanRoot {
			continue
		}
		if err := files.EnsurePathConfined(cleanRoot, cleanDest, false); err == nil {
			confined = true
			break
		}
	}
	if !confined {
		return errors.New("refusing to delete directory outside direct download root")
	}
	return os.RemoveAll(cleanDest)
}

// IsManagedDirectDownloadPath reports whether rawPath lies inside a currently tracked
// direct_downloads destination directory and is free of symlinks.
func (s *Service) IsManagedDirectDownloadPath(ctx context.Context, rawPath string) bool {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath == "" {
		return false
	}
	cleanTarget := filepath.Clean(rawPath)
	st, err := os.Lstat(cleanTarget)
	if err != nil || st.Mode()&os.ModeSymlink != 0 {
		return false
	}

	rows, err := s.db.QueryContext(ctx, "SELECT dest_dir FROM direct_downloads WHERE dest_dir != ''")
	if err != nil {
		return false
	}
	var dirs []string
	for rows.Next() {
		var d string
		if scanErr := rows.Scan(&d); scanErr == nil && strings.TrimSpace(d) != "" {
			dirs = append(dirs, filepath.Clean(strings.TrimSpace(d)))
		}
	}
	_ = rows.Close()

	for _, d := range dirs {
		if cleanTarget == d {
			return true
		}
		if confErr := files.EnsurePathConfined(d, cleanTarget, false); confErr == nil {
			return true
		}
	}
	return false
}

