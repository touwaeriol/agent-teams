# agent-teams v2 control plane (`/server`)

Go module `github.com/touwaeriol/agent-teams/server`, one binary `atctl`.
Spec: `docs/v2/architecture.md` (§3.1, §4, §5.1, §10, §12, §14), `docs/v2/data-model.md`, `docs/v2/api.md`.
The Python v1 platform is retired: v2 took over its database in place (one-shot cut-over,
architecture.md §14) and `00120_drop_v1` removed what only v1 used. Protocol 2 only.

The foundation (accounts, admin, projects, Git connections and the GitHub App, nodes, role
templates, office layouts, the node installer and the web app) and the orchestration engines
(node gateway, orchestrator, scheduler, tools, approvals, status/events/SSE, delivery) that
plug into it through the extension points below; see "Orchestration" at the end.

## Layout

```
cmd/atctl/            serve | migrate | healthcheck | openapi | admin
  wire.go             THE place where orchestration plugs into the HTTP server
migrations/           goose SQL migrations (embedded), runner, production v1 schema test fixture
internal/config/      env → Config, slog JSON logger
internal/auth/        scrypt (v1 format), sha256 tokens, Fernet SecretBox (v1 compatible,
                      key rotation), signed OAuth state (v1 compatible)
internal/store/       GORM models of the goose tables, pool (GORM on pgx), transactions, raw-SQL
                      helpers; every user query scoped by user_id
internal/kv/          Valkey (valkey-go) wrapper + in-memory twin, fixed-window rate limiter
internal/github/      REST client, App JWT, App credentials (at_settings.github_app),
                      installation token cache (memory + sealed in Valkey, keyed by repos+permissions)
internal/office/      layout registry: OFFICE_DIR files (fsnotify, 300 ms debounce) +
                      at_office_layouts, extends merge, schema + structural validation
internal/roles/       role templates: validation, defaults, YAML view
internal/platform/    extension interfaces (NodeRegistry, Events, Hooks) + no-op defaults
internal/httpapi/     Gin + huma v2 (humagin) routes, session/CSRF + Casbin middleware, install-node.sh, SPA
internal/testdb/      fresh database per test from TEST_DATABASE_URL
  orchestration (wired in cmd/atctl/wire.go through internal/engine):
internal/core/        orchestration data layer: rows, views (api.md §2), Tx with the project
                      event seq (at_events ∪ at_status_events), after-commit hints, savepoints
internal/fanout/      realtime hints: local subscribers + Valkey PSUBSCRIBE relay
internal/nodegw/      WS /nodes/connect: auth, hello/welcome, outbox (at_node_commands) with
                      seq/ack/replay/expiry/superseded, inbound dedup + ack, ownership checks
  nodetest/           fake daemon (protocol 2 over a real WebSocket) for tests
internal/status/      employee state machine (§11.3), debounce, at_employee_status
internal/orchestrator/ coordinator, threads (limit/queue/pause), sessions (open/release/
                      resume/handoff/reconcile), session.open per tier (§6.1), prompts + memory
internal/scheduler/   task pool: claim by role (SKIP LOCKED), gates, retries, nudges, plan ticks
internal/approvals/   policy order (deny list → skip → thread auto → rules → card), answers
internal/toolsvc/     all 28 platform tools, idempotent tool.call, blocking calls
internal/delivery/    push jobs, merge queue (trial branches, CI, fast-forward), PR, accept,
                      cleanup, deliverables, cred.request, CI detection / setup PR
internal/ghops/       project-scoped GitHub REST (narrowed App tokens or PAT)
internal/events/      SSE: project/user streams with Last-Event-ID replay, session live output
internal/orchapi/     REST + SSE routes of api.md §1, §3.2–3.5, §3.11, §3.13
internal/engine/      composition, node message router, platform.Hooks; end-to-end tests
```

## Commands

```
atctl migrate up|status|version      # DATABASE_URL; run before serve (compose "migrate" service)
atctl serve                          # refuses to start if the database is behind the binary
atctl healthcheck                    # GET http://127.0.0.1:$PORT/healthz, exit 1 unless 200
atctl openapi > web/src/api/openapi.json
atctl admin reset-password EMAIL [PASSWORD]   # no PASSWORD: random one, must be changed at login
atctl admin reseal                   # re-encrypt sealed PATs and App secrets with the first key
```

