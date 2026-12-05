#!/usr/bin/env node
// End-to-end run with REAL Claude employees against the local v2 stack (deploy/e2e/up.sh):
// registers a user, installs the daemon tarball the control plane serves at /node/dist/, starts
// it under <scratch>/node (never ~/.config/agent-teams/node.env), creates a project on the
// localgh repository local/hello, configures coordinator + lead + one developer, asks the
// coordinator for hello.txt and checks the whole flow over REST and SSE.
// The lead spawns one run of "dev" (docs/v2/subagents.md), merges its branch and reports.
//   node deploy/e2e/run.mjs <scratch-dir> [--model sonnet]
import { createWriteStream, existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { answerApprovals as answerAll, gitIsAncestor, gitShow as gitShowIn, installDaemon, login as loginAt, nodeOnline, record, roleBody, sql, startDaemon } from "./harness.mjs";
import { SSE, check, readEnv, sleep, waitFor } from "./lib.mjs";

const dir = process.argv[2];
const model = process.argv.includes("--model") ? process.argv[process.argv.indexOf("--model") + 1] : "sonnet";
const env = readEnv();
const base = env.AGENT_TEAMS_PUBLIC_URL;
const nodeDir = join(dir, "node");
const statePath = join(dir, "run-state.json");
const state = existsSync(statePath) ? JSON.parse(readFileSync(statePath, "utf8")) : {};
const save = () => writeFileSync(statePath, JSON.stringify(state, null, 2));
const log = createWriteStream(join(dir, "run-events.jsonl"), { flags: "a" });

const ROLES = [
  { tier: "coordinator", role: "coordinator", title: "统筹", count: 1,
    instructions: "Keep replies to one or two sentences. For any change to the repository, call open_thread with a one-line brief; never do the work yourself." },
  { tier: "lead", role: "lead", title: "组长", count: 1,
    instructions: "Keep it minimal: call update_plan with one main task, then call spawn_agent exactly once with agent \"dev\" and the full " +
      "instruction (it must git add and git commit the file, then call report_result). When its result [Agent aN · completed] arrives, call " +
      "merge_branch with source set to that handle, then mark the plan done with update_plan and report in one sentence. Do not review at length." },
  // An "ask" member (roleBody): its first write raises an approval card, which the lead reviews (runs ask their lead first).
  { tier: "member", role: "dev", title: "开发", count: 1,
    instructions: "Do exactly the instruction with the Write tool, git add and git commit it, then call report_result with status completed " +
      "and a one-line summary. No extra files, no tests, no exploration." },
];

async function setup(c) {
  if (state.projectId) return;
  const node = await c.post("/api/nodes", { name: `rc-e2e-${Date.now() % 100000}` });
  state.nodeId = node.node.id;
  state.nodeToken = node.token;
  const conn = await c.post("/api/git/connections", { name: `local-${Date.now() % 100000}`, token: "ghp_e2eToken" });
  const project = await c.post("/api/projects", { name: `hello e2e ${Date.now() % 100000}`, repos: [{ repo: "local/hello", git_connection_id: conn.id }] });
  state.projectId = project.id;
  const roles = await c.put("/api/roles", { roles: ROLES.map((r, i) => roleBody(r, i, model)) });
  check(roles.roles.length === 3, "role templates saved (coordinator, lead, dev)", roles.warnings);
  save();
}

async function threadOf(c) {
  const threads = await c.get(`/api/projects/${state.projectId}/threads`);
  return threads?.[0];
}

const login = () => loginAt(base);
const answerApprovals = (c, answered) => answerAll(c, state.projectId, answered);

async function progress(c, answered) {
  await answerApprovals(c, answered);
  const t = await threadOf(c);
  if (!t) return null;
  const runs = (await c.get(`/api/threads/${t.id}/agents`)).items ?? [];
  console.log(`  thread #${t.no} ${t.status}; runs ${runs.map((r) => `${r.handle}:${r.status}${r.merged ? "+merged" : ""}`).join(", ")}`);
  return { t, runs };
}

const gitShow = (ref, path) => gitShowIn(env.E2E_GIT_ROOT, "local/hello", ref, path);

async function main() {
  const c = await login();
  await setup(c);
  // E2E_DAEMON=node/dist/node.mjs runs a local build instead of the served tarball (faster iteration).
  const pkg = process.env.E2E_DAEMON ? null : installDaemon(base, nodeDir);
  const daemon = startDaemon({ base, nodeDir, token: state.nodeToken, gitRoot: env.E2E_GIT_ROOT, pkg });
  try {
    await drive(c);
  } finally {
    daemon.kill("SIGTERM");
    log.end();
  }
}

async function drive(c) {
  const node = await waitFor("node online", () => nodeOnline(c, state.nodeId), { timeoutMs: 60_000 });
  check(true, `daemon online: ${node.version ?? ""} runtimes ${JSON.stringify(node.runtimes ?? {})}`);
  const sse = new SSE(c, `/api/projects/${state.projectId}/events`);
  const recorder = record(sse, log);
  const coord = await c.get(`/api/projects/${state.projectId}/coordinator`);
  if (!state.sent) {
    await c.post(`/api/conversations/${coord.conversation_id}/messages`, { content: "Please add a file hello.txt at the repository root containing exactly: hello from agent-teams v2" });
    state.sent = true;
    save();
  }
  const answered = new Map();
  const thread = await waitFor("coordinator opens a thread", async () => (await progress(c, answered))?.t, { timeoutMs: 300_000, everyMs: 5000 });
  check(Boolean(thread), `coordinator opened thread #${thread.no}: ${thread.title}`);
  const done = await waitFor("the dev run completes", async () => {
    const p = await progress(c, answered);
    const run = p?.runs.find((r) => r.def_name === "dev");
    return run?.status === "completed" && { ...p, run };
  }, { timeoutMs: 900_000, everyMs: 5000 });
  await verify(c, sse, coord, done);
  await waitFor("lead merges the run", async () => (await progress(c, answered))?.runs.find((r) => r.id === done.run.id && r.merged),
    { timeoutMs: 600_000, everyMs: 5000 });
  const t = await c.get(`/api/threads/${done.t.id}`);
  check(gitShow(t.branch, "hello.txt")?.trim() === "hello from agent-teams v2", `merge_branch merged hello.txt into ${t.branch}`);
  await sleep(1500);
  clearInterval(recorder);
  sse.close();
  writeFileSync(join(dir, "run-summary.json"), JSON.stringify({ state, thread: await threadOf(c), sseTypes: sse.types(), events: sse.events.length }, null, 2));
}

async function verify(c, sse, coord, done) {
  const { t, run } = done;
  check(run.branch === `thread/${t.no}/agent/${run.handle}`, `run ${run.handle} of dev on ${run.branch}`);
  const mainTasks = await c.get(`/api/threads/${t.id}/main-tasks`);
  check((mainTasks ?? []).length >= 1, "lead created the plan (main tasks)", mainTasks);
  const wt = join(nodeDir, "root", "projects", state.projectId, "threads", String(t.no), "agent", run.handle, "local__hello", "hello.txt");
  check(existsSync(wt) && readFileSync(wt, "utf8").trim() === "hello from agent-teams v2", `the run wrote hello.txt in its worktree ${wt}`);
  const sha = run.result?.commits?.["local/hello"];
  check(sha && gitIsAncestor(env.E2E_GIT_ROOT, "local/hello", sha, sha), `the run's commit ${sha} was pushed to the repository`);
  // A run's permission requests always go to its lead first (#119 t59): the lead's review_permission settles the card.
  const reviewed = sql(`SELECT audience, status FROM at_questions WHERE conversation_id = '${t.id}' AND kind = 'approval'
    AND asker = '${run.handle}'`).split("\n").filter(Boolean);
  check(reviewed.some((l) => l === "lead|answered"), "the ask role's approval card went to the lead and was settled", reviewed);
  const coordDir = join(nodeDir, "root", "projects", state.projectId, "coordinator");
  check(!existsSync(join(coordDir, "hello.txt")) && gitShow("main", "hello.txt") === null, "coordinator did not touch code (no hello.txt outside the dev worktree, main unchanged)");
  const coordTools = JSON.parse(sql(`SELECT s.init->'tools' FROM at_agent_sessions s JOIN at_employees e ON e.id = s.employee_id
    WHERE e.project_id = '${state.projectId}' AND e.tier = 'coordinator' AND s.state <> 'closed'`) || "[]");
  // TodoWrite (checklist card) and AskUserQuestion (platform question card) are chat tools every tier has (architecture.md §6.6).
  const chatTools = new Set(["TodoWrite", "AskUserQuestion"]);
  check(coordTools.length > 0 && coordTools.every((n) => n.startsWith("mcp__platform__") || chatTools.has(n)),
    `coordinator session has only platform and chat tools (${coordTools.join(", ")})`);
  const calls = sql(`SELECT t.tool FROM at_tool_calls t JOIN at_agent_sessions s ON s.id = t.session_id JOIN at_employees e ON e.id = s.employee_id
    WHERE e.project_id = '${state.projectId}' AND e.tier = 'coordinator' ORDER BY t.created_at`).split("\n").filter(Boolean);
  check(calls.includes("open_thread"), `coordinator called ${calls.join(", ")}`);
  const types = sse.types();
  check(types.includes("status") && types.includes("thread") && types.includes("agent_run"), `SSE delivered status/thread/agent_run events (${types.join(", ")})`);
  const office = await c.get(`/api/projects/${state.projectId}/office`);
  const emps = office.employees ?? [];
  // Members are run definitions now (#119): only a session holder (coordinator, lead) has a live state; runs are office.runs.
  const holders = emps.filter((e) => e.tier !== "member");
  check(holders.length >= 2 && holders.every((e) => e.status?.state ?? e.state), "office live endpoint lists the coordinator and lead with their states",
    emps.map((e) => `${e.name}:${e.status?.state ?? e.state}`));
  check(Array.isArray(office.runs), `office lists the open runs (${(office.runs ?? []).map((r) => `${r.handle}:${r.status}`).join(", ") || "none"})`);
  console.log(`  office: ${emps.map((e) => `${e.name}=${e.status?.state ?? e.state}${e.status?.substate ? "/" + e.status.substate : ""}`).join(" ")}`);
}

main().then(() => process.exit(0), (e) => {
  console.error(e.stack ?? e);
  process.exit(1); // the SSE reader would keep the process alive
});
