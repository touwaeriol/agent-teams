#!/usr/bin/env node
// Real-Claude run of the compaction threshold (#157): the user default compact_at_tokens is
// 500000, the role "big" overrides it with 256000 and the role "plain" leaves it empty. The lead
// spawns one read-only run of each; while both sleep in a foreground Bash call the Claude CLI
// processes under the daemon are read from /proc: CLAUDE_CODE_AUTO_COMPACT_WINDOW must be
// 256000 + 33000 = 289000 for big and 500000 + 33000 = 533000 for plain (the lead, with no
// override either, gets 533000 too). Evidence lines go to <scratch>/compact-evidence.txt.
//   node deploy/e2e/run_compact.mjs <scratch-dir> [--model haiku]
import { readFileSync, readdirSync, readlinkSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { MANUAL_FLOWS, checkManual, installDaemon, login, manualProject, nodeOnline, roleBody, sql, startDaemon } from "./harness.mjs";
import { check, readEnv, waitFor } from "./lib.mjs";

const dir = process.argv[2];
const model = process.argv.includes("--model") ? process.argv[process.argv.indexOf("--model") + 1] : "haiku";
const env = readEnv();
const base = env.AGENT_TEAMS_PUBLIC_URL;
const nodeDir = join(dir, "node-compact");
const evidence = [];
const note = (s) => { console.log(`  ${s}`); evidence.push(s); };

const WANT = { big: "289000", plain: "533000", lead: "533000" };
const MEMBER = "This is a cheap test. Do exactly the instruction, nothing more.";
const ROLES = [
  { tier: "coordinator", role: "coordinator", title: "统筹", count: 1, instructions: "This is a test. Never open threads. Reply in one short line." },
  { tier: "lead", role: "lead", title: "组长", count: 1, instructions: "This is a cheap test; follow the thread brief exactly. Never spawn anything else." },
  { tier: "member", role: "big", title: "大窗", count: 1, permission_mode: "bypass", instructions: MEMBER, compact_at_tokens: 256000 },
  { tier: "member", role: "plain", title: "默认", count: 1, permission_mode: "bypass", instructions: MEMBER },
];
const SLEEP = "Run the Bash command `sleep 150` in the foreground (timeout 200000 ms), then call report_result with status completed and summary \"slept\".";
const BRIEF = `First call update_plan with steps [{"title":"compact","status":"done"}] and flows ${MANUAL_FLOWS}. ` +
  "Then, in the SAME turn, call spawn_agent twice, both with read_only true and this exact instruction: " + SLEEP +
  " First agent \"big\" (title \"big\"), then agent \"plain\" (title \"plain\"). Then end your turn. When both results arrive, call finish with summary \"done\".";

/** role bodies without the retired context fields (#157 removed them from the API). */
const body = (r, i) => {
  const { context_limit: _a, compact_between_pct: _b, compact_in_task_pct: _c, clear_after_tasks: _d, ...rest } = roleBody(r, i, model);
  return { compact_at_tokens: null, ...rest };
};

/** claudeProcs lists the daemon's descendant Claude CLI processes with their cwd and compaction env. */
function claudeProcs(rootPid) {
  const parent = new Map();
  for (const p of readdirSync("/proc").filter((d) => /^\d+$/.test(d))) {
    try { parent.set(p, readFileSync(`/proc/${p}/stat`, "utf8").replace(/^.*\) /, "").split(" ")[1]); } catch { /* gone */ }
  }
  const under = (p) => { for (let x = p; x && x !== "1"; x = parent.get(x)) if (x === String(rootPid)) return true; return false; };
  const out = [];
  for (const p of parent.keys()) {
    if (p === String(rootPid) || !under(p)) continue;
    try {
      const cmd = readFileSync(`/proc/${p}/cmdline`, "utf8").replaceAll("\0", " ");
      if (!/claude/i.test(cmd) || /\bsleep\b|bash -c/.test(cmd)) continue;
      const vars = Object.fromEntries(readFileSync(`/proc/${p}/environ`, "utf8").split("\0").filter(Boolean)
        .map((kv) => [kv.slice(0, kv.indexOf("=")), kv.slice(kv.indexOf("=") + 1)]));
      out.push({ pid: p, cwd: readlinkSync(`/proc/${p}/cwd`), cmd: cmd.slice(0, 120), window: vars.CLAUDE_CODE_AUTO_COMPACT_WINDOW,
        pct: vars.CLAUDE_AUTOCOMPACT_PCT_OVERRIDE });
    } catch { /* gone */ }
  }
  return out;
}

