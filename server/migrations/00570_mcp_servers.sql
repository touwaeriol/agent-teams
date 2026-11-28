-- +goose Up
-- Skills and MCP servers, two levels only (docs/v2/mcp-servers.md): the user's library (at_skills,
-- at_mcp_servers) and the roles that tick what their employees bring (at_roles.skills,
-- at_roles.mcp_servers, by name). Session open sends the ticked servers in session.open.mcp_servers.
--   icon                 '' (a letter tile) or a data: URL of a small image
--   at_mcp_servers       transport stdio (command, args, env) or http / sse (url, headers);
--                        env / headers hold only the keys (values ''): every value is in sealed,
--                        a credvault envelope of {"env": {...}, "headers": {...}} with AAD
--                        credvault.McpAAD(user, id), never returned;
--                        read_only: a reading server, the only kind read-only sessions (leads) get
ALTER TABLE at_skills ADD COLUMN IF NOT EXISTS icon TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS at_mcp_servers (
  id          TEXT PRIMARY KEY,                   -- mcp_…
  user_id     TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  name        TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  icon        TEXT NOT NULL DEFAULT '',
  transport   TEXT NOT NULL CHECK (transport IN ('stdio', 'http', 'sse')),
  command     TEXT NOT NULL DEFAULT '',
  args        JSONB NOT NULL DEFAULT '[]',
  env         JSONB NOT NULL DEFAULT '{}',
  url         TEXT NOT NULL DEFAULT '',
  headers     JSONB NOT NULL DEFAULT '{}',
  sealed      JSONB,
  read_only   BOOLEAN NOT NULL DEFAULT FALSE,
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  UNIQUE (user_id, name)
);

ALTER TABLE at_roles ADD COLUMN IF NOT EXISTS mcp_servers TEXT[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE at_roles DROP COLUMN IF EXISTS mcp_servers;
DROP TABLE IF EXISTS at_mcp_servers;
ALTER TABLE at_skills DROP COLUMN IF EXISTS icon;