## Environment

| Variable | Meaning |
| --- | --- |
| `DATABASE_URL` | required (no in-memory mode) |
| `AGENT_TEAMS_PUBLIC_URL` (or `PUBLIC_URL`) | required; install commands, GitHub App URLs, Secure cookies on https |
| `AGENT_TEAMS_SECRET_KEY` / `AGENT_TEAMS_SECRET_KEYS=new,old` | Fernet key(s), same derivation as v1 |
| `VALKEY_URL` | optional; without it rate limits and the token cache stay in-process |
| `BIND` (0.0.0.0), `PORT` (3001) | listen address |
| `OFFICE_DIR` (or `OFFICE_LAYOUT_DIR`) | `*.json` layouts, `assets/`; a built-in default is always there |
| `WEB_DIR` | built web app (`index.html`, `assets/`), SPA fallback |
| `NODE_DIST_DIR` (/srv/node-dist) | daemon tarballs served at `/node/dist/` |
| `AGENT_TEAMS_ADMIN_EMAILS` | these emails register as admin (first user always does) |
| `GITHUB_WEBHOOK_SECRET` | optional override of the App's webhook secret |
| `GITHUB_API_URL` / `GITHUB_WEB_URL` | optional REST / web base (GitHub Enterprise, or `deploy/e2e/localgh.mjs` in local end-to-end tests) |
| `LOG_LEVEL` | debug, info (default), warn, error |

## Tests

No local Go needed; everything runs in docker:

```
server/scripts/test.sh            # gofmt check, go vet, go test ./... with throwaway postgres:17 + valkey:9
server/scripts/test.sh -run TestGitHubAppFlow -v
```

Without `TEST_DATABASE_URL` / `TEST_VALKEY_URL` the integration tests skip and the unit tests
still run. Notable tests:

- `migrations`: up on an empty DB; up on the production v1 schema (`testdata/v1_schema.sql`,
  pg_dump -s) with v1 rows; the baseline changes nothing (column/index/constraint snapshot
  identical), accounts/projects/nodes/Git connections survive, and only the v1 elements dropped on
  purpose (00110, 00120) disappear. One test per data-moving migration (00070, 00096, 00097,
  00110, 00120).
- `internal/auth`: `testdata/v1_vectors.json` was produced by the real v1 Python modules
  (`secrets.py`, `security.py`, `credentials.py`): Fernet ciphertexts, a scrypt hash, a token
  hash and a signed state all verify in Go; Go ciphertexts decrypt in Python.
- `internal/httpapi`: end-to-end over HTTP against PostgreSQL with a fake GitHub (accounts,
  CSRF, v1 sessions, projects, memory, PAT + App flow + webhook, nodes, roles, office, admin,
  static, install script). `install_script_test.go` runs `install-node.sh` in a fake HOME with
  stub `node`/`npm`/`curl`/`systemctl` (fresh install, upgrade keeping node.env, rollback, refusals).
- `cmd/atctl`: `web/src/api/openapi.json` must equal `atctl openapi` (regenerate with
  `UPDATE_OPENAPI=1`).

Image: `docker build -f server/Dockerfile -t agent-teams-server .` (repository root as
context; `server/Dockerfile.dockerignore` limits it). Stages: web (Vite) → node daemon
tarball (`node/ npm run pack`) → `atctl` → debian-slim with git.

## Security behaviour

- Session cookie `agent_teams_session` (HttpOnly, SameSite=Lax, Secure on https), `at_sessions`
  stores sha256(token) exactly like v1, so v1 sessions keep working. 30 days, slid back to 30
  when fewer than 7 remain; expired rows are deleted daily.
- CSRF: every cookie-authenticated non-GET request needs `X-CSRF-Token` equal to the session's
  `csrf_secret` (also sent as the non-HttpOnly cookie `agent_teams_csrf`, generated on the first
  request of sessions created by v1). Bearer requests, `/auth/login`, `/auth/register` and the
  signed GitHub webhook are exempt. (One-shot cut-over → the P6 rule from §10.1 applies now.)
