package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Prefix identifies AES-256-GCM v1 ciphertexts stored in SQLite.
const Prefix = "enc:v1:"

const (
	keySize        = 32
	maxKeyFileSize = 4096
)

var (
	// ErrInvalidKey indicates a configured encryption key could not be parsed or is not 32 bytes.
	ErrInvalidKey = errors.New("invalid secret key")
	// ErrDecryptFailed indicates a ciphertext could not be authenticated or decrypted with available keys.
	ErrDecryptFailed = errors.New("failed to decrypt secret")
)

// Box performs authenticated AES-256-GCM encryption and decryption of secrets at rest.
// Optional fallback AEADs support zero-downtime key rotation.
type Box struct {
	primary   cipher.AEAD
	fallbacks []cipher.AEAD
}

// ParseKey decodes a 32-byte key supplied as 64-char hex or base64 (standard, raw, or URL-safe).
// The raw key value is never included in returned errors.
func ParseKey(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: key is empty", ErrInvalidKey)
	}
	if len(trimmed) == keySize*2 {
		if key, err := hex.DecodeString(trimmed); err == nil && len(key) == keySize {
			return key, nil
		}
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if key, err := enc.DecodeString(trimmed); err == nil && len(key) == keySize {
			return key, nil
		}
	}
	return nil, fmt.Errorf("%w: expected 32-byte key encoded as hex or base64", ErrInvalidKey)
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != keySize {
		return nil, fmt.Errorf("%w: key must be %d bytes", ErrInvalidKey, keySize)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm cipher: %w", err)
	}
	return aead, nil
}

// New builds a Box with primaryKey and optional fallback keys for decryption during rotation.
func New(primaryKey []byte, fallbackKeys ...[]byte) (*Box, error) {
	primary, err := newAEAD(primaryKey)
	if err != nil {
		return nil, err
	}
	fallbacks := make([]cipher.AEAD, 0, len(fallbackKeys))
	for _, fk := range fallbackKeys {
		if len(fk) == 0 {
			continue
		}
		aead, err := newAEAD(fk)
		if err != nil {
			return nil, err
		}
		fallbacks = append(fallbacks, aead)
	}
	return &Box{primary: primary, fallbacks: fallbacks}, nil
}

// LoadOrCreate initializes a Box from explicit configuration or bootstraps ${dataDir}/master.key (0600).
// Priority: envKey (GUTTARR_SECRET_KEY) -> envKeyFile (GUTTARR_SECRET_KEY_FILE) -> ${dataDir}/master.key.
func LoadOrCreate(dataDir, envKey, envKeyFile, envPrevKey string) (*Box, error) {
	var primaryKey []byte
	var err error

	switch {
	case strings.TrimSpace(envKey) != "":
		primaryKey, err = ParseKey(envKey)
		if err != nil {
			return nil, fmt.Errorf("GUTTARR_SECRET_KEY: %w", err)
		}
	case strings.TrimSpace(envKeyFile) != "":
		primaryKey, err = readKeyFile(strings.TrimSpace(envKeyFile))
		if err != nil {
			return nil, fmt.Errorf("GUTTARR_SECRET_KEY_FILE: %w", err)
		}
	default:
		primaryKey, err = loadOrBootstrapMasterKey(dataDir)
		if err != nil {
			return nil, err
		}
	}

	var fallbacks [][]byte
	if strings.TrimSpace(envPrevKey) != "" {
		prevKey, prevErr := ParseKey(envPrevKey)
		if prevErr != nil {
			return nil, fmt.Errorf("GUTTARR_SECRET_KEY_PREVIOUS: %w", prevErr)
		}
		fallbacks = append(fallbacks, prevKey)
	}

	return New(primaryKey, fallbacks...)
}

func readKeyFile(path string) ([]byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat key file: %w", err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: key file must be a regular file", ErrInvalidKey)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open key file: %w", err)
	}
	defer func() { _ = f.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, maxKeyFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("read key file: %w", err)
	}
	if len(raw) > maxKeyFileSize {
		return nil, fmt.Errorf("%w: key file exceeds maximum size", ErrInvalidKey)
	}
	return ParseKey(string(raw))
}

func ensureSecureKeyPermissions(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("stat key file: %w", err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%w: key file must be a regular file", ErrInvalidKey)
	}
	if st.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("%w: master key permissions must not be accessible to group or others", ErrInvalidKey)
	}
	return nil
}

