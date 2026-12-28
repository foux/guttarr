-- +goose Up
-- +goose StatementBegin
UPDATE users SET role = 'admin' WHERE role != 'admin';

UPDATE oidc_config
SET auto_register = 0
WHERE id = 1 AND issuer_url = '' AND client_id = '';

DELETE FROM sessions WHERE expires_at <= CURRENT_TIMESTAMP;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
SELECT 1;
-- +goose StatementEnd