- Rate limits: login/register 10/min/IP, node creation 10/hour/user (429 + Retry-After).
- Audit (`at_audit_log`): login, register, password change/reset, role change, user create/delete,
  node create/rotate/delete/isolated, Git connection add/delete, GitHub App create/delete,
  auto-approve toggle, skip-permissions on, settings, office layout save/delete.
- `must_change_password` (admin reset, or an account an admin created with it — the default)
  blocks `/api/*` except `/api/me`, `/api/me/password`.
- `POST /api/admin/users` (admin only, ignores `registration_open`): creates an account with
  an optional display name and role; without `password` the server generates one and answers
  it once as `temp_password`. The audit entry `user_create` records email, role,
  `generated_password` and `must_change_password`, never the password. The access log line
  holds only method, path, status, duration and IP — no request bodies.

## Extension points (for the orchestration engines)

Everything is wired in `cmd/atctl/wire.go`:

```go
func wire(d httpapi.Deps) httpapi.Deps {
    d.Nodes = gateway            // platform.NodeRegistry
    d.Events = publisher         // platform.Events
    d.Hooks = engines            // platform.Hooks
    d.Extensions = append(d.Extensions, func(api huma.API, r gin.IRoutes) {
        r.GET("/nodes/connect", gin.WrapF(gateway.ServeWS)) // also /nodes/v2/connect
        huma.Register(api, huma.Operation{...}, threads.Create)
    })
    return d
}
```

`openapi` calls `wire` with `d.Store == nil`: wiring may build objects and register routes
but must not do I/O. Routes added in `Extensions` run behind the session/CSRF middleware and
share the OpenAPI document (regenerate `web/src/api/openapi.json` afterwards).

## Authorization (Casbin)

`internal/httpapi/authz/model.conf` + `policy.csv` are embedded in the binary. The gin
middleware enforces (subject, gin route template, method) after the session middleware, with
**one explicit policy line per route and method** (exact match, no prefixes): a route without
a line is denied to everyone. Subjects: `anonymous` (no session), `node` (no session but a
Bearer token: a daemon; the handler still verifies it is a node token), or the signed-in
user's **id**, which reaches `user` or `admin` through its grouping rule (admin < user <
anonymous inherit; node inherits anonymous plus the `node-token` set). A denied
caller without a session gets 401 `unauthorized`, a signed-in one 403 (`admin_required` under
`/api/admin/`, else `forbidden`). `cmd/atctl/authz_test.go` builds the server exactly as `serve`
wires it and fails when a route has no line, a line names no route, or any of the four
subjects gets other than its group's access (public, node, user, admin).

Ownership is not a Casbin decision: handlers load rows scoped to the caller's user id
(`store.ProjectOf(userID, …)`, `core.ThreadOfUser`, `ownDeliverable`, `ownSchedule`, …) and
answer 404 for anyone else's.

### Roles live in `casbin_rule`

The route lines and the role hierarchy are code (policy.csv); which role a user holds is data,
and it lives **only** in Casbin's own table `casbin_rule` (standard adapter layout: `id`,
`ptype`, `v0`…`v5`, unique index on all seven), one row per user: `g, <user id>, admin|user`.
There is no `at_users.role` (migration `00110` copied it into `casbin_rule` once and dropped
it), no trigger and no second copy.

- `authzAdapter` (`internal/httpapi/authz_adapter.go`) is a small custom Casbin adapter:
  `LoadPolicy` = embedded policy.csv + the `g` rows of `casbin_rule` read through the store's
  GORM handle; auto-save writes only `g` rows (a `p` write is refused). The table comes from the
  goose migration and is never auto-migrated (that is why `gorm-adapter` is not used: it would
  also need the embedded lines merged in and drags every SQL driver along).
- Every change goes through the enforcer API in the same request: registration
  (`AddGroupingPolicy`: first user and `AGENT_TEAMS_ADMIN_EMAILS` → admin, else user; if that
  fails the new account row is removed again), `POST /api/admin/users` (same, with the role
  the administrator picked), `PATCH /api/admin/users/{id}` with `role`
  (`UpdateGroupingPolicy`), `DELETE /api/admin/users/{id}` (`RemoveFilteredGroupingPolicy`,
  before the account row is deleted), and `atctl admin set-role EMAIL admin|user`. The cache
  of decisions is cleared after each change, so the user's next request already sees it.
