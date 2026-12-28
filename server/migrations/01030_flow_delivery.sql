-- +goose Up
-- How a thread is delivered is set in its workflow only (#183, docs/v2/redesign.md §2): what followed
-- the project (follow) gets the project's value now, and nothing reads or writes at_projects.merge_policy
-- any more. The column stays, as at_threads.delivery does: the previous image (2.2.3) still reads it, so a
-- rollback only changes the image. A later migration drops both.

-- A workflow serves every project of its user: the strictest of their policies (manual, pr, auto).
UPDATE at_workflows w SET delivery = COALESCE((
    SELECT p.merge_policy FROM at_projects p
    WHERE p.user_id = w.user_id AND p.kind = 'project' AND NOT p.archived
    ORDER BY array_position(ARRAY['manual', 'pr', 'auto'], p.merge_policy) LIMIT 1), 'pr')
  WHERE w.delivery = 'follow';

-- 'follow' stays in the CHECK: the previous image writes it for a new workflow (the current one reads it as manual).
ALTER TABLE at_workflows ALTER COLUMN delivery SET DEFAULT 'pr';

-- The workflows recorded on a thread, ended ones too (they may be reopened).
UPDATE at_threads t SET flows = (
    SELECT jsonb_agg(CASE WHEN f.e->>'delivery' = 'follow' THEN jsonb_set(f.e, '{delivery}', to_jsonb(p.merge_policy)) ELSE f.e END ORDER BY f.n)
    FROM jsonb_array_elements(t.flows) WITH ORDINALITY f(e, n))
  FROM at_projects p
  WHERE p.id = t.project_id AND t.flows @> '[{"delivery": "follow"}]';

-- The head commit of a pull request the platform saw last, and since when: a new commit's checks are waited
-- for from its own appearance, not from the pull request's opening. NULL = none seen yet. The previous image ignores both.
ALTER TABLE at_thread_repos
  ADD COLUMN pr_head_sha     TEXT,
  ADD COLUMN pr_head_seen_at TIMESTAMPTZ;

-- +goose Down
ALTER TABLE at_thread_repos DROP COLUMN pr_head_sha, DROP COLUMN pr_head_seen_at;
-- Which values were follow is not kept: they stay as they are, and every one is valid before this migration.
ALTER TABLE at_workflows ALTER COLUMN delivery SET DEFAULT 'follow';