async function main() {
  const c = await login(base);
  const node = await c.post("/api/nodes", { name: `rc-e2e-compact-${Date.now() % 100000}` });
  const conn = await c.post("/api/git/connections", { name: `local-compact-${Date.now() % 100000}`, token: "ghp_e2eToken" });
  const project = await manualProject(c, { name: `compact e2e ${Date.now() % 100000}`, delivery: { ci: { mode: "off" } },
    repos: [{ repo: "local/hello", git_connection_id: conn.id }] });
  const pkg = process.env.E2E_DAEMON ? null : installDaemon(base, nodeDir);
  const daemon = startDaemon({ base, nodeDir, token: node.token, gitRoot: env.E2E_GIT_ROOT, pkg });
  try {
    await waitFor("node online", () => nodeOnline(c, node.node.id), { timeoutMs: 60_000 });
    // roles are checked against the online nodes' runtimes, so they are saved once the node is up.
    await c.put("/api/roles", { roles: ROLES.map(body), defaults: { compact_at_tokens: 500000 } });
    const roles = await c.get("/api/roles");
    note(`GET /api/roles → defaults ${JSON.stringify(roles.defaults)}; ` +
      roles.roles.map((r) => `${r.role}.compact_at_tokens=${r.compact_at_tokens}`).join(", "));
    const tid = (await c.post(`/api/projects/${project.id}/threads`, { title: "compact threshold", brief: BRIEF })).id;
    const runs = await waitFor("big and plain running", async () => {
      const list = (await c.get(`/api/threads/${tid}/agents`)).items ?? [];
      console.log(`  runs: ${list.map((r) => `${r.handle}:${r.def_name}:${r.status}`).join(" ") || "-"}`);
      const m = Object.fromEntries(list.map((r) => [r.def_name, r]));
      return m.big?.status === "running" && m.plain?.status === "running" && m;
    }, { timeoutMs: 600_000, everyMs: 5000 });
    // session dirs: which cwd belongs to which run (the run's session row knows its handle).
    const seen = await waitFor("three Claude CLI processes (lead + two runs)", async () => {
      const procs = claudeProcs(daemon.pid);
      return procs.filter((p) => p.window).length >= 3 && procs;
    }, { timeoutMs: 180_000, everyMs: 3000 });
    note(`daemon pid ${daemon.pid}; runs ${Object.values(runs).map((r) => `${r.handle}=${r.def_name}`).join(", ")}`);
    await checkManual(c, tid);
    for (const p of seen) note(`pid ${p.pid} cwd=${p.cwd} CLAUDE_CODE_AUTO_COMPACT_WINDOW=${p.window ?? "(unset)"} PCT_OVERRIDE=${p.pct ?? "(unset)"} cmd=${p.cmd}`);
    const who = (p) => Object.values(runs).find((r) => p.cwd.includes(`/agent/${r.handle}`) || p.cwd.includes(`/${r.handle}/`) || p.cwd.endsWith(`/${r.handle}`))?.def_name;
    for (const name of ["big", "plain"]) {
      const p = seen.find((x) => who(x) === name);
      check(p && p.window === WANT[name], `${name} run: CLAUDE_CODE_AUTO_COMPACT_WINDOW=${p?.window} (want ${WANT[name]})`);
    }
    const lead = seen.filter((x) => !who(x));
    check(lead.length > 0 && lead.every((x) => x.window === WANT.lead), `lead session: ${lead.map((x) => x.window).join(",")} (want ${WANT.lead})`);
    for (const r of Object.values(runs)) {
      note(`at_agent_sessions for ${r.handle}: ${sql(`SELECT id, state FROM at_agent_sessions WHERE run_id = '${r.id}'`)}`);
    }
    writeFileSync(join(dir, "compact-evidence.txt"), evidence.join("\n") + "\n");
    console.log("PASS");
  } finally {
    daemon.kill("SIGTERM");
  }
}

main().catch((e) => { console.error(e); if (evidence.length) writeFileSync(join(dir, "compact-evidence.txt"), evidence.join("\n") + "\n"); process.exit(1); });
