-- +goose Up
-- Independent execution and panel reviews (#93): a task may be bound to one agent of its role and
-- a model, belong to an independent execution group, be a meeting's attendance task, or work on a
-- panel branch; a group review records its verdict. at_meetings holds the live review meetings
-- (start_meeting / end_meeting), at_panels the panel branches that absorb a group's candidates.
ALTER TABLE at_tasks
  ADD COLUMN IF NOT EXISTS agent         TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS model         TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS task_group    TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS meeting_id    TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS target_branch TEXT NOT NULL DEFAULT '',
  ADD COLUMN IF NOT EXISTS verdict       TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS at_tasks_group ON at_tasks (conversation_id, task_group) WHERE task_group <> '';

CREATE TABLE IF NOT EXISTS at_meetings (
  conversation_id TEXT NOT NULL REFERENCES at_conversations(id) ON DELETE CASCADE,
  id            TEXT NOT NULL,
  topic         TEXT NOT NULL,
  main_task_id  TEXT,
  refs          JSONB NOT NULL DEFAULT '[]',
  dropped       JSONB NOT NULL DEFAULT '[]',
  wait_for      JSONB NOT NULL DEFAULT '[]',
  participants  JSONB NOT NULL,
  writer        JSONB NOT NULL,
  host          JSONB NOT NULL,
  lander        TEXT NOT NULL DEFAULT '',
  state         TEXT NOT NULL DEFAULT 'waiting'
                CHECK (state IN ('waiting','gathering','open','closing','done','cancelled','timeout')),
  max_minutes   INT NOT NULL DEFAULT 30 CHECK (max_minutes BETWEEN 1 AND 60),
  max_turns     INT NOT NULL DEFAULT 4 CHECK (max_turns BETWEEN 1 AND 8),
  gather_min    INT NOT NULL DEFAULT 15 CHECK (gather_min BETWEEN 1 AND 60),
  opened_at     TIMESTAMPTZ,
  deadline      TIMESTAMPTZ,
  last_said_at  TIMESTAMPTZ,
  result        JSONB,
  record_id     TEXT NOT NULL DEFAULT '',
  created_by    TEXT NOT NULL,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (conversation_id, id)
);
CREATE INDEX IF NOT EXISTS at_meetings_live ON at_meetings (state) WHERE state NOT IN ('done','cancelled','timeout');

CREATE TABLE IF NOT EXISTS at_panels (
  conversation_id TEXT NOT NULL REFERENCES at_conversations(id) ON DELETE CASCADE,
  branch      TEXT NOT NULL,
  meeting_id  TEXT NOT NULL DEFAULT '',
  groups      JSONB NOT NULL,
  state       TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open','merged','dropped')),
  ready       BOOLEAN NOT NULL DEFAULT false,
  absorb      TEXT NOT NULL DEFAULT '' CHECK (absorb IN ('','pending','queued')),
  remote_err  TEXT NOT NULL DEFAULT '',
  attempts    INT NOT NULL DEFAULT 0,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (conversation_id, branch)
);
CREATE INDEX IF NOT EXISTS at_panels_pending ON at_panels (conversation_id) WHERE NOT ready OR absorb = 'pending';

-- +goose Down
DROP TABLE IF EXISTS at_panels;
DROP TABLE IF EXISTS at_meetings;
DROP INDEX IF EXISTS at_tasks_group;
ALTER TABLE at_tasks
  DROP COLUMN IF EXISTS agent,
  DROP COLUMN IF EXISTS model,
  DROP COLUMN IF EXISTS task_group,
  DROP COLUMN IF EXISTS meeting_id,
  DROP COLUMN IF EXISTS target_branch,
  DROP COLUMN IF EXISTS verdict;
