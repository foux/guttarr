package secretbox_test

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guttarr/guttarr/internal/secretbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func randomKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	_, err := rand.Read(k)
	require.NoError(t, err)
	return k
}

func TestParseKeyFormatsAndErrorRedaction(t *testing.T) {
	key := randomKey(t)

	got, err := secretbox.ParseKey(hex.EncodeToString(key))
	require.NoError(t, err)
	assert.Equal(t, key, got)

	got, err = secretbox.ParseKey("  " + base64.StdEncoding.EncodeToString(key) + "\n")
	require.NoError(t, err)
	assert.Equal(t, key, got)

	got, err = secretbox.ParseKey(base64.RawURLEncoding.EncodeToString(key))
	require.NoError(t, err)
	assert.Equal(t, key, got)

	secretBad := "super-secret-bad-key-material"
	_, err = secretbox.ParseKey(secretBad)
	require.ErrorIs(t, err, secretbox.ErrInvalidKey)
	assert.NotContains(t, err.Error(), secretBad)

	_, err = secretbox.ParseKey("")
	require.ErrorIs(t, err, secretbox.ErrInvalidKey)
}

func TestEncryptDecryptAndTamperDetection(t *testing.T) {
	k1 := randomKey(t)
	k2 := randomKey(t)
	box1, err := secretbox.New(k1)
	require.NoError(t, err)
	box2, err := secretbox.New(k2)
	require.NoError(t, err)

	// Empty string and legacy plaintext pass through.
	encEmpty, err := box1.Encrypt("")
	require.NoError(t, err)
	assert.Equal(t, "", encEmpty)
	decPlain, err := box1.Decrypt("legacy-plaintext")
	require.NoError(t, err)
	assert.Equal(t, "legacy-plaintext", decPlain)
	assert.True(t, box1.NeedsReencrypt("legacy-plaintext"))
	assert.False(t, box1.NeedsReencrypt(""))

	// Roundtrip produces enc:v1: ciphertext with distinct nonces.
	ct1, err := box1.Encrypt("my-api-secret")
	require.NoError(t, err)
	ct2, err := box1.Encrypt("my-api-secret")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(ct1, secretbox.Prefix))
	assert.NotEqual(t, ct1, ct2)
	assert.False(t, box1.NeedsReencrypt(ct1))

	plain, err := box1.Decrypt(ct1)
	require.NoError(t, err)
	assert.Equal(t, "my-api-secret", plain)

	// Wrong key fails.
	_, err = box2.Decrypt(ct1)
	require.ErrorIs(t, err, secretbox.ErrDecryptFailed)

	// Tampered ciphertext fails.
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ct1, secretbox.Prefix))
	require.NoError(t, err)
	raw[len(raw)-1] ^= 0xff
	tampered := secretbox.Prefix + base64.StdEncoding.EncodeToString(raw)
	_, err = box1.Decrypt(tampered)
	require.ErrorIs(t, err, secretbox.ErrDecryptFailed)

	// Rotation box decrypts old ciphertext and flags it for re-encryption.
	rotated, err := secretbox.New(k2, k1)
	require.NoError(t, err)
	assert.True(t, rotated.NeedsReencrypt(ct1))
	plain, err = rotated.Decrypt(ct1)
	require.NoError(t, err)
	assert.Equal(t, "my-api-secret", plain)
	newCT, err := rotated.Encrypt(plain)
	require.NoError(t, err)
	assert.False(t, rotated.NeedsReencrypt(newCT))
	assert.False(t, box2.NeedsReencrypt(newCT))
}

func TestLoadOrCreateMasterKeyAndKeyFile(t *testing.T) {
	dir := t.TempDir()

	// Bootstrap creates master.key with 0600 permissions.
	box1, err := secretbox.LoadOrCreate(dir, "", "", "")
	require.NoError(t, err)
	keyPath := filepath.Join(dir, "master.key")
	st, err := os.Stat(keyPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())

	ct, err := box1.Encrypt("persisted-secret")
	require.NoError(t, err)

	// Reloading from existing master.key decrypts cleanly.
	box2, err := secretbox.LoadOrCreate(dir, "", "", "")
	require.NoError(t, err)
	plain, err := box2.Decrypt(ct)
	require.NoError(t, err)
	assert.Equal(t, "persisted-secret", plain)

	// GUTTARR_SECRET_KEY_FILE takes precedence over master.key.
	extKey := randomKey(t)
	extPath := filepath.Join(dir, "ext.key")
	require.NoError(t, os.WriteFile(extPath, []byte(hex.EncodeToString(extKey)+"\n"), 0o600))
	boxFile, err := secretbox.LoadOrCreate(dir, "", extPath, "")
	require.NoError(t, err)
	_, err = boxFile.Decrypt(ct)
	require.ErrorIs(t, err, secretbox.ErrDecryptFailed)

	// Rotation via envPrevKey decrypts old master.key ciphertext.
	rawMaster, err := os.ReadFile(keyPath)
	require.NoError(t, err)
	boxRot, err := secretbox.LoadOrCreate(dir, hex.EncodeToString(extKey), "", string(rawMaster))
	require.NoError(t, err)
	assert.True(t, boxRot.NeedsReencrypt(ct))
	plain, err = boxRot.Decrypt(ct)
	require.NoError(t, err)
	assert.Equal(t, "persisted-secret", plain)
}

func TestNilBoxIsNoOp(t *testing.T) {
	var b *secretbox.Box
	out, err := b.Encrypt("hello")
	require.NoError(t, err)
	assert.Equal(t, "hello", out)
	out, err = b.Decrypt("enc:v1:abc")
	require.NoError(t, err)
	assert.Equal(t, "enc:v1:abc", out)
	assert.False(t, b.NeedsReencrypt("hello"))
}

func TestStrictDecryptAndPermissionsTightening(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "master.key")
	key := randomKey(t)
	require.NoError(t, os.WriteFile(keyPath, []byte(base64.StdEncoding.EncodeToString(key)+"\n"), 0o644))

	// Existing 0644 master.key is tightened to 0600 on load.
	box, err := secretbox.LoadOrCreate(dir, "", "", "")
	require.NoError(t, err)
	st, err := os.Stat(keyPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())

	// Read-only 0400 master.key is accepted without error.
	require.NoError(t, os.Chmod(keyPath, 0o400))
	_, err = secretbox.LoadOrCreate(dir, "", "", "")
	require.NoError(t, err)
	_ = os.Chmod(keyPath, 0o600)

	// LooksLikeCiphertext & DecryptStrict distinguish legacy prefix strings from real ciphertexts.
	assert.False(t, box.LooksLikeCiphertext("enc:v1:legacy-password"))
	_, err = box.DecryptStrict("enc:v1:legacy-password")
	require.ErrorIs(t, err, secretbox.ErrDecryptFailed)
	_, err = box.DecryptStrict("plain-value")
	require.ErrorIs(t, err, secretbox.ErrDecryptFailed)

	ct, err := box.Encrypt("real-secret")
	require.NoError(t, err)
	assert.True(t, box.LooksLikeCiphertext(ct))
	got, err := box.DecryptStrict(ct)
	require.NoError(t, err)
	assert.Equal(t, "real-secret", got)
}
