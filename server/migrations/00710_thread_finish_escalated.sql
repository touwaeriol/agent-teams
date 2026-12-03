-- +goose Up
-- When the coordinator was told that a thread's end conditions hold but its lead has not called
-- finish (#103): the platform never ends a thread by itself, it reminds the lead (finish_nudged_at)
-- and then tells the coordinator once. NULL: not told (cleared when the conditions stop holding).
ALTER TABLE at_threads ADD COLUMN IF NOT EXISTS finish_escalated_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE at_threads DROP COLUMN IF EXISTS finish_escalated_at;
