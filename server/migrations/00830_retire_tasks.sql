-- +goose Up
-- The task mechanism is retired (#119, docs/v2/subagents.md): leads delegate through sub-agent
-- runs only. In the threads still open, the tasks not final (meetings and group candidates
-- included), their task-bound schedules and the task merge queue's unfinished entries (rows
-- without a merge_branch handle) are cancelled. Data only: the tables stay, read-only.
-- at_task_retirements remembers, per thread, what was cancelled until the job retired-tasks has
-- told its lead (notified_at).
CREATE TABLE IF NOT EXISTS at_task_retirements (
    thread_id   TEXT PRIMARY KEY REFERENCES at_threads(id) ON DELETE CASCADE,
    task_ids    JSONB NOT NULL DEFAULT '[]',
    members     JSONB NOT NULL DEFAULT '[]',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    notified_at TIMESTAMPTZ
);

CREATE TEMP TABLE retired_tasks ON COMMIT DROP AS
SELECT t.thread_id, t.conversation_id, t.id, t.claimed_by
FROM at_tasks t JOIN at_threads th ON th.id = t.thread_id
WHERE th.status NOT IN ('done','failed','archived') AND t.status NOT IN ('done','failed','cancelled');

UPDATE at_tasks t SET status = 'cancelled', updated_at = now(), finished_at = now(), nudges = 0,
    handoff_asked = FALSE, sync_pending = 0, sync_round = '', compact_id = '', wait_since = NULL,
    reserved_for = '', reserved_until = NULL
FROM retired_tasks r WHERE t.conversation_id = r.conversation_id AND t.id = r.id;

UPDATE at_schedules s SET status = 'cancelled', next_run_at = NULL, ended_at = now(), updated_at = now()
FROM retired_tasks r WHERE s.status = 'active' AND s.thread_id = r.conversation_id AND s.task_id = r.id;

UPDATE at_merge_queue q SET status = 'cancelled', error = '架构迁移到子代理', updated_at = now()
FROM at_threads th
WHERE th.id = q.thread_id AND th.status NOT IN ('done','failed','archived')
  AND q.handle IS NULL AND q.status NOT IN ('merged','cancelled');

-- Task ids in their natural order (t2 before t10); members whose branch may hold pushed commits.
INSERT INTO at_task_retirements (thread_id, task_ids, members)
SELECT thread_id,
       jsonb_agg(id ORDER BY NULLIF(regexp_replace(id, '\D', '', 'g'), '')::int, id),
       COALESCE(jsonb_agg(DISTINCT claimed_by) FILTER (WHERE claimed_by <> ''), '[]')
FROM retired_tasks GROUP BY thread_id;

-- +goose Down
-- The cancellations are not undone: what each task was doing (its status, claim, schedules)
-- is gone, and the code that ran tasks is deleted. Only the notice table goes.
DROP TABLE IF EXISTS at_task_retirements;
