package automation

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// QueueWatcherState describes the current adaptive polling mode of the queue watcher.
type QueueWatcherState string

const (
	WatcherStateIdle     QueueWatcherState = "idle"
	WatcherStateActive   QueueWatcherState = "active"
	WatcherStateCooldown QueueWatcherState = "cooldown"
)

// QueueWatcherStatus summarizes the live state of the adaptive queue watcher.
type QueueWatcherStatus struct {
	State          QueueWatcherState `json:"state"`
	PollIntervalMs int64             `json:"poll_interval_ms"`
	ActiveCount    int               `json:"active_count"`
	StalledCount   int               `json:"stalled_count"`
	UpdatedAt      time.Time         `json:"updated_at"`
}

// QueueSnapshot bundles enriched queue items with the current watcher status.
type QueueSnapshot struct {
	Items   []EnrichedQueueItem `json:"items"`
	Watcher QueueWatcherStatus  `json:"watcher"`
}

// WatcherConfig tunes the adaptive queue watcher timings.
type WatcherConfig struct {
	ActiveInterval  time.Duration
	CooldownBackoff []time.Duration
	GraceWindow     time.Duration
	StallTimeout    time.Duration
}

func defaultWatcherConfig() WatcherConfig {
	return WatcherConfig{
		ActiveInterval:  4 * time.Second,
		CooldownBackoff: []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second},
		GraceWindow:     90 * time.Second,
		StallTimeout:    2 * time.Minute,
	}
}

type itemProgressState struct {
	lastPct        float64
	lastProgressAt time.Time
	wasIncomplete  bool
}

type queueWatcher struct {
	pollMu              sync.Mutex
	mu                  sync.Mutex
	cfg                 WatcherConfig
	status              QueueWatcherStatus
	itemsState          map[string]*itemProgressState
	graceUntil          time.Time
	seenActiveSinceGrab bool
	hasBaseline         bool
	pendingImport       bool
	cooldownStep        int
	lastSig             string
	baseSnap            *QueueSnapshot
	lastSnap            *QueueSnapshot
	refreshRunning      bool
	refreshPending      bool

	wakeCh chan struct{}

	ctxMu   sync.RWMutex
	baseCtx context.Context

	subMu sync.RWMutex
	subs  map[chan QueueSnapshot]struct{}
}

func newQueueWatcher() *queueWatcher {
	return &queueWatcher{
		cfg: defaultWatcherConfig(),
		status: QueueWatcherStatus{
			State: WatcherStateIdle,
		},
		itemsState: make(map[string]*itemProgressState),
		wakeCh:     make(chan struct{}, 1),
		subs:       make(map[chan QueueSnapshot]struct{}),
	}
}

// SetWatcherConfig overrides watcher timings (primarily for tests).
func (s *Service) SetWatcherConfig(cfg WatcherConfig) {
	def := defaultWatcherConfig()
	if cfg.ActiveInterval <= 0 {
		cfg.ActiveInterval = def.ActiveInterval
	}
	if len(cfg.CooldownBackoff) == 0 {
		cfg.CooldownBackoff = def.CooldownBackoff
	}
	if cfg.GraceWindow <= 0 {
		cfg.GraceWindow = def.GraceWindow
	}
	if cfg.StallTimeout <= 0 {
		cfg.StallTimeout = def.StallTimeout
	}
	s.watcher.mu.Lock()
	s.watcher.cfg = cfg
	s.watcher.mu.Unlock()
}

// WatcherStatus returns the latest adaptive queue watcher status.
func (s *Service) WatcherStatus() QueueWatcherStatus {
	s.watcher.mu.Lock()
	defer s.watcher.mu.Unlock()
	return s.watcher.status
}

// LastQueueSnapshot returns a copy of the most recently observed queue snapshot, if any.
func (s *Service) LastQueueSnapshot() *QueueSnapshot {
	s.watcher.mu.Lock()
	defer s.watcher.mu.Unlock()
	if s.watcher.lastSnap == nil {
		return nil
	}
	cp := *s.watcher.lastSnap
	cp.Items = append([]EnrichedQueueItem(nil), s.watcher.lastSnap.Items...)
	return &cp
}

// SubscribeQueue subscribes to live QueueSnapshot broadcasts.
func (s *Service) SubscribeQueue() (<-chan QueueSnapshot, func()) {
	ch := make(chan QueueSnapshot, 16)
	s.watcher.subMu.Lock()
	s.watcher.subs[ch] = struct{}{}
	s.watcher.subMu.Unlock()

	return ch, func() {
		s.watcher.subMu.Lock()
		delete(s.watcher.subs, ch)
		close(ch)
		s.watcher.subMu.Unlock()
	}
}

