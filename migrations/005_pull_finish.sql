-- +goose Up
ALTER TABLE pull_owners ADD COLUMN question_id text REFERENCES questions;
-- A grant covers only one reservation and its exact head. Paid work is
-- opt-in from the local operator, never enabled by a webhook or a draft.
CREATE TABLE pull_finishes (
 repair_id text PRIMARY KEY REFERENCES pull_repairs,
 status text NOT NULL DEFAULT 'queued',
 details jsonb NOT NULL DEFAULT '{}',
 commit_sha text,
 ci_job text
);

-- +goose Down
DROP TABLE pull_finishes;
ALTER TABLE pull_owners DROP COLUMN question_id;
