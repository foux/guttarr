-- +goose Up
ALTER TABLE metadata_providers ADD COLUMN username TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE metadata_providers DROP COLUMN username;
