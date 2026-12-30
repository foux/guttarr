package automation

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// ErrImportInProgress is returned when a concurrent import or post-import cleanup
// already holds a lease on the same source file path, download, or target (series_id, issue_id).
var ErrImportInProgress = errors.New("import already in progress")

type activeImportEntry struct {
	token      string
	sourcePath string
	targetKey  string // seriesID + "|" + issueID
	queueKey   string // clientID + "|" + downloadID (optional)
	fileName   string
	source     string // "auto" | "manual"
	fileIndex  int    // 1-based
	fileTotal  int
	startedAt  time.Time
}

type cleanupLockEntry struct {
	token     string
	queueKey  string
	localPath string
}

type importGuard struct {
	mu           sync.Mutex
	byToken      map[string]*activeImportEntry
	bySource     map[string]string // clean sourcePath -> token
	byTargetKey  map[string]string // seriesID|issueID -> token
	cleanupLocks map[string]*cleanupLockEntry
}

func newImportGuard() *importGuard {
	return &importGuard{
		byToken:      make(map[string]*activeImportEntry),
		bySource:     make(map[string]string),
		byTargetKey:  make(map[string]string),
		cleanupLocks: make(map[string]*cleanupLockEntry),
	}
}

func normalizeGuardPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	return filepath.Clean(trimmed)
}

func cleanupOverlapsImport(cl *cleanupLockEntry, queueKey, cleanSourcePath string) bool {
	if cl.queueKey != "" && queueKey != "" && cl.queueKey == queueKey {
		return true
	}
	if cl.localPath != "" && cl.localPath != "." && cleanSourcePath != "" && pathsOverlap(cleanSourcePath, cl.localPath) {
		return true
	}
	return false
}

func (g *importGuard) acquire(entry activeImportEntry) (func(), error) {
	entry.sourcePath = normalizeGuardPath(entry.sourcePath)
	if entry.fileName == "" && entry.sourcePath != "" {
		entry.fileName = filepath.Base(entry.sourcePath)
	}
	if entry.startedAt.IsZero() {
		entry.startedAt = time.Now().UTC()
	}
	entry.token = uuid.NewString()

	g.mu.Lock()
	for _, cl := range g.cleanupLocks {
		if cleanupOverlapsImport(cl, entry.queueKey, entry.sourcePath) {
			g.mu.Unlock()
			return nil, fmt.Errorf("%w: download post-import cleanup is in progress", ErrImportInProgress)
		}
	}
	if entry.sourcePath != "" {
		if _, busy := g.bySource[entry.sourcePath]; busy {
			g.mu.Unlock()
			return nil, fmt.Errorf("%w: file %q is already being imported", ErrImportInProgress, filepath.Base(entry.sourcePath))
		}
	}
	if entry.targetKey != "" {
		if _, busy := g.byTargetKey[entry.targetKey]; busy {
			g.mu.Unlock()
			return nil, fmt.Errorf("%w: target issue is already being imported", ErrImportInProgress)
		}
	}

	cp := entry
	g.byToken[entry.token] = &cp
	if entry.sourcePath != "" {
		g.bySource[entry.sourcePath] = entry.token
	}
	if entry.targetKey != "" {
		g.byTargetKey[entry.targetKey] = entry.token
	}
	g.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			if cur, ok := g.byToken[entry.token]; ok {
				delete(g.byToken, entry.token)
				if cur.sourcePath != "" && g.bySource[cur.sourcePath] == entry.token {
					delete(g.bySource, cur.sourcePath)
				}
				if cur.targetKey != "" && g.byTargetKey[cur.targetKey] == entry.token {
					delete(g.byTargetKey, cur.targetKey)
				}
			}
			g.mu.Unlock()
		})
	}, nil
}

// acquireCleanupLock atomically verifies that no active import or cleanup holds a lease
// overlapping (queueKey, localPath) and reserves the download against new imports until released.
func (g *importGuard) acquireCleanupLock(queueKey, localPath string) (func(), error) {
	cleanLocal := normalizeGuardPath(localPath)
	token := uuid.NewString()
	cl := &cleanupLockEntry{
		token:     token,
		queueKey:  queueKey,
		localPath: cleanLocal,
	}

	g.mu.Lock()
	for _, e := range g.byToken {
		if cleanupOverlapsImport(cl, e.queueKey, e.sourcePath) {
			g.mu.Unlock()
			return nil, fmt.Errorf("%w: another file in this download (%s) is still being imported", ErrImportInProgress, e.fileName)
		}
	}
	for _, existing := range g.cleanupLocks {
		if cleanupOverlapsImport(existing, queueKey, cleanLocal) {
			g.mu.Unlock()
			return nil, fmt.Errorf("%w: post-import cleanup is already in progress for this download", ErrImportInProgress)
		}
	}
	g.cleanupLocks[token] = cl
	g.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			delete(g.cleanupLocks, token)
			g.mu.Unlock()
		})
	}, nil
}

