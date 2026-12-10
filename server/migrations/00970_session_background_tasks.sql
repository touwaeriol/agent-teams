-- +goose Up
-- Background tasks (Claude run_in_background shells and agents) still running in the session's
-- process, as its node last reported them (session.state background_tasks, #155): the daemon does
-- not park such a session and the runtime wakes the lead itself when one ends, so the platform's
-- stall reminders stay out. 0 when the process is not live.
ALTER TABLE at_agent_sessions ADD COLUMN IF NOT EXISTS background_tasks INT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE at_agent_sessions DROP COLUMN IF EXISTS background_tasks;
