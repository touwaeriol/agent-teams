-- +goose Up
-- A running thread whose lead ended its turn with the plan still open and nothing that would wake
-- it (no sub-agent run, schedule, merge or card) has stalled (#155): the platform reminds the lead
-- once after a grace period (stall_nudged_at) and, still stalled a grace period later, tells the
-- coordinator and shows the thread as waiting on the user (stalled_at). NULL: not reminded / told.
ALTER TABLE at_threads ADD COLUMN IF NOT EXISTS stall_nudged_at TIMESTAMPTZ;
ALTER TABLE at_threads ADD COLUMN IF NOT EXISTS stalled_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE at_threads DROP COLUMN IF EXISTS stalled_at;
ALTER TABLE at_threads DROP COLUMN IF EXISTS stall_nudged_at;
