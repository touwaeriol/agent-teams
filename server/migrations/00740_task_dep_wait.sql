-- +goose Up
-- Soft dependencies (#113 P9): dep_wait is when a task's dependencies unlock it. 'submitted': each
-- dependency was handed in (review, decision, merging or done); 'done': each is done (merged), the
-- rule every task kept before, so existing rows keep it. Lead-created tasks default to submitted in
-- code (assign_task dep_wait); the platform's own tasks keep the column default.
ALTER TABLE at_tasks ADD COLUMN IF NOT EXISTS dep_wait TEXT NOT NULL DEFAULT 'done'
    CONSTRAINT at_tasks_dep_wait_check CHECK (dep_wait IN ('submitted', 'done'));

-- +goose Down
ALTER TABLE at_tasks DROP COLUMN IF EXISTS dep_wait;
