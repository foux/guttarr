-- +goose Up
INSERT OR IGNORE INTO scheduled_tasks (id, name, description, enabled, interval_minutes, last_status, last_message)
VALUES (
    'rss_sync',
    'RSS Sync',
    'Polls recent RSS feeds across Prowlarr and enabled indexers and automatically grabs matching monitored wanted issues.',
    1,
    15,
    'idle',
    ''
);

UPDATE scheduled_tasks
SET enabled = 0,
    description = 'Manual fallback: queries indexers individually per missing issue (disabled by default in favor of RSS Sync).'
WHERE id = 'search_wanted';

ALTER TABLE download_history ADD COLUMN guid TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_download_history_guid ON download_history(guid);

CREATE TABLE IF NOT EXISTS rss_sync_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    pack_policy TEXT NOT NULL DEFAULT 'skip',
    min_seeders INTEGER NOT NULL DEFAULT 0,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT OR IGNORE INTO rss_sync_settings (id, pack_policy, min_seeders) VALUES (1, 'skip', 0);

-- +goose Down
DROP TABLE IF EXISTS rss_sync_settings;
DROP INDEX IF EXISTS idx_download_history_guid;
ALTER TABLE download_history DROP COLUMN guid;
DELETE FROM scheduled_tasks WHERE id = 'rss_sync';
UPDATE scheduled_tasks SET enabled = 1 WHERE id = 'search_wanted';
