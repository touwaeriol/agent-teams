# CLAUDE.md

agent-teams: a multi-user platform that runs teams of Claude Code / Codex employees on the users' own machines. Production (agent.prophey.ai) runs v2; the Python v1 platform is retired and deleted (history in `docs/threads.md`, `docs/agent-comms.md`, `docs/v2/architecture.md` §14).

## Commands

```bash
server/scripts/test.sh                       # Go: gofmt check, go vet, go test against throwaway PG 17 + Valkey 9 (all in docker)
server/scripts/test.sh -run TestRoles        # extra go test args
cd node && npm test && npm run typecheck     # daemon: vitest + tsc
cd web && npm test && npm run typecheck && npm run lint && npm run build
cd protocol && npm test && npm run check:examples && npm run typecheck
cd desktop && npm ci && npm run typecheck && npm test && npm run build   # desktop shell; npm run dist:dir to package
cd mobile && npm ci && npm test && npm run sync                         # mobile shell (www/ + native projects)
node scripts/version.mjs set 2.2.0           # one repo version: VERSION → every package.json/lock, capacitor UA, DAEMON_VERSION (`check` in CI)
make gen-protocol                            # schemas → message.json, bundle, TS types, Go types (Go in docker)
docker run --rm -e GOFLAGS=-mod=mod -v "$PWD:/src" -v agent-teams-gomod:/go/pkg/mod -w /src/server golang:1.26 \
  go run ./cmd/atctl openapi > web/src/api/openapi.json   # after any API change (TestOpenAPIUpToDate)
cd web && npm run gen:api                    # openapi.json → src/api/schema.d.ts
docker build -f server/Dockerfile -t agent-teams-server .   # image: web + daemon tarball + atctl
docker build -f deploy/node/Dockerfile -t agent-teams-node .  # node image: daemon + Claude Code + Codex + git/gh (deploy/node/README.md)
deploy/compose.sh up -d                      # postgres, valkey → migrate → control-plane (env: <repo>/.env)
```

Real-Claude end-to-end runs: `deploy/e2e/README.md` (`up.sh <scratch>` then `run*.mjs`; check `df -h` first, tear down afterwards). There is no Go toolchain on the host: Go always runs in docker.

## Architecture

