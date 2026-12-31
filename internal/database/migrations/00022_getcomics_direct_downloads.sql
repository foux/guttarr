-- +goose Up
CREATE TABLE getcomics_config (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    enabled INTEGER NOT NULL DEFAULT 0,
    base_url TEXT NOT NULL DEFAULT 'https://getcomics.org',
    download_dir TEXT NOT NULL DEFAULT '',
    remove_completed INTEGER NOT NULL DEFAULT 1,
    max_concurrent INTEGER NOT NULL DEFAULT 1,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO getcomics_config (id) VALUES (1);

CREATE TABLE direct_downloads (
    id TEXT PRIMARY KEY,
    series_id TEXT REFERENCES series(id) ON DELETE SET NULL,
    issue_id TEXT REFERENCES issues(id) ON DELETE SET NULL,
    guid TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL,
    source_name TEXT NOT NULL DEFAULT 'GetComics',
    page_url TEXT NOT NULL,
    resolved_url TEXT NOT NULL DEFAULT '',
    root_dir TEXT NOT NULL DEFAULT '',
    dest_dir TEXT NOT NULL DEFAULT '',
    save_path TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'downloading', 'completed', 'error', 'cancelled')),
    total_bytes INTEGER NOT NULL DEFAULT 0,
    downloaded_bytes INTEGER NOT NULL DEFAULT 0,
    speed_bytes INTEGER NOT NULL DEFAULT 0,
    error_message TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    completed_at DATETIME
);

CREATE INDEX idx_direct_downloads_status_created ON direct_downloads(status, created_at);

CREATE TABLE download_history_new (
    id TEXT PRIMARY KEY,
    series_id TEXT REFERENCES series(id) ON DELETE SET NULL,
    issue_id TEXT REFERENCES issues(id) ON DELETE SET NULL,
    release_title TEXT NOT NULL,
    indexer_name TEXT NOT NULL DEFAULT '',
    protocol TEXT NOT NULL CHECK (protocol IN ('torrent', 'usenet', 'ddl')),
    client_id TEXT REFERENCES download_clients(id) ON DELETE SET NULL,
    status TEXT NOT NULL DEFAULT 'grabbed',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    guid TEXT NOT NULL DEFAULT ''
);

INSERT INTO download_history_new (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at, guid)
SELECT id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at, guid
FROM download_history;

DROP TABLE download_history;
ALTER TABLE download_history_new RENAME TO download_history;
CREATE INDEX idx_download_history_guid ON download_history(guid);

-- +goose Down
CREATE TABLE download_history_old (
    id TEXT PRIMARY KEY,
    series_id TEXT REFERENCES series(id) ON DELETE SET NULL,
    issue_id TEXT REFERENCES issues(id) ON DELETE SET NULL,
    release_title TEXT NOT NULL,
    indexer_name TEXT NOT NULL DEFAULT '',
    protocol TEXT NOT NULL CHECK (protocol IN ('torrent', 'usenet')),
    client_id TEXT REFERENCES download_clients(id) ON DELETE SET NULL,
    status TEXT NOT NULL DEFAULT 'grabbed',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    guid TEXT NOT NULL DEFAULT ''
);

INSERT INTO download_history_old (id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at, guid)
SELECT id, series_id, issue_id, release_title, indexer_name, protocol, client_id, status, created_at, guid
FROM download_history
WHERE protocol IN ('torrent', 'usenet');

DROP TABLE download_history;
ALTER TABLE download_history_old RENAME TO download_history;
CREATE INDEX idx_download_history_guid ON download_history(guid);

DROP INDEX IF EXISTS idx_direct_downloads_status_created;
DROP TABLE IF EXISTS direct_downloads;
DROP TABLE IF EXISTS getcomics_config;
