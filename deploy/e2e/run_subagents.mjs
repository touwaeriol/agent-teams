#!/usr/bin/env node
// Real-Claude run of sub-agents (docs/v2/subagents.md; deploy/e2e/up.sh first):
// - the lead gets a small request and, in one turn, spawns three runs of the role "dev":
//   alpha and beta (one file each, own branches thread/<no>/agent/a<n>) and a read-only
//   "waiter" that parks itself on schedule_create; in the same turn its finish is refused
//   while the runs are open;
// - every run is seen running (agent_run SSE), alpha and beta hand in once each
//   ([Agent aN · completed] message with meta.run_ids), the lead merge_branch-es both
//   (run branches deleted, files on the thread branch) and opens the PR;
// - the read-only waiter never pushed its branch; on the user's word the lead cancel_agent-s
//   it (cancelled, a second REST cancel is 409), finishes, the PR is accepted and the thread
//   ends done with both files on main and no run session left open.
// Assertions read REST (/api/threads/{tid}/agents…), SSE and SQL (at_tool_calls, at_messages),
// never the model's wording.
//   node deploy/e2e/run_subagents.mjs <scratch-dir> [--model haiku]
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
const nodeDir = join(dir, "node-subagents");
const statePath = join(dir, "subagents-state.json");
const state = existsSync(statePath) ? JSON.parse(readFileSync(statePath, "utf8")) : {};
const save = () => writeFileSync(statePath, JSON.stringify(state, null, 2));
const log = createWriteStream(join(dir, "subagents-events.jsonl"), { flags: "a" });

const REPO = "local/hello";
const FILES = { alpha: "alpha one", beta: "beta two" };

const ROLES = [
  { tier: "coordinator", role: "coordinator", title: "统筹", count: 1,
    instructions: "This is a test. Never open threads and never call remember. Reply in one short line." },
  { tier: "lead", role: "lead", title: "组长", count: 1,
    instructions: "This is a cheap test; follow the thread brief step by step, exactly. Never spawn anything else, never message a " +
      "sub-agent, never cancel one unless the user tells you to. When the user tells you to do something, do exactly that." },
  // count 3: the project's run limit is the members' headcount, so all three runs start at once.
  { tier: "member", role: "dev", title: "开发", count: 3, permission_mode: "bypass",
    instructions: "This is a cheap test. Do exactly the instruction, nothing more: no tests, no exploration." },
];

const fileRun = (name) => `Create ${name}.txt at the repository root containing exactly: ${FILES[name]}. ` +
  "Use the Write tool in the repository directory, git add and git commit it, then call report_result with status completed " +
  "and a one-line summary. No other files.";

const BRIEF = [
  `Step 0 — call update_plan with steps [{"title":"two files","status":"doing"}] and flows ${MANUAL_FLOWS}, then go on in the same turn.`,
  "Step 1 — in ONE turn, call spawn_agent three times. The agent argument is ALWAYS the role \"dev\" (alpha, beta and waiter are titles, never agents):",
  `  (a) agent "dev", title "alpha", instruction: ${fileRun("alpha")}`,
  `  (b) agent "dev", title "beta", instruction: ${fileRun("beta")}`,
  "  (c) agent \"dev\", title \"waiter\", read_only true, instruction: Run `git rev-parse --abbrev-ref HEAD` once. Then call schedule_create with " +
    "name \"wait\", in_minutes 60 and message \"keep waiting\", and end your turn. Never call report_result. Do nothing else.",
  "Step 2 — still in that same turn, right after the three spawns, call finish with summary \"early\". It is expected to be refused " +
    "because sub-agents are running; then end your turn without anything else.",
  "Step 3 — each time a result [Agent aN · completed] arrives for alpha or beta, call merge_branch with source set to that handle.",
  "Step 4 — once alpha and beta are both merged, mark every step of your plan done with update_plan (open_pr refuses while a main task is open), " +
    "then call open_pr with a one-line title and end your turn. Wait for the user.",
].join("\n");

