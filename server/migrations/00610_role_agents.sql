-- +goose Up
-- A role lists its agent configurations (#70): each entry has its own runtime, model and
-- candidate nodes and can be switched off; the same runtime may appear several times (Claude
-- with opus on node A, Claude with sonnet on node B). Every new session takes the (agent, node)
-- pair with the lowest load score over the enabled entries (orchestrator.pickNode). Existing
-- roles get one entry per runtime, id = the runtime id, with the role's model of that runtime
-- and the role's node_ids (store.Role.AgentList derives the same list from a role snapshot taken
-- before this migration). runtime / runtimes / models / model / node_ids stay, derived from the
-- enabled entries (roles.Normalize) for older readers.
-- at_employees.agent_id is the entry the employee's latest session runs (store.Role.Agent
-- resolves it, falling back to the first enabled entry of the employee's runtime).
ALTER TABLE at_roles ADD COLUMN agents JSONB NOT NULL DEFAULT '[]';
UPDATE at_roles r SET agents = (
    SELECT COALESCE(jsonb_agg(jsonb_build_object('id', u.rt, 'runtime', u.rt,
        'model', CASE WHEN u.ord = 1 THEN COALESCE(r.model, '') ELSE COALESCE(r.models->>u.rt, '') END,
        'node_ids', to_jsonb(COALESCE(r.node_ids, '{}'::text[])), 'enabled', true) ORDER BY u.ord), '[]'::jsonb)
    FROM unnest(CASE WHEN cardinality(r.runtimes) > 0 THEN r.runtimes ELSE ARRAY[r.runtime] END) WITH ORDINALITY AS u(rt, ord));
ALTER TABLE at_employees ADD COLUMN agent_id TEXT NOT NULL DEFAULT '';
UPDATE at_employees SET agent_id = runtime;

-- +goose Down
ALTER TABLE at_employees DROP COLUMN agent_id;
ALTER TABLE at_roles DROP COLUMN agents;