func loadOrBootstrapMasterKey(dataDir string) ([]byte, error) {
	if strings.TrimSpace(dataDir) == "" {
		dataDir = "./data"
	}
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return nil, fmt.Errorf("create data directory for master key: %w", err)
	}
	keyPath := filepath.Join(dataDir, "master.key")

	if _, err := os.Stat(keyPath); err == nil {
		if permErr := ensureSecureKeyPermissions(keyPath); permErr != nil {
			return nil, fmt.Errorf("master.key: %w", permErr)
		}
		key, readErr := readKeyFile(keyPath)
		if readErr != nil {
			return nil, fmt.Errorf("master.key: %w", readErr)
		}
		return key, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("stat master.key: %w", err)
	}

	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generate master key: %w", err)
	}
	encoded := base64.StdEncoding.EncodeToString(key) + "\n"

	f, err := os.OpenFile(keyPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		if permErr := ensureSecureKeyPermissions(keyPath); permErr != nil {
			return nil, fmt.Errorf("master.key: %w", permErr)
		}
		existing, readErr := readKeyFile(keyPath)
		if readErr != nil {
			return nil, fmt.Errorf("master.key: %w", readErr)
		}
		return existing, nil
	}
	if err != nil {
		return nil, fmt.Errorf("create master.key: %w", err)
	}
	if _, err := f.WriteString(encoded); err != nil {
		_ = f.Close()
		_ = os.Remove(keyPath)
		return nil, fmt.Errorf("write master.key: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("sync master.key: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("close master.key: %w", err)
	}
	if permErr := ensureSecureKeyPermissions(keyPath); permErr != nil {
		return nil, fmt.Errorf("master.key: %w", permErr)
	}
	return key, nil
}

// Encrypt encrypts plaintext under the primary AES-256-GCM key.
// Empty strings pass through unchanged so empty secret columns remain empty.
// Nil Box is a no-op for tests/callers without encryption configured.
func (b *Box) Encrypt(plaintext string) (string, error) {
	if b == nil || plaintext == "" {
		return plaintext, nil
	}
	nonce := make([]byte, b.primary.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	sealed := b.primary.Seal(nonce, nonce, []byte(plaintext), nil)
	return Prefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// LooksLikeCiphertext reports whether stored matches the structural shape of an enc:v1:
// AES-256-GCM ciphertext (prefix, valid base64, and minimum nonce + tag length).
func (b *Box) LooksLikeCiphertext(stored string) bool {
	if b == nil || !strings.HasPrefix(stored, Prefix) {
		return false
	}
	blob, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, Prefix))
	if err != nil {
		return false
	}
	return len(blob) >= b.primary.NonceSize()+b.primary.Overhead()
}

// DecryptStrict requires stored to be a valid authenticated enc:v1: ciphertext decryptable
// by the primary or fallback keys. Plaintext and corrupted values fail closed with ErrDecryptFailed.
func (b *Box) DecryptStrict(stored string) (string, error) {
	if b == nil || stored == "" {
		return stored, nil
	}
	if !strings.HasPrefix(stored, Prefix) {
		return "", fmt.Errorf("%w: missing ciphertext prefix", ErrDecryptFailed)
	}
	blob, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, Prefix))
	if err != nil {
		return "", fmt.Errorf("%w: invalid base64 payload", ErrDecryptFailed)
	}
	if plain, ok := openWith(b.primary, blob); ok {
		return plain, nil
	}
	for _, fb := range b.fallbacks {
		if plain, ok := openWith(fb, blob); ok {
			return plain, nil
		}
	}
	return "", ErrDecryptFailed
}

// Decrypt decrypts an enc:v1: ciphertext using the primary or fallback keys.
// Empty strings and legacy plaintext values without the enc:v1: prefix pass through unchanged.
// Nil Box is a no-op.
func (b *Box) Decrypt(stored string) (string, error) {
	if b == nil || stored == "" || !strings.HasPrefix(stored, Prefix) {
		return stored, nil
	}
	return b.DecryptStrict(stored)
}

// NeedsReencrypt reports whether stored should be encrypted under the primary key:
// true for legacy plaintext or ciphertexts encrypted only under a fallback key.
func (b *Box) NeedsReencrypt(stored string) bool {
	if b == nil || stored == "" {
		return false
	}
	if !strings.HasPrefix(stored, Prefix) {
		return true
	}
	blob, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(stored, Prefix))
	if err != nil {
		return false
	}
	if _, ok := openWith(b.primary, blob); ok {
		return false
	}
	for _, fb := range b.fallbacks {
		if _, ok := openWith(fb, blob); ok {
			return true
		}
	}
	return false
}

func openWith(aead cipher.AEAD, blob []byte) (string, bool) {
	ns := aead.NonceSize()
	if len(blob) < ns+aead.Overhead() {
		return "", false
	}
	nonce := blob[:ns]
	ct := blob[ns:]
	plain, err := aead.Open(nil, nonce, ct, nil)
	if err != nil {
		return "", false
	}
	return string(plain), true
}
