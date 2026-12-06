-- +goose Up
-- Roles carry no tier limits any more (#125): what the coordinator and the lead got implicitly
-- becomes explicit configuration. platform_only is the coordinator's platform-tools-only profile;
-- the coordinator becomes platform_only and the lead read_only, in the templates (and project
-- copies), the employees' copies of their role and thread snapshots. A session's employee (spec
-- solo) is a lead that writes, so it is left as it is.
ALTER TABLE at_roles ADD COLUMN IF NOT EXISTS platform_only BOOLEAN NOT NULL DEFAULT FALSE;

UPDATE at_roles SET platform_only = TRUE WHERE tier = 'coordinator';
UPDATE at_roles SET read_only = TRUE WHERE tier = 'lead' AND NOT read_only;

UPDATE at_employees SET spec = jsonb_set(spec, '{platform_only}', 'true')
 WHERE tier = 'coordinator' AND jsonb_typeof(spec) = 'object';
UPDATE at_employees SET spec = jsonb_set(spec, '{read_only}', 'true')
 WHERE tier = 'lead' AND jsonb_typeof(spec) = 'object' AND COALESCE(spec->>'solo', 'false') <> 'true'
   AND COALESCE(spec->>'read_only', 'false') <> 'true';

UPDATE at_threads SET roles_snapshot = (
    SELECT jsonb_agg(CASE WHEN r->>'tier' = 'lead' AND COALESCE(r->>'solo', 'false') <> 'true'
                          THEN jsonb_set(r, '{read_only}', 'true') ELSE r END ORDER BY i)
      FROM jsonb_array_elements(roles_snapshot) WITH ORDINALITY AS e(r, i))
 WHERE jsonb_typeof(roles_snapshot) = 'array'
   AND jsonb_path_exists(roles_snapshot, '$[*] ? (@.tier == "lead" && !(@.solo == true) && !(@.read_only == true))');

-- +goose Down
-- read_only stays as written (the lead was read-only before as well); platform_only goes.
UPDATE at_employees SET spec = spec - 'platform_only' WHERE jsonb_typeof(spec) = 'object';
ALTER TABLE at_roles DROP COLUMN IF EXISTS platform_only;
