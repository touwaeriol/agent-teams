-- +goose Up
-- The lead was told that only one task moves while members idle and the plan is open (#114 P1):
-- the state it was told about (the ids of the ready / in-progress tasks and of the open plan
-- steps). The same state is never reported twice; NULL: never told.
ALTER TABLE at_threads ADD COLUMN IF NOT EXISTS parallel_note_key TEXT;

-- +goose Down
ALTER TABLE at_threads DROP COLUMN IF EXISTS parallel_note_key;