func (w *queueWatcher) broadcast(snap QueueSnapshot) {
	w.subMu.RLock()
	defer w.subMu.RUnlock()
	for ch := range w.subs {
		select {
		case ch <- snap:
		default:
			// Drop oldest stale frame if consumer lags.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- snap:
			default:
			}
		}
	}
}

func (w *queueWatcher) signalWake() {
	select {
	case w.wakeCh <- struct{}{}:
	default:
	}
}

// NotifyQueueChange wakes the adaptive queue watcher immediately to observe a state change
// (such as direct download completion, cancellation, or removal) without extending grab grace.
func (s *Service) NotifyQueueChange() {
	s.watcher.signalWake()
}

// NotifyGrab wakes the adaptive queue watcher into active mode for the configured grace window.
func (s *Service) NotifyGrab() {
	now := time.Now().UTC()
	w := s.watcher
	w.mu.Lock()
	grace := now.Add(w.cfg.GraceWindow)
	if grace.After(w.graceUntil) {
		w.graceUntil = grace
	}
	w.seenActiveSinceGrab = false
	w.cooldownStep = 0
	if w.status.State != WatcherStateActive {
		w.status.State = WatcherStateActive
		w.status.PollIntervalMs = w.cfg.ActiveInterval.Milliseconds()
		w.status.UpdatedAt = now
	}
	w.mu.Unlock()
	w.signalWake()
}

func (w *queueWatcher) setBaseContext(ctx context.Context) {
	w.ctxMu.Lock()
	w.baseCtx = ctx
	w.ctxMu.Unlock()
}

func (w *queueWatcher) hasBaseContext() bool {
	w.ctxMu.RLock()
	ok := w.baseCtx != nil
	w.ctxMu.RUnlock()
	return ok
}

func (w *queueWatcher) hasSubscribers() bool {
	w.subMu.RLock()
	ok := len(w.subs) > 0
	w.subMu.RUnlock()
	return ok
}

func (w *queueWatcher) context() context.Context {
	w.ctxMu.RLock()
	ctx := w.baseCtx
	w.ctxMu.RUnlock()
	if ctx != nil {
		return ctx
	}
	return context.Background()
}

// StartQueueWatcher runs the adaptive queue watcher loop until ctx is canceled.
func (s *Service) StartQueueWatcher(ctx context.Context) {
	s.watcher.setBaseContext(ctx)

	// One quiet initial check on boot so in-progress downloads are resumed immediately,
	// while idle/stalled queues stay asleep.
	_, _ = s.pollQueue(ctx, false)

	var timer *time.Timer
	var timerCh <-chan time.Time

	resetTimer := func(d time.Duration) {
		if timer != nil {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer = nil
			timerCh = nil
		}
		if d > 0 {
			timer = time.NewTimer(d)
			timerCh = timer.C
		}
	}
	defer resetTimer(0)

	nextDelay := func() time.Duration {
		s.watcher.mu.Lock()
		defer s.watcher.mu.Unlock()
		if s.watcher.status.State == WatcherStateIdle || s.watcher.status.PollIntervalMs <= 0 {
			return 0
		}
		return time.Duration(s.watcher.status.PollIntervalMs) * time.Millisecond
	}

	resetTimer(nextDelay())

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.watcher.wakeCh:
			_, _ = s.pollQueue(ctx, false)
			resetTimer(nextDelay())
		case <-timerCh:
			_, _ = s.pollQueue(ctx, true)
			resetTimer(nextDelay())
		}
	}
}

// CheckQueueSnapshot refreshes the enriched queue immediately, updates the adaptive watcher state,
// wakes the watcher if an active download is progressing, and returns the current snapshot.
func (s *Service) CheckQueueSnapshot(ctx context.Context) (*QueueSnapshot, error) {
	return s.pollQueue(ctx, false)
}

