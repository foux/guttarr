package metadata

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubBasicProvider struct {
	id string
}

func (s *stubBasicProvider) ID() string          { return s.id }
func (s *stubBasicProvider) DisplayName() string { return "Stub Basic" }
func (s *stubBasicProvider) AuthType() string    { return AuthTypeBasic }
func (s *stubBasicProvider) SearchSeries(_ context.Context, _ ProviderConfig, _ string) ([]SeriesSearchResult, error) {
	return []SeriesSearchResult{{Provider: s.id, ExternalID: "1", Title: "Test"}}, nil
}
func (s *stubBasicProvider) GetSeries(_ context.Context, _ ProviderConfig, externalID string) (*SeriesDetails, error) {
	return &SeriesDetails{Provider: s.id, ExternalID: externalID, Title: "Test"}, nil
}
func (s *stubBasicProvider) GetIssue(_ context.Context, _ ProviderConfig, externalID string) (*IssueMetadata, error) {
	return &IssueMetadata{ExternalID: externalID, Number: "1"}, nil
}
func (s *stubBasicProvider) TestConnection(_ context.Context, _ ProviderConfig) (*TestResult, error) {
	return &TestResult{OK: true, Message: "ok"}, nil
}

func openTestDB(t *testing.T) *Manager {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	m := NewManager(db, nil)
	m.SetRateLimiter(nil)
	return m
}

func TestProviderDefaultsAndAuthMetadata(t *testing.T) {
	m := openTestDB(t)
	ctx := context.Background()

	configs, err := m.ListConfigs(ctx)
	require.NoError(t, err)
	require.Len(t, configs, 4)

	byID := make(map[string]ProviderConfig, len(configs))
	for _, c := range configs {
		byID[c.ID] = c
	}

	bd := byID["bedetheque"]
	assert.True(t, bd.Enabled, "credential-free bedetheque should be enabled by default")
	assert.Equal(t, AuthTypeNone, bd.AuthType)
	assert.False(t, bd.RequiresAuth)

	md := byID["mangadex"]
	assert.True(t, md.Enabled, "credential-free mangadex should be enabled by default")
	assert.Equal(t, AuthTypeNone, md.AuthType)
	assert.False(t, md.RequiresAuth)

	cv := byID["comicvine"]
	assert.False(t, cv.Enabled, "credentialed comicvine should be disabled by default")
	assert.Equal(t, AuthTypeAPIKey, cv.AuthType)
	assert.True(t, cv.RequiresAuth)
	assert.False(t, cv.HasAPIKey)
	assert.Empty(t, cv.APIKey)

	mt := byID["metron"]
	assert.False(t, mt.Enabled, "credentialed metron should be disabled by default")
	assert.Equal(t, AuthTypeBasic, mt.AuthType)
	assert.True(t, mt.RequiresAuth)
	assert.False(t, mt.HasAPIKey)
	assert.Empty(t, mt.APIKey)
}

func TestProviderUpdateUsernameAndSecretStripping(t *testing.T) {
	m := openTestDB(t)
	ctx := context.Background()

	m.Register(&stubBasicProvider{id: "stubbasic"})
	_, err := m.db.ExecContext(ctx, `
		INSERT INTO metadata_providers (id, display_name, enabled, base_url, username, api_key, rate_limit_rpm, default_language_iso)
		VALUES ('stubbasic', 'Stub Basic', 0, 'https://example.test/api', '', '', 20, 'en')`)
	require.NoError(t, err)

	updated, err := m.UpdateConfig(ctx, "stubbasic", UpdateConfigInput{
		Enabled:      true,
		BaseURL:      "https://example.test/api/",
		Username:     "alice",
		APIKey:       "super-secret-pass",
		RateLimitRPM: 30,
	})
	require.NoError(t, err)
	assert.True(t, updated.Enabled)
	assert.Equal(t, "https://example.test/api", updated.BaseURL)
	assert.Equal(t, "alice", updated.Username)
	assert.True(t, updated.HasAPIKey)
	assert.Empty(t, updated.APIKey, "UpdateConfig must not return raw secret")
	assert.Equal(t, AuthTypeBasic, updated.AuthType)
	assert.True(t, updated.RequiresAuth)

	// Preserves existing username and secret when omitted on subsequent update.
	updated2, err := m.UpdateConfig(ctx, "stubbasic", UpdateConfigInput{
		Enabled:      false,
		RateLimitRPM: 25,
	})
	require.NoError(t, err)
	assert.False(t, updated2.Enabled)
	assert.Equal(t, "alice", updated2.Username)
	assert.True(t, updated2.HasAPIKey)
	assert.Equal(t, 25, updated2.RateLimitRPM)

	// Internal GetConfig still has decrypted secret and username.
	full, err := m.GetConfig(ctx, "stubbasic")
	require.NoError(t, err)
	assert.Equal(t, "alice", full.Username)
	assert.Equal(t, "super-secret-pass", full.APIKey)
}

func TestDisabledProviderBlockedOnSearchGetSeriesAndGetIssue(t *testing.T) {
	m := openTestDB(t)
	ctx := context.Background()

	m.Register(&stubBasicProvider{id: "stubbasic"})
	_, err := m.db.ExecContext(ctx, `
		INSERT INTO metadata_providers (id, display_name, enabled, base_url, username, api_key, rate_limit_rpm, default_language_iso)
		VALUES ('stubbasic', 'Stub Basic', 0, 'https://example.test/api', '', '', 20, 'en')`)
	require.NoError(t, err)

	_, err = m.Search(ctx, "batman", "stubbasic")
	assert.ErrorIs(t, err, ErrProviderDisabled)

	_, err = m.GetSeries(ctx, "stubbasic", "123")
	assert.ErrorIs(t, err, ErrProviderDisabled)

	_, err = m.GetIssue(ctx, "stubbasic", "456")
	assert.ErrorIs(t, err, ErrProviderDisabled)

	// Enabling allows all operations.
	_, err = m.UpdateConfig(ctx, "stubbasic", UpdateConfigInput{Enabled: true})
	require.NoError(t, err)

	res, err := m.Search(ctx, "batman", "stubbasic")
	require.NoError(t, err)
	assert.Len(t, res, 1)

	ser, err := m.GetSeries(ctx, "stubbasic", "123")
	require.NoError(t, err)
	assert.Equal(t, "123", ser.ExternalID)

	iss, err := m.GetIssue(ctx, "stubbasic", "456")
	require.NoError(t, err)
	assert.Equal(t, "456", iss.ExternalID)
}
