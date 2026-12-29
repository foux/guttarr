-- +goose Up
ALTER TABLE series ADD COLUMN custom_title TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE series DROP COLUMN custom_title;
