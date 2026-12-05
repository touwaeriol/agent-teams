#!/usr/bin/env node
// Real-Claude run for daemon restarts in the middle of work (#118 phase 0). The daemon runs under
// the launcher like on a real node, seeded with release A; release B is a second tarball the console
// serves for the update.
//   upgrade  the dev runs a long Bash step; the lead gets a message for the dev mid-turn; the node is
//            updated (wait_idle, short deadline, on_deadline=now); while it drains the idle lead gets a
//            user message, which is held and arrives once after the restart. The dev resumes with the
//            cut-turn note naming its last tool call, finishes and pushes; every message is in the
//            transcripts once; Claude's resume answered the dangling tool_use as interrupted.
//   sigkill  the same work and mid-turn message; the daemon process is killed with SIGKILL mid-step (the
//            launcher restarts it); the dev resumes, gets the message once and finishes; the credential
//            helper answers the new session secret and refuses the old one.
//   offline  the daemon is stopped, a message for the idle lead waits in the outbox past its expiry
//            (expires_at moved back instead of waiting 10 minutes), the daemon comes back: the message
//            is sent again under the same msg_id and reaches the lead once (G3).
//   E2E_ENV_FILE=<scratch>/env NODE_PATH=<dir with pg> node deploy/e2e/run_upgrade_resume.mjs <scratch-dir> \
//     --seed <unpacked release A with node_modules> --next <release B .tgz> [--model haiku] [--only upgrade,sigkill,offline]
import { execFileSync, spawn } from "node:child_process";
import { copyFileSync, createWriteStream, existsSync, mkdirSync, readdirSync, readFileSync, rmSync, utimesSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";
import { daemonEnv, gitShow, login, nodeOnline, roleBody, sql } from "./harness.mjs";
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
  { tier: "lead", role: "lead", title: "组长", count: 1, can_delegate: true, permission_mode: "bypass",
    instructions: "Keep it minimal. For a new thread: call update_plan with one main task, then assign_task exactly one task to role dev whose instruction is the brief copied verbatim. When the user asks you to pass a message to dev-1, call send_message once with exactly that text and nothing else. When the user gives a code word to repeat, reply with just the code word. When the dev reports the task done, report in one sentence." },
  { tier: "member", role: "dev", title: "开发", count: 1, permission_mode: "bypass",
    instructions: "Follow the numbered steps exactly, one tool call per step, in your worktree. A message that arrives while you work adds a step: do it before the next numbered step. Then call complete_task with a one-line summary. No other files, no tests, no exploration." },
];

