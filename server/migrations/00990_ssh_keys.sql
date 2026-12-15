-- +goose Up
-- SSH key list (#163, remote-servers.md §11.1, data-model.md §2.14): the user's private keys, kept
-- once and picked by servers. The private key is sealed here only (credvault.SSHKeyAAD(user_id, id):
-- not bound to a host, one key serves many servers), stored without a passphrase (an uploaded
-- key is opened with its passphrase and re-encoded; the passphrase is never kept).
CREATE TABLE at_ssh_keys (
  id              TEXT PRIMARY KEY,                                           -- sk_…
  user_id         TEXT NOT NULL REFERENCES at_users(id) ON DELETE CASCADE,
  name            TEXT NOT NULL CHECK (name <> '' AND length(name) <= 80),
  kind            TEXT NOT NULL CHECK (kind IN ('ed25519', 'rsa', 'ecdsa')),
  bits            INT  NOT NULL DEFAULT 0,                                    -- rsa modulus, ecdsa curve, ed25519 256
  fingerprint     TEXT NOT NULL,                                              -- SHA256:… of the public key
  public_key      TEXT NOT NULL,                                              -- authorized_keys line
  cred_ciphertext BYTEA NOT NULL,                                             -- AES-256-GCM(DEK, JSON {private_key}): OpenSSH PEM without passphrase
  cred_nonce      BYTEA NOT NULL,
  wrapped_dek     BYTEA NOT NULL,
  dek_nonce       BYTEA NOT NULL,
  kek_id          TEXT  NOT NULL,
  has_passphrase  BOOLEAN NOT NULL DEFAULT FALSE,                             -- the uploaded file had one (display only)
  generated       BOOLEAN NOT NULL DEFAULT FALSE,                             -- made by the platform
  created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
  CONSTRAINT at_ssh_keys_name UNIQUE (user_id, name),
  CONSTRAINT at_ssh_keys_fingerprint UNIQUE (user_id, fingerprint)           -- one row per key
);

-- A private_key server points at its key. Deleting the key leaves the server without one (it cannot
-- connect until the user picks another). The store only links keys of the server's own user.
ALTER TABLE at_remote_servers ADD COLUMN ssh_key_id TEXT REFERENCES at_ssh_keys(id) ON DELETE SET NULL;
CREATE INDEX at_remote_servers_ssh_key ON at_remote_servers (ssh_key_id) WHERE ssh_key_id IS NOT NULL;

-- Key servers carry no inline credential; until the ssh-key-migration job has run, older private_key
-- servers still keep theirs (sealed with ServerAAD) and the gateway reads either.
ALTER TABLE at_remote_servers
  ALTER COLUMN cred_ciphertext DROP NOT NULL, ALTER COLUMN cred_nonce DROP NOT NULL,
  ALTER COLUMN wrapped_dek DROP NOT NULL, ALTER COLUMN dek_nonce DROP NOT NULL, ALTER COLUMN kek_id DROP NOT NULL,
  ADD CONSTRAINT at_remote_servers_cred CHECK (
    auth_kind = 'private_key' OR (cred_ciphertext IS NOT NULL AND ssh_key_id IS NULL));

-- +goose Down
-- Fails (NOT NULL) once a server keeps its key only in at_ssh_keys: restore from a backup then.
ALTER TABLE at_remote_servers DROP CONSTRAINT at_remote_servers_cred,
  ALTER COLUMN cred_ciphertext SET NOT NULL, ALTER COLUMN cred_nonce SET NOT NULL,
  ALTER COLUMN wrapped_dek SET NOT NULL, ALTER COLUMN dek_nonce SET NOT NULL, ALTER COLUMN kek_id SET NOT NULL;
ALTER TABLE at_remote_servers DROP COLUMN ssh_key_id;
DROP TABLE at_ssh_keys;
