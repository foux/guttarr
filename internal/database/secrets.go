package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/guttarr/guttarr/internal/secretbox"
)

type secretColumnUpdate struct {
	table  string
	column string
	id     any
	value  string
}

type singleColSpec struct {
	table  string
	idCol  string
	valCol string
}

// MigrateSecrets encrypts any legacy plaintext third-party secrets and re-encrypts
// values stored under fallback rotation keys using the primary key in box.
// It uses secret_encryption_state.legacy_migrated to distinguish initial legacy plaintext
// (including literal strings starting with "enc:v1:") from post-migration ciphertexts,
// which always fail closed on decryption errors.
// When any row is modified, VACUUM and WAL truncation scrub residual plaintext from freed
// pages, overflow pages, and stale WAL frames.
func MigrateSecrets(ctx context.Context, db *sql.DB, box *secretbox.Box) (int, error) {
	if box == nil || db == nil {
		return 0, nil
	}

	var migratedFlag int
	err := db.QueryRowContext(ctx, "SELECT legacy_migrated FROM secret_encryption_state WHERE id = 1").Scan(&migratedFlag)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("read secret encryption state: %w", err)
	}
	legacyMigrated := migratedFlag == 1

	var updates []secretColumnUpdate

	singleSpecs := []singleColSpec{
		{table: "oidc_config", idCol: "id", valCol: "client_secret"},
		{table: "metadata_providers", idCol: "id", valCol: "api_key"},
		{table: "prowlarr_config", idCol: "id", valCol: "api_key"},
		{table: "indexers", idCol: "id", valCol: "api_key"},
		{table: "download_clients", idCol: "id", valCol: "password"},
		{table: "download_clients", idCol: "id", valCol: "api_key"},
		{table: "notification_channels", idCol: "id", valCol: "url"},
		{table: "notification_channels", idCol: "id", valCol: "token"},
	}

	for _, spec := range singleSpecs {
		query := fmt.Sprintf("SELECT %s, %s FROM %s", spec.idCol, spec.valCol, spec.table)
		rows, err := db.QueryContext(ctx, query)
		if err != nil {
			return 0, fmt.Errorf("scan %s.%s: %w", spec.table, spec.valCol, err)
		}

		type rowEntry struct {
			id  any
			val string
		}
		var entries []rowEntry
		for rows.Next() {
			var id any
			var val string
			if err := rows.Scan(&id, &val); err != nil {
				_ = rows.Close()
				return 0, fmt.Errorf("read %s.%s: %w", spec.table, spec.valCol, err)
			}
			entries = append(entries, rowEntry{id: id, val: val})
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return 0, fmt.Errorf("iterate %s.%s: %w", spec.table, spec.valCol, err)
		}
		_ = rows.Close()

		for _, e := range entries {
			if e.val == "" {
				continue
			}

			if legacyMigrated {
				// After initial migration, every non-empty secret must be valid authenticated ciphertext.
				plain, decErr := box.DecryptStrict(e.val)
				if decErr != nil {
					return 0, fmt.Errorf("decrypt %s.%s: %w", spec.table, spec.valCol, decErr)
				}
				if !box.NeedsReencrypt(e.val) {
					continue
				}
				enc, encErr := box.Encrypt(plain)
				if encErr != nil {
					return 0, fmt.Errorf("encrypt %s.%s: %w", spec.table, spec.valCol, encErr)
				}
				updates = append(updates, secretColumnUpdate{
					table:  spec.table,
					column: spec.valCol,
					id:     e.id,
					value:  enc,
				})
				continue
			}

			// Initial legacy migration: try strict decrypt first so already-encrypted DBs
			// opened with the wrong key still fail closed.
			if plain, decErr := box.DecryptStrict(e.val); decErr == nil {
				if !box.NeedsReencrypt(e.val) {
					continue
				}
				enc, encErr := box.Encrypt(plain)
				if encErr != nil {
					return 0, fmt.Errorf("encrypt %s.%s: %w", spec.table, spec.valCol, encErr)
				}
				updates = append(updates, secretColumnUpdate{
					table:  spec.table,
					column: spec.valCol,
					id:     e.id,
					value:  enc,
				})
				continue
			} else if box.LooksLikeCiphertext(e.val) {
				return 0, fmt.Errorf("decrypt %s.%s: %w", spec.table, spec.valCol, decErr)
			}

			// Treat verbatim as legacy plaintext (even if starting with "enc:v1:").
			enc, encErr := box.Encrypt(e.val)
			if encErr != nil {
				return 0, fmt.Errorf("encrypt %s.%s: %w", spec.table, spec.valCol, encErr)
			}
			updates = append(updates, secretColumnUpdate{
				table:  spec.table,
				column: spec.valCol,
				id:     e.id,
				value:  enc,
			})
		}
	}

	if len(updates) == 0 && legacyMigrated {
		return 0, nil
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin secrets migration tx: %w", err)
	}
	for _, u := range updates {
		stmt := fmt.Sprintf("UPDATE %s SET %s = ? WHERE id = ?", u.table, u.column)
		if _, err := tx.ExecContext(ctx, stmt, u.value, u.id); err != nil {
			_ = tx.Rollback()
			return 0, fmt.Errorf("update %s.%s: %w", u.table, u.column, err)
		}
	}
	if !legacyMigrated {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO secret_encryption_state (id, legacy_migrated, updated_at)
			VALUES (1, 1, CURRENT_TIMESTAMP)
			ON CONFLICT(id) DO UPDATE SET legacy_migrated = 1, updated_at = CURRENT_TIMESTAMP`); err != nil {
			_ = tx.Rollback()
			return 0, fmt.Errorf("update secret encryption state: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit secrets migration tx: %w", err)
	}

	// Scrub freed/overflow pages and stale WAL frames containing legacy plaintext.
	if len(updates) > 0 {
		if _, err := db.ExecContext(ctx, "VACUUM"); err != nil {
			return len(updates), fmt.Errorf("vacuum after secrets migration: %w", err)
		}
		if _, err := db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
			return len(updates), fmt.Errorf("checkpoint WAL after secrets migration: %w", err)
		}
	}

	return len(updates), nil
}
