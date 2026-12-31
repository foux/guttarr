-- +goose Up
ALTER TABLE direct_downloads ADD COLUMN root_dir TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE direct_downloads DROP COLUMN root_dir;
