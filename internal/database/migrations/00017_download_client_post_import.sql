-- +goose Up
ALTER TABLE download_clients ADD COLUMN post_import_category TEXT NOT NULL DEFAULT '';
ALTER TABLE download_clients ADD COLUMN remove_completed INTEGER NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE download_clients DROP COLUMN remove_completed;
ALTER TABLE download_clients DROP COLUMN post_import_category;
