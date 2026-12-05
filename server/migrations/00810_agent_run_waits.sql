-- +goose Up
-- Sub-agent run lifecycle (#119 block 2, docs/v2/subagents.md §4).
-- wait_id: the wait_agents set a run belongs to (its result waits until the whole set is final and
-- goes to the lead as one message); '' = none, a later wait_agents takes the run over.
ALTER TABLE at_agent_runs ADD COLUMN IF NOT EXISTS wait_id TEXT NOT NULL DEFAULT '';
-- run_id: a wake-up a run scheduled for itself (schedule_create, target member without an
-- employee or task); while one is active the run's ended turn is a wait, not its delivery.
ALTER TABLE at_schedules ADD COLUMN IF NOT EXISTS run_id TEXT REFERENCES at_agent_runs(id) ON DELETE CASCADE;
CREATE INDEX IF NOT EXISTS at_schedules_run ON at_schedules (run_id) WHERE run_id IS NOT NULL AND status = 'active';
ALTER TABLE at_schedules DROP CONSTRAINT at_schedules_member_task,
    ADD CONSTRAINT at_schedules_member_task CHECK (target <> 'member' OR (kind = 'once' AND thread_id IS NOT NULL
        AND ((employee_id IS NOT NULL AND task_id IS NOT NULL) OR (run_id IS NOT NULL AND employee_id IS NULL))));

-- +goose Down
DELETE FROM at_schedules WHERE run_id IS NOT NULL;
ALTER TABLE at_schedules DROP CONSTRAINT at_schedules_member_task,
    ADD CONSTRAINT at_schedules_member_task CHECK (target <> 'member'
        OR (kind = 'once' AND thread_id IS NOT NULL AND employee_id IS NOT NULL AND task_id IS NOT NULL));
DROP INDEX IF EXISTS at_schedules_run;
ALTER TABLE at_schedules DROP COLUMN IF EXISTS run_id;
ALTER TABLE at_agent_runs DROP COLUMN IF EXISTS wait_id;
