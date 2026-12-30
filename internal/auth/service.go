package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/guttarr/guttarr/internal/secretbox"
	"github.com/google/uuid"
)

var (
	ErrAlreadyInitialized   = errors.New("admin account already initialized")
	ErrInvalidCredentials   = errors.New("invalid username or password")
	ErrUnauthorized         = errors.New("unauthorized")
	ErrNotFound             = errors.New("not found")
	ErrInvalidOIDCNonce     = errors.New("invalid OIDC nonce")
	ErrOIDCGroupDenied      = errors.New("OIDC user is not a member of the required group")
	ErrOIDCAlreadyLinked    = errors.New("OIDC identity is already linked to another account")
	ErrCannotUnlinkOnlyAuth = errors.New("cannot unlink OIDC without a local password set")
)

const (
	SessionCookieName    = "guttarr_session"
	shortSessionDuration = 24 * time.Hour
	longSessionDuration  = 30 * 24 * time.Hour
)

// User represents a Guttarr administrator account (single-role *Arr model).
type User struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	Email       string    `json:"email"`
	Role        string    `json:"role"`
	HasPassword bool      `json:"has_password"`
	OIDCIssuer  string    `json:"oidc_issuer,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

// Session represents an authenticated user session.
type Session struct {
	ID         string    `json:"id"`
	UserID     string    `json:"user_id"`
	AuthMethod string    `json:"auth_method"`
	UserAgent  string    `json:"user_agent"`
	IPAddress  string    `json:"ip_address"`
	ExpiresAt  time.Time `json:"expires_at"`
	CreatedAt  time.Time `json:"created_at"`
}

// APIKey represents an API key metadata record (raw secret is never stored).
type APIKey struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	KeyPrefix  string     `json:"key_prefix"`
	UserID     string     `json:"user_id"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
}

// Service manages local authentication, OIDC, sessions, and API keys.
type Service struct {
	db      *sql.DB
	secrets *secretbox.Box
}

// NewService creates a new authentication service backed by SQLite.
func NewService(db *sql.DB) *Service {
	return &Service{db: db}
}

// SetSecretBox configures AES-256-GCM encryption at rest for OIDC client secrets.
func (s *Service) SetSecretBox(box *secretbox.Box) {
	s.secrets = box
}

// NeedsSetup returns true when no user accounts exist yet.
func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		return false, fmt.Errorf("count users: %w", err)
	}
	return count == 0, nil
}

