package auth_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/guttarr/guttarr/internal/auth"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHashAndVerifyPassword(t *testing.T) {
	hash, err := auth.HashPassword("super-secret-password-123")
	require.NoError(t, err)
	assert.Contains(t, hash, "$argon2id$")

	ok, err := auth.VerifyPassword("super-secret-password-123", hash)
	require.NoError(t, err)
	assert.True(t, ok)

	ok, err = auth.VerifyPassword("wrong-password", hash)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestHashPasswordUniqueSalts(t *testing.T) {
	h1, err := auth.HashPassword("same-password")
	require.NoError(t, err)
	h2, err := auth.HashPassword("same-password")
	require.NoError(t, err)
	assert.NotEqual(t, h1, h2)
}

func TestPasswordMaxLengthAndConcurrencySemaphore(t *testing.T) {
	oversizedNew := strings.Repeat("a", auth.MaxPasswordBytes+1)
	_, err := auth.HashPassword(oversizedNew)
	require.ErrorIs(t, err, auth.ErrPasswordTooLong)

	validHash, err := auth.HashPassword("valid-password-123")
	require.NoError(t, err)

	// Legacy passwords between 257 and MaxVerifyPasswordBytes can still be verified for upgrade recovery,
	// while inputs above MaxVerifyPasswordBytes are rejected.
	ok, err := auth.VerifyPassword(oversizedNew, validHash)
	require.NoError(t, err)
	assert.False(t, ok)

	oversizedVerify := strings.Repeat("a", auth.MaxVerifyPasswordBytes+1)
	ok, err = auth.VerifyPassword(oversizedVerify, validHash)
	require.ErrorIs(t, err, auth.ErrPasswordTooLong)
	assert.False(t, ok)

	// Run 10 concurrent verifications through the bounded semaphore cleanly.
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			matched, verifyErr := auth.VerifyPassword("valid-password-123", validHash)
			assert.NoError(t, verifyErr)
			assert.True(t, matched)
		}()
	}
	wg.Wait()
}