func (s *Service) pollQueue(ctx context.Context, advanceCooldown bool) (*QueueSnapshot, error) {
	w := s.watcher
	// Serialize observations, state commits, and SSE broadcasts so overlapping API/watcher/post-import
	// polls never overwrite or deliver a stale snapshot after a fresher one.
	w.pollMu.Lock()
	defer w.pollMu.Unlock()

	items, allHealthy, queriedClients, err := s.listEnrichedQueueWithHealth(ctx)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()

	w.mu.Lock()
	cfg := w.cfg
	inGrace := now.Before(w.graceUntil)

	seenKeys := make(map[string]bool, len(items))
	activeCount := 0
	stalledCount := 0
	newlyCompleted := false
	newlyArrivedCompleted := false

	for i := range items {
		it := &items[i]
		key := it.ClientID + "|" + it.ID
		seenKeys[key] = true

		prev := w.itemsState[key]
		if it.Status != "completed" {
			if prev == nil {
				prev = &itemProgressState{
					lastPct:        it.ProgressPct,
					lastProgressAt: now,
					wasIncomplete:  true,
				}
				w.itemsState[key] = prev
			} else {
				if it.SpeedBytes > 0 || it.ProgressPct > prev.lastPct+0.001 {
					prev.lastPct = it.ProgressPct
					prev.lastProgressAt = now
				}
				prev.wasIncomplete = true
			}

			switch it.Status {
			case "paused", "error":
				stalledCount++
			case "stalled":
				if it.SpeedBytes > 0 {
					activeCount++
				} else {
					stalledCount++
				}
			case "queued":
				// Queued items are waiting on client slot limits: never relabel them as stalled,
				// but don't keep the watcher actively spinning if nothing is transferring.
				if it.SpeedBytes > 0 || inGrace {
					activeCount++
				}
			default:
				// downloading: verify real progress vs silent stall (0 B/s).
				if it.SpeedBytes > 0 || inGrace || now.Sub(prev.lastProgressAt) < cfg.StallTimeout {
					activeCount++
				} else {
					it.ImportState = "stalled"
					it.ImportDetail = "Stalled (no progress)"
					stalledCount++
				}
			}
		} else {
			if prev != nil && prev.wasIncomplete && it.ImportState != "imported" && it.ImportState != "importing" {
				newlyCompleted = true
			} else if prev == nil && inGrace && w.hasBaseline {
				// Fast downloads (e.g. Usenet/SABnzbd finishing in <2s) may appear directly
				// in client history as completed before any in-progress poll observed them.
				if it.ImportState == "pending_import" || it.ImportState == "partial" {
					newlyCompleted = true
				} else if it.ImportState == "needs_manual_import" {
					newlyArrivedCompleted = true
				}
			}
			if prev == nil {
				w.itemsState[key] = &itemProgressState{
					lastPct:        100,
					lastProgressAt: now,
					wasIncomplete:  false,
				}
			} else {
				prev.lastPct = 100
				prev.wasIncomplete = false
			}
		}
	}

	// Prune items no longer in the download client's queue.
	for k := range w.itemsState {
		if !seenKeys[k] {
			delete(w.itemsState, k)
		}
	}

	// Re-sort in case any item was reclassified to stalled during stall timeout detection.
	sortEnrichedQueueItems(items)

	if activeCount > 0 {
		w.seenActiveSinceGrab = true
	} else if w.seenActiveSinceGrab || newlyCompleted || newlyArrivedCompleted {
		// The grabbed download already appeared and finished (or completed directly),
		// so end the post-grab grace window early and transition straight into cooldown.
		w.graceUntil = time.Time{}
		w.seenActiveSinceGrab = false
		inGrace = false
	}
	w.hasBaseline = true

	prevState := w.status.State
	prevPollMs := w.status.PollIntervalMs
	var nextState QueueWatcherState
	var nextInterval time.Duration

	if activeCount > 0 || inGrace {
		nextState = WatcherStateActive
		nextInterval = cfg.ActiveInterval
		w.cooldownStep = 0
	} else if prevState == WatcherStateActive || prevState == WatcherStateCooldown {
		if !advanceCooldown {
			if prevState == WatcherStateCooldown && prevPollMs > 0 {
				nextState = WatcherStateCooldown
				nextInterval = time.Duration(prevPollMs) * time.Millisecond
			} else if len(cfg.CooldownBackoff) > 0 {
				nextState = WatcherStateCooldown
				nextInterval = cfg.CooldownBackoff[0]
				w.cooldownStep = 1
			} else {
				nextState = WatcherStateIdle
				nextInterval = 0
				w.cooldownStep = 0
			}
		} else if w.cooldownStep < len(cfg.CooldownBackoff) {
			nextState = WatcherStateCooldown
			nextInterval = cfg.CooldownBackoff[w.cooldownStep]
			w.cooldownStep++
		} else {
			nextState = WatcherStateIdle
			nextInterval = 0
			w.cooldownStep = 0
		}
	} else {
		nextState = WatcherStateIdle
		nextInterval = 0
		w.cooldownStep = 0
	}

	status := QueueWatcherStatus{
		State:          nextState,
		PollIntervalMs: nextInterval.Milliseconds(),
		ActiveCount:    activeCount,
		StalledCount:   stalledCount,
		UpdatedAt:      now,
	}
	w.status = status

	// Save pure (non-ephemeral) base snapshot so subsequent overlays clear expired importing states,
	// then re-check and overlay active import leases under w.mu so a slower poll can never overwrite
	// a freshly acquired importing lease with a stale pending_import frame.
	baseItems := append([]EnrichedQueueItem(nil), items...)
	w.baseSnap = &QueueSnapshot{
		Items:   baseItems,
		Watcher: status,
	}

	s.applyActiveImportOverlay(items)
	snap := QueueSnapshot{
		Items:   items,
		Watcher: status,
	}

	sig := queueSnapshotSignature(snap)
	changed := sig != w.lastSig
	w.lastSig = sig
	w.lastSnap = &snap
	w.mu.Unlock()

	s.reconcileDownloadingIssues(ctx, items, allHealthy, queriedClients)

	if nextState == WatcherStateActive && prevState == WatcherStateIdle {
		w.signalWake()
	}

	if changed {
		w.broadcast(snap)
	}

	if newlyCompleted && ctx.Err() == nil {
		s.triggerInstantAutoImport()
	}

	return &snap, nil
}

