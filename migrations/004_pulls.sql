-- +goose Up
-- Store normalized, signed deliveries before looking up their current PRs.
CREATE TABLE pull_deliveries (
 seq bigserial PRIMARY KEY,
 delivery text NOT NULL UNIQUE,
 digest text NOT NULL,
 observation jsonb NOT NULL,
 ready_at timestamptz DEFAULT now(),
 error text NOT NULL DEFAULT ''
);
CREATE INDEX pull_ready ON pull_deliveries (ready_at) WHERE ready_at IS NOT NULL;
CREATE TABLE pull_owners (
 run_id text PRIMARY KEY REFERENCES runs,
 number integer NOT NULL,
 head text NOT NULL,
 generation integer NOT NULL DEFAULT 1,
 closed boolean NOT NULL,
 step integer NOT NULL DEFAULT 0
);
CREATE TABLE pull_repairs (
 id text PRIMARY KEY,
 run_id text NOT NULL REFERENCES pull_owners,
 generation integer NOT NULL,
 head text NOT NULL,
 status text NOT NULL DEFAULT 'reserved',
 result jsonb,
 proposal jsonb,
 UNIQUE(run_id,generation)
);
CREATE TABLE pull_inbox (
 run_id text REFERENCES pull_owners,
 seq bigint REFERENCES pull_deliveries,
 observation_id text NOT NULL,
 generation integer NOT NULL,
 input jsonb NOT NULL,
 disposition text,
 repair_id text REFERENCES pull_repairs,
 reason jsonb,
 PRIMARY KEY(run_id,seq),
 UNIQUE(run_id,observation_id)
);
CREATE INDEX pull_pending ON pull_inbox(run_id,seq) WHERE disposition IS NULL;

-- +goose Down
DROP TABLE pull_inbox, pull_repairs, pull_owners, pull_deliveries;
