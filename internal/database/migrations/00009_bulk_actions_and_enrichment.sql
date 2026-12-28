-- +goose Up
ALTER TABLE issues ADD COLUMN enriched_at DATETIME;

-- +goose Down
ALTER TABLE issues DROP COLUMN enriched_at;
