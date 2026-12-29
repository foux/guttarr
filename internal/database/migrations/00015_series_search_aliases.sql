-- +goose Up
ALTER TABLE series ADD COLUMN search_aliases TEXT NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE series DROP COLUMN search_aliases;
