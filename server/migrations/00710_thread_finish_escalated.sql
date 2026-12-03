-- +goose Up
-- When the coordinator was told that a thread's end conditions hold but its lead has not called
-- finish (#103): the platform never ends a thread by itself, it reminds the lead (finish_nudged_at)
-- and then tells the coordinator once. NULL: not told (cleared when the conditions stop holding).
ALTER TABLE at_threads ADD COLUMN IF NOT EXISTS finish_escalated_at TIMESTAMPTZ;
-- done_pending_at now means "the lead's finish in its current turn"; marks left by the old
-- automatic end must not end a thread at some later turn.
UPDATE at_threads SET done_pending_at = NULL WHERE done_pending_at IS NOT NULL;

-- +goose Down
ALTER TABLE at_threads DROP COLUMN IF EXISTS finish_escalated_at;
