-- +goose Up
-- Servers reached through another server, and port forwards in the access log (#180,
-- docs/v2/remote-servers.md §5.9, §5.10). Only additions, so the previous image still runs on this
-- schema (it ignores via_server_id and dials the address directly).

-- via_server_id: the jump server the console logs in to first; NULL = dialled directly. One hop, same
-- owner (checked in the store). NO ACTION, not SET NULL: without its jump server the console would
-- dial an address of someone's inner network itself. Deleting the user still removes both rows.
ALTER TABLE at_remote_servers
  ADD COLUMN via_server_id TEXT REFERENCES at_remote_servers(id),
  ADD CONSTRAINT at_remote_servers_via_self CHECK (via_server_id <> id);
CREATE INDEX at_remote_servers_via ON at_remote_servers (via_server_id) WHERE via_server_id IS NOT NULL;

-- forward: one direct-tcpip channel (ssh -J / -W / -L) through the gateway.
ALTER TABLE at_ssh_audit DROP CONSTRAINT at_ssh_audit_kind_check,
  ADD CONSTRAINT at_ssh_audit_kind_check CHECK (kind IN ('connect', 'disconnect', 'exec', 'shell', 'subsystem',
    'forward', 'denied', 'auth_fail', 'host_key_mismatch', 'test'));

-- +goose Down
-- NOT VALID keeps the forward rows already written.
ALTER TABLE at_ssh_audit DROP CONSTRAINT at_ssh_audit_kind_check,
  ADD CONSTRAINT at_ssh_audit_kind_check CHECK (kind IN ('connect', 'disconnect', 'exec', 'shell', 'subsystem',
    'denied', 'auth_fail', 'host_key_mismatch', 'test')) NOT VALID;
-- The same address dialled directly may be another machine: its host key has to be confirmed again.
UPDATE at_remote_servers SET host_key = '', host_key_fp = '', host_key_mac = NULL, host_key_confirmed_at = NULL
 WHERE via_server_id IS NOT NULL;
ALTER TABLE at_remote_servers DROP COLUMN via_server_id;
