-- +goose Up
-- Workflows switch on or off by default (docs/v2/workflows.md): at_workflows.is_default (only the
-- list order, at most one per user) becomes enabled_by_default, TRUE for every existing flow so
-- projects that picked nothing keep following all of them. A project stores its adjustments to
-- the defaults instead of a pick list, so a flow whose default changes reaches every project
-- that did not adjust it:
--   workflows_enabled   flows off by default that the project turned on
--   workflows_disabled  flows on by default that the project turned off
-- Old picks convert to: {} → no adjustment; {none} → every flow of the owner turned off; ids →
-- the owner's flows not picked turned off (picked ids that no longer exist are dropped).
DROP INDEX IF EXISTS at_workflows_default;
ALTER TABLE at_workflows RENAME COLUMN is_default TO enabled_by_default;
ALTER TABLE at_workflows ALTER COLUMN enabled_by_default SET DEFAULT TRUE;
UPDATE at_workflows SET enabled_by_default = TRUE;

ALTER TABLE at_projects
  ADD COLUMN IF NOT EXISTS workflows_enabled TEXT[] NOT NULL DEFAULT '{}',
  ADD COLUMN IF NOT EXISTS workflows_disabled TEXT[] NOT NULL DEFAULT '{}';
UPDATE at_projects p SET workflows_disabled = (
  SELECT COALESCE(array_agg(w.id ORDER BY w.name), '{}') FROM at_workflows w
  WHERE w.user_id = p.user_id AND ('none' = ANY(p.workflows) OR w.id <> ALL(p.workflows)))
WHERE cardinality(p.workflows) > 0;
ALTER TABLE at_projects DROP COLUMN workflows;

-- +goose Down
-- Back to a pick list: every flow followed → {}, none → {none}, else the followed ids by name.
ALTER TABLE at_projects ADD COLUMN IF NOT EXISTS workflows TEXT[] NOT NULL DEFAULT '{}';
UPDATE at_projects p SET workflows = (
  SELECT CASE
    WHEN count(*) FILTER (WHERE f.followed) = count(*) THEN '{}'::text[]
    WHEN count(*) FILTER (WHERE f.followed) = 0 THEN '{none}'::text[]
    ELSE array_agg(f.id ORDER BY f.name) FILTER (WHERE f.followed) END
  FROM (SELECT w.id, w.name, (w.enabled_by_default AND w.id <> ALL(p.workflows_disabled)) OR w.id = ANY(p.workflows_enabled) AS followed
        FROM at_workflows w WHERE w.user_id = p.user_id) f);
ALTER TABLE at_projects DROP COLUMN workflows_enabled, DROP COLUMN workflows_disabled;

UPDATE at_workflows SET enabled_by_default = FALSE;
ALTER TABLE at_workflows ALTER COLUMN enabled_by_default SET DEFAULT FALSE;
ALTER TABLE at_workflows RENAME COLUMN enabled_by_default TO is_default;
CREATE UNIQUE INDEX IF NOT EXISTS at_workflows_default ON at_workflows (user_id) WHERE is_default;
