-- +goose Up
-- Review gates are gone with the task mechanism (#119): read-only is the role's read_only alone and
-- gate no longer means anything. Roles with gate review / decision were read-only by default, so
-- they become read_only explicitly, in the templates, the employees' copies and thread snapshots.
-- The gate column stays (data only; nothing reads it).
UPDATE at_roles SET read_only = TRUE WHERE gate IN ('review','decision') AND NOT read_only;

UPDATE at_employees SET spec = jsonb_set(spec, '{read_only}', 'true')
 WHERE spec->>'gate' IN ('review','decision') AND COALESCE(spec->>'read_only', 'false') <> 'true';

UPDATE at_threads SET roles_snapshot = (
    SELECT jsonb_agg(CASE WHEN r->>'gate' IN ('review','decision') THEN jsonb_set(r, '{read_only}', 'true') ELSE r END ORDER BY i)
      FROM jsonb_array_elements(roles_snapshot) WITH ORDINALITY AS e(r, i))
 WHERE jsonb_typeof(roles_snapshot) = 'array'
   AND jsonb_path_exists(roles_snapshot, '$[*] ? (@.gate == "review" || @.gate == "decision")');

-- +goose Down
-- Nothing to undo: the read_only values written match what gate implied before.
SELECT 1;
