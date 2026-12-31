-- +goose Up
-- Only new v2 requests opt in. Never replay historical work on migration.
ALTER TABLE runs ADD COLUMN start_pending boolean NOT NULL DEFAULT false;
CREATE INDEX pending_starts ON runs (created) WHERE start_pending;
-- +goose Down
DROP INDEX pending_starts;
ALTER TABLE runs DROP COLUMN start_pending;
