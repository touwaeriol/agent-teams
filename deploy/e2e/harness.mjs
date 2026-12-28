// Pieces shared by the real-Claude runs (run.mjs, run_multi.mjs…): login, the daemon installed
// from the tarball the control plane serves (or E2E_DAEMON), approval answering, the thread's
// sub-agent runs and read-only SQL against the compose PostgreSQL.
import { spawn, execFileSync } from "node:child_process";
import { createWriteStream, existsSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { Client, check, envFile, readEnv, repoRoot, waitFor } from "./lib.mjs";

export const E2E_USER = { email: "e2e@example.com", password: "e2e-password-123456" };

export async function login(base) {
  const c = new Client(base);
  const r = await c.raw("POST", "/auth/register", E2E_USER);
  if (r.status >= 400) await c.post("/auth/login", E2E_USER);
  check(Boolean(c.cookies.agent_teams_session), "registered / logged in via the API");
  await c.get("/api/me");
  return c;
}

/**
 * roleBody fills a role template with the defaults the e2e runs use. Members ask for every
 * write (permission_mode "ask") so the runs see real approval cards; with the default "bypass"
 * nothing would ask.
 */
export function roleBody(r, i, model) {
  return { id: "", runtime: "claude", node_ids: [], description: r.title, model, effort: "", permission_mode: "ask",
    can_delegate: false, allowed_tools: [], disallowed_tools: [], sandbox: "", max_turns: null, task_kinds: [], skills: [], mcp_servers: [], servers: [],
    context_limit: null, compact_between_pct: null, compact_in_task_pct: null, clear_after_tasks: null, compact_focus: "",
    look: { color: ["#7A4FD1", "#C8622A", "#4C7BD0", "#2E9E6B"][i % 4], outfit: ["hoodie", "suit", "tee", "hoodie"][i % 4], accessory: "none", hair: null },
    sort: i, ...r };
}

/** SPAWN_ONE: the lead of the short runs starts one run of the role dev on the brief (docs/v2/subagents.md). */
export const SPAWN_ONE = "Keep it minimal: call update_plan with one main task, then call spawn_agent exactly once with agent \"dev\" " +
  "and the brief copied verbatim as the instruction. When its result [Agent aN · completed] arrives, report in one sentence.";

/** What the lead passes to update_plan so its thread waits for the user's acceptance (manualProject turns that flow on). */
export const MANUAL_FLOWS = '["等验收"]';

/** manualProject creates a project whose lead can record the flow 等验收 (delivered as manual); other projects do not follow it. */
export async function manualProject(c, body) {
  const [name] = JSON.parse(MANUAL_FLOWS);
  const mine = (await c.get("/api/workflows")).workflows.find((f) => f.name === name);
  const flow = mine ?? await c.post("/api/workflows", { name, delivery: "manual", enabled_by_default: false,
    description: "For every thread of this test.", steps: [{ id: "s1", name: "按任务说明做" }] });
  const project = await c.post("/api/projects", body);
  return c.patch(`/api/projects/${project.id}`, { workflows_enabled: [flow.id] });
}

/** checkManual: the lead recorded the flow, so its PR is only merged once the user accepts. */
export async function checkManual(c, threadId) {
  const { delivery } = await c.get(`/api/threads/${threadId}`);
  check(delivery.value === "manual", "the thread is delivered as manual", delivery);
}

/** REPORT: how a run hands in (docs/v2/subagents.md §5). */
export const REPORT = "call report_result with status completed and a one-line summary";

/** threadRuns lists a thread's sub-agent runs (GET /api/threads/{tid}/agents). */
export async function threadRuns(c, threadId) {
  return (await c.get(`/api/threads/${threadId}/agents`)).items ?? [];
}

/** devRun waits for the thread's run of the role dev to reach one of the states. */
export function devRun(c, threadId, states, opts) {
  return waitFor(`the dev run ${states.join("/")}`, async () =>
    (await threadRuns(c, threadId)).find((r) => r.def_name === "dev" && states.includes(r.status)), opts);
}

/** runMode is the permission mode the run's latest session opened in. */
export const runMode = (runId) => sql(`SELECT permission_mode FROM at_agent_sessions WHERE run_id = '${runId}' ORDER BY opened_at DESC LIMIT 1`);

export function installDaemon(base, nodeDir) {
  const pkg = join(nodeDir, "pkg");
  if (existsSync(join(pkg, "node_modules"))) return pkg;
  mkdirSync(pkg, { recursive: true });
  // The release the console serves (<version>+<build>) is the one its install script names.
  const script = execFileSync("curl", ["-fsS", `${base}/install-node.sh`]).toString();
  const release = /^release_version="([^"]+)"/m.exec(script)?.[1];
  check(Boolean(release), `the console serves a daemon release (${release})`);
  const tgz = join(nodeDir, `agent-teams-node-${release}.tgz`);
  execFileSync("curl", ["-fsS", "-o", tgz, `${base}/node/dist/agent-teams-node-${encodeURIComponent(release)}.tgz`]);
  const want = execFileSync("curl", ["-fsS", `${base}/node/dist/agent-teams-node-${encodeURIComponent(release)}.tgz.sha256`]).toString().trim();
  const got = execFileSync("sha256sum", [tgz]).toString().split(" ")[0];
  check(want === got, "daemon tarball from /node/dist/ matches its sha256");
  execFileSync("tar", ["-xzf", tgz, "-C", pkg, "--strip-components=1"]);
  execFileSync("npm", ["ci", "--omit=dev", "--no-audit", "--no-fund"], { cwd: pkg, stdio: "inherit" });
  return pkg;
}

