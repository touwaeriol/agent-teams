-- +goose Up
-- A sub-agent run's session is reached by a thread's delete twice: through its run (run_id,
-- CASCADE) and through thread_id (SET NULL). When the session row was written earlier in the same
-- transaction (sessions closed before the delete), PostgreSQL re-checks run_id on the SET NULL
-- update against the run just deleted and refuses it (23503). Sessions of a deleted thread go with
-- it instead: the lead's and the runs' rows are deleted anyway, and no member works across
-- threads any more (#119).
ALTER TABLE at_agent_sessions DROP CONSTRAINT IF EXISTS at_agent_sessions_thread_id_fkey,
  ADD CONSTRAINT at_agent_sessions_thread_id_fkey FOREIGN KEY (thread_id) REFERENCES at_threads(id) ON DELETE CASCADE;

-- +goose Down
ALTER TABLE at_agent_sessions DROP CONSTRAINT IF EXISTS at_agent_sessions_thread_id_fkey,
  ADD CONSTRAINT at_agent_sessions_thread_id_fkey FOREIGN KEY (thread_id) REFERENCES at_threads(id) ON DELETE SET NULL;
