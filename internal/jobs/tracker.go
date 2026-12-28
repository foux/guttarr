package jobs

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Job represents an active or recently finished background/long-running operation.
type Job struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Label      string     `json:"label"`
	Status     string     `json:"status"` // running | completed | failed | cancelled
	Current    int        `json:"current"`
	Total      int        `json:"total"`
	Processed  int        `json:"processed"`
	Skipped    int        `json:"skipped"`
	ErrorCount int        `json:"error_count"`
	Errors     []string   `json:"errors,omitempty"`
	Cancellable bool      `json:"cancellable"`
	Message    string     `json:"message"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// Tracker manages live job state and broadcasts updates to SSE subscribers.
type Tracker struct {
	mu          sync.RWMutex
	jobs        map[string]*Job
	cancels     map[string]context.CancelFunc
	order       []string
	subscribers map[chan Job]struct{}
}

// NewTracker constructs a new in-memory job progress tracker.
func NewTracker() *Tracker {
	return &Tracker{
		jobs:        make(map[string]*Job),
		cancels:     make(map[string]context.CancelFunc),
		subscribers: make(map[chan Job]struct{}),
	}
}

// Start registers a new running job and notifies subscribers.
func (t *Tracker) Start(kind, label string, total int) string {
	return t.StartCancellable(kind, label, total, nil)
}

// StartCancellable registers a new running job with an optional cancellation callback.
func (t *Tracker) StartCancellable(kind, label string, total int, cancel context.CancelFunc) string {
	job := &Job{
		ID:          uuid.NewString(),
		Kind:        kind,
		Label:       label,
		Status:      "running",
		Current:     0,
		Total:       total,
		Cancellable: cancel != nil,
		StartedAt:   time.Now().UTC(),
	}

	t.mu.Lock()
	t.jobs[job.ID] = job
	if cancel != nil {
		t.cancels[job.ID] = cancel
	}
	t.order = append(t.order, job.ID)
	// Keep at most 25 recent jobs in memory.
	if len(t.order) > 25 {
		oldest := t.order[0]
		t.order = t.order[1:]
		delete(t.jobs, oldest)
		delete(t.cancels, oldest)
	}
	snapshot := cloneJob(job)
	t.mu.Unlock()

	t.broadcast(snapshot)
	return job.ID
}

// Advance updates the current progress count and status message of a running job.
func (t *Tracker) Advance(id string, current int, message string) {
	t.mu.Lock()
	job, ok := t.jobs[id]
	if !ok {
		t.mu.Unlock()
		return
	}
	job.Current = current
	job.Message = message
	snapshot := cloneJob(job)
	t.mu.Unlock()

	t.broadcast(snapshot)
}

// AdvanceStats updates progress, processed/skipped/error counters, and status message.
func (t *Tracker) AdvanceStats(id string, current, processed, skipped, errCount int, message string) {
	t.mu.Lock()
	job, ok := t.jobs[id]
	if !ok {
		t.mu.Unlock()
		return
	}
	job.Current = current
	job.Processed = processed
	job.Skipped = skipped
	job.ErrorCount = errCount
	job.Message = message
	snapshot := cloneJob(job)
	t.mu.Unlock()

	t.broadcast(snapshot)
}

// Finish marks a job as completed or failed and notifies subscribers.
func (t *Tracker) Finish(id, message string, failed bool) {
	status := "completed"
	if failed {
		status = "failed"
	}
	t.FinishWithStats(id, status, message, -1, -1, nil)
}

// FinishWithStats marks a job with a final status ("completed", "failed", or "cancelled") and stats.
// Negative processed/skipped preserve the previously recorded values.
func (t *Tracker) FinishWithStats(id, status, message string, processed, skipped int, errs []string) {
	now := time.Now().UTC()

	t.mu.Lock()
	job, ok := t.jobs[id]
	if !ok {
		t.mu.Unlock()
		return
	}
	job.Status = status
	if status == "completed" && job.Total > 0 {
		job.Current = job.Total
	}
	if processed >= 0 {
		job.Processed = processed
	}
	if skipped >= 0 {
		job.Skipped = skipped
	}
	if errs != nil {
		job.ErrorCount = len(errs)
		if len(errs) > 20 {
			job.Errors = append([]string(nil), errs[:20]...)
		} else {
			job.Errors = append([]string(nil), errs...)
		}
	}
	job.Cancellable = false
	job.Message = message
	job.FinishedAt = &now
	delete(t.cancels, id)
	snapshot := cloneJob(job)
	t.mu.Unlock()

	t.broadcast(snapshot)
}

// Cancel invokes the cancellation callback for a running job if present.
func (t *Tracker) Cancel(id string) bool {
	t.mu.Lock()
	cancel, ok := t.cancels[id]
	job := t.jobs[id]
	if !ok || job == nil || job.Status != "running" {
		t.mu.Unlock()
		return false
	}
	job.Message = "Cancelling…"
	snapshot := cloneJob(job)
	t.mu.Unlock()

	t.broadcast(snapshot)
	cancel()
	return true
}

// Get returns a single job snapshot by ID.
func (t *Tracker) Get(id string) (Job, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	j, ok := t.jobs[id]
	if !ok {
		return Job{}, false
	}
	return cloneJob(j), true
}

// List returns active and recent jobs (newest first).
func (t *Tracker) List() []Job {
	t.mu.RLock()
	defer t.mu.RUnlock()

	out := make([]Job, 0, len(t.order))
	for i := len(t.order) - 1; i >= 0; i-- {
		if j, ok := t.jobs[t.order[i]]; ok {
			out = append(out, cloneJob(j))
		}
	}
	return out
}

// Subscribe registers a channel that receives every job update.
func (t *Tracker) Subscribe() (<-chan Job, func()) {
	ch := make(chan Job, 32)
	t.mu.Lock()
	t.subscribers[ch] = struct{}{}
	t.mu.Unlock()

	unsub := func() {
		t.mu.Lock()
		if _, ok := t.subscribers[ch]; ok {
			delete(t.subscribers, ch)
			close(ch)
		}
		t.mu.Unlock()
	}
	return ch, unsub
}

func (t *Tracker) broadcast(job Job) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	for ch := range t.subscribers {
		select {
		case ch <- job:
		default:
			// Drop if a slow client lags behind.
		}
	}
}

func cloneJob(j *Job) Job {
	cp := *j
	if len(j.Errors) > 0 {
		cp.Errors = append([]string(nil), j.Errors...)
	}
	return cp
}