func (g *importGuard) isActive(sourcePath, seriesID, issueID string) bool {
	cleanPath := normalizeGuardPath(sourcePath)
	targetKey := ""
	if seriesID != "" && issueID != "" {
		targetKey = seriesID + "|" + issueID
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if cleanPath != "" {
		if _, ok := g.bySource[cleanPath]; ok {
			return true
		}
	}
	if targetKey != "" {
		if _, ok := g.byTargetKey[targetKey]; ok {
			return true
		}
	}
	return false
}

func (g *importGuard) activeForQueueItem(clientID, downloadID, localPath string) *activeImportEntry {
	queueKey := ""
	if clientID != "" && downloadID != "" {
		queueKey = clientID + "|" + downloadID
	}
	cleanLocal := normalizeGuardPath(localPath)

	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.byToken) == 0 {
		return nil
	}
	// First pass: exact (client_id, download_id) match.
	if queueKey != "" {
		for _, e := range g.byToken {
			if e.queueKey == queueKey {
				cp := *e
				return &cp
			}
		}
	}
	// Second pass: source file path sits at or inside the download's local path.
	if cleanLocal != "" && cleanLocal != "." {
		for _, e := range g.byToken {
			if e.sourcePath != "" && pathsOverlap(e.sourcePath, cleanLocal) {
				cp := *e
				return &cp
			}
		}
	}
	return nil
}

func formatActiveImportDetail(e *activeImportEntry) string {
	if e == nil {
		return "Importing…"
	}
	prefix := "Auto-importing"
	if e.source == "manual" {
		prefix = "Manual import"
	}
	name := strings.TrimSpace(e.fileName)
	if e.fileTotal > 1 && e.fileIndex > 0 {
		if name != "" {
			return fmt.Sprintf("%s %d/%d: %s…", prefix, e.fileIndex, e.fileTotal, name)
		}
		return fmt.Sprintf("%s %d/%d…", prefix, e.fileIndex, e.fileTotal)
	}
	if name != "" {
		if e.source == "manual" {
			return fmt.Sprintf("%s: %s…", prefix, name)
		}
		return fmt.Sprintf("%s %s…", prefix, name)
	}
	return prefix + "…"
}

func sortEnrichedQueueItems(items []EnrichedQueueItem) {
	sort.SliceStable(items, func(i, j int) bool {
		ri := importStatePriority(items[i].ImportState)
		rj := importStatePriority(items[j].ImportState)
		if ri != rj {
			return ri < rj
		}
		ai, aj := items[i].AddedAt, items[j].AddedAt
		if ai != nil && aj != nil && !ai.Equal(*aj) {
			return ai.After(*aj)
		}
		if (ai != nil) != (aj != nil) {
			return ai != nil
		}
		return strings.ToLower(items[i].Title) < strings.ToLower(items[j].Title)
	})
}

// applyActiveImportOverlay overlays currently active import leases onto a slice of
// pure (non-ephemeral) queue items and re-sorts them by priority.
func (s *Service) applyActiveImportOverlay(items []EnrichedQueueItem) {
	if s.importGuard == nil || len(items) == 0 {
		return
	}
	changed := false
	for i := range items {
		it := &items[i]
		if it.Status != "completed" {
			continue
		}
		if act := s.importGuard.activeForQueueItem(it.ClientID, it.ID, it.LocalPath); act != nil {
			it.ImportState = "importing"
			it.ImportDetail = formatActiveImportDetail(act)
			changed = true
		}
	}
	if changed {
		sortEnrichedQueueItems(items)
	}
}

// AcquireImportLeaseForTest acquires an active import lease for testing API/UI conflict handling.
func (s *Service) AcquireImportLeaseForTest(sourcePath, seriesID, issueID, source string) (func(), error) {
	targetKey := ""
	if seriesID != "" && issueID != "" {
		targetKey = seriesID + "|" + issueID
	}
	return s.importGuard.acquire(activeImportEntry{
		sourcePath: sourcePath,
		targetKey:  targetKey,
		fileName:   filepath.Base(sourcePath),
		source:     source,
	})
}

// broadcastActiveImportOverlay rebuilds the live queue snapshot from the latest pure polled
// base snapshot overlaid with currently active import leases (automatically clearing expired
// importing states) and broadcasts immediately over SSE if anything changed.
func (s *Service) broadcastActiveImportOverlay() {
	w := s.watcher
	if w == nil {
		return
	}

	w.mu.Lock()
	base := w.baseSnap
	if base == nil {
		w.mu.Unlock()
		return
	}
	items := append([]EnrichedQueueItem(nil), base.Items...)
	s.applyActiveImportOverlay(items)

	snap := QueueSnapshot{
		Items:   items,
		Watcher: base.Watcher,
	}
	sig := queueSnapshotSignature(snap)
	if sig == w.lastSig {
		w.mu.Unlock()
		return
	}
	w.lastSig = sig
	w.lastSnap = &snap
	w.mu.Unlock()

	w.broadcast(snap)
}

func (s *Service) refreshQueueAfterImport(ctx context.Context) {
	if s.downloaders == nil || s.watcher == nil {
		return
	}
	w := s.watcher
	if w.hasBaseContext() {
		runCtx := w.context()
		if runCtx.Err() != nil {
			return
		}
		w.mu.Lock()
		if w.refreshRunning {
			w.refreshPending = true
			w.mu.Unlock()
			return
		}
		w.refreshRunning = true
		w.refreshPending = false
		w.mu.Unlock()

		go func() {
			for {
				_, _ = s.pollQueue(runCtx, false)
				w.mu.Lock()
				if !w.refreshPending || runCtx.Err() != nil {
					w.refreshRunning = false
					w.refreshPending = false
					w.mu.Unlock()
					return
				}
				w.refreshPending = false
				w.mu.Unlock()
			}
		}()
		return
	}
	if w.hasSubscribers() && ctx.Err() == nil {
		_, _ = s.pollQueue(ctx, false)
	}
}
