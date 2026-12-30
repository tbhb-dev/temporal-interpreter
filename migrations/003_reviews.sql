-- +goose Up
CREATE TABLE reviews (
 run_id text PRIMARY KEY REFERENCES runs(id), state jsonb NOT NULL,
 question_id text UNIQUE REFERENCES questions(run_id),
 consumed integer NOT NULL DEFAULT 0,
 dirty boolean NOT NULL DEFAULT true, updated timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE review_deliveries (
 run_id text REFERENCES reviews, id text, version bigint NOT NULL,
 PRIMARY KEY(run_id,id)
);
CREATE TABLE review_effects (
 run_id text REFERENCES reviews, token text, result jsonb NOT NULL,
 PRIMARY KEY(run_id,token)
);
-- +goose Down
DROP TABLE review_effects, review_deliveries, reviews;
