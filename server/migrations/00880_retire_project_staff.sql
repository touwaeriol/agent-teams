-- +goose Up
-- Project staff is retired (#127): members are only role definitions and every spawn_agent starts
-- a run, so the project-level member rows (thread_id NULL, tier member; a session's employee, spec
-- solo, is a lead and not touched) go inactive and keep their history read-only. Their sessions
-- that are still open are closed; a node that still runs one closes it when it reports its
-- sessions (Reconcile closes what the database closed).
UPDATE at_tool_calls SET status = 'cancelled', finished_at = now()
 WHERE status IN ('running', 'waiting') AND session_id IN (
       SELECT s.id FROM at_agent_sessions s JOIN at_employees e ON e.id = s.employee_id
        WHERE s.state <> 'closed' AND e.tier = 'member' AND e.thread_id IS NULL
          AND NOT COALESCE((e.spec->>'solo')::boolean, FALSE));

UPDATE at_agent_sessions s SET state = 'closed', closed_at = now(), close_reason = 'employee_removed'
  FROM at_employees e
 WHERE e.id = s.employee_id AND s.state <> 'closed' AND e.tier = 'member' AND e.thread_id IS NULL
   AND NOT COALESCE((e.spec->>'solo')::boolean, FALSE);

UPDATE at_employees SET active = FALSE
 WHERE tier = 'member' AND thread_id IS NULL AND active
   AND NOT COALESCE((spec->>'solo')::boolean, FALSE);

-- +goose Down
-- Not reversible: which members were active before is not kept (re-activating every member would
-- bring back retired ones). Nothing to undo in the schema.
SELECT 1;
