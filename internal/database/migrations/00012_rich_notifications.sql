-- +goose Up
-- +goose StatementBegin
ALTER TABLE notification_channels ADD COLUMN username TEXT NOT NULL DEFAULT '';
ALTER TABLE notification_channels ADD COLUMN avatar_url TEXT NOT NULL DEFAULT '';
ALTER TABLE notification_channels ADD COLUMN cover_style TEXT NOT NULL DEFAULT 'thumbnail';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE notification_channels DROP COLUMN cover_style;
ALTER TABLE notification_channels DROP COLUMN avatar_url;
ALTER TABLE notification_channels DROP COLUMN username;
-- +goose StatementEnd
