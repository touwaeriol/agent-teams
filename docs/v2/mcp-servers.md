# MCP servers and secrets

Two levels only (decided 2026-11-28):

1. **The user's library**: skills (`at_skills`), MCP servers (`at_mcp_servers`) and secrets
   (`at_secrets`), all scoped by user id. Nothing in the library is on by default.
2. **Roles tick what their employees bring**: `at_roles.skills` and `mcp_servers` (MCP servers by
   name, like skills). There is no project level.

Plugins were retired the same day: the routes, the role field and the session wiring are gone.
`at_plugins`, `at_plugin_versions` and `at_roles.plugins` stay in the schema, unread, until a later
migration drops them (that drop loses data, so it waits for an explicit go-ahead).

Nothing is installed on nodes: everything rides along with `session.open`.

## Tables (migration 00570)

- `at_secrets(user_id, name, sealed)`: `name` matches `^[A-Z][A-Z0-9_]{0,63}$`; `sealed` is a credvault
  envelope with AAD `credvault.SecretAAD(user, name)`. Values are at most 16 KB, 100 per user, and are
  **never returned** by any route.
- `at_mcp_servers(user_id, name, description, transport, command, args, env, url, headers, read_only)`:
  `transport` is `stdio` (command, args, env) or `http` / `sse` (url, headers). Names are lower-case
  (`^[a-z0-9][a-z0-9_-]{0,47}$`), never `platform` or `plugin_*` (the daemon's own names). 50 per user.
  `read_only` marks a server that only reads; read-only sessions (leads, review roles) get only those.
- `at_roles.mcp_servers TEXT[]`: at most 16; the coordinator ticks none. Renaming a server rewrites the
  roles that tick it; deleting it removes it from them.

## Routes

| Route | What |
| --- | --- |
| `GET /api/mcp-servers` | the library, each with the `roles` that tick it and its `missing_secrets` |
| `POST /api/mcp-servers`, `PUT/DELETE /api/mcp-servers/{id}` | edit the library |
| `GET /api/secrets` | `{secrets: [{name, set, updated_at, used_by}], ready}`; names referenced but not set appear with `set: false` |
| `PUT /api/secrets/{name}` | set a value (`{value}`); 503 when the vault has no key |
| `DELETE /api/secrets/{name}` | remove it |

## Session open

`orchestrator.addMcpServers` runs after the skills are added:

- `${secret:NAME}` in `env` and `headers` is replaced with the opened secret. A server with a missing secret is left out and logged (`缺少密钥 NAME`).
- A read-only session gets only `read_only` servers (`可写的 MCP 服务器不给只读会话`); a solo lead
  writes, so it gets them all.
- The servers go in `session.open.mcp_servers` (`map[name]McpServer`, McpServer = PluginMcpServer +
  `read_only`). Claude's `allowed_tools` gets `mcp__<name>__*` for each reading server.

The daemon (`node/src/sessions/plugins.ts`, `standaloneServers`) turns them into a pseudo plugin with
no directory, so every runtime reuses the daemon's plugin MCP wiring (kept for this): Claude `mcpServers`, Codex `mcp_servers`
(`default_tools_approval_mode: "approve"` for reading servers), Antigravity ACP `mcpServers`. Older
daemons ignore the field.
