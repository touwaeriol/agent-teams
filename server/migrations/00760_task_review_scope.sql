-- +goose Up
-- The commits a task under review adds by itself, per repository ({repo: {base, head, files}}, #113
-- P9): from its pre-task sync head (thread branch and upstream tasks merged in) to what it pushed,
-- computed after complete_task for a branch that carries upstream tasks, so the reviewer's brief
-- tells the task's own changes from the upstream commits. '{}' while not computed.
ALTER TABLE at_tasks ADD COLUMN IF NOT EXISTS review_scope JSONB NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE at_tasks DROP COLUMN IF EXISTS review_scope;
