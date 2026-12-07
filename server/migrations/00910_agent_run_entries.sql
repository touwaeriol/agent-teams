-- +goose Up
-- A sub-agent run's conversation (#141): instructions and messages to it, its thinking, tool calls
-- (input, then output and outcome filled in place) and replies, for the run drawer. Runs only: the
-- lead's and coordinator's conversations stay in at_messages.
CREATE TABLE at_agent_run_entries (
    id          BIGSERIAL PRIMARY KEY,
    run_id      TEXT NOT NULL REFERENCES at_agent_runs(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,
    role        TEXT NOT NULL DEFAULT '',
    author      TEXT NOT NULL DEFAULT '',
    content     TEXT NOT NULL DEFAULT '',
    tool        TEXT NOT NULL DEFAULT '',
    category    TEXT NOT NULL DEFAULT '',
    tool_use_id TEXT NOT NULL DEFAULT '',
    summary     TEXT NOT NULL DEFAULT '',
    input       TEXT NOT NULL DEFAULT '',
    output      TEXT NOT NULL DEFAULT '',
    ok          BOOLEAN,
    duration_ms INT,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_agent_run_entries_run ON at_agent_run_entries (run_id, id);
CREATE INDEX at_agent_run_entries_tool ON at_agent_run_entries (run_id, tool_use_id) WHERE tool_use_id <> '';

-- +goose Down
DROP TABLE IF EXISTS at_agent_run_entries;
