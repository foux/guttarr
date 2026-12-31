-- +goose Up
ALTER TABLE getcomics_config ADD COLUMN pixeldrain_enabled INTEGER NOT NULL DEFAULT 1;
ALTER TABLE getcomics_config ADD COLUMN speed_limit_kbps INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE getcomics_config DROP COLUMN speed_limit_kbps;
ALTER TABLE getcomics_config DROP COLUMN pixeldrain_enabled;
