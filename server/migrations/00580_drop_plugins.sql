-- +goose Up
-- Plugins were retired (docs/v2/mcp-servers.md): nothing reads these since 00570. Dropping them
-- loses the uploaded plugin packages; approved by the user on 2026-11-28.
DROP TABLE IF EXISTS at_plugin_versions;
DROP TABLE IF EXISTS at_plugins;
ALTER TABLE at_roles DROP COLUMN IF EXISTS plugins;

-- +goose Down
-- Brings the empty schema back (as 00080 made it); the dropped data does not come back.
ALTER TABLE at_roles ADD COLUMN IF NOT EXISTS plugins TEXT[] NOT NULL DEFAULT '{}';
CREATE TABLE IF NOT EXISTS at_plugins (
  id          TEXT PRIMARY KEY,
  user_id     TEXT REFERENCES at_users(id) ON DELETE CASCADE,
  name        TEXT NOT NULL,
  enabled     BOOLEAN NOT NULL DEFAULT TRUE,
  latest      INT NOT NULL DEFAULT 0,
  created_by  TEXT NOT NULL DEFAULT '',
  created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS at_plugins_user_name ON at_plugins (user_id, name) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS at_plugins_builtin_name ON at_plugins (name) WHERE user_id IS NULL;
CREATE TABLE IF NOT EXISTS at_plugin_versions (
  plugin_id        TEXT NOT NULL REFERENCES at_plugins(id) ON DELETE CASCADE,
  version          INT  NOT NULL,
  manifest_version TEXT NOT NULL DEFAULT '',
  description      TEXT NOT NULL DEFAULT '',
  files            JSONB NOT NULL,
  contents         JSONB NOT NULL,
  size             INT  NOT NULL,
  sha256           TEXT NOT NULL,
  created_by       TEXT NOT NULL DEFAULT '',
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  PRIMARY KEY (plugin_id, version)
);
