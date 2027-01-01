-- +goose Up
ALTER TABLE file_management_settings ADD COLUMN recycle_bin_enabled INTEGER NOT NULL DEFAULT 0;
UPDATE file_management_settings SET recycle_bin_enabled = 1 WHERE TRIM(COALESCE(recycle_bin_path, '')) != '';

-- +goose Down
ALTER TABLE file_management_settings DROP COLUMN recycle_bin_enabled;