export function daemonEnv(nodeDir) {
  const clean = Object.fromEntries(Object.entries(process.env).filter(([k]) => !k.startsWith("AGENT_TEAMS_")));
  return { ...clean, XDG_CONFIG_HOME: join(nodeDir, "config"), XDG_DATA_HOME: join(nodeDir, "data"),
    XDG_STATE_HOME: join(nodeDir, "state"), XDG_RUNTIME_DIR: join(nodeDir, "run"), AGENT_TEAMS_ENV_FILE: join(nodeDir, "no-node.env") };
}

/** startDaemon runs the daemon under nodeDir (never ~/.config/agent-teams/node.env); pkg null = E2E_DAEMON. */
export function startDaemon({ base, nodeDir, token, gitRoot, pkg }) {
  for (const d of ["config", "data", "state", "run", "root"]) mkdirSync(join(nodeDir, d), { recursive: true });
  const entry = pkg === null ? process.env.E2E_DAEMON : existsSync(join(pkg, "dist/node.mjs")) ? join(pkg, "dist/node.mjs") : join(pkg, "node.mjs");
  const out = createWriteStream(join(nodeDir, "daemon.log"), { flags: "a" });
  const child = spawn(process.execPath, [entry, "run", "--console", base, "--token", token, "--root", join(nodeDir, "root"),
    "--state", join(nodeDir, "state"), "--max-sessions", "6", "--git-base-url", `file://${gitRoot}`, "--log-level", "debug"],
  { env: daemonEnv(nodeDir), stdio: ["ignore", "pipe", "pipe"] });
  child.stdout.pipe(out);
  child.stderr.pipe(out);
  child.on("exit", (code) => console.log(`daemon exited ${code}`));
  return child;
}

export async function nodeOnline(c, nodeId) {
  const nodes = await c.get("/api/nodes");
  const n = (nodes.nodes ?? nodes).find((x) => x.id === nodeId);
  return n?.online && n;
}

/** answerApprovals allows every approval card and says yes to every question of the project. */
export async function answerApprovals(c, projectId, answered) {
  const waiting = await c.get(`/api/projects/${projectId}/waiting`);
  for (const q of waiting.questions ?? []) {
    if (answered.has(q.id)) continue;
    console.log(`  card ${q.kind} from ${q.asker}: ${String(q.text).slice(0, 160)}`);
    const answer = q.kind === "approval" ? "allow" : "Yes, go ahead.";
    await c.post(`/api/conversations/${q.conversation_id}/questions/${q.id}/answer`, { answer });
    answered.set(q.id, q);
  }
}

/** record appends every SSE event to a JSONL log. */
export function record(sse, log) {
  let seen = 0;
  return setInterval(() => {
    for (; seen < sse.events.length; seen++) log.write(JSON.stringify(sse.events[seen]) + "\n");
  }, 500);
}

/** gitShow reads a file at a ref of a bare repository under the e2e git root (null when missing). */
export function gitShow(gitRoot, slug, ref, path) {
  try {
    return execFileSync("git", ["--git-dir", join(gitRoot, `${slug}.git`), "show", `${ref}:${path}`], { stdio: ["ignore", "pipe", "ignore"] }).toString();
  } catch {
    return null;
  }
}

export function gitIsAncestor(gitRoot, slug, a, b) {
  try {
    execFileSync("git", ["--git-dir", join(gitRoot, `${slug}.git`), "merge-base", "--is-ancestor", a, b], { stdio: "ignore" });
    return true;
  } catch {
    return false;
  }
}

/**
 * sql runs a read-only query in the compose PostgreSQL (facts the REST API does not expose).
 * Without docker, E2E_PSQL in the env file names a command that takes the query last and prints
 * rows like `psql -At` (e.g. a pgx one-liner and the database URL).
 */
export function sql(query) {
  const url = readEnv().E2E_DATABASE_URL; // up_local.sh: no compose, query with the pg package (NODE_PATH)
  if (url) return execFileSync(process.execPath, ["-e", PG_QUERY, url, query]).toString().trim();
  const psql = readEnv().E2E_PSQL?.split(" ");
  if (psql) return execFileSync(psql[0], [...psql.slice(1), "-c", query]).toString().trim();
  return execFileSync(join(repoRoot, "deploy/compose.sh"), ["exec", "-T", "postgres", "psql", "-U", "agent_teams", "-d", "agent_teams", "-At", "-c", query],
    { env: { ...process.env, ENV_FILE: envFile } }).toString().trim();
}

// PG_QUERY prints rows like psql -At: columns joined by |, NULL as "".
const PG_QUERY = `const { Client } = require("pg");
(async () => {
  const c = new Client(process.argv[1]);
  await c.connect();
  const r = await c.query({ text: process.argv[2], rowMode: "array" });
  const cell = (v) => (v === null ? "" : typeof v === "object" ? JSON.stringify(v) : String(v));
  console.log(r.rows.map((row) => row.map(cell).join("|")).join("\\n"));
  await c.end();
})().catch((e) => { console.error(e.message); process.exit(1); });`;
