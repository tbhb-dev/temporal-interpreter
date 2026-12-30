-- +goose Up
CREATE TABLE questions (
 run_id text PRIMARY KEY REFERENCES runs(id), state jsonb NOT NULL,
 dirty boolean NOT NULL DEFAULT true, updated timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE question_deliveries (
 run_id text REFERENCES questions, id text, payload jsonb NOT NULL,
 PRIMARY KEY(run_id,id)
);
CREATE TABLE question_effects (
 run_id text REFERENCES questions, token text, result jsonb NOT NULL,
 PRIMARY KEY(run_id,token)
);
CREATE TABLE question_wakes (
 run_id text REFERENCES questions, seq integer, result jsonb NOT NULL,
 PRIMARY KEY(run_id,seq)
);
-- +goose Down
DROP TABLE question_wakes, question_effects, question_deliveries, questions;
