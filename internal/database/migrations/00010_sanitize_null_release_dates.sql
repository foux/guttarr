-- +goose Up
UPDATE issues
SET release_date = ''
WHERE UPPER(TRIM(release_date)) = 'NULL';

-- +goose Down
SELECT 1;
