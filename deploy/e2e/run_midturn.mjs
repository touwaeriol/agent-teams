#!/usr/bin/env node
// Real-runtime mid-turn delivery of a sub-agent's result into the lead's running turn (#137):
// - the lead (writer + bypass so it may run `sleep 60` in the foreground) spawns one fast `dev`
//   run (`midturn.txt`) and immediately runs `sleep 60` in the same turn;
// - the sub-agent commits and calls report_result while the lead's `sleep 60` is still running;
// - the control plane delivers `[Agent a1 · completed]` with priority "next";
// - on Claude (streaming input `priority: "next"`) and Codex (`turn/steer`), the event folds into
//   the lead's active turn: the lead calls `merge_branch` and `open_pr` before its first turn ends
//   (1 turn in total, `queued_command` / `<!-- msg_id -->` recorded in the runtime transcript).
//   node deploy/e2e/run_midturn.mjs <scratch-dir> [--model haiku] [--lead-runtime claude|codex]
import { createHash } from "node:crypto";
import { createWriteStream, existsSync, readdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { MANUAL_FLOWS, answerApprovals, checkManual, gitShow, installDaemon, login, manualProject, nodeOnline, record, roleBody, sql, startDaemon, threadRuns } from "./harness.mjs";
import { SSE, check, readEnv, sleep, waitFor } from "./lib.mjs";

const dir = process.argv[2];
const argOf = (flag, fallback) => (process.argv.includes(flag) ? process.argv[process.argv.indexOf(flag) + 1] : fallback);
const model = argOf("--model", "haiku");
const leadRuntime = argOf("--lead-runtime", "claude");
const env = readEnv();
const base = env.AGENT_TEAMS_PUBLIC_URL;
const gitRoot = env.E2E_GIT_ROOT;
const tag = `midturn-${leadRuntime}`;
const nodeDir = join(dir, `node-${tag}`);
const statePath = join(dir, `${tag}-state.json`);
const state = existsSync(statePath) ? JSON.parse(readFileSync(statePath, "utf8")) : {};
const save = () => writeFileSync(statePath, JSON.stringify(state, null, 2));
const log = createWriteStream(join(dir, `${tag}-events.jsonl`), { flags: "a" });

const REPO = "local/hello";
const FILE = `midturn-${leadRuntime}.txt`;
const CONTENT = `midturn-ok-${leadRuntime}`;

const ROLES = [
  { tier: "coordinator", role: "coordinator", title: "统筹", count: 1,
    instructions: "This is a test. Never open threads and never call remember. Reply in one short line." },
  // read_only false + bypass: lets the lead run a 60 s foreground command to hold its turn open.
  { tier: "lead", role: "lead", title: "组长", count: 1, runtime: leadRuntime,
    model: leadRuntime === "codex" ? "" : model, read_only: false, platform_only: false,
    permission_mode: "bypass", can_delegate: true,
    instructions: "This is an automated test; follow the thread brief step by step, in ONE single turn. " +
      "Never use run_in_background or Monitor: run the node sleep command synchronously in the foreground." },
  { tier: "member", role: "dev", title: "开发", count: 2, runtime: "claude", model, permission_mode: "bypass",
    instructions: "This is a cheap test. Do exactly the instruction, nothing more: no exploration." },
];

const RUN_INSTRUCTION = `Create ${FILE} inside the repository directory (local__hello/${FILE}) containing ` +
  `exactly: ${CONTENT}. Run git add ${FILE} and git commit -m "add ${FILE}" in that repository directory, ` +
  `then immediately call report_result with status "completed", summary "${FILE} committed" and ` +
  `checks [{"command":"test -f ${FILE}","ok":true}], and end your turn. Do nothing else.`;

const BRIEF = [
  "Execute ALL steps below in a SINGLE turn without ending your turn early:",
  `1. Call tell_user with a one-line receipt and call update_plan with one step: [{"title":"midturn","status":"doing"}] and flows ${MANUAL_FLOWS}.`,
  `2. Call spawn_agent once with agent "dev", title "fast" and instruction: ${RUN_INSTRUCTION}`,
  "3. IMMEDIATELY in this SAME turn (do NOT end your turn after spawn_agent!), run this foreground shell command " +
    "(never run_in_background, never Monitor; set timeout to 120000 ms if the tool takes a timeout) and wait for it to return: " +
    "`node -e \"setTimeout(() => console.log('lead-awake'), 60000)\"`.",
  "4. When that command finishes, `[Agent a1 · completed]` will appear in this same turn. Right away — still in this SAME turn — " +
    "call merge_branch with source \"a1\", call update_plan marking \"midturn\" as \"done\", call open_pr with title \"midturn pr\" and body \"e2e\", and then end your turn.",
].join("\n");

/** Deterministic UUID mapping matching node/src/util/ids.ts msgUuid(). */
function msgUuid(msgId) {
  const h = createHash("sha1").update("agent-teams:msg:" + msgId).digest();
  h[6] = (h[6] & 0x0f) | 0x50;
  h[8] = (h[8] & 0x3f) | 0x80;
  const x = h.subarray(0, 16).toString("hex");
  return `${x.slice(0, 8)}-${x.slice(8, 12)}-${x.slice(12, 16)}-${x.slice(16, 20)}-${x.slice(20, 32)}`;
}

function findFile(rootDir, match, depth = 5) {
  if (!existsSync(rootDir) || depth < 0) return null;
  for (const name of readdirSync(rootDir)) {
    const p = join(rootDir, name);
    let st;
    try { st = statSync(p); } catch { continue; }
    if (st.isFile() && match(name, p)) return p;
    if (st.isDirectory()) {
      const hit = findFile(p, match, depth - 1);
      if (hit) return hit;
    }
  }
  return null;
}

const q = (s) => String(s).replaceAll("'", "''");

function leadCalls(tid) {
  const rows = sql(`SELECT tc.tool, tc.status, to_char(tc.created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"'),
      replace(coalesce(tc.result->>'text', ''), E'\\n', ' ')
    FROM at_tool_calls tc JOIN at_agent_sessions s ON s.id = tc.session_id JOIN at_employees e ON e.id = s.employee_id
    WHERE e.tier = 'lead' AND e.thread_id = '${q(tid)}' ORDER BY tc.created_at`);
  return rows ? rows.split("\n").map((l) => {
    const [tool, status, at, ...text] = l.split("|");
    return { tool, status, at, text: text.join("|") };
  }) : [];
}

function leadSession(tid) {
  const row = sql(`SELECT s.id, coalesce(s.sdk_session_id, ''), coalesce(s.codex_thread_id, ''), s.state,
      to_char(s.opened_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')
    FROM at_agent_sessions s JOIN at_employees e ON e.id = s.employee_id
    WHERE e.tier = 'lead' AND e.thread_id = '${q(tid)}' ORDER BY s.opened_at DESC LIMIT 1`);
  if (!row) return null;
  const [id, sdkSessionId, codexThreadId, sessionState, openedAt] = row.split("|");
  return { id, sdkSessionId, codexThreadId, state: sessionState, openedAt };
}

function leadTurnEnds(sessionId) {
  const rows = sql(`SELECT to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')
    FROM at_usage WHERE session_id = '${q(sessionId)}' ORDER BY created_at`);
  return rows ? rows.split("\n").filter(Boolean) : [];
}

function resultMessage(tid, runId) {
  const row = sql(`SELECT coalesce(meta->>'msg_id', ''), to_char(created_at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.MS"Z"')
    FROM at_messages WHERE conversation_id = '${q(tid)}' AND meta ? 'run_ids' AND meta->'run_ids' ? '${q(runId)}'
    ORDER BY created_at LIMIT 1`);
  if (!row) return null;
  const [msgId, at] = row.split("|");
  return { msgId, at };
}

async function setup(c) {
  if (state.projectId) return;
  const node = await c.post("/api/nodes", { name: `rc-e2e-${tag}-${Date.now() % 100000}` });
  // NeedsIsolation runtimes (codex) require an isolated node before PUT /api/roles accepts the role.
  await c.patch(`/api/nodes/${node.node.id}`, { isolated: true });
  state.nodeId = node.node.id;
  state.nodeToken = node.token;
  await c.put("/api/roles", { roles: ROLES.map((r, i) => roleBody({ ...r, node_ids: [node.node.id] }, i, model)) });
  const conn = await c.post("/api/git/connections", { name: `local-${tag}-${Date.now() % 100000}`, token: "ghp_e2eToken" });
  const project = await manualProject(c, {
    name: `${tag} e2e ${Date.now() % 100000}`,
    delivery: { ci: { mode: "off" } },
    repos: [{ repo: REPO, git_connection_id: conn.id }],
  });
  state.projectId = project.id;
  check(true, `project ${project.id}, node ${node.node.id}, leadRuntime ${leadRuntime}, model ${model}`);
  save();
}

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
  const tStart = Date.now();
  const relS = (iso) => `${((new Date(iso).getTime() - tStart) / 1000).toFixed(2)}s`;
  const node = await waitFor("node online", () => nodeOnline(c, state.nodeId), { timeoutMs: 60_000 });
  check(true, `daemon online: ${node.version ?? ""}`);
  const sse = new SSE(c, `/api/projects/${state.projectId}/events`);
  const recorder = record(sse, log);

  if (!state.threadId) {
    state.threadId = (await c.post(`/api/projects/${state.projectId}/threads`, { title: `midturn ${leadRuntime}`, brief: BRIEF })).id;
    save();
  }
  const tid = state.threadId;
  const answered = new Map();

  const run = await waitFor("fast run completed", async () => {
    await answerApprovals(c, state.projectId, answered);
    const list = await threadRuns(c, tid);
    if (list.length) console.log(`  runs: ${list.map((r) => `${r.handle}:${r.status}${r.merged ? "+merged" : ""}`).join(" ")}`);
    return list.find((r) => r.status === "completed");
  }, { timeoutMs: 360_000, everyMs: 3000 });
  check(Boolean(run), `sub-agent ${run.handle} completed (${run.finished_at})`);

  const msg = await waitFor("result message delivered", async () => resultMessage(tid, run.id), { timeoutMs: 30_000, everyMs: 1000 });
  check(Boolean(msg?.msgId), `result message ${msg.msgId} delivered at ${msg.at} (+${relS(msg.at)})`);

  const prio = sql(`SELECT body->>'priority' FROM at_node_commands WHERE idem_key = 'session.send:${q(msg.msgId)}' LIMIT 1`);
  check(prio === "next", `session.send for sub-agent result used priority=${prio}`);

  const sessAtDelivery = leadSession(tid);
  const turnsBeforeMerge = leadTurnEnds(sessAtDelivery.id);
  console.log(`  at result delivery: lead session ${sessAtDelivery.id} state=${sessAtDelivery.state} completed_turns=${turnsBeforeMerge.length}`);

  await waitFor("lead merged branch and opened PR", async () => {
    await answerApprovals(c, state.projectId, answered);
    const list = await threadRuns(c, tid);
    const calls = leadCalls(tid);
    const merged = list.find((r) => r.id === run.id)?.merged;
    const pr = calls.find((x) => x.tool === "open_pr" && x.status === "done");
    return merged && pr;
  }, { timeoutMs: 360_000, everyMs: 3000 });

  const sess = await waitFor("lead first turn ended", async () => {
    const s = leadSession(tid);
    return s && leadTurnEnds(s.id).length >= 1 && s;
  }, { timeoutMs: 120_000, everyMs: 2000 });

  const calls = leadCalls(tid);
  const turns = leadTurnEnds(sess.id);
  const spawnCall = calls.find((x) => x.tool === "spawn_agent" && x.status === "done");
  const mergeCall = calls.find((x) => x.tool === "merge_branch" && x.status === "done");
  const prCall = calls.find((x) => x.tool === "open_pr" && x.status === "done");
  const firstTurnEnd = turns[0];

  check(Boolean(spawnCall && mergeCall && prCall), "lead called spawn_agent, merge_branch and open_pr");
  // Core mid-turn proof: result delivery and merge_branch both happened BEFORE the lead's first turn ended!
  check(new Date(msg.at).getTime() < new Date(firstTurnEnd).getTime(),
    `result delivered (${msg.at}) before lead turn #1 ended (${firstTurnEnd})`);
  check(new Date(mergeCall.at).getTime() < new Date(firstTurnEnd).getTime(),
    `lead called merge_branch (${mergeCall.at}) inside turn #1 before turn_ended (${firstTurnEnd})`);
  check(turns.length === 1, `lead handled spawn → result → merge_branch → open_pr in 1 turn (turns=${turns.length})`);

  const deliveries = Number(sql(`SELECT count(*) FROM at_messages WHERE conversation_id = '${q(tid)}'
    AND meta ? 'run_ids' AND meta->'run_ids' ? '${q(run.id)}'`));
  check(deliveries === 1, `${run.handle}'s result was delivered exactly once`);

  const thread = await c.get(`/api/threads/${tid}`);
  check(gitShow(gitRoot, REPO, thread.branch, FILE)?.trim() === CONTENT, `${FILE} merged onto thread branch`);

  let runtimeProof = {};
  if (leadRuntime === "claude") {
    const claudeDir = process.env.CLAUDE_CONFIG_DIR || join(homedir(), ".claude");
    const tPath = findFile(join(claudeDir, "projects"), (name) => name === `${sess.sdkSessionId}.jsonl`);
    check(Boolean(tPath), `found Claude lead transcript ${tPath}`);
    const wantUuid = msgUuid(msg.msgId);
    const lines = readFileSync(tPath, "utf8").split("\n").filter(Boolean).map((l) => {
      try { return JSON.parse(l); } catch { return {}; }
    });
    const qcIdx = lines.findIndex((r) => r.attachment?.type === "queued_command" && r.attachment?.source_uuid === wantUuid);
    const absorbed = lines.find((r) => r.type === "queue-operation" && r.reason === "absorbed_mid_turn" && r.commandUuid === wantUuid);
    const mergeUseIdx = lines.findIndex((r) => r.type === "assistant" && JSON.stringify(r.message?.content ?? []).includes("merge_branch"));
    check(qcIdx >= 0, `Claude transcript recorded queued_command with source_uuid=${wantUuid}`);
    check(Boolean(absorbed), `Claude transcript recorded queue-operation remove reason=absorbed_mid_turn`);
    check(mergeUseIdx > qcIdx, `queued_command (line ${qcIdx}) appeared before merge_branch tool_use (line ${mergeUseIdx})`);
    runtimeProof = { transcript: tPath, wantUuid, queuedCommandLine: qcIdx, absorbedReason: absorbed?.reason, mergeToolUseLine: mergeUseIdx };
  } else if (leadRuntime === "codex") {
    const codexDir = process.env.CODEX_HOME || join(homedir(), ".codex");
    const rPath = findFile(codexDir, (name) => name.startsWith("rollout-") && name.endsWith(`${sess.codexThreadId}.jsonl`));
    const marker = `<!-- ${msg.msgId} -->`;
    const inRollout = rPath ? readFileSync(rPath, "utf8").includes(marker) : false;
    check(Boolean(rPath && inRollout), `Codex rollout ${rPath} recorded steered marker ${marker}`);
    runtimeProof = { rollout: rPath, codexThreadId: sess.codexThreadId, markerFound: inRollout };
  }

  // Wrap up: accept PR so the thread closes cleanly and leaves no open sessions.
  await checkManual(c, tid);
  await c.post(`/api/threads/${tid}/accept`, {});
  await waitFor("thread done", async () => {
    const v = await c.get(`/api/threads/${tid}`);
    return v.status === "done" && v;
  }, { timeoutMs: 180_000, everyMs: 3000 });
  check(gitShow(gitRoot, REPO, "main", FILE)?.trim() === CONTENT, `${FILE} merged into ${REPO} main`);

  const timeline = {
    leadRuntime,
    model: leadRuntime === "codex" ? "(codex default)" : model,
    leadSessionOpenedAt: sess.openedAt,
    spawnCalledAt: spawnCall.at,
    subagentFinishedAt: run.finished_at,
    resultDeliveredAt: msg.at,
    mergeBranchCalledAt: mergeCall.at,
    openPrCalledAt: prCall.at,
    leadFirstTurnEndedAt: firstTurnEnd,
    leadTotalTurnsBeforeAccept: turns.length,
    relativeSeconds: {
      leadOpened: relS(sess.openedAt),
      spawnCalled: relS(spawnCall.at),
      subagentFinished: relS(run.finished_at),
      resultDelivered: relS(msg.at),
      mergeBranchCalled: relS(mergeCall.at),
      openPrCalled: relS(prCall.at),
      leadFirstTurnEnded: relS(firstTurnEnd),
    },
    outboxPriority: prio,
    resultMsgId: msg.msgId,
    runtimeProof,
  };
  console.log("TIMELINE", JSON.stringify(timeline, null, 2));
  clearInterval(recorder);
  sse.close();
  writeFileSync(join(dir, `${tag}-summary.json`), JSON.stringify({ timeline, calls }, null, 2));
}

main().then(() => process.exit(0), (e) => {
  console.error(e.stack ?? e);
  process.exit(1);
});
