package api

import (
	"bufio"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJobsSSEInitialFlushHeartbeatAndUpdates(t *testing.T) {
	origInterval := sseHeartbeatInterval
	sseHeartbeatInterval = 25 * time.Millisecond
	t.Cleanup(func() { sseHeartbeatInterval = origInterval })

	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "sse.db"))
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	srv := NewServer(Options{DB: db})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Setup admin user & capture session cookie.
	resp, err := http.Post(ts.URL+"/api/v1/auth/setup", "application/json",
		bytes.NewBufferString(`{"username":"admin","password":"strong-password-123"}`))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	cookies := resp.Cookies()
	_ = resp.Body.Close()

	reqCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, ts.URL+"/api/v1/jobs/stream", nil)
	require.NoError(t, err)
	for _, c := range cookies {
		req.AddCookie(c)
	}

	sseResp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer func() { _ = sseResp.Body.Close() }()
	require.Equal(t, http.StatusOK, sseResp.StatusCode)
	assert.Equal(t, "text/event-stream", sseResp.Header.Get("Content-Type"))

	reader := bufio.NewReader(sseResp.Body)
	readLine := func() string {
		line, readErr := reader.ReadString('\n')
		require.NoError(t, readErr)
		return strings.TrimRight(line, "\r\n")
	}

	// 1. Initial connected comment is flushed immediately.
	assert.Equal(t, ": connected", readLine())
	assert.Equal(t, "", readLine())

	// 2. Heartbeat ping arrives while idle.
	assert.Equal(t, ": ping", readLine())
	assert.Equal(t, "", readLine())

	// 3. Live job event arrives alongside heartbeats.
	jobID := srv.jobs.Start("test", "SSE Test Job", 1)
	defer srv.jobs.Finish(jobID, "done", false)

	foundJob := false
	for i := 0; i < 10; i++ {
		line := readLine()
		if strings.HasPrefix(line, "data: ") && strings.Contains(line, `"SSE Test Job"`) {
			foundJob = true
			break
		}
	}
	assert.True(t, foundJob, "expected live job JSON frame on SSE stream")

	// 4. Queue snapshot update arrives as a named "event: queue" SSE frame.
	_, err = srv.automation.CheckQueueSnapshot(ctx)
	require.NoError(t, err)

	foundQueueEvent := false
	for i := 0; i < 12; i++ {
		line := readLine()
		if line == "event: queue" {
			dataLine := readLine()
			if strings.HasPrefix(dataLine, "data: ") && strings.Contains(dataLine, `"watcher"`) {
				foundQueueEvent = true
				break
			}
		}
	}
	assert.True(t, foundQueueEvent, "expected named 'event: queue' snapshot frame on SSE stream")
}
