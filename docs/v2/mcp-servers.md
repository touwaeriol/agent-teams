# Skills and MCP servers

Two levels only (decided 2026-11-28):

1. **The user's library**: skills (`at_skills`) and MCP servers (`at_mcp_servers`), scoped by user
   id. Nothing in the library is on by default.
2. **Roles tick what their employees bring**: `at_roles.skills` and `mcp_servers` (by name). There is
   no project level.

Plugins were retired the same day: the routes, the role field and the session wiring are gone.
`at_plugins`, `at_plugin_versions` and `at_roles.plugins` stay in the schema, unread, until a later
migration drops them (that drop loses data, so it waits for an explicit go-ahead).

Nothing is installed on nodes: everything rides along with `session.open`.

## Settings page (技能与 MCP)

One list with a 全部 / 技能 / MCP 服务器 filter, each row an icon, the name, a source line and the
description. Which roles bring an item is shown only in the role dialog, never here.

- **Skills are uploaded, never edited online.** Upload a folder (or a zip); uploading the same name
  again replaces its files and keeps its id and icon. The detail view shows the files read-only.
- **MCP servers are configured as JSON**, the `.mcp.json` shape (`{"mcpServers": {name: {command,
  args, env} | {type, url, headers}}}`). The web parses it and saves one server per entry; editing
  shows one server's JSON with its values as `••••••`.
- **Icons**: `''` draws a letter tile (the web has its own pictures for the shipped built-ins), or a
  data URL of a PNG / JPEG / WebP / SVG image of at most 256 KB (`internal/icon`).

## Tables (migration 00570)

- `at_skills.icon`.
- `at_mcp_servers(user_id, name, description, icon, transport, command, args, env, url, headers,
  sealed, read_only)`: `transport` is `stdio` (command, args, env) or `http` / `sse` (url, headers).
  Names are lower-case (`^[a-z0-9][a-z0-9_-]{0,47}$`), never `platform` or `plugin_*` (the daemon's
  own names); 50 per user. `env` / `headers` keep only the keys; **every value** is in `sealed`, a
  credvault envelope of `{"env", "headers"}` with AAD `credvault.McpAAD(user, id)`, never returned.
  `read_only` marks a server that only reads; read-only sessions (leads, review roles) get only those.
- `at_roles.mcp_servers TEXT[]`: at most 16; the coordinator ticks none. Renaming a server rewrites the
  roles that tick it; deleting it removes it from them.

## Routes

| Route | What |
| --- | --- |
| `GET /api/skills` | built-in and uploaded skills (`icon`, `file_count`) |
| `POST /api/skills` | upload (zip or files); the same name again replaces it |
| `GET /api/skill-files?name=` | one skill's files, to read |
| `PUT /api/skills/{id}/icon`, `PUT /api/admin/skills/{id}/icon` | change an icon |
| `GET /api/mcp-servers` | `{servers, ready}`; env / header values show as `••••••`; `ready` false = no vault key |
| `POST /api/mcp-servers`, `PUT/DELETE /api/mcp-servers/{id}` | edit the library; a value sent as `••••••` keeps the stored one; 503 when values need a vault that has no key |

## Session open

`orchestrator.addMcpServers` runs after the skills are added:

- The sealed values are opened into `env` / `headers`. A server whose values do not open is left out
  and logged.
- A read-only session gets only `read_only` servers; a solo lead writes, so it gets them all.
- The servers go in `session.open.mcp_servers` (`map[name]McpServer`, McpServer = PluginMcpServer +
  `read_only`). Claude's `allowed_tools` gets `mcp__<name>__*` for each reading server.

The daemon (`node/src/sessions/plugins.ts`, `standaloneServers`) turns them into a pseudo plugin with
no directory, so every runtime reuses the daemon's plugin MCP wiring (kept for this): Claude
`mcpServers`, Codex `mcp_servers` (`default_tools_approval_mode: "approve"` for reading servers),
Antigravity `.agents/mcp_config.json` of the session sidecar (stdio and http; sse is not supported). Older daemons ignore the field.
