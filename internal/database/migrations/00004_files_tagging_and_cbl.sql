-- +goose Up
CREATE TABLE file_management_settings (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    series_folder_template TEXT NOT NULL DEFAULT '{Series Title} ({Year})',
    file_naming_template TEXT NOT NULL DEFAULT '{Series Title} - T{Issue:00} - {Issue Title} ({Year}).{Ext}',
    use_hardlinks INTEGER NOT NULL DEFAULT 1,
    auto_convert_mode TEXT NOT NULL DEFAULT 'cbr_to_cbz' CHECK (auto_convert_mode IN ('none', 'cbr_to_cbz', 'cbr_pdf_to_cbz')),
    embed_comicinfo INTEGER NOT NULL DEFAULT 1,
    auto_sync_comicinfo INTEGER NOT NULL DEFAULT 1,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

INSERT INTO file_management_settings (id) VALUES (1);

CREATE TABLE reading_lists (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE reading_list_entries (
    id TEXT PRIMARY KEY,
    reading_list_id TEXT NOT NULL REFERENCES reading_lists(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    series_name TEXT NOT NULL,
    issue_number TEXT NOT NULL DEFAULT '',
    volume TEXT NOT NULL DEFAULT '',
    year INTEGER NOT NULL DEFAULT 0,
    matched_series_id TEXT REFERENCES series(id) ON DELETE SET NULL,
    matched_issue_id TEXT REFERENCES issues(id) ON DELETE SET NULL
);

CREATE INDEX idx_reading_list_entries_list ON reading_list_entries (reading_list_id, position);

-- +goose Down
DROP TABLE IF EXISTS reading_list_entries;
DROP TABLE IF EXISTS reading_lists;
DROP TABLE IF EXISTS file_management_settings;
