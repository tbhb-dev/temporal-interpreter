-- +goose Up
-- Hashes identify launches in existing trailers. Raw session IDs stay in
-- the ACP client. Keep observations independent of graph-controlled data.
CREATE TABLE agent_sessions (
 launch text PRIMARY KEY,
 run_id text NOT NULL REFERENCES runs,
 node text NOT NULL,
 operation text NOT NULL,
 subject text NOT NULL,
 attribution jsonb NOT NULL,
 trailer text NOT NULL,
 created timestamptz NOT NULL DEFAULT now(),
 CHECK (launch = attribution->>'run')
);
CREATE INDEX agent_sessions_run ON agent_sessions(run_id,created);

-- +goose Down
DROP TABLE agent_sessions;
