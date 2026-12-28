-- +goose Up
ALTER TABLE root_folders ADD COLUMN default_monitor_policy TEXT NOT NULL DEFAULT 'main_only'
    CHECK (default_monitor_policy IN ('main_only', 'all', 'future', 'none'));
ALTER TABLE root_folders ADD COLUMN default_monitor_specials INTEGER NOT NULL DEFAULT 0;
ALTER TABLE root_folders ADD COLUMN default_monitor_omnibuses INTEGER NOT NULL DEFAULT 0;

ALTER TABLE series ADD COLUMN monitor_policy TEXT NOT NULL DEFAULT ''
    CHECK (monitor_policy IN ('', 'main_only', 'all', 'future', 'none'));
ALTER TABLE series ADD COLUMN monitor_specials INTEGER;
ALTER TABLE series ADD COLUMN monitor_omnibuses INTEGER;

UPDATE series
SET monitor_policy = 'none', monitor_specials = 0, monitor_omnibuses = 0
WHERE monitored = 0;

-- +goose Down
ALTER TABLE series DROP COLUMN monitor_omnibuses;
ALTER TABLE series DROP COLUMN monitor_specials;
ALTER TABLE series DROP COLUMN monitor_policy;
ALTER TABLE root_folders DROP COLUMN default_monitor_omnibuses;
ALTER TABLE root_folders DROP COLUMN default_monitor_specials;
ALTER TABLE root_folders DROP COLUMN default_monitor_policy;
