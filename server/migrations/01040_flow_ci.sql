-- +goose Up
-- What a thread's lead does about GitHub CI is set in its workflow, next to its delivery (#188,
-- docs/v2/redesign.md §2); the platform enforces none of it, and nothing reads ci and gates in
-- at_projects.delivery, at_ci_watch, at_ci_runs and at_thread_repos.pr_head_* any more. They stay as they are: the previous image (2.2.4) still reads it, so a rollback only changes the image.
ALTER TABLE at_workflows
  ADD COLUMN ci TEXT NOT NULL DEFAULT 'checks' CHECK (ci IN ('checks', 'background', 'off')),
  -- The flow has no delivery step: the work done is the end. delivery is then report, which is what 2.2.4 does with it.
  ADD COLUMN no_delivery BOOLEAN NOT NULL DEFAULT false;

-- What each project had in effect: its own mode, else the admin default's, else checks (also for an unknown one).
CREATE TEMP TABLE project_ci ON COMMIT DROP AS
  SELECT p.id, p.user_id, p.kind = 'project' AND NOT p.archived AS counts,
    CASE WHEN m.mode IN ('background', 'off') THEN m.mode ELSE 'checks' END AS mode
  FROM at_projects p CROSS JOIN LATERAL (SELECT COALESCE(p.delivery->'ci'->>'mode',
    (SELECT s.value->'ci'->>'mode' FROM at_settings s WHERE s.key = 'delivery_default')) AS mode) m;

-- A workflow serves every project of its user: the strictest of theirs (checks, background, off).
UPDATE at_workflows w SET ci = COALESCE((
    SELECT p.mode FROM project_ci p WHERE p.user_id = w.user_id AND p.counts
    ORDER BY array_position(ARRAY['checks', 'background', 'off'], p.mode) LIMIT 1), 'checks');

-- The workflows recorded on a thread get its own project's, so its lead is asked what the project was set to; those of
-- ended threads too (they may be reopened). One that has a ci keeps it.
UPDATE at_threads t SET flows = (
    SELECT jsonb_agg(jsonb_build_object('ci', p.mode) || f.e ORDER BY f.n)
    FROM jsonb_array_elements(t.flows) WITH ORDINALITY f(e, n))
  FROM project_ci p
  WHERE p.id = t.project_id AND t.flows <> '[]';

-- +goose Down
UPDATE at_threads t SET flows = (
    SELECT jsonb_agg(f.e - 'ci' - 'no_delivery' ORDER BY f.n) FROM jsonb_array_elements(t.flows) WITH ORDINALITY f(e, n))
  WHERE t.flows <> '[]';
ALTER TABLE at_workflows DROP COLUMN no_delivery, DROP COLUMN ci;
