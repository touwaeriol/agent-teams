-- +goose Up
-- A sub-agent run's conversation leaves PostgreSQL (#165, protocol.md §4.13): its node archives it
-- at the run's end into the object store (gzip JSONL at transcript_key, kept until
-- transcript_expires_at, then blobgc deletes it and clears both). The entries kept since #141
-- (00910) are dropped with their table: older runs show the pieced-together conversation.
DROP TABLE IF EXISTS at_agent_run_entries;
ALTER TABLE at_agent_runs ADD COLUMN transcript_key TEXT, ADD COLUMN transcript_expires_at TIMESTAMPTZ;
CREATE INDEX at_agent_runs_transcript_expiry ON at_agent_runs (transcript_expires_at) WHERE transcript_expires_at IS NOT NULL;

-- +goose Down
-- The dropped entries do not come back: the table is made again empty (00910).
DROP INDEX IF EXISTS at_agent_runs_transcript_expiry;
ALTER TABLE at_agent_runs DROP COLUMN IF EXISTS transcript_key, DROP COLUMN IF EXISTS transcript_expires_at;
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
