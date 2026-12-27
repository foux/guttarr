package auth_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/foux/guttarr/internal/auth"
	"github.com/foux/guttarr/internal/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestService(t *testing.T) *auth.Service {
	t.Helper()
	db, err := database.Open(context.Background(), filepath.Join(t.TempDir(), "auth.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return auth.NewService(db)
}

func TestSetupAdminAndLocalLogin(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)

	needsSetup, err := svc.NeedsSetup(ctx)
	require.NoError(t, err)
	assert.True(t, needsSetup)

	user, err := svc.SetupAdmin(ctx, "foux", "correct-horse-battery")
	require.NoError(t, err)
	assert.Equal(t, "foux", user.Username)
	assert.Equal(t, "admin", user.Role)

	needsSetup, err = svc.NeedsSetup(ctx)
	require.NoError(t, err)
	assert.False(t, needsSetup)

	// Second setup call must fail.
	_, err = svc.SetupAdmin(ctx, "attacker", "password123")
	require.ErrorIs(t, err, auth.ErrAlreadyInitialized)

	// Invalid password fails.
	_, _, err = svc.LoginLocal(ctx, "foux", "wrong", "Mozilla/5.0", "127.0.0.1", false)
	require.ErrorIs(t, err, auth.ErrInvalidCredentials)

	// Valid login creates a session.
	loggedUser, token, err := svc.LoginLocal(ctx, "foux", "correct-horse-battery", "Mozilla/5.0", "127.0.0.1", true)
	require.NoError(t, err)
	assert.Equal(t, user.ID, loggedUser.ID)
	assert.NotEmpty(t, token)

	// Session authenticates cleanly.
	authUser, sess, err := svc.AuthenticateSession(ctx, token)
	require.NoError(t, err)
	assert.Equal(t, user.ID, authUser.ID)
	assert.Equal(t, "local", sess.AuthMethod)

	// List & revoke sessions.
	sessions, err := svc.ListSessions(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, sessions, 1)

	err = svc.RevokeSession(ctx, user.ID, sessions[0].ID)
	require.NoError(t, err)

	_, _, err = svc.AuthenticateSession(ctx, token)
	require.ErrorIs(t, err, auth.ErrUnauthorized)
}

func TestAPIKeysLifecycle(t *testing.T) {
	ctx := context.Background()
	svc := newTestService(t)

	user, err := svc.SetupAdmin(ctx, "foux", "secret-pass-123")
	require.NoError(t, err)

	keyMeta, rawKey, err := svc.CreateAPIKey(ctx, user.ID, "Prowlarr")
	require.NoError(t, err)
	assert.Equal(t, "Prowlarr", keyMeta.Name)
	assert.True(t, len(rawKey) > 20)
	assert.Contains(t, rawKey, "gtr_live_")

	// Authenticate with API key.
	authUser, err := svc.AuthenticateAPIKey(ctx, rawKey)
	require.NoError(t, err)
	assert.Equal(t, user.ID, authUser.ID)

	// Invalid API key rejected.
	_, err = svc.AuthenticateAPIKey(ctx, "gtr_live_invalid")
	require.ErrorIs(t, err, auth.ErrUnauthorized)

	// List & delete API key.
	keys, err := svc.ListAPIKeys(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, keys, 1)

	err = svc.DeleteAPIKey(ctx, user.ID, keyMeta.ID)
	require.NoError(t, err)

	_, err = svc.AuthenticateAPIKey(ctx, rawKey)
	require.ErrorIs(t, err, auth.ErrUnauthorized)
}