func (s *Service) triggerInstantAutoImport() {
	runCtx := s.watcher.context()
	if runCtx.Err() != nil {
		return
	}
	if s.isTaskRunning("import_completed") {
		// Record a pending follow-up run so completions arriving mid-import aren't delayed until the next cron tick.
		s.watcher.mu.Lock()
		s.watcher.pendingImport = true
		s.watcher.mu.Unlock()
		return
	}
	task, err := s.getTask(runCtx, "import_completed")
	if err != nil || !task.Enabled {
		return
	}
	go func() {
		slog.Info("queue watcher triggering instant auto-import for newly completed download")
		if _, err := s.RunTaskNow(runCtx, "import_completed"); err != nil && runCtx.Err() == nil {
			if strings.Contains(strings.ToLower(err.Error()), "already running") {
				s.watcher.mu.Lock()
				s.watcher.pendingImport = true
				s.watcher.mu.Unlock()
				return
			}
			slog.Warn("instant auto-import failed", "error", err)
		}
	}()
}

func (s *Service) consumePendingInstantImport() bool {
	s.watcher.mu.Lock()
	defer s.watcher.mu.Unlock()
	if !s.watcher.pendingImport {
		return false
	}
	s.watcher.pendingImport = false
	return true
}

func queueSnapshotSignature(snap QueueSnapshot) string {
	type itemSig struct {
		ID           string  `json:"id"`
		ClientID     string  `json:"c"`
		Title        string  `json:"t"`
		SavePath     string  `json:"sv"`
		LocalPath    string  `json:"lp"`
		SizeBytes    int64   `json:"sz"`
		Status       string  `json:"s"`
		ImportState  string  `json:"is"`
		ImportDetail string  `json:"d"`
		ProgressPct  float64 `json:"p"`
		SpeedBytes   int64   `json:"sp"`
		FileCount    int     `json:"fc"`
		RetryCount   int     `json:"rc"`
		ErrorMessage string  `json:"em"`
	}
	type fullSig struct {
		State   QueueWatcherState `json:"st"`
		PollMs  int64             `json:"pm"`
		Active  int               `json:"a"`
		Stalled int               `json:"sl"`
		Items   []itemSig         `json:"i"`
	}
	fs := fullSig{
		State:   snap.Watcher.State,
		PollMs:  snap.Watcher.PollIntervalMs,
		Active:  snap.Watcher.ActiveCount,
		Stalled: snap.Watcher.StalledCount,
		Items:   make([]itemSig, 0, len(snap.Items)),
	}
	for _, it := range snap.Items {
		fs.Items = append(fs.Items, itemSig{
			ID:           it.ID,
			ClientID:     it.ClientID,
			Title:        it.Title,
			SavePath:     it.SavePath,
			LocalPath:    it.LocalPath,
			SizeBytes:    it.SizeBytes,
			Status:       it.Status,
			ImportState:  it.ImportState,
			ImportDetail: it.ImportDetail,
			ProgressPct:  it.ProgressPct,
			SpeedBytes:   it.SpeedBytes,
			FileCount:    it.FileCount,
			RetryCount:   it.RetryCount,
			ErrorMessage: it.ErrorMessage,
		})
	}
	raw, _ := json.Marshal(fs)
	return string(raw)
}
