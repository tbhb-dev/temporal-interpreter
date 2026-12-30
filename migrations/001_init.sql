-- +goose Up
CREATE TABLE revisions (
 id text PRIMARY KEY, name text NOT NULL, definition jsonb NOT NULL,
 created timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE runs (
 id text PRIMARY KEY, revision text NOT NULL REFERENCES revisions,
 input jsonb NOT NULL, status text NOT NULL DEFAULT 'starting',
 detail text NOT NULL DEFAULT '', created timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE events (
 run_id text REFERENCES runs, step integer, phase text,
 payload jsonb NOT NULL, created timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(run_id, step, phase)
);
-- +goose Down
DROP TABLE events, runs, revisions;
