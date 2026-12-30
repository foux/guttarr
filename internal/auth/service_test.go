package auth_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/guttarr/guttarr/internal/auth"
	"github.com/guttarr/guttarr/internal/database"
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

func TestChangePasswordRevokesOtherSessionsAndDefaults(t *testing.T) {
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "pwd.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	svc := auth.NewService(db)

	// Fresh DB must default OIDC auto_register to false.
	oidcCfg, err := svc.GetOIDCConfig(ctx)
	require.NoError(t, err)
	assert.False(t, oidcCfg.AutoRegister, "fresh installations must default OIDC auto_register to false")

	user, err := svc.SetupAdmin(ctx, "foux", "old-password-123")
	require.NoError(t, err)
	assert.True(t, user.HasPassword)

	_, tokKeep, err := svc.LoginLocal(ctx, "foux", "old-password-123", "Browser-1", "127.0.0.1", true)
	require.NoError(t, err)
	_, sessKeep, err := svc.AuthenticateSession(ctx, tokKeep)
	require.NoError(t, err)

	_, tokOther, err := svc.LoginLocal(ctx, "foux", "old-password-123", "Browser-2", "127.0.0.2", true)
	require.NoError(t, err)

	// Wrong current password must fail.
	err = svc.ChangePassword(ctx, user.ID, "wrong-old", "new-password-456", sessKeep.ID)
	require.ErrorIs(t, err, auth.ErrInvalidCredentials)

	// Valid change updates password and revokes other sessions while keeping sessKeep.
	err = svc.ChangePassword(ctx, user.ID, "old-password-123", "new-password-456", sessKeep.ID)
	require.NoError(t, err)

	_, _, err = svc.AuthenticateSession(ctx, tokKeep)
	require.NoError(t, err, "current session must remain active")

	_, _, err = svc.AuthenticateSession(ctx, tokOther)
	require.ErrorIs(t, err, auth.ErrUnauthorized, "secondary sessions must be revoked on password rotation")

	// Old password no longer works; new password succeeds.
	_, _, err = svc.LoginLocal(ctx, "foux", "old-password-123", "Browser-1", "127.0.0.1", false)
	require.ErrorIs(t, err, auth.ErrInvalidCredentials)
	_, _, err = svc.LoginLocal(ctx, "foux", "new-password-456", "Browser-1", "127.0.0.1", false)
	require.NoError(t, err)

	// Insert an expired session row and ensure PurgeExpiredSessions removes it.
	_, err = db.ExecContext(ctx, `
		INSERT INTO sessions (id, token_hash, user_id, auth_method, user_agent, ip_address, expires_at, created_at)
		VALUES ('expired-sess', 'expired-hash', ?, 'local', 'OldUA', '127.0.0.9', '2020-01-01T00:00:00Z', '2019-12-31T00:00:00Z')`,
		user.ID,
	)
	require.NoError(t, err)
	require.NoError(t, svc.PurgeExpiredSessions(ctx))

	var expiredCount int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sessions WHERE id = 'expired-sess'").Scan(&expiredCount))
	assert.Equal(t, 0, expiredCount)
}
