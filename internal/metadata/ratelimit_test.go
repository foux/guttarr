package metadata_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/guttarr/guttarr/internal/metadata"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRateLimiterPacingAndCancellation(t *testing.T) {
	// maxBurst=1, 1200 RPM => 1 req / 50ms.
	rl := metadata.NewRateLimiter(1)

	start := time.Now()
	require.NoError(t, rl.Wait(context.Background(), "comicvine", 1200))
	require.NoError(t, rl.Wait(context.Background(), "comicvine", 1200))
	elapsed := time.Since(start)
	assert.GreaterOrEqual(t, elapsed, 40*time.Millisecond, "second request should be paced")

	// Independent provider should not be blocked by comicvine.
	p2Start := time.Now()
	require.NoError(t, rl.Wait(context.Background(), "bedetheque", 1200))
	assert.Less(t, time.Since(p2Start), 30*time.Millisecond)

	// Cancelled context aborts waiting immediately.
	rl.SetCooldown("comicvine", 5*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	err := rl.Wait(ctx, "comicvine", 1200)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestComicVineReturnsTypedRateLimitError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "45")
		w.WriteHeader(420)
	}))
	defer srv.Close()

	p := metadata.NewComicVineProvider(srv.Client())
	_, err := p.GetIssue(context.Background(), metadata.ProviderConfig{
		ID:      "comicvine",
		Enabled: true,
		BaseURL: srv.URL,
		APIKey:  "test-key",
	}, "12345")
	require.Error(t, err)
	assert.True(t, errors.Is(err, metadata.ErrRateLimited))

	var rle *metadata.RateLimitError
	require.True(t, errors.As(err, &rle))
	assert.Equal(t, 420, rle.StatusCode)
	assert.Equal(t, 45*time.Second, rle.RetryAfter)
}

func TestBedethequeReturnsTypedRateLimitError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	p := metadata.NewBedethequeProvider(srv.Client())
	_, err := p.GetIssue(context.Background(), metadata.ProviderConfig{
		ID:      "bedetheque",
		Enabled: true,
		BaseURL: srv.URL,
	}, "99999")
	require.Error(t, err)
	assert.True(t, errors.Is(err, metadata.ErrRateLimited))
}

func TestParseRetryAfterCap(t *testing.T) {
	assert.Equal(t, 45*time.Second, metadata.ParseRetryAfter("45", 30*time.Second))
	assert.Equal(t, 45*time.Second, metadata.ParseRetryAfter(" 45 ", 30*time.Second))
	assert.Equal(t, metadata.MaxRetryAfter, metadata.ParseRetryAfter("86400", 30*time.Second))

	farFuture := time.Now().UTC().Add(48 * time.Hour).Format(http.TimeFormat)
	assert.Equal(t, metadata.MaxRetryAfter, metadata.ParseRetryAfter(farFuture, 30*time.Second))

	pastDate := time.Now().UTC().Add(-10 * time.Minute).Format(http.TimeFormat)
	assert.Equal(t, 30*time.Second, metadata.ParseRetryAfter(pastDate, 30*time.Second))
	assert.Equal(t, 30*time.Second, metadata.ParseRetryAfter("", 30*time.Second))
	assert.Equal(t, metadata.MaxRetryAfter, metadata.ParseRetryAfter("invalid", 2*time.Hour))
}
