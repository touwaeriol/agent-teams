-- +goose Up
-- Sub-agent runs (#119, docs/v2/subagents.md): every spawn_agent opens one independent run of an
-- employee or role definition; the run, not an employee, owns its session, branch and credentials.
-- handle is the thread-local a<n>; spec is the AgentSpec snapshot taken at spawn.
CREATE TABLE IF NOT EXISTS at_agent_runs (
    id            TEXT PRIMARY KEY,
    thread_id     TEXT NOT NULL REFERENCES at_threads(id) ON DELETE CASCADE,
    project_id    TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
    user_id       TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
    handle        TEXT NOT NULL,
    parent_kind   TEXT NOT NULL DEFAULT 'lead',
    parent_id     TEXT NOT NULL DEFAULT '',
    def_kind      TEXT NOT NULL,
    def_name      TEXT NOT NULL,
    spec          JSONB NOT NULL DEFAULT '{}',
    node_id       TEXT REFERENCES at_nodes(id) ON DELETE SET NULL,
    session_id    TEXT,
    title         TEXT NOT NULL DEFAULT '',
    instruction   TEXT NOT NULL,
    inputs        JSONB NOT NULL DEFAULT '{}',
    attachments   JSONB NOT NULL DEFAULT '[]',
    repos         JSONB NOT NULL DEFAULT '[]',
    read_only     BOOLEAN NOT NULL DEFAULT FALSE,
    branch        TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued','starting','running','interrupted','completed','failed','cancelled','timed_out')),
    queue_reason  TEXT NOT NULL DEFAULT '',
    result        JSONB,
    delivered_at  TIMESTAMPTZ,
    output_schema JSONB,
    group_tag     TEXT NOT NULL DEFAULT '',
    timeout_min   INT NOT NULL DEFAULT 120,
    timeout_at    TIMESTAMPTZ,
    warned_at     TIMESTAMPTZ,
    attempts      INT NOT NULL DEFAULT 0,
    error_kind    TEXT NOT NULL DEFAULT '',
    progress      TEXT NOT NULL DEFAULT '',
    usage         JSONB NOT NULL DEFAULT '{}',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at    TIMESTAMPTZ,
    finished_at   TIMESTAMPTZ,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (thread_id, handle)
);
-- Concurrency counts and the queue: the runs not in a final state, per project and per thread.
CREATE INDEX IF NOT EXISTS at_agent_runs_active ON at_agent_runs (project_id, thread_id, created_at)
    WHERE status IN ('queued','starting','running','interrupted');
-- Results still to deliver to the lead (delivered_at NULL after a final state).
CREATE INDEX IF NOT EXISTS at_agent_runs_undelivered ON at_agent_runs (thread_id)
    WHERE delivered_at IS NULL AND status IN ('completed','failed','cancelled','timed_out');

-- A session belongs to exactly one subject: an employee (employee_id) or a run (run_id).
ALTER TABLE at_agent_sessions ALTER COLUMN employee_id DROP NOT NULL;
ALTER TABLE at_agent_sessions ADD COLUMN IF NOT EXISTS run_id TEXT REFERENCES at_agent_runs(id) ON DELETE CASCADE;
ALTER TABLE at_agent_sessions ADD CONSTRAINT at_agent_sessions_subject
    CHECK ((employee_id IS NULL) <> (run_id IS NULL));
CREATE UNIQUE INDEX IF NOT EXISTS at_agent_sessions_run_live
    ON at_agent_sessions (run_id) WHERE run_id IS NOT NULL AND state <> 'closed';

-- Per-project switch (off by default) and the per-thread cap on runs not in a final state.
ALTER TABLE at_projects ADD COLUMN IF NOT EXISTS subagents BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE at_projects ADD COLUMN IF NOT EXISTS agent_runs_per_thread INT NOT NULL DEFAULT 8;

-- +goose Down
ALTER TABLE at_projects DROP COLUMN IF EXISTS agent_runs_per_thread;
ALTER TABLE at_projects DROP COLUMN IF EXISTS subagents;
DELETE FROM at_agent_sessions WHERE run_id IS NOT NULL;
DROP INDEX IF EXISTS at_agent_sessions_run_live;
ALTER TABLE at_agent_sessions DROP CONSTRAINT IF EXISTS at_agent_sessions_subject;
ALTER TABLE at_agent_sessions DROP COLUMN IF EXISTS run_id;
ALTER TABLE at_agent_sessions ALTER COLUMN employee_id SET NOT NULL;
DROP TABLE IF EXISTS at_agent_runs;
