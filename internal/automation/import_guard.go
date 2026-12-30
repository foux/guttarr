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

// ErrImportInProgress is returned when a concurrent import already holds a lease
// on the same source file path or target (series_id, issue_id).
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

type importGuard struct {
	mu          sync.Mutex
	byToken     map[string]*activeImportEntry
	bySource    map[string]string // clean sourcePath -> token
	byTargetKey map[string]string // seriesID|issueID -> token
}

func newImportGuard() *importGuard {
	return &importGuard{
		byToken:     make(map[string]*activeImportEntry),
		bySource:    make(map[string]string),
		byTargetKey: make(map[string]string),
	}
}

func normalizeGuardPath(p string) string {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return ""
	}
	return filepath.Clean(trimmed)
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

// broadcastActiveImportOverlay patches the latest cached queue snapshot with active import states
// and broadcasts it immediately over SSE without adding extra download-client polling load.
func (s *Service) broadcastActiveImportOverlay() {
	w := s.watcher
	if w == nil {
		return
	}

	w.mu.Lock()
	if w.lastSnap == nil {
		w.mu.Unlock()
		return
	}
	items := append([]EnrichedQueueItem(nil), w.lastSnap.Items...)
	for i := range items {
		it := &items[i]
		if it.Status != "completed" {
			continue
		}
		if act := s.importGuard.activeForQueueItem(it.ClientID, it.ID, it.LocalPath); act != nil {
			it.ImportState = "importing"
			it.ImportDetail = formatActiveImportDetail(act)
		}
	}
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

	snap := QueueSnapshot{
		Items:   items,
		Watcher: w.lastSnap.Watcher,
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
	if s.watcher.hasBaseContext() {
		runCtx := s.watcher.context()
		if runCtx.Err() == nil {
			go func() {
				_, _ = s.pollQueue(runCtx, false)
			}()
		}
		return
	}
	if s.watcher.hasSubscribers() && ctx.Err() == nil {
		_, _ = s.pollQueue(ctx, false)
	}
}
