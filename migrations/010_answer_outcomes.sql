-- +goose Up
-- Historical deliveries cannot be matched reliably to a particular wake.
ALTER TABLE question_deliveries
  ADD COLUMN outcome text,
  ADD COLUMN answer_version integer;
-- +goose Down
ALTER TABLE question_deliveries DROP COLUMN answer_version, DROP COLUMN outcome;