const brief = (k) => [
  "Do these steps in order, one tool call per step, in your worktree:",
  // A loop, not "sleep 120 && …": Claude Code blocks a foreground sleep chained with a command.
  `1. Run with Bash in the foreground (timeout 600000 ms, not in the background): for i in $(seq 120); do sleep 1; done; echo one > step1-${k}.txt`,
  `2. Write the file step2-${k}.txt containing: two`,
  `3. Run with Bash: git add -A && git commit -qm "e2e ${k}" && git push origin HEAD`,
  "4. Call complete_task with a one-line summary.",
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

/** The live session of an employee of the thread; name "lead" is the thread's lead (lead-1, lead-2 …). */
function session(threadId, name) {
  const row = sql(`SELECT a.id || '|' || a.state || '|' || coalesce(a.sdk_session_id, '') || '|' || a.cwd FROM at_agent_sessions a
    JOIN at_employees e ON e.id = a.employee_id WHERE a.thread_id = '${threadId}' AND (e.name = '${name}' OR ('${name}' = 'lead' AND e.tier = 'lead')) AND a.state <> 'closed'
    ORDER BY a.opened_at DESC LIMIT 1`);
  if (!row) return null;
  const [id, state, sdk, cwd] = row.split("|");
  return { id, state, sdk, cwd };
}

/** The session's current transcript (the file of its latest SDK session id). */
function transcript(s) {
  const projects = join(claudeDir, "projects");
  for (const d of readdirSync(projects)) {
    const f = join(projects, d, `${s.sdk}.jsonl`);
    if (existsSync(f)) return readFileSync(f, "utf8").split("\n").filter(Boolean).map((l) => { try { return JSON.parse(l); } catch { return {}; } });
  }
  return [];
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
    AND created_at > '${after}' ORDER BY created_at DESC LIMIT 1`);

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

/** Waits until the dev is in its long Bash step (turn running, the sleep under its worktree). */
async function inLongStep(t, k) {
  return waitFor(`dev-1 in the sleep of ${k}`, async () => {
    const s = session(t.id, "dev-1");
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
  const task = await waitFor(`the dev completes ${k}`, async () =>
    ((await c.get(`/api/threads/${t.id}/tasks`)) ?? []).find((x) => x.claimed_by?.startsWith("dev") && ["review", "merging", "done"].includes(x.status)),
  { timeoutMs: 1_200_000, everyMs: 5000 });
  const branch = `thread/${t.no}/dev-1`;
  const pushed = gitShow(env.E2E_GIT_ROOT, "local/hello", branch, `step2-${k}.txt`);
  return { task, branch, pushed };
}

function checkResume(item, t, after, k) {
  const text = resumeNote(t.id, after);
  note(item, Boolean(text), `resume note sent to the dev: ${JSON.stringify((text ?? "").slice(0, 400))}`);
  note(item, /节点维护|结果未知/.test(text ?? ""), "the note uses the new cut-turn wording");
  // input_digest keeps ~200 characters: the command's "cd <worktree> &&" prefix may push the file name out.
  note(item, /中断前最后一步：Bash（/.test(text ?? "") && /seq 120|step1-/.test(text), "the note names the last tool call (Bash … seq 120)");
}

/** The lead passes the dev a message while its long step runs; returns the code word once it is in the dev's runtime. */
async function pushMidTurn(c, t, k) {
  const mid = `MIDTURN-${tag()}`;
  await c.post(`/api/conversations/${t.id}/messages`, { content: `Pass this message to dev-1 with send_message, exactly: "${mid}: before step 3 also write midturn-${k}.txt containing ${mid}."` });
  await waitFor("the mid-turn message reaches the dev's runtime", async () =>
    sql(`SELECT 1 FROM at_messages WHERE conversation_id = '${t.id}' AND content LIKE '%${mid}%' AND role <> 'user' AND delivered_at IS NOT NULL LIMIT 1`),
  { timeoutMs: 300_000 });
  return mid;
}

/** The mid-turn message survived the restart: acted on (its file pushed) and in the transcript once. */
function checkMidTurn(item, done, devLines, mid, k) {
  const file = gitShow(env.E2E_GIT_ROOT, "local/hello", done.branch, `midturn-${k}.txt`);
  note(item, Boolean(file?.includes(mid)), `the mid-turn message was acted on (midturn-${k}.txt pushed)`);
  const n = arrivals(devLines, mid);
  note(item, n === 1, `mid-turn message in the dev's transcript ${n} time(s)`);
}

async function upgrade(c, st) {
  const k = `u${tag()}`;
  const t = await openThread(c, st, "upgrade mid-turn", k);
  const dev = await inLongStep(t, k);
  // A message for the dev pushed into its running turn.
  const mid = await pushMidTurn(c, t, k);
  const lead = session(t.id, "lead");
  const before = now();
  const from = release(st.nodeId);
  const served = join(env.NODE_DIST_DIR, basename(next));
  copyFileSync(next, served);
  utimesSync(served, new Date(), new Date());
  await c.post(`/api/nodes/${st.nodeId}/upgrade`, { mode: "wait_idle", deadline_s: 40, on_deadline: "now" });
  await waitFor("the node drains", async () => (await nodeOnline(c, st.nodeId))?.upgrade?.phase === "draining", { timeoutMs: 120_000, everyMs: 1000 });
  note("1-upgrade", true, `drain started with the dev mid-step (release ${from})`);
  // A user message to the idle lead while the node drains: held until the restart.
  const drain = `DRAIN-${tag()}`;
  await c.post(`/api/conversations/${t.id}/messages`, { content: `Code word ${drain}: reply with just this code word.` });
  await sleep(8000);
  const held = userMessage(t.id, drain);
  note("2-drain", Boolean(held) && held.split("|")[1] === "", `message to the idle lead during the drain is held (delivered_at empty): ${held}`);
  await waitFor("the node runs release B", async () => release(st.nodeId) !== from && (await nodeOnline(c, st.nodeId)), { timeoutMs: 300_000, everyMs: 2000 });
  note("1-upgrade", true, `node updated ${from} → ${release(st.nodeId)} (on_deadline=now cut the dev's turn)`);
  await waitFor("the held message arrives after the restart", async () => userMessage(t.id, drain).split("|")[1], { timeoutMs: 300_000 });
  await waitFor("the dev gets the resume note", async () => resumeNote(t.id, before), { timeoutMs: 300_000 });
  checkResume("1-upgrade", t, before, k);
  const done = await finished(c, t, k);
  note("1-upgrade", Boolean(done.pushed), `the dev finished (${done.task.id} ${done.task.status}) and pushed step2 to ${done.branch}`);
  note("3-mcp", true, "the dev called complete_task after the restart (platform MCP rebound)");
  const devLines = transcript(session(t.id, "dev-1") ?? dev);
  checkMidTurn("2-midturn", done, devLines, mid, k);
  const leadLines = transcript(session(t.id, "lead") ?? lead);
  const m = arrivals(leadLines, drain);
  note("2-drain", m === 1, `held message in the lead's transcript ${m} time(s)`);
  // A drained daemon stops the CLI gracefully: it records the killed command's own result (exit 137), so
  // here the resume has nothing to fill in; the SIGKILL case checks the synthetic result.
  const cut = cutResult(devLines, k);
  note("4-interrupted", Boolean(cut?.is_error), `the cut call's result after the update: ${JSON.stringify(cut?.content ?? null).slice(0, 300)}`);
}

/** The cred helper environment of the claude process of a session (AT_CRED_*), from /proc. */
function credEnv(sessionId) {
  for (const pid of readdirSync("/proc").filter((p) => /^\d+$/.test(p))) {
    let raw;
    try { raw = readFileSync(`/proc/${pid}/environ`, "utf8"); } catch { continue; }
    if (!raw.includes(`AT_CRED_SESSION=${sessionId}\0`)) continue;
    const e = Object.fromEntries(raw.split("\0").filter(Boolean).map((kv) => [kv.slice(0, kv.indexOf("=")), kv.slice(kv.indexOf("=") + 1)]));
    return { sock: e.AT_CRED_SOCK, session: e.AT_CRED_SESSION, secret: e.AT_CRED_SECRET };
  }
  return null;
}

function askHelper(cred) {
  const entry = join(nodeDir, "data", "agent-teams", "current", "node.mjs");
  const r = execFileSync("bash", ["-c", `printf 'protocol=https\\nhost=github.com\\npath=local/hello.git\\n\\n' | "${process.execPath}" "${entry}" git-credential --socket "$1" --session "$2" --secret "$3" get 2>&1; echo "exit=$?"`,
    "_", cred.sock, cred.session, cred.secret]).toString();
  return r.replace(/password=.*/g, "password=<redacted>");
}

async function sigkill(c, st, launcher) {
  const k = `k${tag()}`;
  const t = await openThread(c, st, "sigkill mid-turn", k);
  const dev = await inLongStep(t, k);
  const mid = await pushMidTurn(c, t, k);
  const old = credEnv(dev.id);
  note("3-cred", Boolean(old), `old session secret found for ${dev.id}`);
  const before = now();
  const pid = daemonPid(launcher);
  process.kill(pid, "SIGKILL");
  note("1-sigkill", true, `daemon ${pid} killed with SIGKILL mid-step`);
  await waitFor("the launcher restarts the daemon", async () => { try { return daemonPid(launcher) !== pid && (await nodeOnline(c, st.nodeId)); } catch { return null; } }, { timeoutMs: 120_000 });
  await waitFor("the dev gets the resume note", async () => resumeNote(t.id, before), { timeoutMs: 300_000 });
  checkResume("1-sigkill", t, before, k);
  const fresh = await waitFor("the resumed dev's claude process", async () => { const e = credEnv(dev.id); return e && e.secret !== old?.secret && e; }, { timeoutMs: 300_000 });
  const good = askHelper(fresh);
  note("3-cred", good.includes("username=") && good.includes("exit=0"), `helper with the new secret: ${good.trim().replace(/\n/g, " ")}`);
  if (old) {
    const bad = askHelper({ ...old, sock: fresh.sock });
    note("3-cred", !bad.includes("password="), `helper with the old secret: ${JSON.stringify(bad.trim())}`);
  }
  const done = await finished(c, t, k);
  note("1-sigkill", Boolean(done.pushed), `the dev finished (${done.task.id} ${done.task.status}) and pushed step2 to ${done.branch}`);
  note("3-git", Boolean(done.pushed), "git push after the restart works");
  const devLines = transcript(session(t.id, "dev-1") ?? dev);
  checkMidTurn("2-midturn-sigkill", done, devLines, mid, k);
  const synthetic = interrupted(devLines);
  note("4-interrupted", synthetic.length > 0, `SIGKILL: resume answered the dangling tool_use: ${JSON.stringify(synthetic.map((x) => x.content)).slice(0, 300)}`);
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
    const steps = { upgrade: () => upgrade(c, st), sigkill: () => sigkill(c, st, launcher), offline: async () => { launcher = await offline(c, st, launcher); } };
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
