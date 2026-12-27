-- +goose Up
CREATE TABLE prowlarr_config (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    enabled INTEGER NOT NULL DEFAULT 0,
    url TEXT NOT NULL DEFAULT 'http://prowlarr:9696',
    api_key TEXT NOT NULL DEFAULT '',
    categories TEXT NOT NULL DEFAULT '7030,7020',
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO prowlarr_config (id) VALUES (1);

CREATE TABLE indexers (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    protocol TEXT NOT NULL CHECK (protocol IN ('torznab', 'newznab')),
    url TEXT NOT NULL,
    api_key TEXT NOT NULL DEFAULT '',
    categories TEXT NOT NULL DEFAULT '7030,7020',
    enabled INTEGER NOT NULL DEFAULT 1,
    prowlarr_id INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE download_clients (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    client_type TEXT NOT NULL CHECK (client_type IN ('qbittorrent', 'sabnzbd', 'nzbget')),
    url TEXT NOT NULL,
    username TEXT NOT NULL DEFAULT '',
    password TEXT NOT NULL DEFAULT '',
    api_key TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL DEFAULT 'guttarr',
    priority INTEGER NOT NULL DEFAULT 1,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE download_history (
    id TEXT PRIMARY KEY,
    series_id TEXT REFERENCES series(id) ON DELETE SET NULL,
    issue_id TEXT REFERENCES issues(id) ON DELETE SET NULL,
    release_title TEXT NOT NULL,
    indexer_name TEXT NOT NULL DEFAULT '',
    protocol TEXT NOT NULL CHECK (protocol IN ('torrent', 'usenet')),
    client_id TEXT REFERENCES download_clients(id) ON DELETE SET NULL,
    status TEXT NOT NULL DEFAULT 'grabbed',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- +goose Down
DROP TABLE IF EXISTS download_history;
DROP TABLE IF EXISTS download_clients;
DROP TABLE IF EXISTS indexers;
DROP TABLE IF EXISTS prowlarr_config;