// SetupAdmin creates the initial administrator account if no users exist yet.
func (s *Service) SetupAdmin(ctx context.Context, username, password string) (*User, error) {
	username = strings.TrimSpace(username)
	if username == "" {
		return nil, errors.New("username is required")
	}

	needsSetup, err := s.NeedsSetup(ctx)
	if err != nil {
		return nil, err
	}
	if !needsSetup {
		return nil, ErrAlreadyInitialized
	}

	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}

	user := &User{
		ID:          uuid.NewString(),
		Username:    username,
		DisplayName: username,
		Role:        "admin",
		HasPassword: true,
		CreatedAt:   time.Now().UTC(),
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO users (id, username, display_name, password_hash, role, created_at, updated_at)
		VALUES (?, ?, ?, ?, 'admin', ?, ?)`,
		user.ID, user.Username, user.DisplayName, hash, user.CreatedAt, user.CreatedAt,
	)
	if err != nil {
		return nil, fmt.Errorf("insert admin user: %w", err)
	}

	return user, nil
}

// LoginLocal validates local credentials in constant time and creates a new session.
func (s *Service) LoginLocal(ctx context.Context, username, password, userAgent, ip string, rememberMe bool) (*User, string, error) {
	if len(password) > MaxVerifyPasswordBytes {
		return nil, "", ErrInvalidCredentials
	}

	var user User
	var passwordHash string

	err := s.db.QueryRowContext(ctx, `
		SELECT id, username, display_name, email, password_hash, oidc_issuer, created_at
		FROM users WHERE username = ?`, strings.TrimSpace(username),
	).Scan(&user.ID, &user.Username, &user.DisplayName, &user.Email, &passwordHash, &user.OIDCIssuer, &user.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) || passwordHash == "" {
		VerifyDummyPassword(password)
		return nil, "", ErrInvalidCredentials
	}
	if err != nil {
		return nil, "", fmt.Errorf("query user: %w", err)
	}

	ok, err := VerifyPassword(password, passwordHash)
	if err != nil || !ok {
		return nil, "", ErrInvalidCredentials
	}

	user.Role = "admin"
	user.HasPassword = true

	_ = s.PurgeExpiredSessions(ctx)

	duration := shortSessionDuration
	if rememberMe {
		duration = longSessionDuration
	}

	token, err := s.createLocalSessionMatchingHash(ctx, user.ID, passwordHash, userAgent, ip, duration)
	if err != nil {
		return nil, "", err
	}

	return &user, token, nil
}

// ChangePassword sets or rotates a user's local password and atomically revokes all sessions other than keepSessionID.
func (s *Service) ChangePassword(ctx context.Context, userID, currentPassword, newPassword, keepSessionID string) error {
	var existingHash string
	err := s.db.QueryRowContext(ctx, "SELECT password_hash FROM users WHERE id = ?", userID).Scan(&existingHash)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("lookup user password: %w", err)
	}

	if existingHash != "" {
		ok, verifyErr := VerifyPassword(currentPassword, existingHash)
		if verifyErr != nil || !ok {
			return ErrInvalidCredentials
		}
	}

	newHash, err := HashPassword(newPassword)
	if err != nil {
		return err
	}

	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin password update tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	res, err := tx.ExecContext(ctx,
		"UPDATE users SET password_hash = ?, role = 'admin', updated_at = ? WHERE id = ?",
		newHash, now, userID,
	)
	if err != nil {
		return fmt.Errorf("update password: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}

	if keepSessionID != "" {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ? AND id != ?", userID, keepSessionID); err != nil {
			return fmt.Errorf("revoke secondary sessions: %w", err)
		}
	} else {
		if _, err := tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id = ?", userID); err != nil {
			return fmt.Errorf("revoke sessions: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit password update: %w", err)
	}
	return nil
}

// PurgeExpiredSessions deletes expired session rows from SQLite.
func (s *Service) PurgeExpiredSessions(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE expires_at <= ?", time.Now().UTC())
	return err
}

func (s *Service) createLocalSessionMatchingHash(ctx context.Context, userID, verifiedHash, userAgent, ip string, duration time.Duration) (string, error) {
	rawToken, err := randomHex(32)
	if err != nil {
		return "", err
	}

	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO sessions (id, token_hash, user_id, auth_method, user_agent, ip_address, expires_at, created_at)
		SELECT ?, ?, id, 'local', ?, ?, ?, ?
		FROM users
		WHERE id = ? AND password_hash = ?`,
		uuid.NewString(), sha256Hex(rawToken), userAgent, ip, now.Add(duration), now, userID, verifiedHash,
	)
	if err != nil {
		return "", fmt.Errorf("insert session: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrInvalidCredentials
	}
	return rawToken, nil
}

func (s *Service) createSession(ctx context.Context, userID, method, userAgent, ip string, duration time.Duration) (string, error) {
	rawToken, err := randomHex(32)
	if err != nil {
		return "", err
	}

	now := time.Now().UTC()
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO sessions (id, token_hash, user_id, auth_method, user_agent, ip_address, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		uuid.NewString(), sha256Hex(rawToken), userID, method, userAgent, ip, now.Add(duration), now,
	)
	if err != nil {
		return "", fmt.Errorf("insert session: %w", err)
	}

	return rawToken, nil
}

// AuthenticateSession validates a raw session token and returns the user and session.
func (s *Service) AuthenticateSession(ctx context.Context, rawToken string) (*User, *Session, error) {
	if rawToken == "" {
		return nil, nil, ErrUnauthorized
	}

	var user User
	var sess Session
	var passwordHash string
	err := s.db.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.display_name, u.email, u.password_hash, u.oidc_issuer, u.created_at,
		       s.id, s.user_id, s.auth_method, s.user_agent, s.ip_address, s.expires_at, s.created_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = ? AND s.expires_at > ?`,
		sha256Hex(rawToken), time.Now().UTC(),
	).Scan(
		&user.ID, &user.Username, &user.DisplayName, &user.Email, &passwordHash, &user.OIDCIssuer, &user.CreatedAt,
		&sess.ID, &sess.UserID, &sess.AuthMethod, &sess.UserAgent, &sess.IPAddress, &sess.ExpiresAt, &sess.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrUnauthorized
	}
	if err != nil {
		return nil, nil, fmt.Errorf("authenticate session: %w", err)
	}

	user.Role = "admin"
	user.HasPassword = passwordHash != ""
	return &user, &sess, nil
}

// Logout deletes the session associated with the raw token.
func (s *Service) Logout(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE token_hash = ?", sha256Hex(rawToken))
	return err
}

// ListSessions returns active sessions for a user (and purges expired rows).
func (s *Service) ListSessions(ctx context.Context, userID string) ([]Session, error) {
	_ = s.PurgeExpiredSessions(ctx)

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, auth_method, user_agent, ip_address, expires_at, created_at
		FROM sessions
		WHERE user_id = ? AND expires_at > ?
		ORDER BY created_at DESC`, userID, time.Now().UTC(),
	)
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	sessions := make([]Session, 0)
	for rows.Next() {
		var sess Session
		if err := rows.Scan(&sess.ID, &sess.UserID, &sess.AuthMethod, &sess.UserAgent, &sess.IPAddress, &sess.ExpiresAt, &sess.CreatedAt); err != nil {
			return nil, err
		}
		sessions = append(sessions, sess)
	}
	return sessions, rows.Err()
}

