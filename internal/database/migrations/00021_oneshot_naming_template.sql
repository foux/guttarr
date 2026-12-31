-- +goose Up
ALTER TABLE file_management_settings
    ADD COLUMN oneshot_naming_template TEXT NOT NULL DEFAULT '{Series Title} ({Year}).{Ext}';

-- +goose Down
ALTER TABLE file_management_settings DROP COLUMN oneshot_naming_template;