- `UserView.role` and `requireAdmin` read the role from the enforcer (`principal.Role` is
  resolved with the session). A user id with no rule is shown as `user` but denied every
  user route (fail closed).
- Several console replicas: each applies its own changes at once and reloads the policy every
  10 s (`Server.RunAuthz`, started by `serve`), so a change made on another replica — or by
  `atctl admin set-role` — takes effect everywhere within 10 s. A periodic reload was chosen
  over a Valkey watcher because it also heals missed messages and needs no subscription.
`engine/isolation_test.go` sweeps every route that names a row with a second user (404 or a
refused body, nothing changed, lists and node attachment fetches do not leak) and checks that
every write refuses a cookie session without `X-CSRF-Token`; `httpapi/artifacthost_test.go`
checks that the file origin serves nothing but `/files/`.

| Interface / helper | Used by the REST layer for | Default |
| --- | --- | --- |
| `platform.NodeRegistry.Status(id)` | `online`, `since`, version, runtimes, capacity, session counts in `GET /api/nodes` | offline |
| `.Disconnect(ctx, id, reason)` | token rotation, node delete, user deactivate/delete | no-op |
| `.Configure(ctx, node)` | `PATCH /api/nodes/{id}` → `node.config` | no-op |
| `.Upgrade` / `.Drain` | `POST /api/nodes/{id}/upgrade|drain` (409 `node_offline` on `platform.ErrNodeOffline`) | offline |
| `platform.Events.Project(ctx, pid, type, payload)` | `memory` events, `layout` events (fan-out to projects using a layout) | log |
| `platform.Events.User(ctx, uid, type, payload)` | `project` events (create/update/delete) | log |
| `platform.Hooks.ProjectCreated(ctx, p, firstMessage)` | `first_message` of `POST /api/projects` → coordinator | no-op |
| `.ProjectDeleting(ctx, uid, pid)` | close sessions, `git.purge` before the rows go | no-op |
| `.UserCutOff(ctx, uid)` | deactivate/delete user: close sessions, cancel waits | no-op |
| `.NodeDeleting(ctx, uid, nodeID)` | reassign employees before the node row goes | no-op |
| `.GitHubEvent(ctx, event, payload)` | verified webhook deliveries (`check_run`, `pull_request`, …) | no-op |
| `httpapi.CurrentUser/RequireUser/RequireAdmin/Fail/StoreError` | shared auth and `{detail, code}` errors in extension handlers | — |
| `store.Store` (`Tx`, `NodeByToken`, `Roles`, `ProjectOf`, …) | node WS auth by sha256 token, role snapshots | — |
| `github.Tokens.Installation(ctx, id, TokenRequest{Repositories, Permissions})` | narrowed tokens for `cred.request` and push jobs (pass the same instance via `Deps.Tokens`) | — |
| `office.Registry.Get(id)` / `office.LooksOf` | office snapshot, employee looks | — |
| `store.Store.EnsurePartitions` | event partitions (already run daily by `serve`) | — |

Tables for the engines (`at_threads`, `at_employees`, `at_agent_sessions`, `at_events`, …)
are created by the migrations here; their queries belong to the orchestration packages.

## Deviations from the spec

- No Python proxy, no `/internal/*`, no `platform_version` routing, no `legacy_guard` check in
  migrations (one-shot cut-over); `00120_drop_v1` dropped `platform_version`, `at_teams`, the v1
  conversations and the other v1-only columns.
- `go.mod` says `go 1.26.0`: the current huma, goose, x/crypto releases require it (spec: 1.25).
- GitHub: a small hand-written REST client (`internal/github`) instead of go-github +
  ghinstallation; same behaviour as v1 `github.py`, plus pagination and narrowed tokens.
- GORM (on the pgx pool) instead of sqlc; goose SQL migrations stay the only schema source
  (no AutoMigrate). The few statements GORM's builder cannot express (UNION event streams,
  CTE upserts, `UPDATE … RETURNING`, `DISTINCT ON`) are hand-written SQL through `Raw`/`Exec`.