async function setup(c) {
  if (state.projectId) return;
  await c.put("/api/roles", { roles: ROLES.map((r, i) => roleBody(r, i, model)) });
  const node = await c.post("/api/nodes", { name: `rc-e2e-subagents-${Date.now() % 100000}` });
  state.nodeId = node.node.id;
  state.nodeToken = node.token;
  const conn = await c.post("/api/git/connections", { name: `local-subagents-${Date.now() % 100000}`, token: "ghp_e2eToken" });
  const project = await manualProject(c, { name: `subagents e2e ${Date.now() % 100000}`, delivery: { ci: { mode: "off" } },
    repos: [{ repo: REPO, git_connection_id: conn.id }] });
  state.projectId = project.id;
  check(true, `project ${project.id}, node ${node.node.id}, model ${model}`);
  save();
}

const q = (s) => s.replaceAll("'", "''");

/** leadCalls lists the thread lead's platform tool calls in order (tool, status, result text). */
function leadCalls(tid) {
  const rows = sql(`SELECT tc.tool, tc.status, replace(coalesce(tc.result->>'text', ''), E'\\n', ' ') FROM at_tool_calls tc
    JOIN at_agent_sessions s ON s.id = tc.session_id JOIN at_employees e ON e.id = s.employee_id
    WHERE e.tier = 'lead' AND e.thread_id = '${q(tid)}' ORDER BY tc.created_at`);
  return rows ? rows.split("\n").map((l) => { const [tool, status, ...text] = l.split("|"); return { tool, status, text: text.join("|") }; }) : [];
}

/** deliveries counts the result messages to the lead that carry a run (meta.run_ids, §5). */
const deliveries = (tid, runId) => Number(sql(`SELECT count(*) FROM at_messages WHERE conversation_id = '${q(tid)}'
  AND meta ? 'run_ids' AND meta->'run_ids' ? '${q(runId)}'`));

const openRunSessions = (tid) => Number(sql(`SELECT count(*) FROM at_agent_sessions s JOIN at_agent_runs r ON r.id = s.run_id
  WHERE r.thread_id = '${q(tid)}' AND s.state <> 'closed'`));

function remoteBranch(branch) {
  try {
    execFileSync("git", ["--git-dir", join(gitRoot, `${REPO}.git`), "rev-parse", "--verify", "--quiet", `refs/heads/${branch}`], { stdio: "ignore" });
    return true;
  } catch {
    return false;
  }
}

/** settled: a tool call has its final result (Later tools such as finish, merge_branch and open_pr pass through waiting). */
const settled = (x) => x.status === "done" || x.status === "failed";

