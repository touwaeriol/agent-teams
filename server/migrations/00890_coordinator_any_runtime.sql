-- +goose Up
-- The coordinator may run on any runtime since 87a72f93 (Codex and Antigravity restrict it by
-- their own means), but 00010's unnamed CHECK (NOT (tier = 'coordinator' AND runtime <> 'claude'))
-- was left behind: saving such a coordinator failed with a 500.
ALTER TABLE at_roles DROP CONSTRAINT IF EXISTS at_roles_check;

-- +goose Down
UPDATE at_roles SET runtime = 'claude' WHERE tier = 'coordinator' AND runtime <> 'claude';
ALTER TABLE at_roles ADD CONSTRAINT at_roles_check CHECK (NOT (tier = 'coordinator' AND runtime <> 'claude'));
