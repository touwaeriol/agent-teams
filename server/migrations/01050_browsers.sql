-- +goose Up
-- The employees' browsers (#191, docs/v2/browser.md §3). The rows say what exists and who may use it; the containers
-- are the browser service's, which knows them by id only.
CREATE TABLE at_browsers (
  id              TEXT PRIMARY KEY,
  user_id         TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  project_id      TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  thread_id       TEXT REFERENCES at_threads(id) ON DELETE CASCADE,
  conversation_id TEXT REFERENCES at_conversations(id) ON DELETE CASCADE,
  kind            TEXT NOT NULL CHECK (kind IN ('project', 'task', 'session', 'incognito')),
  name            TEXT NOT NULL DEFAULT '',
  phase           TEXT NOT NULL DEFAULT 'starting' CHECK (phase IN ('starting', 'queued', 'live', 'idle', 'failed')),
  error           TEXT NOT NULL DEFAULT '',
  setup           JSONB NOT NULL DEFAULT '{}',
  -- The proxy address with its password (credvault); setup.proxy is the same address without it.
  proxy_sealed    JSONB,
  external        BOOLEAN NOT NULL DEFAULT false,
  last_used_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  closed_at       TIMESTAMPTZ,
  -- A project's browser belongs to no conversation, every other one to exactly one.
  CHECK ((kind = 'project') = (conversation_id IS NULL))
);
CREATE UNIQUE INDEX at_browsers_one_project ON at_browsers (project_id) WHERE kind = 'project' AND closed_at IS NULL;
CREATE UNIQUE INDEX at_browsers_one_session ON at_browsers (conversation_id) WHERE kind = 'session' AND closed_at IS NULL;
CREATE INDEX at_browsers_project ON at_browsers (project_id, created_at);
CREATE INDEX at_browsers_conversation ON at_browsers (conversation_id) WHERE closed_at IS NULL;

-- Whose tab is whose, kept so a console restart does not orphan them.
CREATE TABLE at_browser_tabs (
  browser_id      TEXT NOT NULL REFERENCES at_browsers(id) ON DELETE CASCADE,
  target_id       TEXT NOT NULL,
  -- NULL: the user opened it. No foreign key: a deleted session must not turn its tab into the user's.
  session_id      TEXT,
  conversation_id TEXT NOT NULL REFERENCES at_conversations(id) ON DELETE CASCADE,
  owner_label     TEXT NOT NULL DEFAULT '',
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (browser_id, target_id)
);
CREATE INDEX at_browser_tabs_session ON at_browser_tabs (session_id) WHERE session_id IS NOT NULL;
CREATE INDEX at_browser_tabs_conversation ON at_browser_tabs (conversation_id);

-- Host names the project's browser is signed in to; never a cookie.
CREATE TABLE at_browser_sites (
  project_id   TEXT NOT NULL REFERENCES at_projects(id) ON DELETE CASCADE,
  site         TEXT NOT NULL,
  signed_in_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id, site)
);

-- Deleted projects whose profile (cookies) the browser service still has: no foreign key, they outlive the rows.
CREATE TABLE at_browser_left_profiles (
  project_id TEXT PRIMARY KEY,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

ALTER TABLE at_projects
  ADD COLUMN browser_default TEXT NOT NULL DEFAULT 'project' CHECK (browser_default IN ('project', 'task')),
  ADD COLUMN browser_external_sealed JSONB,
  ADD COLUMN browser_external_at TIMESTAMPTZ;

-- Every member role gets the built-in browser skill (the user agreed); 16 = roles.MaxSkills.
UPDATE at_roles SET skills = array_append(skills, 'browser')
  WHERE tier = 'member' AND NOT 'browser' = ANY (skills) AND cardinality(skills) < 16;

-- +goose Down
-- Loses at_browser_left_profiles: finish that list first (browser.md §10), or those profiles stay with the browser service.
-- Also takes the skill from roles whose user ticked it later: the previous version does not know it and refuses to save them.
UPDATE at_roles SET skills = array_remove(skills, 'browser') WHERE 'browser' = ANY (skills);
ALTER TABLE at_projects DROP COLUMN browser_external_at, DROP COLUMN browser_external_sealed, DROP COLUMN browser_default;
DROP TABLE at_browser_left_profiles;
DROP TABLE at_browser_sites;
DROP TABLE at_browser_tabs;
DROP TABLE at_browsers;
