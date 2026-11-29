-- +goose Up
-- When the built-in workflow templates were added to the user's library (workflows.Seed, on the
-- first read of the library after this): NULL = not yet. Set once, so a template the user deletes
-- later is not added again.
ALTER TABLE at_users ADD COLUMN IF NOT EXISTS workflows_seeded_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE at_users DROP COLUMN IF EXISTS workflows_seeded_at;