// RevokeSession deletes a specific session owned by userID.
func (s *Service) RevokeSession(ctx context.Context, userID, sessionID string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id = ? AND user_id = ?", sessionID, userID)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// CreateAPIKey generates a new API key and stores its SHA-256 hash.
func (s *Service) CreateAPIKey(ctx context.Context, userID, name string) (*APIKey, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Default API Key"
	}

	secretPart, err := randomHex(20)
	if err != nil {
		return nil, "", err
	}
	rawKey := "gtr_live_" + secretPart
	now := time.Now().UTC()

	key := &APIKey{
		ID:        uuid.NewString(),
		Name:      name,
		KeyPrefix: rawKey[:14] + "…",
		UserID:    userID,
		CreatedAt: now,
	}

	_, err = s.db.ExecContext(ctx, `
		INSERT INTO api_keys (id, name, key_prefix, key_hash, user_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		key.ID, key.Name, key.KeyPrefix, sha256Hex(rawKey), userID, now,
	)
	if err != nil {
		return nil, "", fmt.Errorf("insert api key: %w", err)
	}

	return key, rawKey, nil
}

// ListAPIKeys returns all API keys belonging to a user.
func (s *Service) ListAPIKeys(ctx context.Context, userID string) ([]APIKey, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, key_prefix, user_id, last_used_at, created_at
		FROM api_keys
		WHERE user_id = ?
		ORDER BY created_at DESC`, userID,
	)
	if err != nil {
		return nil, fmt.Errorf("list api keys: %w", err)
	}
	defer func() { _ = rows.Close() }()

	keys := make([]APIKey, 0)
	for rows.Next() {
		var k APIKey
		var lastUsed sql.NullTime
		if err := rows.Scan(&k.ID, &k.Name, &k.KeyPrefix, &k.UserID, &lastUsed, &k.CreatedAt); err != nil {
			return nil, err
		}
		if lastUsed.Valid {
			t := lastUsed.Time
			k.LastUsedAt = &t
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

// DeleteAPIKey revokes an API key owned by userID.
func (s *Service) DeleteAPIKey(ctx context.Context, userID, keyID string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM api_keys WHERE id = ? AND user_id = ?", keyID, userID)
	if err != nil {
		return fmt.Errorf("delete api key: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// AuthenticateAPIKey validates an X-Api-Key value and returns its owning administrator user.
func (s *Service) AuthenticateAPIKey(ctx context.Context, rawKey string) (*User, error) {
	if rawKey == "" {
		return nil, ErrUnauthorized
	}

	var user User
	var keyID, passwordHash string
	err := s.db.QueryRowContext(ctx, `
		SELECT k.id, u.id, u.username, u.display_name, u.email, u.password_hash, u.oidc_issuer, u.created_at
		FROM api_keys k
		JOIN users u ON u.id = k.user_id
		WHERE k.key_hash = ?`, sha256Hex(rawKey),
	).Scan(&keyID, &user.ID, &user.Username, &user.DisplayName, &user.Email, &passwordHash, &user.OIDCIssuer, &user.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrUnauthorized
	}
	if err != nil {
		return nil, fmt.Errorf("authenticate api key: %w", err)
	}

	user.Role = "admin"
	user.HasPassword = passwordHash != ""
	_, _ = s.db.ExecContext(ctx, "UPDATE api_keys SET last_used_at = ? WHERE id = ?", time.Now().UTC(), keyID)
	return &user, nil
}

func randomHex(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate random bytes: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func sha256Hex(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}
