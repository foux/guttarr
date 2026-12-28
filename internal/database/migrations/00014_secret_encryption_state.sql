-- +goose Up
CREATE TABLE IF NOT EXISTS secret_encryption_state (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    legacy_migrated INTEGER NOT NULL DEFAULT 0,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
INSERT OR IGNORE INTO secret_encryption_state (id, legacy_migrated) VALUES (1, 0);

-- +goose Down
DROP TABLE IF EXISTS secret_encryption_state;
