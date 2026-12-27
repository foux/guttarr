-- +goose Up
-- +goose StatementBegin
CREATE TABLE scheduled_tasks (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    interval_minutes INTEGER NOT NULL DEFAULT 60,
    last_run_at DATETIME,
    last_status TEXT NOT NULL DEFAULT 'idle',
    last_message TEXT NOT NULL DEFAULT ''
);

INSERT INTO scheduled_tasks (id, name, description, enabled, interval_minutes) VALUES
    ('import_completed', 'Import Completed Downloads', 'Imports completed qBittorrent, SABnzbd & NZBGet downloads via safe hardlink, converts to CBZ and embeds ComicInfo.xml.', 1, 5),
    ('refresh_metadata', 'Refresh Monitored Series Metadata', 'Checks Bedetheque & Comic Vine for newly announced albums and updates release dates.', 1, 720),
    ('search_wanted', 'Auto-Search Wanted Issues', 'Searches Prowlarr & enabled indexers for released monitored wanted issues and grabs the best match.', 0, 360);

CREATE TABLE remote_path_mappings (
    id TEXT PRIMARY KEY,
    client_id TEXT NOT NULL REFERENCES download_clients(id) ON DELETE CASCADE,
    remote_path TEXT NOT NULL,
    local_path TEXT NOT NULL,
    created_at DATETIME NOT NULL
);

CREATE TABLE notification_channels (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    provider TEXT NOT NULL,
    url TEXT NOT NULL,
    token TEXT NOT NULL DEFAULT '',
    on_grab INTEGER NOT NULL DEFAULT 1,
    on_import INTEGER NOT NULL DEFAULT 1,
    on_new_issue INTEGER NOT NULL DEFAULT 1,
    on_error INTEGER NOT NULL DEFAULT 0,
    enabled INTEGER NOT NULL DEFAULT 1,
    created_at DATETIME NOT NULL
);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TABLE IF EXISTS notification_channels;
DROP TABLE IF EXISTS remote_path_mappings;
DROP TABLE IF EXISTS scheduled_tasks;
-- +goose StatementEnd
