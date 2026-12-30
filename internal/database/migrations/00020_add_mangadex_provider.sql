-- +goose Up
INSERT OR IGNORE INTO metadata_providers (id, display_name, enabled, base_url, username, api_key, rate_limit_rpm, default_language_iso)
VALUES ('mangadex', 'MangaDex', 1, 'https://api.mangadex.org', '', '', 30, 'en');

-- +goose Down
DELETE FROM metadata_providers WHERE id = 'mangadex';
