package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	argonMemory      = 64 * 1024
	argonIterations  = 3
	argonParallelism = 2
	argonSaltLen     = 16
	argonKeyLen      = 32

	// MaxPasswordBytes bounds newly created or rotated plaintext passwords.
	MaxPasswordBytes = 256
	// MaxVerifyPasswordBytes bounds password verification input while still permitting pre-existing longer
	// passwords (257..4096 bytes) to sign in and rotate down to MaxPasswordBytes.
	MaxVerifyPasswordBytes = 4096
)

// ErrPasswordTooLong is returned when a password exceeds MaxPasswordBytes.
var ErrPasswordTooLong = errors.New("password must not exceed 256 bytes")

// argonSem caps concurrent Argon2id derivations to bound peak memory usage (4 * 64 MiB = 256 MiB).
var argonSem = make(chan struct{}, 4)

// dummyArgon2Hash is a valid Argon2id hash with the production parameters (m=65536,t=3,p=2)
// used to equalize response latency when a login targets a non-existent username.
const dummyArgon2Hash = "$argon2id$v=19$m=65536,t=3,p=2$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"

// HashPassword hashes a plaintext password using Argon2id with a random salt.
func HashPassword(password string) (string, error) {
	if len(password) < 8 {
		return "", errors.New("password must be at least 8 characters long")
	}
	if len(password) > MaxPasswordBytes {
		return "", ErrPasswordTooLong
	}

	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}

	argonSem <- struct{}{}
	hash := argon2.IDKey([]byte(password), salt, argonIterations, argonMemory, argonParallelism, argonKeyLen)
	<-argonSem

	b64Salt := base64.RawStdEncoding.EncodeToString(salt)
	b64Hash := base64.RawStdEncoding.EncodeToString(hash)

	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonIterations, argonParallelism, b64Salt, b64Hash), nil
}

// VerifyPassword compares a plaintext password against a stored Argon2id hash.
func VerifyPassword(password, encodedHash string) (bool, error) {
	if len(password) > MaxVerifyPasswordBytes {
		return false, ErrPasswordTooLong
	}

	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("invalid argon2id hash format")
	}

	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return false, fmt.Errorf("parse argon2 version: %w", err)
	}

	var memory, iterations uint32
	var parallelism uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism); err != nil {
		return false, fmt.Errorf("parse argon2 params: %w", err)
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, fmt.Errorf("decode salt: %w", err)
	}

	expectedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, fmt.Errorf("decode hash: %w", err)
	}

	argonSem <- struct{}{}
	computed := argon2.IDKey([]byte(password), salt, iterations, memory, parallelism, uint32(len(expectedHash)))
	<-argonSem

	return subtle.ConstantTimeCompare(computed, expectedHash) == 1, nil
}

// VerifyDummyPassword performs a constant-cost Argon2id derivation to prevent timing-based username enumeration.
func VerifyDummyPassword(password string) {
	if len(password) > MaxPasswordBytes {
		password = password[:MaxPasswordBytes]
	}
	_, _ = VerifyPassword(password, dummyArgon2Hash)
}
