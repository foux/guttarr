-- +goose NO TRANSACTION
-- +goose Up
PRAGMA foreign_keys = OFF;
BEGIN TRANSACTION;

CREATE TABLE download_clients_new (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    client_type TEXT NOT NULL CHECK (client_type IN ('qbittorrent', 'sabnzbd', 'nzbget', 'amule')),
    url TEXT NOT NULL,
    username TEXT NOT NULL DEFAULT '',
    password TEXT NOT NULL DEFAULT '',
    api_key TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL DEFAULT 'guttarr',
    post_import_category TEXT NOT NULL DEFAULT '',
    remove_completed INTEGER NOT NULL DEFAULT 1,
    post_import_action TEXT NOT NULL DEFAULT '',
    priority INTEGER NOT NULL DEFAULT 1,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO download_clients_new (
    id, name, client_type, url, username, password, api_key,
    category, post_import_category, remove_completed, post_import_action,
    priority, enabled, created_at, updated_at
)
SELECT
    id, name, client_type, url, username, password, api_key,
    category, post_import_category, remove_completed, '',
    priority, enabled, created_at, updated_at
FROM download_clients;

DROP TABLE download_clients;
ALTER TABLE download_clients_new RENAME TO download_clients;

CREATE TABLE download_history_new (
    id TEXT PRIMARY KEY,
    series_id TEXT REFERENCES series(id) ON DELETE SET NULL,
    issue_id TEXT REFERENCES issues(id) ON DELETE SET NULL,
    release_title TEXT NOT NULL,
    indexer_name TEXT NOT NULL DEFAULT '',
    protocol TEXT NOT NULL CHECK (protocol IN ('torrent', 'usenet', 'ddl', 'ed2k')),
    client_id TEXT REFERENCES download_clients(id) ON DELETE SET NULL,
    status TEXT NOT NULL DEFAULT 'grabbed',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    guid TEXT NOT NULL DEFAULT '',
    failed_attempts INTEGER NOT NULL DEFAULT 0
);

INSERT INTO download_history_new (
    id, series_id, issue_id, release_title, indexer_name, protocol,
    client_id, status, created_at, guid, failed_attempts
)
SELECT
    id, series_id, issue_id, release_title, indexer_name, protocol,
    client_id, status, created_at, guid, failed_attempts
FROM download_history;

DROP TABLE download_history;
ALTER TABLE download_history_new RENAME TO download_history;
CREATE INDEX idx_download_history_guid ON download_history(guid);

CREATE TABLE emule_config (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    enabled INTEGER NOT NULL DEFAULT 0,
    client_id TEXT NOT NULL DEFAULT '',
    search_type TEXT NOT NULL DEFAULT 'all' CHECK (search_type IN ('all', 'global', 'kad', 'local')),
    search_timeout_seconds INTEGER NOT NULL DEFAULT 12,
    min_complete_sources INTEGER NOT NULL DEFAULT 1,
    allowed_extensions TEXT NOT NULL DEFAULT 'cbz,cbr,cb7,pdf,zip,rar,7z,epub',
    include_in_auto_search INTEGER NOT NULL DEFAULT 0,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO emule_config (id) VALUES (1);

COMMIT;
PRAGMA foreign_keys = ON;

-- +goose Down
PRAGMA foreign_keys = OFF;
BEGIN TRANSACTION;

DROP TABLE IF EXISTS emule_config;

CREATE TABLE download_history_old (
    id TEXT PRIMARY KEY,
    series_id TEXT REFERENCES series(id) ON DELETE SET NULL,
    issue_id TEXT REFERENCES issues(id) ON DELETE SET NULL,
    release_title TEXT NOT NULL,
    indexer_name TEXT NOT NULL DEFAULT '',
    protocol TEXT NOT NULL CHECK (protocol IN ('torrent', 'usenet', 'ddl')),
    client_id TEXT REFERENCES download_clients(id) ON DELETE SET NULL,
    status TEXT NOT NULL DEFAULT 'grabbed',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    guid TEXT NOT NULL DEFAULT '',
    failed_attempts INTEGER NOT NULL DEFAULT 0
);

INSERT INTO download_history_old (
    id, series_id, issue_id, release_title, indexer_name, protocol,
    client_id, status, created_at, guid, failed_attempts
)
SELECT
    id, series_id, issue_id, release_title, indexer_name, protocol,
    client_id, status, created_at, guid, failed_attempts
FROM download_history
WHERE protocol IN ('torrent', 'usenet', 'ddl');

DROP TABLE download_history;
ALTER TABLE download_history_old RENAME TO download_history;
CREATE INDEX idx_download_history_guid ON download_history(guid);

CREATE TABLE download_clients_old (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    client_type TEXT NOT NULL CHECK (client_type IN ('qbittorrent', 'sabnzbd', 'nzbget')),
    url TEXT NOT NULL,
    username TEXT NOT NULL DEFAULT '',
    password TEXT NOT NULL DEFAULT '',
    api_key TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL DEFAULT 'guttarr',
    post_import_category TEXT NOT NULL DEFAULT '',
    remove_completed INTEGER NOT NULL DEFAULT 1,
    priority INTEGER NOT NULL DEFAULT 1,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO download_clients_old (
    id, name, client_type, url, username, password, api_key,
    category, post_import_category, remove_completed,
    priority, enabled, created_at, updated_at
)
SELECT
    id, name, client_type, url, username, password, api_key,
    category, post_import_category, remove_completed,
    priority, enabled, created_at, updated_at
FROM download_clients
WHERE client_type IN ('qbittorrent', 'sabnzbd', 'nzbget');

DELETE FROM remote_path_mappings
WHERE client_id IN (
    SELECT id FROM download_clients WHERE client_type NOT IN ('qbittorrent', 'sabnzbd', 'nzbget')
);

DROP TABLE download_clients;
ALTER TABLE download_clients_old RENAME TO download_clients;

COMMIT;
PRAGMA foreign_keys = ON;
