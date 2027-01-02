-- +goose Up
ALTER TABLE book_files ADD COLUMN manually_unmatched INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE book_files DROP COLUMN manually_unmatched;