- `/server` (Go, one binary `atctl`: serve | migrate | healthcheck | openapi | admin): Gin + huma (humagin, OpenAPI 3.1) for REST/SSE, Casbin route authorization (`internal/httpapi/authz/policy.csv` lists every route explicitly; `casbin_rule` holds only the user→role `g` rows), GORM over pgx (`internal/store`, `internal/core`), goose SQL migrations in `server/migrations` are the only schema source (no AutoMigrate), coder/websocket node gateway (`internal/nodegw`), Valkey for fan-out, locks and rate limits. Engines in `internal/`: orchestrator (who has a session where, resume), agentrun (subagent run lifecycle: queue and concurrency, results stored and delivered to the lead, timeouts, cancel), toolsvc (platform MCP tools for coordinator / lead / runs), approvals, status (employee state machine), delivery (branches, merge_branch, CI, PRs, acceptance), github (App + PAT tokens). They are wired into the HTTP server in `cmd/atctl/wire.go`.
- Domain: a project (one or more GitHub repos + context) has a coordinator conversation; the coordinator opens threads; each thread has its own lead, which does the work through subagents (`docs/v2/subagents.md`): employees and roles are only definitions (headcount = the user's role templates, `at_roles`, YAML view `coordinator/lead/members`, caps concurrency), every `spawn_agent` starts an independent run (`at_agent_runs`) on any node with a one-off branch `thread/<no>/agent/a<n>`, its result is stored and wakes the lead with an event, and the lead merges it into the thread branch with `merge_branch` (the platform does not review; the old task pool, merge queue and meetings are gone, their tables kept read-only); one branch per thread and per repository, PRs; deliverables (published files, signed URLs); an office view driven by JSON layouts (`/office`, `docs/v2/office-layout.md`).
- `/node` (TypeScript daemon, Node ≥ 22, Claude Agent SDK + `codex app-server`): long-lived employee sessions, canUseTool approvals, platform MCP tools forwarded as `tool.call`, local git (clone / worktree / cleanup), short-lived GitHub credentials on demand. Dials `/nodes/connect` with its token; protocol 2 only. Installed by `/install-node.sh` (tarball served by the control plane).
- `/protocol`: JSON Schemas are the single source for node messages, tool args and the office layout; Go and TS types are generated (`make gen-protocol`).
- `/web`: Vue 3 + Vite + TypeScript + Element Plus + vue-query + Pinia + vue-router, Tailwind with the shared design tokens (light by default, `.dark` opt-in via `lib/theme.ts`; shells in `components/shell`: `ProjectShell` and `SettingsShell`). Pages compose `src/components/common` (`Page`, `Panel`, `Field`, `FormDialog`, `ConfirmAction`, `DataTable`…) and Element Plus (themed in `styles/element.css`); API types come from `src/api/openapi.json`, writes go through `useAction` (api/mutations.ts). `server/Dockerfile` builds it into the image.
- `/desktop`: Mac / Windows client, an Electron shell (TypeScript, electron-builder, electron-updater). Bundles `web/dist` locally under the privileged `app://bundle` protocol (`src/bundleProtocol.ts`): first start shows the server picker (`/clients/connect`), the main process checks `<origin>/healthz`, then the bundled SPA talks to that server over HTTPS/WSS with `Authorization: Bearer` (`web/src/lib/runtimeOrigin.ts`, `fetchSse.ts`; `safeStorage` seals the token; `AGENT_TEAMS_URL` overrides in development). Pure logic (bundle protocol, servers, navigation, deep links `agentteams://`, permissions, menu) has vitest tests; it is built by `.github/workflows/desktop-release.yml` and released by `release.yml` (one tag `v<VERSION>` for all clients, `desktop/README.md`).
- `/mobile`: iOS / Android client, a Capacitor shell bundling `web/dist` + `/clients/connect` locally into `www/` (`scripts/build-www.mjs`, host bridge in `host.js`: localStorage + native CapacitorHttp for `/healthz`, no `allowNavigation: ["*"]`); the local SPA calls the chosen server with `Authorization: Bearer`. `android/` and `ios/` are the generated native projects; `.github/workflows/mobile.yml` builds them on every change and, when `release.yml` calls it (tag `v<VERSION>`) or on a manual run, uploads the iOS app to TestFlight (one build per edition in `mobile/editions.json`: global, and cn = the China mainland app, which never names our hosted server; `AGENT_TEAMS_EDITION`, `scripts/apply-edition.mjs`, `window.AgentTeamsBuild.edition`) and builds the signed Android APK + `latest-android.json` for the GitHub Release (`mobile/README.md`). The clients keep one server (更换服务器 re-checks the new address and clears the old one's token and cache); the desktop keeps its client settings in the app menu, while inside the mobile app the site shows 更换服务器 / 更新与版本 on 我的 (`web/src/lib/clientShell.ts`).
- Employees' browsers (`docs/v2/browser.md`): containers run by `atctl browserd` + `atctl browser-egress` (`server/internal/browserd`, a compose project of its own in `deploy/browser`); the control plane relays CDP, `localhost` and the live view (`internal/browserhub`, `browserview`; rows and types in `internal/browsers`), the daemon gives sessions `agent-browser` (`node/src/browser`), the page is `web/src/components/browser`. Without that service everything behaves as before.
- `/deploy`: production compose (`docker-compose.yml` via `compose.sh`, project dir = repo root), `env.example`, `node/` (node container image + compose example, runs as uid 1000), `e2e/` (local stack + GitHub emulator `localgh.mjs` + real-Claude runs).
- Design docs: `docs/v2/architecture.md`, `data-model.md`, `api.md`, `protocol.md`, `office-layout.md`, `browser.md` (the employees' browsers).

## Conventions

- Code review checks six things, in this order:
  - **Abstraction**: name the concept once (a type, a helper, a table-driven rule), not a copy per caller.
  - **Reuse**: before writing a helper or component, look for one: `internal/store`, `msg`, `credvault`, `icon`, `web/src/components/common`, `useAction`. Extend it rather than fork it.
  - **Decoupling**: packages talk through small exported functions. HTTP handlers only parse, authorize and map errors; rules live in the domain package. Vue pages wire components, while pure logic goes in a `.ts` file with its own vitest.
  - **Low nesting**: keep functions small and flat, using early returns and dispatch tables (`Record<Command, fn>`, `switch` over error kinds).
  - **Concise**: no dead code, no speculative options, and one comment line per non-obvious why. A retired feature is deleted, not left behind a flag (data drops wait for a go-ahead).
  - **Low intrusion**: a change touches as few files as it needs. Optional additions to the protocol are ignored by older daemons and clients. Never reshape shared helpers for one caller.
- Schema changes are new goose migrations (`000N0_name.sql`, next free number, with a Down when it can be reversed) plus a test in `server/migrations/migrations_test.go`; `TestLatest` pins the highest version.
- A new route needs its line in `policy.csv` (`TestEveryRouteHasExplicitPolicy`) and a regenerated `web/src/api/openapi.json` + `schema.d.ts` (`TestOpenAPIUpToDate`).
- Scheduled work is a built-in `jobs.Job` registered in `server/internal/engine/jobs.go` (name, title, description, default interval, optional wake channel and timeout, a one-round `Run` returning a summary), never a bare goroutine with a ticker: every job runs on River (a periodic job per task, one run at a time under its advisory lock), the registry records every run, and 设置 → 管理 → 后台任务 (/admin/jobs) lists, pauses, reschedules (interval or cron) and runs it. Other River jobs add their workers through `jobs.Registry.Workers()` and share its client.
- Every user query is scoped by user id; tool failures go back to the model as `isError` results, never as exceptions.
- Add a test for every behavior change (Go tests run against real PostgreSQL/Valkey; node and web use vitest with fakes).
- Default model is `claude-opus-5-6`; don't hardcode other model IDs.
