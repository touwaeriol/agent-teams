#!/usr/bin/env node
// Real-Claude run for daemon restarts in the middle of work (#118 phase 0). The daemon runs under
// the launcher like on a real node, seeded with release A; release B is a second tarball the console
// serves for the update.
// The dev is a sub-agent run the lead spawns (spawn_agent, role dev); a message for a run in a turn
// is held until the turn ends (docs/v2/subagents.md §4.1), so the "mid-turn" message reaches it once,
// after the restart.
//   upgrade  the run does a long Bash step; the lead passes it a message mid-turn (message_agent); the
//            node is updated (wait_idle, short deadline, on_deadline=now); while it drains the idle lead
//            gets a user message, which is held and arrives once after the restart. The run resumes with
//            the cut-turn note naming its last tool call, finishes and pushes; every message is in the
//            transcripts once; Claude's resume answered the dangling tool_use as interrupted.
//   sigkill  the same work and mid-turn message; the daemon process is killed with SIGKILL mid-step (the
//            launcher restarts it); its old CLI and tools are gone, the run resumes, gets the message
//            once and finishes. (The credential helper's new/old secret check of the first rounds read
//            the CLI's environment and was dropped; cred.test.ts covers the stale-secret message.)
//   card     (run on its own: it makes the dev ask) the run waits on the user's approval card (the lead
//            hands the request over with review_permission ask_user) when the node updates: the
//            cancelled card's call gets the neutral maintenance denial.
//   offline  the daemon is stopped, a message for the idle lead waits in the outbox past its expiry
//            (expires_at moved back instead of waiting 10 minutes), the daemon comes back: the message
//            is sent again under the same msg_id and reaches the lead once (G3).
//   E2E_ENV_FILE=<scratch>/env NODE_PATH=<dir with pg> node deploy/e2e/run_upgrade_resume.mjs <scratch-dir> \
//     --seed <unpacked release A with node_modules> --next <release B .tgz> [--model haiku] [--only upgrade,sigkill,offline]
import { execFileSync, spawn } from "node:child_process";
import { copyFileSync, createWriteStream, existsSync, mkdirSync, readdirSync, readFileSync, readlinkSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";
import { REPORT, answerApprovals, daemonEnv, devRun, gitShow, login, nodeOnline, roleBody, sql } from "./harness.mjs";
import { check, readEnv, sleep, waitFor } from "./lib.mjs";

const dir = process.argv[2];
const arg = (name, dflt) => (process.argv.includes(name) ? process.argv[process.argv.indexOf(name) + 1] : dflt);
const model = arg("--model", "haiku");
const seed = arg("--seed");
const next = arg("--next");
const only = arg("--only", "upgrade,sigkill,offline").split(",");
const env = readEnv();
const base = env.AGENT_TEAMS_PUBLIC_URL;
const nodeDir = join(dir, "node-upgrade");
const claudeDir = process.env.CLAUDE_CONFIG_DIR ?? join(process.env.HOME, ".claude");
const tag = () => Math.random().toString(36).slice(2, 8).toUpperCase();
const report = []; // [item, ok, detail]
const note = (item, ok, detail) => (report.push([item, ok, detail]), console.log(`${ok ? "ok  " : "FAIL"} [${item}] ${detail}`));

const ROLES = [
  { tier: "coordinator", role: "coordinator", title: "统筹", count: 1, instructions: "Keep replies to one sentence." },
  { tier: "lead", role: "lead", title: "组长", count: 1, permission_mode: "bypass",
    instructions: "Keep it minimal. For a new thread: call update_plan with one main task, then call spawn_agent exactly once with agent \"dev\" and the brief copied verbatim as the instruction. " +
      "When the user asks you to pass a message to a sub-agent, call message_agent once with its handle and exactly that text, nothing else. " +
      "When you receive a [Permission request qN …] message, call review_permission with decision ask_user and reason \"请用户确认\". " +
      "When the user gives a code word to repeat, reply with just the code word. When a result [Agent aN · completed] arrives, report in one sentence." },
  { tier: "member", role: "dev", title: "开发", count: 1, permission_mode: "bypass",
    instructions: `Follow the numbered steps exactly, one tool call per step, in your worktree. A message that arrives adds a step: do it next. Then ${REPORT}. No other files, no tests, no exploration.` },
];

const brief = (k) => [
  "Do these steps in order, one tool call per step, in your worktree:",
  // A loop, not "sleep 120 && …": Claude Code blocks a foreground sleep chained with a command.
  `1. Run with Bash in the foreground (timeout 600000 ms, not in the background): for i in $(seq 120); do sleep 1; done; echo one > step1-${k}.txt`,
  `2. Write the file step2-${k}.txt containing: two`,
  `3. Run with Bash: git add -A && git commit -qm "e2e ${k}" && git push origin HEAD`,
  `4. Then ${REPORT}.`,
].join("\n");

// ---- daemon under the launcher ----

const SESSION_VARS = /^(CLAUDECODE|CLAUDE_CODE_(?!OAUTH)|CLAUDE_PID|CLAUDE_EFFORT|CLAUDE_AUTOCOMPACT|CLAUDE_AGENT_SDK_|GIT_CONFIG_|GH_TOKEN|GITHUB_TOKEN)/;

function startLauncher(token) {
  for (const d of ["config", "data", "state", "run", "root"]) mkdirSync(join(nodeDir, d), { recursive: true });
  const clean = Object.fromEntries(Object.entries(daemonEnv(nodeDir)).filter(([k]) => !SESSION_VARS.test(k)));
  const out = createWriteStream(join(nodeDir, "daemon.log"), { flags: "a" });
  const child = spawn(process.execPath, [join(seed, "launch.mjs"), "run", "--console", base, "--token", token, "--root", join(nodeDir, "root"),
    "--state", join(nodeDir, "state"), "--max-sessions", "6", "--git-base-url", `file://${env.E2E_GIT_ROOT}`, "--log-level", "debug"],
  { env: { ...clean, AGENT_TEAMS_SEED: seed, CLAUDE_CONFIG_DIR: claudeDir }, stdio: ["ignore", "pipe", "pipe"] });
  child.stdout.pipe(out);
  child.stderr.pipe(out);
  return child;
}

async function stopLauncher(launcher) {
  if (launcher.exitCode !== null) return;
  const exited = new Promise((r) => launcher.once("exit", r));
  launcher.kill("SIGTERM");
  await exited;
}

/** The daemon process the launcher runs (its only node child). */
const daemonPid = (launcher) => Number(execFileSync("pgrep", ["-P", String(launcher.pid), "-f", "node.mjs"]).toString().trim().split("\n")[0]);

const release = (nodeId) => sql(`SELECT last_hello->>'version' FROM at_nodes WHERE id = '${nodeId}'`);

// ---- sessions, messages, transcripts ----

/** The thread's dev run (the one the lead spawned): its handle names it in session() and the notes. */
const devHandle = (threadId) => sql(`SELECT handle FROM at_agent_runs WHERE thread_id = '${threadId}' AND def_name = 'dev' ORDER BY created_at LIMIT 1`);

/** The live session of the thread's lead (name "lead") or of one of its runs (name = its handle, e.g. a1). */
function session(threadId, name) {
  const row = sql(`SELECT a.id || '|' || a.state || '|' || coalesce(a.sdk_session_id, '') || '|' || a.cwd FROM at_agent_sessions a
    LEFT JOIN at_employees e ON e.id = a.employee_id LEFT JOIN at_agent_runs r ON r.id = a.run_id
    WHERE ((a.thread_id = '${threadId}' AND '${name}' = 'lead' AND e.tier = 'lead') OR (r.thread_id = '${threadId}' AND r.handle = '${name}'))
    AND a.state <> 'closed' ORDER BY a.opened_at DESC LIMIT 1`);
  if (!row) return null;
  const [id, state, sdk, cwd] = row.split("|");
  return { id, state, sdk, cwd };
}

/** The session's current transcript (the file of its latest SDK session id). */
function transcript(s) {
  const projects = join(claudeDir, "projects");
  for (const d of readdirSync(projects)) {
    const f = join(projects, d, `${s.sdk}.jsonl`);
    if (!existsSync(f)) continue;
    const lines = readFileSync(f, "utf8").split("\n").filter(Boolean).map((l) => { try { return JSON.parse(l); } catch { return { broken: l.slice(0, 120) }; } });
    lines.broken = lines.filter((l) => l.broken !== undefined).map((l) => l.broken); // a line cut by a killed writer
    return lines;
  }
  return [];
}

/** Every transcript line is whole JSON (no writer was killed halfway through a line). */
function checkWhole(item, lines) {
  note(item, (lines.broken ?? []).length === 0, `transcript lines all whole JSON (${lines.length} lines): ${JSON.stringify(lines.broken ?? [])}`);
}

/** How many times text reached the model as input: user lines (not tool results) and queued-command attachments. */
function arrivals(lines, text) {
  return lines.filter((l) => {
    if (l.type === "attachment") return l.attachment?.type === "queued_command" && JSON.stringify(l.attachment).includes(text);
    if (l.type !== "user") return false;
    const c = l.message?.content;
    if (Array.isArray(c) && c.some((x) => x.type === "tool_result")) return false;
    return JSON.stringify(c).includes(text);
  }).length;
}

/** The result the first call of the long step got (the call the restart cut). */
function cutResult(lines, k) {
  const call = lines.flatMap((l) => (l.type === "assistant" && Array.isArray(l.message?.content) ? l.message.content : []))
    .find((x) => x.type === "tool_use" && String(x.input?.command).includes(`step1-${k}`));
  return lines.flatMap((l) => (l.type === "user" && Array.isArray(l.message?.content) ? l.message.content : []))
    .find((x) => x.type === "tool_result" && x.tool_use_id === call?.id);
}

/** The tool results Claude's resume wrote for tool calls the restart cut off. */
function interrupted(lines) {
  return lines.flatMap((l) => (l.type === "user" && Array.isArray(l.message?.content) ? l.message.content : []))
    .filter((x) => x.type === "tool_result" && x.is_error && /interrupt/i.test(JSON.stringify(x.content)));
}

const resumeNote = (threadId, after) =>
  sql(`SELECT content FROM at_messages WHERE conversation_id = '${threadId}' AND (meta->>'resume_cut')::boolean
    AND meta->>'to' = '${devHandle(threadId)}' AND created_at > '${after}' ORDER BY created_at DESC LIMIT 1`);

const userMessage = (threadId, text) =>
  sql(`SELECT coalesce(meta->>'msg_id', '') || '|' || coalesce(delivered_at::text, '') FROM at_messages
    WHERE conversation_id = '${threadId}' AND role = 'user' AND content LIKE '%${text}%' ORDER BY created_at DESC LIMIT 1`);

const now = () => sql("SELECT now()");

// ---- the work ----

async function openThread(c, st, title, k) {
  const t = await c.post(`/api/projects/${st.projectId}/threads`, { title, brief: brief(k) });
  check(true, `thread ${t.id} (${title})`);
  return t;
}

/** Waits until the dev run is in its long Bash step (turn running, the sleep under its worktree). */
async function inLongStep(t, k) {
  return waitFor(`the dev run in the sleep of ${k}`, async () => {
    const s = session(t.id, devHandle(t.id));
    if (s?.state !== "turn_running") return null;
    try {
      execFileSync("pgrep", ["-f", `step1-${k}`]);
      return s;
    } catch {
      return null;
    }
  }, { timeoutMs: 600_000, everyMs: 2000 });
}

async function finished(c, t, k) {
  const run = await devRun(c, t.id, ["completed"], { timeoutMs: 1_200_000, everyMs: 5000 });
  const pushed = gitShow(env.E2E_GIT_ROOT, "local/hello", run.branch, `step2-${k}.txt`);
  return { run, branch: run.branch, pushed };
}

function checkResume(item, t, after, k) {
  const text = resumeNote(t.id, after);
  note(item, Boolean(text), `resume note sent to the run: ${JSON.stringify((text ?? "").slice(0, 400))}`);
  note(item, /节点维护|结果未知/.test(text ?? ""), "the note uses the new cut-turn wording");
  // input_digest keeps ~200 characters: the command's "cd <worktree> &&" prefix may push the file name out.
  note(item, /中断前最后一步：Bash（/.test(text ?? "") && /seq 120|step1-/.test(text), "the note names the last tool call (Bash … seq 120)");
  const last = /中断前最后一步：(.*)/.exec(text ?? "")?.[1] ?? "";
  note(item, !/"command":"cd \//.test(last), `the last step is not filled with a cd <worktree> prefix: ${last.slice(0, 200)}`);
}

/** The lead passes the run a message while its long step runs; returns the code word once the
 * platform holds it for the run (run_held) or, if the turn already ended, delivered it. */
async function pushMidTurn(c, t, k) {
  const mid = `MIDTURN-${tag()}`;
  const handle = devHandle(t.id);
  await c.post(`/api/conversations/${t.id}/messages`, { content: `Pass this message to ${handle} with message_agent, exactly: ` +
    `"${mid}: also write midturn-${k}.txt containing ${mid}, then git add, git commit and git push origin HEAD."` });
  await waitFor("the lead's message for the run is kept", async () =>
    sql(`SELECT 1 FROM at_messages WHERE conversation_id = '${t.id}' AND content LIKE '%${mid}%' AND role <> 'user'
      AND (meta ? 'run_held' OR delivered_at IS NOT NULL) LIMIT 1`),
  { timeoutMs: 300_000 });
  return mid;
}

/** The mid-turn message survived the restart: acted on (its file pushed) and in the transcript once. */
function checkMidTurn(item, done, devLines, mid, k) {
  const file = gitShow(env.E2E_GIT_ROOT, "local/hello", done.branch, `midturn-${k}.txt`);
  note(item, Boolean(file?.includes(mid)), `the mid-turn message was acted on (midturn-${k}.txt pushed)`);
  const n = arrivals(devLines, mid);
  note(item, n === 1, `mid-turn message in the run's transcript ${n} time(s)`);
}

async function upgrade(c, st) {
  const k = `u${tag()}`;
  const t = await openThread(c, st, "upgrade mid-turn", k);
  const dev = await inLongStep(t, k);
  // A message for the run while its turn runs (held until the turn ends).
  const mid = await pushMidTurn(c, t, k);
  const lead = session(t.id, "lead");
  const devPids = sessionPids(dev);
  const before = now();
  const from = release(st.nodeId);
  const served = join(env.NODE_DIST_DIR, basename(next));
  copyFileSync(next, served);
  utimesSync(served, new Date(), new Date());
  await c.post(`/api/nodes/${st.nodeId}/upgrade`, { mode: "wait_idle", deadline_s: 40, on_deadline: "now" });
  await waitFor("the node drains", async () => (await nodeOnline(c, st.nodeId))?.upgrade?.phase === "draining", { timeoutMs: 120_000, everyMs: 1000 });
  note("1-upgrade", true, `drain started with the run mid-step (release ${from})`);
  // A user message to the idle lead while the node drains: held until the restart.
  const drain = `DRAIN-${tag()}`;
  await c.post(`/api/conversations/${t.id}/messages`, { content: `Code word ${drain}: reply with just this code word.` });
  await sleep(8000);
  const held = userMessage(t.id, drain);
  note("2-drain", Boolean(held) && held.split("|")[1] === "", `message to the idle lead during the drain is held (delivered_at empty): ${held}`);
  await waitFor("the node runs release B", async () => release(st.nodeId) !== from && (await nodeOnline(c, st.nodeId)), { timeoutMs: 300_000, everyMs: 2000 });
  note("1-upgrade", true, `node updated ${from} → ${release(st.nodeId)} (on_deadline=now cut the run's turn)`);
  checkGone("1-upgrade-orphans", devPids, "the updated daemon");
  await waitFor("the held message arrives after the restart", async () => userMessage(t.id, drain).split("|")[1], { timeoutMs: 300_000 });
  await waitFor("the run gets the resume note", async () => resumeNote(t.id, before), { timeoutMs: 300_000 });
  checkResume("1-upgrade", t, before, k);
  const done = await finished(c, t, k);
  note("1-upgrade", Boolean(done.pushed), `the run ${done.run.handle} handed in (${done.run.status}) and pushed step2 to ${done.branch}`);
  note("3-mcp", true, "the run called report_result after the restart (platform MCP rebound)");
  const devLines = transcript(session(t.id, done.run.handle) ?? dev);
  checkMidTurn("2-midturn", done, devLines, mid, k);
  checkWhole("2-transcript", devLines);
  const leadLines = transcript(session(t.id, "lead") ?? lead);
  const m = arrivals(leadLines, drain);
  note("2-drain", m === 1, `held message in the lead's transcript ${m} time(s)`);
  // A drained daemon stops the CLI gracefully: it records the killed command's own result (exit 137), so
  // here the resume has nothing to fill in; the SIGKILL case checks the synthetic result.
  const cut = cutResult(devLines, k);
  note("4-interrupted", Boolean(cut?.is_error), `the cut call's result after the update: ${JSON.stringify(cut?.content ?? null).slice(0, 300)}`);
}

/** Every live process of a session: the CLI and the tools it runs work under the session's directory. */
function sessionPids(s) {
  const root = join(nodeDir, "root", s.cwd);
  return readdirSync("/proc").filter((p) => /^\d+$/.test(p)).filter((pid) => {
    try {
      return readlinkSync(`/proc/${pid}/cwd`).startsWith(root) && alive(pid);
    } catch {
      return false;
    }
  });
}

/** Running, not a zombie. */
function alive(pid) {
  try {
    return !/^\S+ \(.*\) Z /.test(readFileSync(`/proc/${pid}/stat`, "utf8"));
  } catch {
    return false;
  }
}

/** None of a session's processes from before the restart (the CLI and the tools it ran) is still alive. */
function checkGone(item, pids, who) {
  const left = pids.filter(alive);
  const ps = left.length ? execFileSync("ps", ["-o", "pid,ppid,pgid,sid,lstart,args", "-p", left.join(",")]).toString() : "none left";
  note(item, pids.length > 0 && left.length === 0, `${who} left none of the run's ${pids.length} processes (CLI and its tools): ${ps}`);
}

/** uuids written more than once to a transcript (two CLIs on one session). */
function duplicateUuids(lines) {
  const seen = new Map();
  for (const l of lines) if (l.uuid) seen.set(l.uuid, (seen.get(l.uuid) ?? 0) + 1);
  return [...seen].filter(([, n]) => n > 1).map(([u]) => u);
}

async function sigkill(c, st, launcher) {
  const k = `k${tag()}`;
  const t = await openThread(c, st, "sigkill mid-turn", k);
  const dev = await inLongStep(t, k);
  const mid = await pushMidTurn(c, t, k);
  const oldPids = sessionPids(dev);
  const before = now();
  const pid = daemonPid(launcher);
  process.kill(pid, "SIGKILL");
  note("1-sigkill", true, `daemon ${pid} killed with SIGKILL mid-step`);
  await waitFor("the launcher restarts the daemon", async () => { try { return daemonPid(launcher) !== pid && (await nodeOnline(c, st.nodeId)); } catch { return null; } }, { timeoutMs: 120_000 });
  checkGone("1-orphans", oldPids, `the killed daemon (pgid ${pid})`);
  await waitFor("the run gets the resume note", async () => resumeNote(t.id, before), { timeoutMs: 300_000 });
  checkResume("1-sigkill", t, before, k);
  const done = await finished(c, t, k);
  note("1-sigkill", Boolean(done.pushed), `the run ${done.run.handle} handed in (${done.run.status}) and pushed step2 to ${done.branch}`);
  note("3-git", Boolean(done.pushed), "git push after the restart works");
  const devLines = transcript(session(t.id, done.run.handle) ?? dev);
  checkMidTurn("2-midturn-sigkill", done, devLines, mid, k);
  checkWhole("2-transcript", devLines);
  const dups = duplicateUuids(devLines);
  note("1-orphans", dups.length === 0, `no uuid written twice to the run's transcript (one CLI): ${JSON.stringify(dups)}`);
  const cut = cutResult(devLines, k);
  note("1-orphans", /interrupt/i.test(JSON.stringify(cut?.content ?? "")), `the cut command was not finished by the old CLI; its only result: ${JSON.stringify(cut?.content ?? null).slice(0, 160)}`);
  const synthetic = interrupted(devLines);
  note("4-interrupted", synthetic.length > 0, `SIGKILL: resume answered the dangling tool_use: ${JSON.stringify(synthetic.map((x) => x.content)).slice(0, 300)}`);
}

/**
 * A dev run that asks for its writes (its lead hands each request to the user) waits on the user's
 * approval card when the node updates: the daemon's shutdown cancels the card, and Claude gets the
 * neutral maintenance denial, not "STOP … wait for the user". Then the card is answered and the run
 * hands in.
 */
async function card(c, st) {
  await c.put("/api/roles", { roles: ROLES.map((r, i) => roleBody(r.role === "dev" ? { ...r, permission_mode: "ask" } : r, i, model)) });
  const k = `c${tag()}`;
  const t = await c.post(`/api/projects/${st.projectId}/threads`, { title: "card at update",
    brief: `Do these steps in order, one tool call per step, in your worktree:\n1. Write the file card-${k}.txt containing: card\n2. Then ${REPORT}.` });
  const pending = await waitFor("the run's write waits on the user's card", async () =>
    ((await c.get(`/api/projects/${st.projectId}/waiting`)).questions ?? []).find((q) => q.kind === "approval" && JSON.stringify(q.detail ?? {}).includes(`card-${k}`)),
  { timeoutMs: 600_000, everyMs: 2000 });
  const dev = session(t.id, pending.asker);
  const from = release(st.nodeId);
  const served = join(env.NODE_DIST_DIR, basename(next));
  copyFileSync(next, served);
  utimesSync(served, new Date(), new Date());
  await c.post(`/api/nodes/${st.nodeId}/upgrade`, { mode: arg("--card-mode", "wait_idle") }); // a turn that only waits on a card does not hold the drain
  await waitFor("the node runs release B", async () => release(st.nodeId) !== from && (await nodeOnline(c, st.nodeId)), { timeoutMs: 300_000, everyMs: 2000 });
  note("2-card", true, `node updated ${from} → ${release(st.nodeId)} while card ${pending.id} was open`);
  const answered = new Map();
  const run = await waitFor("the run hands in after the card is answered", async () => {
    await answerApprovals(c, st.projectId, answered);
    return (await c.get(`/api/threads/${t.id}/agents`)).items?.find((r) => r.def_name === "dev" && r.status === "completed");
  }, { timeoutMs: 900_000, everyMs: 3000 });
  note("2-card", true, `the run ${run.handle} handed in (${run.status})`);
  const results = transcript(session(t.id, run.handle) ?? dev).flatMap((l) => (l.type === "user" && Array.isArray(l.message?.content) ? l.message.content : []))
    .filter((x) => x.type === "tool_result" && x.is_error).map((x) => JSON.stringify(x.content));
  note("2-card", results.some((r) => r.includes("节点维护，这次工具调用没有执行")), `the cancelled card's call got the neutral denial: ${results.join(" | ").slice(0, 400)}`);
  const stop = results.filter((r) => r.includes("STOP what you are doing"));
  note("2-card", stop.length === 0, `no "STOP … wait for the user" result (${stop.length})`);
}

async function offline(c, st, launcher) {
  const t = (await c.get(`/api/projects/${st.projectId}/threads`))[0] ?? await openThread(c, st, "offline", `o${tag()}`);
  await waitFor("the lead is idle", async () => ["active", "parked"].includes(session(t.id, "lead")?.state), { timeoutMs: 600_000, everyMs: 3000 });
  await stopLauncher(launcher);
  await waitFor("node offline", async () => !(await nodeOnline(c, st.nodeId)), { timeoutMs: 120_000 });
  const word = `OFFLINE-${tag()}`;
  await c.post(`/api/conversations/${t.id}/messages`, { content: `Code word ${word}: reply with just this code word.` });
  const msgId = await waitFor("the message is queued", async () => userMessage(t.id, word).split("|")[0], { timeoutMs: 60_000 });
  // Ten minutes offline, compressed: the queued send's expiry is moved into the past.
  sql(`UPDATE at_node_commands SET expires_at = now() - interval '1 second' WHERE idem_key = 'session.send:${msgId}' RETURNING seq`);
  const relaunched = startLauncher(st.token);
  await waitFor("node online again", () => nodeOnline(c, st.nodeId), { timeoutMs: 120_000 });
  await waitFor("the expired send is delivered", async () => userMessage(t.id, word).split("|")[1], { timeoutMs: 300_000 });
  const cmd = sql(`SELECT status || '|' || seq FROM at_node_commands WHERE idem_key = 'session.send:${msgId}'`);
  note("5-g3", true, `expired send queued again under the same msg_id ${msgId} (command now ${cmd})`);
  await sleep(15_000);
  const n = arrivals(transcript(session(t.id, "lead")), word);
  note("5-g3", n === 1, `the message reached the lead ${n} time(s)`);
  return relaunched;
}

async function setup(c) {
  await c.put("/api/roles", { roles: ROLES.map((r, i) => roleBody(r, i, model)) });
  const nodes = await c.get("/api/nodes"); // earlier runs' nodes count against the quota
  for (const n of (nodes.nodes ?? nodes).filter((x) => x.name.startsWith("e2e-upgrade-"))) await c.call("DELETE", `/api/nodes/${n.id}`);
  const node = await c.post("/api/nodes", { name: `e2e-upgrade-${Date.now() % 100000}` });
  const conn = await c.post("/api/git/connections", { name: `local-${Date.now() % 100000}`, token: "ghp_e2eToken" });
  const project = await c.post("/api/projects", { name: `upgrade e2e ${Date.now() % 100000}`, repos: [{ repo: "local/hello", git_connection_id: conn.id }] });
  check(true, `project ${project.id}, node ${node.node.id}, model ${model}`);
  return { projectId: project.id, nodeId: node.node.id, token: node.token };
}

function versions() {
  const sdk = JSON.parse(readFileSync(join(seed, "node_modules/@anthropic-ai/claude-agent-sdk/package.json"), "utf8")).version;
  let cli = "";
  try { cli = execFileSync("claude", ["--version"]).toString().trim(); } catch { /* none on PATH */ }
  return { sdk, cli };
}

async function main() {
  check(Boolean(seed && next && existsSync(join(seed, "launch.mjs")) && existsSync(next)), "release A (--seed) and B (--next) given");
  rmSync(nodeDir, { recursive: true, force: true });
  const c = await login(base);
  const st = await setup(c);
  let launcher = startLauncher(st.token);
  const v = versions();
  try {
    await waitFor("node online", () => nodeOnline(c, st.nodeId), { timeoutMs: 120_000 });
    check(true, `node online on release ${release(st.nodeId)} (agent SDK ${v.sdk}, ${v.cli})`);
    const steps = { upgrade: () => upgrade(c, st), sigkill: () => sigkill(c, st, launcher), card: () => card(c, st), offline: async () => { launcher = await offline(c, st, launcher); } };
    for (const name of only) {
      try {
        await steps[name]();
      } catch (e) {
        note(name, false, e.message);
      }
    }
  } finally {
    await stopLauncher(launcher);
    writeFileSync(join(dir, "upgrade-resume-report.json"), JSON.stringify({ versions: v, report }, null, 2));
  }
  const failed = report.filter((r) => !r[1]);
  console.log(`\n${report.length - failed.length}/${report.length} checks passed`);
  if (failed.length) process.exitCode = 1;
}

main().catch((e) => {
  console.error(e.stack ?? e);
  process.exitCode = 1;
});
