-- +goose Up
CREATE TABLE partitions (
 run_id text REFERENCES runs ON DELETE CASCADE,
 step integer NOT NULL,
 path text NOT NULL,
 record jsonb NOT NULL,
 PRIMARY KEY(run_id,step,path)
);
-- +goose Down
DROP TABLE partitions;
