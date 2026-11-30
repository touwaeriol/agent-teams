-- +goose Up
-- Where a project's name (a session's title) came from, and whether a model is writing one (#83):
-- manual = typed by the user (kept: a generated title never replaces it); generated = written by
-- the title model; truncated = the first line of the session's first message; fallback = a session
-- started with attachments only. Existing rows are manual, so nothing renames them.
ALTER TABLE at_projects
  ADD COLUMN IF NOT EXISTS title_source TEXT NOT NULL DEFAULT 'manual'
    CHECK (title_source IN ('manual', 'generated', 'truncated', 'fallback')),
  ADD COLUMN IF NOT EXISTS title_state TEXT NOT NULL DEFAULT 'idle'
    CHECK (title_state IN ('idle', 'pending', 'failed'));

-- +goose Down
ALTER TABLE at_projects DROP COLUMN IF EXISTS title_state, DROP COLUMN IF EXISTS title_source;
