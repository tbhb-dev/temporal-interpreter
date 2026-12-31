-- +goose Up
-- Historical rows have no known receipt time. Never substitute migration time.
ALTER TABLE pull_deliveries ADD COLUMN received timestamptz,
 ADD COLUMN repeats integer NOT NULL DEFAULT 0,
 ADD COLUMN conflicts integer NOT NULL DEFAULT 0,
 ADD COLUMN targets text[];
ALTER TABLE pull_deliveries ALTER COLUMN received SET DEFAULT now();
ALTER TABLE pull_inbox ADD COLUMN first_step integer;
CREATE TABLE webhook_receipts (
 id bigserial PRIMARY KEY,
 received timestamptz NOT NULL DEFAULT now(),
 delivery text NOT NULL, kind text NOT NULL, disposition text NOT NULL, run_id text
);
-- +goose Down
DROP TABLE webhook_receipts;
ALTER TABLE pull_inbox DROP COLUMN first_step;
ALTER TABLE pull_deliveries DROP COLUMN received, DROP COLUMN repeats,
 DROP COLUMN conflicts, DROP COLUMN targets;
