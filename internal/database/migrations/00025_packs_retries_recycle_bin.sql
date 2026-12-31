-- +goose Up
ALTER TABLE file_management_settings ADD COLUMN recycle_bin_path TEXT NOT NULL DEFAULT '';
ALTER TABLE file_management_settings ADD COLUMN recycle_bin_cleanup_days INTEGER NOT NULL DEFAULT 7;

ALTER TABLE getcomics_config ADD COLUMN max_retries INTEGER NOT NULL DEFAULT 3;

ALTER TABLE direct_downloads ADD COLUMN retry_count INTEGER NOT NULL DEFAULT 0;
ALTER TABLE direct_downloads ADD COLUMN next_retry_at DATETIME;

ALTER TABLE download_history ADD COLUMN failed_attempts INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE download_history DROP COLUMN failed_attempts;
ALTER TABLE direct_downloads DROP COLUMN next_retry_at;
ALTER TABLE direct_downloads DROP COLUMN retry_count;
ALTER TABLE getcomics_config DROP COLUMN max_retries;
ALTER TABLE file_management_settings DROP COLUMN recycle_bin_cleanup_days;
ALTER TABLE file_management_settings DROP COLUMN recycle_bin_path;
