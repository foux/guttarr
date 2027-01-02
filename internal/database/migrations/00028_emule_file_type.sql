-- +goose Up
ALTER TABLE emule_config ADD COLUMN file_type TEXT NOT NULL DEFAULT 'archive';

-- +goose Down
ALTER TABLE emule_config DROP COLUMN file_type;
