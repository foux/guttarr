package jobs

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// Job represents an active or recently finished background/long-running operation.
type Job struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Label      string     `json:"label"`
	Status     string     `json:"status"` // running | completed | failed
	Current    int        `json:"current"`
	Total      int        `json:"total"`
	Message    string     `json:"message"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// Tracker manages live job state and broadcasts updates to SSE subscribers.
type Tracker struct {
	mu          sync.RWMutex
	jobs        map[string]*Job
	order       []string
	subscribers map[chan Job]struct{}
}

// NewTracker constructs a new in-memory job progress tracker.
func NewTracker() *Tracker {
	return &Tracker{
		jobs:        make(map[string]*Job),
		subscribers: make(map[chan Job]struct{}),
	}
}

// Start registers a new running job and notifies subscribers.
func (t *Tracker) Start(kind, label string, total int) string {
	job := &Job{
		ID:        uuid.NewString(),
		Kind:      kind,
		Label:     label,
		Status:    "running",
		Current:   0,
		Total:     total,
		StartedAt: time.Now().UTC(),
	}

	t.mu.Lock()
	t.jobs[job.ID] = job
	t.order = append(t.order, job.ID)
	// Keep at most 20 recent jobs in memory.
	if len(t.order) > 20 {
		oldest := t.order[0]
		t.order = t.order[1:]
		delete(t.jobs, oldest)
	}
	snapshot := *job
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
	snapshot := *job
	t.mu.Unlock()

	t.broadcast(snapshot)
}

// Finish marks a job as completed or failed and notifies subscribers.
func (t *Tracker) Finish(id, message string, failed bool) {
	now := time.Now().UTC()

	t.mu.Lock()
	job, ok := t.jobs[id]
	if !ok {
		t.mu.Unlock()
		return
	}
	if failed {
		job.Status = "failed"
	} else {
		job.Status = "completed"
		if job.Total > 0 {
			job.Current = job.Total
		}
	}
	job.Message = message
	job.FinishedAt = &now
	snapshot := *job
	t.mu.Unlock()

	t.broadcast(snapshot)
}

// List returns active and recent jobs (newest first).
func (t *Tracker) List() []Job {
	t.mu.RLock()
	defer t.mu.RUnlock()

	out := make([]Job, 0, len(t.order))
	for i := len(t.order) - 1; i >= 0; i-- {
		if j, ok := t.jobs[t.order[i]]; ok {
			out = append(out, *j)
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
