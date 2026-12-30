package jobs_test

import (
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrackerLifecycleAndSubscription(t *testing.T) {
	tracker := jobs.NewTracker()
	ch, unsub := tracker.Subscribe()
	defer unsub()

	id := tracker.Start("sync-metadata", "Sync ComicInfo.xml — Alix", 2)

	select {
	case ev := <-ch:
		assert.Equal(t, id, ev.ID)
		assert.Equal(t, "running", ev.Status)
		assert.Equal(t, 0, ev.Current)
		assert.Equal(t, 2, ev.Total)
	case <-time.After(time.Second):
		t.Fatal("expected start event")
	}

	tracker.Advance(id, 1, "Alix - T01.cbz")
	ev := <-ch
	assert.Equal(t, 1, ev.Current)
	assert.Equal(t, "Alix - T01.cbz", ev.Message)

	tracker.Finish(id, "Done", false)
	ev = <-ch
	assert.Equal(t, "completed", ev.Status)
	assert.Equal(t, 2, ev.Current)
	require.NotNil(t, ev.FinishedAt)

	list := tracker.List()
	require.Len(t, list, 1)
	assert.Equal(t, "completed", list[0].Status)
}
