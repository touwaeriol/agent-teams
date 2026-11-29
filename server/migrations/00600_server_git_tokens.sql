-- +goose Up
-- Short-lived GitHub App tokens the platform installed on a remote server for a member session
-- (server_git_access): the sealed token (to revoke it), where it was written, and when it is cleaned
-- up (file removed, token revoked). No foreign keys: a token outlives its session and server rows
-- until it is revoked.
CREATE TABLE at_server_git_tokens (
  id           TEXT PRIMARY KEY,
  user_id      TEXT NOT NULL,
  project_id   TEXT NOT NULL,
  session_id   TEXT NOT NULL,
  employee     TEXT NOT NULL DEFAULT '',
  server_id    TEXT NOT NULL,
  server_name  TEXT NOT NULL,
  repo         TEXT NOT NULL,
  write        BOOLEAN NOT NULL DEFAULT FALSE,
  path         TEXT NOT NULL DEFAULT '',
  token_sealed TEXT NOT NULL DEFAULT '',
  expires_at   TIMESTAMPTZ NOT NULL,
  cleaned_at   TIMESTAMPTZ,
  clean_error  TEXT NOT NULL DEFAULT '',
  created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX at_server_git_tokens_open ON at_server_git_tokens (expires_at) WHERE cleaned_at IS NULL;

-- +goose Down
DROP TABLE at_server_git_tokens;
