# AgentSpec golden fixtures (#96)

Each `*.json` is one employee setup, written by the server test
`TestAgentSpecFixtures` (`server/internal/orchestrator/agentspec_test.go`):

```
cd server && go test ./internal/orchestrator -run TestAgentSpecFixtures -update
```

Without `-update` the test fails when a file is stale or no longer a case. Do not edit them by hand.

Every file has three parts:

- `agent`: the `session.open.agent` (AgentSpec) a daemon with the `agent_spec` feature gets.
- `top`: the top-level `session.open` fields the translator may read: `runtime`, `employee`,
  `skills`, `mcp_servers`, `env`.
- `legacy`: the per-runtime block (`claude`, `codex` or `antigravity`) a daemon without
  `agent_spec` gets for the same employee, byte-for-byte what the server sends it.

The node's translator is tested against them: `translator(agent, top)` must equal `legacy`,
except for these intended changes:

1. **builtin_tools (Claude writers).** `legacy.claude.tools` is always the fixed member set
   (Read, Glob, Grep, Edit, Write, Bash, TodoWrite, AskUserQuestion, EnterPlanMode,
   ExitPlanMode, plus Skill with skills). With `builtin_tools.mode = all` the translator turns
   every built-in tool on (no tools list); `allow` / `deny` narrow it by the listed names. The
   coordinator's and read-only sessions' fixed tool sets (`profile` coordinator / read_only) do
   not change. Codex applies `builtin_tools` to its feature switches only; Antigravity ignores it
   (runtimes.go: BuiltinTools full / features / none).
2. **Skills (Codex, Antigravity).** `legacy.codex.developer_instructions` and
   `legacy.antigravity.system_append` end with the skills' text (`# Skills …`); the translator
   leaves `agent.instructions` as it is and loads `top.skills` from a native skills directory.
3. **Effort (Antigravity).** `legacy.antigravity` has no `effort` (older drivers do not know the
   field); the translator sets `antigravity.effort` (ACP thought_level) from `agent.effort`, which
   Antigravity takes like Claude: the session's pick, else the project's, else the role's, for
   every profile. A model id that already ends with a thought level (`gemini-4-neon-high`, ids from
   `agy models`) keeps it: the translator then leaves `effort` out, since the driver would let it
   win over the suffix.
4. **The Codex coordinator.** `legacy.codex` is the read-only sandbox only; the translator also
   switches off every Codex feature but the checklist (`update_plan`) in thread/start config, so the
   coordinator has no shell, web search, image or sub-agent tools left, only the platform's.

Everything else the translator derives must match: `mcp__platform__*` and the profile's tools in
Claude's allowed_tools, the Skill tool when `top.skills` is set, `mcp__<name>__*` for the
`read_only` servers of `top.mcp_servers` (for all of them in the coordinator and read_only profiles), the memory file tools with `memory_files`, Codex's
sandbox / approval_policy / approvals_reviewer / config from `profile`, `mode`, `solo`,
`writable_roots` and `network`, Antigravity's `read_only` and `approval`.

Cases (name = runtime-tier-variant): coordinator / lead / member / solo (a session's employee
on a daemon with session controls) × read-only / writer × bypass / ask; the coordinator and the lead
take their default role (platform_only, read_only) unless the case configures it (`-writer`,
`member-platform-only`), with skills, MCP
servers, the memory files grant, a sandbox node, a tuned role (effort, max_turns, rules) and
builtin_tools allow / deny.
