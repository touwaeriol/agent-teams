-- +goose Up
-- Sessions are named from the first # heading of the employee's reply (#83), no longer by a title
-- model: its running state and the admin's model settings go. title_source stays.
ALTER TABLE at_projects DROP COLUMN IF EXISTS title_state;
DELETE FROM at_settings WHERE key = 'title_model';

-- +goose Down
-- The column comes back idle; the deleted title model settings do not (set them up again).
ALTER TABLE at_projects
  ADD COLUMN IF NOT EXISTS title_state TEXT NOT NULL DEFAULT 'idle'
    CHECK (title_state IN ('idle', 'pending', 'failed'));
