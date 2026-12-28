#!/usr/bin/env node
// Real-Claude run of a paused thread's sub-agent (docs/v2/subagents.md "讨论串暂停"):
// - the lead spawns one run of "dev" that sleeps in Bash, then writes pause.txt and hands in;
// - while it sleeps the user pauses the thread: the run turns interrupted (no slot, its turn cut),
//   stays so and hands nothing in; a user message to it is held (meta.run_held);
// - the thread runs again: the run gets the resume note, goes back to running, finishes the file,
//   hands in once with its commit, the held message is released and the lead merges the branch.
// Assertions read REST, SQL and the bare repository, never the model's wording.
//   node deploy/e2e/run_pause.mjs <scratch-dir> [--model haiku]
import { execFileSync } from "node:child_process";
import { createWriteStream, existsSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { MANUAL_FLOWS, answerApprovals, checkManual, gitShow, installDaemon, login, manualProject, nodeOnline, record, roleBody, sql, startDaemon } from "./harness.mjs";
import { SSE, check, readEnv, sleep, waitFor } from "./lib.mjs";

const dir = process.argv[2];
const model = process.argv.includes("--model") ? process.argv[process.argv.indexOf("--model") + 1] : "haiku";
const env = readEnv();
const base = env.AGENT_TEAMS_PUBLIC_URL;
const gitRoot = env.E2E_GIT_ROOT;
const nodeDir = join(dir, "node-pause");
const statePath = join(dir, "pause-state.json");
const state = existsSync(statePath) ? JSON.parse(readFileSync(statePath, "utf8")) : {};
const save = () => writeFileSync(statePath, JSON.stringify(state, null, 2));
const log = createWriteStream(join(dir, "pause-events.jsonl"), { flags: "a" });

const REPO = "local/hello";
const CONTENT = "resumed ok";

const ROLES = [
  { tier: "coordinator", role: "coordinator", title: "统筹", count: 1,
    instructions: "This is a test. Never open threads and never call remember. Reply in one short line." },
  { tier: "lead", role: "lead", title: "组长", count: 1,
    instructions: "This is a cheap test; follow the thread brief step by step, exactly. Never spawn anything else, never message or " +
      "cancel a sub-agent." },
  { tier: "member", role: "dev", title: "开发", count: 1, permission_mode: "bypass",
    instructions: "This is a cheap test. Do exactly the instruction, nothing more: no tests, no exploration." },
];

const BRIEF = [
  `Step 0 — call update_plan with steps [{"title":"pause","status":"doing"}] and flows ${MANUAL_FLOWS}, then go on in the same turn.`,
  "Step 1 — call spawn_agent once: agent \"dev\", title \"slow\", instruction: Run the Bash command `python3 -c 'import time; time.sleep(90)'` in the " +
    "foreground (never run_in_background, never a Monitor; set the Bash timeout to 200000 ms) and wait for it to return. " +
    `After it, create pause.txt at the repository root containing exactly: ${CONTENT}. Use the Write tool, git add and git ` +
    "commit it, then call report_result with status completed and a one-line summary. If your turn was interrupted, just check whether " +
    "pause.txt is committed and carry on from there; do not sleep again.",
  "Step 2 — end your turn and wait.",
  "Step 3 — when the result [Agent aN · completed] arrives, call merge_branch with source set to that handle, then end your turn.",
].join("\n");

async function setup(c) {
  if (state.projectId) return;
  await c.put("/api/roles", { roles: ROLES.map((r, i) => roleBody(r, i, model)) });
  const node = await c.post("/api/nodes", { name: `rc-e2e-pause-${Date.now() % 100000}` });
  state.nodeId = node.node.id;
  state.nodeToken = node.token;
  const conn = await c.post("/api/git/connections", { name: `local-pause-${Date.now() % 100000}`, token: "ghp_e2eToken" });
  const project = await manualProject(c, { name: `pause e2e ${Date.now() % 100000}`, delivery: { ci: { mode: "off" } },
    repos: [{ repo: REPO, git_connection_id: conn.id }] });
  state.projectId = project.id;
  check(true, `project ${project.id}, node ${node.node.id}, model ${model}`);
  save();
}

const q = (s) => s.replaceAll("'", "''");
const deliveries = (tid, runId) => Number(sql(`SELECT count(*) FROM at_messages WHERE conversation_id = '${q(tid)}'
  AND meta ? 'run_ids' AND meta->'run_ids' ? '${q(runId)}'`));
const held = (tid, runId) => Number(sql(`SELECT count(*) FROM at_messages WHERE conversation_id = '${q(tid)}'
  AND meta->>'run_id' = '${q(runId)}' AND meta ? 'run_held'`));
const interrupts = (runId) => Number(sql(`SELECT count(*) FROM at_node_commands o JOIN at_agent_sessions s ON s.id = o.session_id
  WHERE s.run_id = '${q(runId)}' AND o.type = 'session.interrupt' AND o.body->>'reason' = 'thread_paused'`));
const inTurn = (runId) => sql(`SELECT s.in_turn FROM at_agent_sessions s WHERE s.run_id = '${q(runId)}' AND s.state <> 'closed' LIMIT 1`) === "true";

function remoteFile(branch, path) {
  try {
    execFileSync("git", ["--git-dir", join(gitRoot, `${REPO}.git`), "rev-parse", "--verify", "--quiet", `refs/heads/${branch}`], { stdio: "ignore" });
  } catch {
    return null;
  }
  return gitShow(gitRoot, REPO, branch, path);
}

const runOf = async (c, tid) => ((await c.get(`/api/threads/${tid}/agents`)).items ?? [])[0];

async function main() {
  const c = await login(base);
  await setup(c);
  const pkg = process.env.E2E_DAEMON ? null : installDaemon(base, nodeDir);
  const daemon = startDaemon({ base, nodeDir, token: state.nodeToken, gitRoot, pkg });
  try {
    await drive(c);
  } finally {
    daemon.kill("SIGTERM");
    log.end();
  }
}

async function drive(c) {
  await waitFor("node online", () => nodeOnline(c, state.nodeId), { timeoutMs: 60_000 });
  const sse = new SSE(c, `/api/projects/${state.projectId}/events`);
  const recorder = record(sse, log);
  if (!state.threadId) {
    state.threadId = (await c.post(`/api/projects/${state.projectId}/threads`, { title: "pause", brief: BRIEF })).id;
    save();
  }
  const tid = state.threadId;
  const answered = new Map();

  // a. the run works (in a turn) for a while: pause the thread mid-sleep.
  const run = await waitFor("the run is running in a turn", async () => {
    await answerApprovals(c, state.projectId, answered);
    const r = await runOf(c, tid);
    console.log(`  run: ${r ? `${r.handle}:${r.status}` : "-"}`);
    return r?.status === "running" && inTurn(r.id) && r;
  }, { timeoutMs: 600_000, everyMs: 3000 });
  await sleep(20_000); // well inside its 90 s sleep
  check((await runOf(c, tid)).status === "running" && !remoteFile(run.branch, "pause.txt"), `${run.handle} still sleeping, nothing handed in`);
  await c.patch(`/api/threads/${tid}`, { status: "paused" });
  check((await c.get(`/api/threads/${tid}`)).status === "paused", "thread paused");
  const r1 = await waitFor("run interrupted", async () => { const r = await runOf(c, tid); return r.status === "interrupted" && r; },
    { timeoutMs: 30_000, everyMs: 1000 });
  check(r1.status === "interrupted", `${run.handle} interrupted by the pause`);
  check(interrupts(run.id) >= 1, "its turn was cut with session.interrupt thread_paused");

  // b. paused: no hand-in, no result; a user message is held.
  await c.post(`/api/threads/${tid}/agents/${run.handle}/message`, { content: "Note from the user: after pause.txt, nothing else is needed." });
  await sleep(60_000);
  const r2 = await runOf(c, tid);
  check(r2.status === "interrupted", `still interrupted a minute later (${r2.status})`);
  check(deliveries(tid, run.id) === 0, "no result reached the lead while paused");
  // The lead may forward its own note on seeing the user's copy: that one is held too.
  check(held(tid, run.id) >= 1, `the user's message is held while paused (${held(tid, run.id)} held)`);

  // c. resume: the run goes on, hands in once with its commit, the lead merges it.
  await c.patch(`/api/threads/${tid}`, { status: "running" });
  check(["running", "queued"].includes((await c.get(`/api/threads/${tid}`)).status), "thread resumed");
  await waitFor("run back to running", async () => ["running", "completed"].includes((await runOf(c, tid)).status), { timeoutMs: 60_000, everyMs: 1000 });
  check(true, `${run.handle} back to work after the resume`);
  const done = await waitFor("run completed", async () => {
    await answerApprovals(c, state.projectId, answered);
    const r = await runOf(c, tid);
    console.log(`  run: ${r.handle}:${r.status}${r.merged ? "+merged" : ""}`);
    return ["completed", "failed", "cancelled", "timed_out"].includes(r.status) && r;
  }, { timeoutMs: 900_000, everyMs: 5000 });
  check(done.status === "completed", `${run.handle} completed after the resume (${done.status} ${done.error_kind ?? ""})`);
  check(Object.keys(done.result?.commits ?? {}).length > 0, `its result names the commit (${JSON.stringify(done.result?.commits)})`);
  check(held(tid, run.id) === 0, "the held message was released after the resume");
  await waitFor("lead merges the run", async () => (await runOf(c, tid)).merged, { timeoutMs: 600_000, everyMs: 5000 });
  const t = await c.get(`/api/threads/${tid}`);
  await checkManual(c, tid);
  check(gitShow(gitRoot, REPO, t.branch, "pause.txt")?.trim() === CONTENT, `pause.txt merged into ${t.branch}`);
  check(deliveries(tid, run.id) === 1, "its result reached the lead exactly once");
  await c.patch(`/api/threads/${tid}`, { status: "archived" });
  await sleep(1500);
  clearInterval(recorder);
  sse.close();
  writeFileSync(join(dir, "pause-summary.json"), JSON.stringify({ state, run: await runOf(c, tid), sseTypes: sse.types() }, null, 2));
}

main().then(() => process.exit(0), (e) => {
  console.error(e.stack ?? e);
  process.exit(1);
});
