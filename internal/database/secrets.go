package database

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/foux/guttarr/internal/secretbox"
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
// It scans every table into memory and closes all *sql.Rows before opening the write
// transaction to preserve the SQLite MaxOpenConns(1) invariant.
func MigrateSecrets(ctx context.Context, db *sql.DB, box *secretbox.Box) (int, error) {
	if box == nil || db == nil {
		return 0, nil
	}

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
			plain, err := box.Decrypt(e.val)
			if err != nil {
				return 0, fmt.Errorf("decrypt %s.%s: %w", spec.table, spec.valCol, err)
			}
			if !box.NeedsReencrypt(e.val) {
				continue
			}
			enc, err := box.Encrypt(plain)
			if err != nil {
				return 0, fmt.Errorf("encrypt %s.%s: %w", spec.table, spec.valCol, err)
			}
			updates = append(updates, secretColumnUpdate{
				table:  spec.table,
				column: spec.valCol,
				id:     e.id,
				value:  enc,
			})
		}
	}

	if len(updates) == 0 {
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
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit secrets migration tx: %w", err)
	}
	return len(updates), nil
}
