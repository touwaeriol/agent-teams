-- +goose Up
-- Auto-compaction threshold in tokens (#157): a role's own (at_roles) over the user's default for
-- every role (at_users); NULL = inherit, and with neither set the runtime's default. Replaces the
-- role's context_limit / compact_in_task_pct / compact_between_pct / clear_after_tasks, which stay
-- in the table but are no longer read.
ALTER TABLE at_roles ADD COLUMN IF NOT EXISTS compact_at_tokens INT;
ALTER TABLE at_users ADD COLUMN IF NOT EXISTS compact_at_tokens INT;

-- +goose Down
ALTER TABLE at_roles DROP COLUMN IF EXISTS compact_at_tokens;
ALTER TABLE at_users DROP COLUMN IF EXISTS compact_at_tokens;
