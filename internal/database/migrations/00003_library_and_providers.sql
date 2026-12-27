-- +goose Up
CREATE TABLE metadata_providers (
    id TEXT PRIMARY KEY,
    display_name TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 0,
    base_url TEXT NOT NULL DEFAULT '',
    api_key TEXT NOT NULL DEFAULT '',
    rate_limit_rpm INTEGER NOT NULL DEFAULT 20,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO metadata_providers (id, display_name, enabled, base_url, api_key, rate_limit_rpm) VALUES
    ('bedetheque', 'Bedetheque', 1, 'https://www.bedetheque.com', '', 20),
    ('comicvine', 'Comic Vine', 0, 'https://comicvine.gamespot.com/api', '', 3);

CREATE TABLE series (
    id TEXT PRIMARY KEY,
    root_folder_id TEXT NOT NULL REFERENCES root_folders(id) ON DELETE RESTRICT,
    folder_name TEXT NOT NULL,
    title TEXT NOT NULL,
    sort_title TEXT NOT NULL,
    media_type TEXT NOT NULL CHECK (media_type IN ('bd', 'comic', 'manga')),
    primary_metadata_provider TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'continuing' CHECK (status IN ('continuing', 'ended', 'hiatus')),
    publisher TEXT NOT NULL DEFAULT '',
    start_year INTEGER NOT NULL DEFAULT 0,
    synopsis TEXT NOT NULL DEFAULT '',
    cover_url TEXT NOT NULL DEFAULT '',
    monitored INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (root_folder_id, folder_name)
);

CREATE INDEX idx_series_root_folder ON series (root_folder_id);
CREATE INDEX idx_series_sort_title ON series (sort_title);

CREATE TABLE series_external_ids (
    series_id TEXT NOT NULL REFERENCES series(id) ON DELETE CASCADE,
    provider TEXT NOT NULL,
    external_id TEXT NOT NULL,
    external_url TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (series_id, provider),
    UNIQUE (provider, external_id)
);

CREATE TABLE issues (
    id TEXT PRIMARY KEY,
    series_id TEXT NOT NULL REFERENCES series(id) ON DELETE CASCADE,
    number TEXT NOT NULL,
    sort_order REAL NOT NULL DEFAULT 0,
    issue_type TEXT NOT NULL DEFAULT 'volume' CHECK (issue_type IN ('volume', 'issue', 'special', 'omnibus', 'oneshot')),
    title TEXT NOT NULL DEFAULT '',
    release_date TEXT NOT NULL DEFAULT '',
    isbn TEXT NOT NULL DEFAULT '',
    writers TEXT NOT NULL DEFAULT '',
    artists TEXT NOT NULL DEFAULT '',
    cover_url TEXT NOT NULL DEFAULT '',
    monitored INTEGER NOT NULL DEFAULT 1,
    status TEXT NOT NULL DEFAULT 'wanted' CHECK (status IN ('wanted', 'downloading', 'downloaded', 'unmonitored')),
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (series_id, issue_type, number)
);

CREATE INDEX idx_issues_series_order ON issues (series_id, sort_order);

CREATE TABLE issue_external_ids (
    issue_id TEXT NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
    provider TEXT NOT NULL,
    external_id TEXT NOT NULL,
    PRIMARY KEY (issue_id, provider)
);

CREATE TABLE book_files (
    id TEXT PRIMARY KEY,
    series_id TEXT NOT NULL REFERENCES series(id) ON DELETE CASCADE,
    issue_id TEXT REFERENCES issues(id) ON DELETE SET NULL,
    relative_path TEXT NOT NULL,
    format TEXT NOT NULL CHECK (format IN ('cbz', 'cbr', 'pdf', 'epub')),
    size_bytes INTEGER NOT NULL DEFAULT 0,
    sha256 TEXT NOT NULL DEFAULT '',
    is_hardlinked INTEGER NOT NULL DEFAULT 0,
    metadata_hash TEXT NOT NULL DEFAULT '',
    comicinfo_synced_at DATETIME,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    UNIQUE (series_id, relative_path)
);

CREATE INDEX idx_book_files_issue ON book_files (issue_id);

-- +goose Down
DROP TABLE IF EXISTS book_files;
DROP TABLE IF EXISTS issue_external_ids;
DROP TABLE IF EXISTS issues;
DROP TABLE IF EXISTS series_external_ids;
DROP TABLE IF EXISTS series;
DROP TABLE IF EXISTS metadata_providers;
