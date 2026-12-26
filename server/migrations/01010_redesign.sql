-- +goose Up
-- The redesign's data (#175, docs/v2/redesign.md): project goal and milestones, how a thread is
-- delivered, what changed since the user last looked, the observer, and more kinds of notifications.
-- Only additions (two constraints are loosened), so the previous image still runs on this schema.

-- goal: what the project is for (the coordinator's prompt, the observer's yardstick).
-- milestones_confirmed_at: NULL while the coordinator's first split is a draft the user has not confirmed.
-- observer: the daily check against the goal runs a model, so existing projects start with it off.
-- observer_since: when it could first compare: created, switched on, or given its goal (the first
-- daily check is the next morning's).
-- digest: the project takes part in the owner's daily digest.
-- roles_disabled: role keys its leads cannot spawn.  seen_at: when the owner last looked at it.
ALTER TABLE at_projects
  ADD COLUMN goal                    TEXT NOT NULL DEFAULT '',
  ADD COLUMN milestones_confirmed_at TIMESTAMPTZ,
  ADD COLUMN observer                BOOLEAN NOT NULL DEFAULT FALSE,
  ADD COLUMN observer_since          TIMESTAMPTZ NOT NULL DEFAULT now(),
  ADD COLUMN digest                  BOOLEAN NOT NULL DEFAULT TRUE,
  ADD COLUMN roles_disabled          TEXT[] NOT NULL DEFAULT '{}',
  ADD COLUMN seen_at                 TIMESTAMPTZ;
UPDATE at_projects SET goal = description WHERE btrim(description) <> '';

CREATE TABLE at_milestones (
  id         TEXT PRIMARY KEY,                                          -- ms_…
  project_id TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  pos        INT  NOT NULL,
  title      TEXT NOT NULL CHECK (title <> ''),
  done_when  TEXT NOT NULL DEFAULT '',
  status     TEXT NOT NULL DEFAULT 'todo' CHECK (status IN ('todo', 'doing', 'done')),
  done_at    TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_milestones_project ON at_milestones (project_id, pos);

-- status_since: NULL for a thread whose status has not changed since this migration.
-- flows: the workflows its lead works by, as recorded then: [{"id", "name", "delivery"}].
-- delivery: how the user wants this one thread delivered ('' = by its flows, then the project).
ALTER TABLE at_threads
  ADD COLUMN milestone_id TEXT REFERENCES at_milestones(id) ON DELETE SET NULL,
  ADD COLUMN goal         TEXT NOT NULL DEFAULT '',
  ADD COLUMN status_since TIMESTAMPTZ,
  ADD COLUMN flows        JSONB NOT NULL DEFAULT '[]',
  ADD COLUMN delivery     TEXT NOT NULL DEFAULT '' CHECK (delivery IN ('', 'pr', 'auto', 'manual', 'report'));
CREATE INDEX at_threads_milestone ON at_threads (milestone_id) WHERE milestone_id IS NOT NULL;

-- A flow's last step (交付), the one the platform carries out; follow = the project's merge_policy.
ALTER TABLE at_workflows
  ADD COLUMN delivery TEXT NOT NULL DEFAULT 'follow' CHECK (delivery IN ('follow', 'pr', 'auto', 'manual', 'report'));

-- What happened, one row per event the user may want to see: the project home reads those since
-- at_projects.seen_at, the inbox (动态) the kinds core.FeedKinds lists there. Kept 90 days.
-- project_id is NULL for the digest of every project; data: {"projects": [{"project_id", "text"}]};
-- title_text, detail_text in data: the platform's words as translatable messages (core.Words).
-- push_at: when it is due as a system notification (NULL: never), pushed_at: when it was dealt with.
CREATE TABLE at_feed (
  id         BIGSERIAL PRIMARY KEY,
  user_id    TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  project_id TEXT REFERENCES at_projects(id) ON DELETE CASCADE,
  thread_id  TEXT REFERENCES at_threads(id) ON DELETE CASCADE,
  kind       TEXT NOT NULL,
  title      TEXT NOT NULL,
  detail     TEXT NOT NULL DEFAULT '',
  url        TEXT NOT NULL DEFAULT '',
  data       JSONB NOT NULL DEFAULT '{}',
  push_at    TIMESTAMPTZ,
  pushed_at  TIMESTAMPTZ,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_feed_user ON at_feed (user_id, id DESC);
CREATE INDEX at_feed_project ON at_feed (project_id, created_at DESC) WHERE project_id IS NOT NULL;
CREATE INDEX at_feed_thread ON at_feed (thread_id) WHERE thread_id IS NOT NULL;
CREATE INDEX at_feed_push ON at_feed (push_at) WHERE push_at IS NOT NULL AND pushed_at IS NULL;
ALTER TABLE at_users ADD COLUMN feed_seen_at TIMESTAMPTZ;

-- One check of a project against its goal. inputs_hash: what it looked at (unchanged = skipped).
-- items: [{"title", "threads": [no], "status"}]. Kept 90 days, the latest completed one always.
CREATE TABLE at_observer_checks (
  id          TEXT PRIMARY KEY,                                         -- oc_…
  project_id  TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  trigger     TEXT NOT NULL CHECK (trigger IN ('daily', 'milestone')),
  status      TEXT NOT NULL DEFAULT 'running' CHECK (status IN ('running', 'completed', 'skipped', 'failed')),
  inputs_hash TEXT NOT NULL DEFAULT '',
  items       JSONB NOT NULL DEFAULT '[]',
  summary     TEXT NOT NULL DEFAULT '',
  error       TEXT NOT NULL DEFAULT '',
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  finished_at TIMESTAMPTZ
);
CREATE INDEX at_observer_checks_project ON at_observer_checks (project_id, created_at DESC);

-- What the observer raised (值得关注), once per problem: dedupe_key names it in the project. Rows
-- handed over or ignored stay with the project, so the same problem is not raised again; resolved
-- ones (the problem went away by itself) are deleted after 90 days.
CREATE TABLE at_observer_findings (
  id         TEXT PRIMARY KEY,                                          -- of_…
  project_id TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  thread_id  TEXT REFERENCES at_threads(id) ON DELETE CASCADE,
  source     TEXT NOT NULL CHECK (source IN ('rule', 'goal')),
  severity   TEXT NOT NULL DEFAULT 'normal' CHECK (severity IN ('normal', 'serious')),
  dedupe_key TEXT NOT NULL,
  title      TEXT NOT NULL,
  detail     TEXT NOT NULL DEFAULT '',
  data       JSONB NOT NULL DEFAULT '{}',                               -- title_text, detail_text: a rule's words as translatable messages
  status     TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'handed', 'ignored', 'resolved')),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (project_id, dedupe_key)
);
CREATE INDEX at_observer_findings_thread ON at_observer_findings (thread_id) WHERE thread_id IS NOT NULL;

-- The observer's session is a run without a thread: parent_kind observer, parent_id its check.
-- One per project at a time.
ALTER TABLE at_agent_runs ALTER COLUMN thread_id DROP NOT NULL;
ALTER TABLE at_agent_runs ADD CONSTRAINT at_agent_runs_parent CHECK ((thread_id IS NULL) = (parent_kind = 'observer'));
CREATE UNIQUE INDEX at_agent_runs_observer_live ON at_agent_runs (project_id)
  WHERE parent_kind = 'observer' AND status IN ('queued', 'starting', 'running', 'interrupted');

-- digest: {"enabled", "time"} in dnd.timezone; digest_at: when the last one was made or found empty.
ALTER TABLE at_user_notification_prefs
  ADD COLUMN digest    JSONB NOT NULL DEFAULT '{"enabled":true,"time":"09:00"}',
  ADD COLUMN digest_at TIMESTAMPTZ;
-- held_until: the quiet hours that kept a suppressed item back end then (NULL: suppressed for good).
ALTER TABLE at_notification_items ADD COLUMN held_until TIMESTAMPTZ;
CREATE INDEX at_notification_items_held ON at_notification_items (held_until) WHERE status = 'suppressed' AND held_until IS NOT NULL;
-- bundle_id: the iOS app the device registered from ('' = the configured one).
ALTER TABLE at_push_devices ADD COLUMN bundle_id TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE at_push_devices DROP COLUMN bundle_id;
ALTER TABLE at_notification_items DROP COLUMN held_until;
ALTER TABLE at_user_notification_prefs DROP COLUMN digest, DROP COLUMN digest_at;
DELETE FROM at_agent_runs WHERE thread_id IS NULL;
DROP INDEX at_agent_runs_observer_live;
ALTER TABLE at_agent_runs DROP CONSTRAINT at_agent_runs_parent, ALTER COLUMN thread_id SET NOT NULL;
DROP TABLE at_observer_findings;
DROP TABLE at_observer_checks;
ALTER TABLE at_users DROP COLUMN feed_seen_at;
DROP TABLE at_feed;
ALTER TABLE at_workflows DROP COLUMN delivery;
ALTER TABLE at_threads DROP COLUMN milestone_id, DROP COLUMN goal, DROP COLUMN status_since, DROP COLUMN flows, DROP COLUMN delivery;
DROP TABLE at_milestones;
ALTER TABLE at_projects DROP COLUMN goal, DROP COLUMN milestones_confirmed_at, DROP COLUMN observer, DROP COLUMN observer_since, DROP COLUMN digest,
  DROP COLUMN roles_disabled, DROP COLUMN seen_at;
