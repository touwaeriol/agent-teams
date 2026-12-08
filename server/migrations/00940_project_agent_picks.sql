-- +goose Up
-- A project's agent choices (#151): coordinator_pick is the coordinator's agent, model and effort
-- (kept: switching the coordinator in its conversation writes it), lead_pick the one new threads'
-- leads start on ({agent: '' = auto, the lead role's enabled agents by load}). Both are
-- {agent, model, effort} (store.AgentPick). They replace the model overrides coordinator_model,
-- thread_model, thread_codex_model and thread_effort, which stay (unread) until their data may go;
-- members and sub-agent runs no longer take a project override.
--
-- Old values: coordinator_pick is the coordinator's #143 switch when it has one (its agent and
-- model), else the user's coordinator role's first enabled agent (the built-in role's: claude)
-- with coordinator_model when that agent's runtime runs it, else the first enabled agent that
-- does, else no model. lead_pick is the lead role's first enabled Claude agent with thread_model,
-- else (no thread_model or no such agent) its first enabled Codex agent with thread_codex_model,
-- else auto; its effort is thread_effort (none on a Codex agent: Codex takes no role effort).
-- Coordinators without a switch are pinned to their coordinator_pick.
ALTER TABLE at_projects ADD COLUMN coordinator_pick JSONB NOT NULL DEFAULT '{}',
    ADD COLUMN lead_pick JSONB NOT NULL DEFAULT '{}';

CREATE TEMP TABLE pick_agents AS
SELECT p.id AS project_id, t.tier, a.ord, a.agent, a.agent->>'id' AS id, a.agent->>'runtime' AS runtime,
    COALESCE((a.agent->>'enabled')::boolean, false) AS enabled
FROM at_projects p
CROSS JOIN (VALUES ('coordinator'), ('lead')) AS t(tier)
CROSS JOIN LATERAL (
    SELECT x.agent, x.ord FROM at_roles r, jsonb_array_elements(r.agents) WITH ORDINALITY AS x(agent, ord)
    WHERE r.user_id = p.user_id AND r.project_id IS NULL AND r.tier = t.tier
    UNION ALL -- no role of the tier: the built-in one (a single Claude agent, id claude)
    SELECT '{"id":"claude","runtime":"claude","enabled":true}'::jsonb, 1
    WHERE NOT EXISTS (SELECT 1 FROM at_roles r WHERE r.user_id = p.user_id AND r.project_id IS NULL AND r.tier = t.tier)
) AS a;

-- runtimes.Runtime.Runs: a model naming another runtime's family is refused.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION pg_temp.runs(rt text, m text) RETURNS boolean LANGUAGE sql IMMUTABLE AS $$
    SELECT m = '' OR CASE rt
        WHEN 'claude' THEN lower(m) !~ '^(gpt-|o1|o3|o4|codex|gemini)'
        WHEN 'codex' THEN lower(m) !~ '^(claude|opus|sonnet|haiku|fable|gemini)'
        ELSE true END
$$;
-- +goose StatementEnd

UPDATE at_projects p SET coordinator_pick = COALESCE(
    (SELECT jsonb_build_object('agent', e.pin_agent->>'id', 'model', e.model, 'effort', '')
        FROM at_employees e WHERE e.project_id = p.id AND e.tier = 'coordinator' AND e.pin_agent IS NOT NULL LIMIT 1),
    (SELECT jsonb_build_object('agent', a.id,
            'model', CASE WHEN pg_temp.runs(a.runtime, p.coordinator_model) THEN p.coordinator_model ELSE '' END, 'effort', '')
        FROM pick_agents a WHERE a.project_id = p.id AND a.tier = 'coordinator'
        ORDER BY a.enabled DESC, pg_temp.runs(a.runtime, p.coordinator_model) DESC, a.ord LIMIT 1),
    '{"agent":"","model":"","effort":""}');

UPDATE at_projects p SET lead_pick = COALESCE(
    (SELECT jsonb_build_object('agent', a.id, 'model', CASE a.runtime WHEN 'claude' THEN p.thread_model ELSE p.thread_codex_model END,
            'effort', CASE a.runtime WHEN 'claude' THEN COALESCE(p.thread_effort, '') ELSE '' END) -- Codex takes no role effort
        FROM pick_agents a WHERE a.project_id = p.id AND a.tier = 'lead' AND a.enabled
            AND ((a.runtime = 'claude' AND p.thread_model <> '') OR (a.runtime = 'codex' AND p.thread_codex_model <> ''))
        ORDER BY a.runtime = 'claude' DESC, a.ord LIMIT 1),
    jsonb_build_object('agent', '', 'model', '', 'effort', COALESCE(p.thread_effort, '')));

-- Coordinators without a #143 switch run their coordinator_pick from now on: pinned to it (a
-- snapshot of the role template's agent, as orchestrator.PinNew does) with its model.
UPDATE at_employees e SET pin_agent = a.agent || jsonb_build_object('enabled', true, 'since', now()),
    model = p.coordinator_pick->>'model'
FROM at_projects p, pick_agents a
WHERE e.project_id = p.id AND e.tier = 'coordinator' AND e.pin_agent IS NULL
    AND a.project_id = p.id AND a.tier = 'coordinator' AND a.id = p.coordinator_pick->>'agent';
DROP FUNCTION pg_temp.runs(text, text);
DROP TABLE pick_agents;

-- +goose Down
ALTER TABLE at_projects DROP COLUMN coordinator_pick, DROP COLUMN lead_pick;
