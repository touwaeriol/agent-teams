-- +goose Up
-- The user's MCP servers and secrets (docs/v2/mcp-servers.md). Two levels only: the user's library
-- (these tables, plus at_skills / at_plugins) and the roles that tick what their employees bring
-- (at_roles.mcp_servers, by name, like skills). Session open replaces ${secret:NAME} in env and
-- headers with the opened secret and sends the servers in session.open.mcp_servers.
--   at_secrets.sealed   credvault envelope (JSON), AAD = credvault.SecretAAD(user, name); never returned
--   at_mcp_servers      transport stdio (command, args, env) or http / sse (url, headers);
--                       read_only: a reading server, the only kind read-only sessions (leads) get
CREATE TABLE IF NOT EXISTS at_secrets (
  id         TEXT PRIMARY KEY,                    -- sec_…
  user_id    TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  name       TEXT NOT NULL,
  sealed     JSONB NOT NULL,
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, name)
);

CREATE TABLE IF NOT EXISTS at_mcp_servers (
  id          TEXT PRIMARY KEY,                   -- mcp_…
  user_id     TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  name        TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  transport   TEXT NOT NULL CHECK (transport IN ('stdio', 'http', 'sse')),
  command     TEXT NOT NULL DEFAULT '',
  args        JSONB NOT NULL DEFAULT '[]',
  env         JSONB NOT NULL DEFAULT '{}',
  url         TEXT NOT NULL DEFAULT '',
  headers     JSONB NOT NULL DEFAULT '{}',
  read_only   BOOLEAN NOT NULL DEFAULT FALSE,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, name)
);

ALTER TABLE at_roles ADD COLUMN IF NOT EXISTS mcp_servers TEXT[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE at_roles DROP COLUMN IF EXISTS mcp_servers;
DROP TABLE IF EXISTS at_mcp_servers;
DROP TABLE IF EXISTS at_secrets;