const runs = async (c, tid) => (await c.get(`/api/threads/${tid}/agents`)).items ?? [];
const byTitle = (list) => Object.fromEntries(list.map((r) => [r.title, r]));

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
  const node = await waitFor("node online", () => nodeOnline(c, state.nodeId), { timeoutMs: 60_000 });
  check(true, `daemon online: ${node.version ?? ""}`);
  const sse = new SSE(c, `/api/projects/${state.projectId}/events`);
  const recorder = record(sse, log);
  if (!state.threadId) {
    state.threadId = (await c.post(`/api/projects/${state.projectId}/threads`, { title: "two files", brief: BRIEF })).id;
    save();
  }
  const tid = state.threadId;
  const answered = new Map();
  const t0 = await c.get(`/api/threads/${tid}`);

  // a. three runs spawned in one turn, own branches; the early finish refused.
  const spawned = byTitle(await waitFor("three runs spawned", async () => {
    await answerApprovals(c, state.projectId, answered);
    const list = await runs(c, tid);
    console.log(`  runs: ${list.map((r) => `${r.handle}:${r.title}:${r.status}`).join(" ") || "-"}`);
    return list.length >= 3 && list;
  }, { timeoutMs: 600_000, everyMs: 5000 }));
  const { alpha, beta, waiter } = spawned;
  check(alpha && beta && waiter, `runs alpha ${alpha?.handle}, beta ${beta?.handle}, waiter ${waiter?.handle}`, Object.keys(spawned));
  check(new Set([alpha.handle, beta.handle, waiter.handle]).size === 3, "three distinct handles");
  check(alpha.branch === `thread/${t0.no}/agent/${alpha.handle}` && beta.branch === `thread/${t0.no}/agent/${beta.handle}` && alpha.branch !== beta.branch,
    `alpha and beta on their own branches (${alpha.branch}, ${beta.branch})`);
  check(waiter.read_only && waiter.branch === "", "the waiter is read-only with no branch to merge");
  check([alpha, beta, waiter].every((r) => r.def_kind === "role" && r.def_name === "dev"), "all three are runs of the role dev");
  const early = await waitFor("the lead's early finish", async () => {
    const calls = leadCalls(tid);
    const i = calls.findIndex((x) => x.tool === "finish");
    return i >= 0 && settled(calls[i]) && { calls, i };
  }, { timeoutMs: 300_000, everyMs: 3000 });
  // Haiku now and then gets one spawn's arguments wrong and redoes it after the finish; what is
  // checked is that runs were open at the finish and the refusal names them.
  const spawnsBefore = early.calls.slice(0, early.i).filter((x) => x.tool === "spawn_agent" && x.status === "done");
  const openAtFinish = spawnsBefore.map((x) => /^(a\d+) /.exec(x.text)?.[1]).filter(Boolean);
  check(openAtFinish.length >= 2, `spawn_agent succeeded before the first finish (${openAtFinish.join(", ")}; ${early.calls.slice(0, early.i).filter((x) => x.tool === "spawn_agent").length} calls)`);
  // A refused finish is an ordinary answer (okText "The thread cannot end yet: <blocker>"), not an isError.
  const refusal = early.calls[early.i].text;
  check(early.calls[early.i].status === "done" && /cannot end yet/.test(refusal) && /still running/.test(refusal) && openAtFinish.every((h) => refusal.includes(h)),
    `finish refused while runs are open: ${refusal.slice(0, 160)}`);
  const still = await c.get(`/api/threads/${tid}`);
  check(!["review", "done"].includes(still.status), `the thread did not end (${still.status})`);

  // b. alpha and beta run and hand in once each; both merged, the PR opened.
  const done = byTitle(await waitFor("alpha and beta completed", async () => {
    await answerApprovals(c, state.projectId, answered);
    const list = await runs(c, tid);
    console.log(`  runs: ${list.map((r) => `${r.handle}:${r.status}${r.merged ? "+merged" : ""}`).join(" ")}`);
    const m = byTitle(list);
    return ["alpha", "beta"].every((k) => m[k]?.status === "completed") && list;
  }, { timeoutMs: 900_000, everyMs: 5000 }));
  const seen = (h, status) => sse.events.some((e) => e.event === "agent_run" && e.json?.thread_id === tid && e.json?.handle === h && e.json?.status === status);
  for (const r of [alpha, beta, waiter]) check(seen(r.handle, "running"), `agent_run SSE showed ${r.handle} running`);
  for (const k of ["alpha", "beta"]) {
    check(Object.keys(done[k].result?.commits ?? {}).length > 0, `${k} result names its commit (${JSON.stringify(done[k].result?.commits)})`);
    check(done[k].result?.summary, `${k} handed in a summary: ${String(done[k].result?.summary).slice(0, 100)}`);
  }
  await waitFor("alpha and beta merged, PR opened", async () => {
    const m = byTitle(await runs(c, tid));
    const pr = leadCalls(tid).find((x) => x.tool === "open_pr" && x.status === "done");
    return m.alpha?.merged && m.beta?.merged && pr;
  }, { timeoutMs: 600_000, everyMs: 5000 });
  const thread = await c.get(`/api/threads/${tid}`);
  const calls = leadCalls(tid);
  const merges = calls.filter((x) => x.tool === "merge_branch");
  check(merges.filter((x) => x.status === "done").length >= 2, `merge_branch succeeded twice (${merges.map((x) => x.status).join(", ")})`);
  check(calls.some((x) => x.tool === "open_pr" && x.status === "done"), "open_pr succeeded");
  for (const k of ["alpha", "beta"]) {
    check(deliveries(tid, done[k].id) === 1, `${done[k].handle}'s result reached the lead exactly once`);
    check(gitShow(gitRoot, REPO, thread.branch, `${k}.txt`)?.trim() === FILES[k], `${k}.txt on the thread branch`);
    await waitFor(`${done[k].branch} deleted after the merge`, async () => !remoteBranch(done[k].branch), { timeoutMs: 60_000, everyMs: 2000 });
    check(true, `${done[k].branch} deleted after the merge`);
  }
  check(thread.pr_number, `PR #${thread.pr_number} opened`);

  // e. the read-only waiter is still open and never pushed its branch.
  const w = await c.get(`/api/threads/${tid}/agents/${waiter.handle}`);
  check(w.status === "running", `the waiter is still running (${w.status})`);
  check(!remoteBranch(`thread/${t0.no}/agent/${waiter.handle}`), "the read-only run pushed no branch");

  // c/d. the lead cancels the waiter on the user's word, then finishes.
  await c.post(`/api/conversations/${tid}/messages`, { content: `Call cancel_agent with handle "${waiter.handle}" and reason "e2e cancel". Then call finish with a one-line summary.` });
  const cancelled = await waitFor("waiter cancelled", async () => {
    const r = await c.get(`/api/threads/${tid}/agents/${waiter.handle}`);
    return r.status === "cancelled" && r;
  }, { timeoutMs: 300_000, everyMs: 3000 });
  check(leadCalls(tid).some((x) => x.tool === "cancel_agent" && x.status === "done"), `cancel_agent succeeded (error_kind ${cancelled.error_kind})`);
  const again = await c.raw("POST", `/api/threads/${tid}/agents/${waiter.handle}/cancel`, { reason: "twice" });
  check(again.status === 409, `cancelling a cancelled run again is 409 (${again.status})`);
  await waitFor("waiter's cancel result delivered", async () => deliveries(tid, waiter.id) === 1, { timeoutMs: 60_000, everyMs: 2000 });
  check(true, "the waiter's cancel result reached the lead exactly once");

  // the thread ends: accept the PR, both files on main, no run session left.
  let accepted = false;
  const end = await waitFor("thread done", async () => {
    await answerApprovals(c, state.projectId, answered);
    const v = await c.get(`/api/threads/${tid}`);
    console.log(`  #${v.no} ${v.status}`);
    if (v.status === "review" && !accepted) {
      await checkManual(c, tid);
      await c.post(`/api/threads/${tid}/accept`, {});
      accepted = true;
      console.log(`  accepted #${v.no}`);
    }
    return v.status === "done" && v;
  }, { timeoutMs: 900_000, everyMs: 5000 });
  for (const k of ["alpha", "beta"]) check(gitShow(gitRoot, REPO, "main", `${k}.txt`)?.trim() === FILES[k], `${k}.txt merged into ${REPO} main`);
  for (const k of ["alpha", "beta", "waiter"]) check(deliveries(tid, spawned[k].id) === 1, `${spawned[k].handle} delivered once in total`);
  await waitFor("run sessions closed", async () => openRunSessions(tid) === 0, { timeoutMs: 120_000, everyMs: 3000 });
  check(true, `#${end.no} done, no run session open`);
  await sleep(1500);
  clearInterval(recorder);
  sse.close();
  writeFileSync(join(dir, "subagents-summary.json"), JSON.stringify({ state, runs: await runs(c, tid), leadCalls: leadCalls(tid), sseTypes: sse.types() }, null, 2));
}

main().then(() => process.exit(0), (e) => {
  console.error(e.stack ?? e);
  process.exit(1); // the SSE reader would keep the process alive
});