- Web app: Vue 3 + Element Plus (`/web`), replacing the React app with the same screens and API.
- Office validation: JSON Schema + size, furniture count and required built-in looks.
  The geometric checks of office-layout.md §6.3 (references, nav connectivity, walls) are
  not implemented in Go yet.
- Runtime image is debian-slim (git included) rather than distroless.
- `/metrics`, OTel, `Idempotency-Key` and the orchestration endpoints of api.md are out of scope here.
- Added columns: `at_users.must_change_password`, `at_git_connections.account_type` (org vs user
  installation settings URL). Added endpoint `GET /api/office/layout?project=` (layout in effect).
- `node_release` in admin settings is omitted (not `null`) when unset; PATCH bodies clear nullable
  numbers with `clear_*` flags as in v1 (`clear_max_nodes`, `clear_max_active_sessions`, …).
- Role `sort` is the position in the list on `PUT /api/roles`.

## Orchestration

`cmd/atctl/wire.go` builds `engine.New(...)` and sets `Deps.Nodes` (the gateway), `Deps.Events`
(the event hub), `Deps.Hooks` and the `orchapi` extension; `serve` runs `engine.Start` (Valkey
relay, scheduler loop, merge/PR loop, approval timeout sweep — the two loops run only in the
replica holding their PostgreSQL advisory lock).

Flow of a request (all state in PostgreSQL, node commands through the outbox):

```
POST /api/conversations/{coordinator}/messages
  → orchestrator.Deliver: message + session.open(first_message) on the least loaded node
  ← session.opened → tool check (§10.2) → session.release
  ← tool.call open_thread → thread (queued) + employees from the role snapshot → running
  → lead: git.prepare + session.open(brief)            ← tool.call update_plan / spawn_agent
  → agentrun: run a1 (queued → starting) → git.prepare thread/<no>/agent/a1 + session.open(brief) → running
  ← approval.request → approvals policy → lead "[Permission request …]" → review_permission (or ask_user → card)
  ← tool.call report_result (run) → turn ends → git.push job ← git.result → completed
    → result event to the lead "[Agent a1 · completed] …"
  ← tool.call merge_branch a1 → trial merge (+ CI) → fast-forward the thread branch → run branch deleted
  ← tool.call open_pr → PR + deliverable → review → accept → merge → done → cleanup
```

Tests: `go test ./internal/engine` runs the control plane against PostgreSQL/Valkey with the
fake daemon (`nodegw/nodetest`) and a fake GitHub: `TestThreadEndToEnd` (user message →
coordinator `open_thread` → lead `spawn_agent` → the run's approval handed to the user by the
lead, `report_result` → result event → events on SSE), `TestDeliveryEndToEnd` (push jobs,
`merge_branch`, PR, acceptance, cleanup, credentials), gateway rules (4401/4426/4409, outbox
replay, epoch change, inbound dedup, ownership), blocking questions, reconcile after a daemon
restart, SSE replay, thread limit and pause, and the REST surface. Sub-agents: docs/v2/subagents.md.

Deviations and limits of the orchestration side:

- `decided_by` for the built-in policies is `policy:rule:builtin-deny-list` and
  `policy:rule:builtin-skip-permissions`: the protocol schema only allows
  `user:… | policy:thread_auto | policy:rule:… | policy:timeout`.
- Sub-agent flow (docs/v2/subagents.md): `spawn_agent` opens one run on its own branch
  `thread/<no>/agent/a<n>`; the run hands in with `report_result`, the result wakes the lead as
  `[Agent aN · status]`, and the lead merges with `merge_branch` (conflict → nothing changes, the
  lead sends the run back with `message_agent`). The platform does not review: reviews are runs
  the lead spawns. The task tables (`at_tasks`, `at_merge_queue` task rows) stay read-only history.
- Extra migration `00040_orchestration.sql`: `at_node_commands.env_id/meta`, `at_tasks.nudges/
  created_by`, `at_user_events` (user stream replay), two indexes.
- Session live output (`stream.delta`) is relayed only inside the replica holding the node link.
- Users without role templates get `roles.Defaults` on the first `GET /api/roles`.
- `/metrics`, OTel, Codex-specific approval decisions beyond allow/deny/allow_always and the
  geometric office checks are not implemented.
