#!/usr/bin/env node
// Tiny mock of the v2 API (docs/v2/api.md) for `npm run dev:mock` and the
// screenshot runs: in-memory demo data, cookie session + CSRF check, SSE with
// Last-Event-ID resume and a looping script of status events for the office.
// Not shipped: the production build only contains src/.
import { createHash } from "node:crypto";
import { createServer } from "node:http";
import { browserMock } from "./browser.mjs";
import { sitePage } from "./browserSite.mjs";
import * as F from "./fixtures.mjs";
import { home } from "./home.mjs";
import { serverRoutes } from "./servers.mjs";
import { settingsRoutes } from "./settings.mjs";

const PORT = Number(process.env.MOCK_PORT ?? 3001);
const { ago, ...data } = F;
const state = structuredClone(data);
const rolesBody = () => ({ roles: state.roles, defaults: state.roleDefaults, context_windows: F.contextWindows, warnings: [], runtimes: F.runtimeCaps });
// Projects keep a manual order (sort_order); new ones go first, like the server.
state.projects.forEach((p, i) => (p.sort_order ??= i));
const firstOrder = () => Math.min(0, ...state.projects.map((p) => p.sort_order)) - 1;
const byOrder = (a, b) => Number(b.pinned) - Number(a.pinned) || a.sort_order - b.sort_order || Date.parse(b.created_at) - Date.parse(a.created_at);
state.feedback ??= [];
let seq = 100;
const streams = new Set();

const json = (res, status, body, headers = {}) => {
  res.writeHead(status, { "Content-Type": "application/json", ...headers });
  res.end(body === undefined ? "" : JSON.stringify(body));
};
const fail = (res, status, detail, code = "") => json(res, status, { detail, code });
const cookies = (req) => Object.fromEntries((req.headers.cookie ?? "").split(";").map((c) => c.trim().split("=")).filter((p) => p[0]));
const now = () => new Date().toISOString();
const threadById = (tid) => state.threads.find((t) => t.id === tid) ?? state.sessionThreads.find((t) => t.id === tid);
/** What the server adds to a thread: its phase, delivery and milestone (home.mjs), its deliverable count, newest deliverable and when anything last happened. */
const threadOut = (t) => {
  const own = state.deliverables.filter((d) => d.project_id === t.project_id && d.thread_no === t.no);
  const latest = [...own].sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at))[0] ?? null;
  const times = [t.updated_at, t.lead_last?.at, latest?.updated_at].filter(Boolean).map((x) => Date.parse(x));
  return { ...homeView.threadOut(t), counts: { ...t.counts, deliverables: own.length }, latest_deliverable: latest, last_activity_at: new Date(Math.max(...times)).toISOString() };
};
/** Threads whose merge already failed once in the mock (the next accept merges). */
const mergeTried = new Set();
/** The built-in last resort per runtime (orchestrator.DefaultModel / DefaultCodexModel). */
const builtinModel = (runtime) => (runtime === "codex" ? "" : "claude-opus-5-6");
const roleOf = (tier, roleKey) => state.roles.find((r) => (roleKey ? r.role === roleKey : r.tier === tier));
/** orchestrator.Model: member /model → role → built in; lead lead_pick → role → built in; coordinator coordinator_pick → role → built in (#151). */
function effectiveModel(m, p) {
  const runtime = m.runtime ?? "claude";
  const project = m.tier === "coordinator" ? p?.coordinator_pick?.model : m.tier === "lead" ? p?.lead_pick?.model : "";
  const role = m.tier === "member" ? roleOf("member", m.role) : roleOf(m.tier);
  return (m.tier === "member" && m.override) || project || role?.model || builtinModel(runtime);
}
/** #143/#151: the lead's / coordinator's pick per conversation: { agent, model, effort } (kept until reset), and a cross-runtime one waiting for the turn. */
const pins = {};
const switchWaits = {};
/** The role's agents as GET /model choices (ready: Antigravity has no logged-in node in the mock). */
const agentChoices = (tier) => (roleOf(tier)?.agents ?? []).map((a) => ({ id: a.id, runtime: a.runtime, model: a.model ?? "", enabled: a.enabled, ready: a.runtime !== "antigravity", reason: a.runtime === "antigravity" ? "没有已登录 Antigravity 的在线节点" : "" }));
/** The #143 fields: the agent in use (the pin or the project's coordinator pick, else the role's first enabled agent of the runtime), effort, source, switch_pending, choices. */
function switchFields(cid, tier, runtime, model, p) {
  const choices = agentChoices(tier);
  const pin = pins[cid] ?? (tier === "coordinator" && p?.coordinator_pick?.agent ? p.coordinator_pick : null);
  const agent = pin ? choices.find((c) => c.id === pin.agent) : choices.find((c) => c.runtime === runtime && c.enabled);
  const w = switchWaits[cid];
  return {
    runtime: agent?.runtime ?? runtime, model: pin ? pin.model || agent?.model || builtinModel(agent?.runtime) : model,
    agent: agent ? { id: agent.id, runtime: agent.runtime, model: agent.model } : null, pinned: Boolean(pin),
    effort: pin?.effort ?? (tier === "lead" ? (p?.lead_pick?.effort ?? "") : (p?.coordinator_pick?.effort ?? "")),
    source: tier === "coordinator" ? "project" : pins[cid] ? "thread" : "auto",
    switch_pending: w ? { agent: w.agent, runtime: w.runtime, model: w.model, since: w.since, stage: "turn" } : null, choices,
  };
}
/** GET /api/conversations/{cid}/model: the coordinator's or the lead's model (a #143 pick first, then project → role → built in); members as above. */
function conversationModel(cid) {
  const t = threadById(cid);
  if (!t) {
    const p = state.projects.find((x) => x.id === pidOf(cid));
    const sw = switchFields(cid, "coordinator", "claude", effectiveModel({ tier: "coordinator", runtime: "claude" }, p), p);
    return { scope: "coordinator", employee: state.coordinator.name, override: pins[cid]?.model ?? "", inherited: sw.model, session: "", live: true, members: [], ...sw };
  }
  const p = state.projects.find((x) => x.id === t.project_id);
  const lead = t.members.find((m) => m.tier === "lead");
  const sw = switchFields(cid, "lead", lead?.runtime ?? "claude", effectiveModel({ tier: "lead", runtime: lead?.runtime ?? "claude" }, p), p);
  const members = t.members.map((m) => ({ name: m.name, tier: m.tier, runtime: m.runtime, model: m.tier === "lead" ? sw.model : effectiveModel(m, p), override: "" }));
  return { scope: "thread", employee: lead?.name ?? "", override: pins[cid]?.model ?? "", inherited: sw.model, session: "", live: true, members, ...sw };
}
/** PUT /api/conversations/{cid}/model (#143): same runtime at once; another runtime after a running turn (MOCK_SWITCH_MS) unless when=now, else now (a model_switched card). */
async function setConversationModel(req, res, cid) {
  const b = await body(req);
  const pid = pidOf(cid);
  const tier = threadById(cid) ? "lead" : "coordinator";
  const before = conversationModel(cid);
  if (b.reset && tier === "coordinator") return fail(res, 422, "统筹必须指定一个方案", "coordinator_pick_required");
  if (b.reset) {
    delete pins[cid];
    delete switchWaits[cid];
    const def = conversationModel(cid);
    emit("conversation_model", { conversation_id: cid }, pid);
    return json(res, 200, { applied: [], skipped: [], switch: { from_runtime: before.runtime, to_runtime: def.runtime, how: def.runtime === before.runtime ? "live" : "handoff" }, state: def });
  }
  const to = agentChoices(tier).find((c) => c.id === b.agent);
  if (!to) return fail(res, 422, "岗位里没有这个方案：只能选组长 / 统筹岗位里配置过的方案", "agent_not_in_role");
  const from = { runtime: before.runtime, model: before.model };
  const done = (how) => {
    delete switchWaits[cid];
    pins[cid] = { agent: to.id, model: b.model, effort: b.effort ?? before.effort };
    if (tier === "coordinator") Object.assign(state.projects.find((x) => x.id === pid) ?? {}, { coordinator_pick: pins[cid] });
    const m = conversationModel(cid);
    const card = { id: String(Date.now()), role: "system", author: before.employee, kind: "model_switched", content: "", created_at: now(),
      meta: { employee: tier === "lead" ? "组长" : "统筹", model_switch: { from, to: { runtime: m.runtime, model: m.model }, how } } };
    (state.messages[cid] ??= []).push(card);
    emit("message", { conversation_id: cid, message: card }, pid);
    emit("conversation_model", { conversation_id: cid }, pid);
  };
  const lead = threadById(cid)?.members.find((m) => m.tier === "lead") ?? state.coordinator;
  const inTurn = WORKING.has(lead?.status?.state);
  const how = to.runtime === before.runtime ? "live" : inTurn && b.when !== "now" ? "after_turn" : "handoff";
  if (how === "after_turn") {
    switchWaits[cid] = { agent: to.id, runtime: to.runtime, model: b.model || to.model, since: now() };
    setTimeout(() => switchWaits[cid] && done("handoff"), Number(process.env.MOCK_SWITCH_MS ?? 8000));
    emit("conversation_model", { conversation_id: cid }, pid);
  } else done(how);
  json(res, 200, { applied: [], skipped: [], switch: { from_runtime: before.runtime, to_runtime: to.runtime, how }, state: conversationModel(cid) });
}
const threadsOf = (pid) => [...state.threads, ...state.sessionThreads].filter((t) => t.project_id === pid);
/** The project of a conversation: a thread's, or the coordinator's (c0 is p1's, the others c_<pid>). */
const pidOf = (cid) => threadById(cid)?.project_id ?? (cid.startsWith("c_") ? cid.slice(2) : "p1");

function body(req) {
  return new Promise((resolve) => {
    let raw = "";
    req.on("data", (c) => (raw += c));
    req.on("end", () => {
      try {
        resolve(raw ? JSON.parse(raw) : {});
      } catch {
        resolve({});
      }
    });
  });
}

function emit(type, data, pid = "p1") {
  seq += 1;
  for (const s of streams) if (s.pid === pid) s.res.write(`id: ${seq}\nevent: ${type}\ndata: ${JSON.stringify(data)}\n\n`);
}

function openStream(req, res, pid) {
  res.writeHead(200, { "Content-Type": "text/event-stream", "Cache-Control": "no-cache", "X-Accel-Buffering": "no", Connection: "keep-alive" });
  res.write(`id: ${seq}\n: hello\n\n`);
  const s = { pid, res };
  streams.add(s);
  const ping = setInterval(() => res.write(": ping\n\n"), 15000);
  req.on("close", () => {
    clearInterval(ping);
    streams.delete(s);
  });
}

/** The user says something to a project's coordinator. */
function post(pid, content) {
  const cid = pid === "p1" ? "c0" : `c_${pid}`;
  const message = { id: String(Date.now()), role: "user", author: state.me.display_name, kind: "chat", content, meta: {}, created_at: now() };
  (state.messages[cid] ??= []).push(message);
  emit("message", { conversation_id: cid, message }, pid);
}

const homeView = home(state, { json, fail, body, emit, now, threadsOf, listThread: (t) => threadOut(t), waiting: (pid) => waiting(pid), post });

// Looping office script: who does what, every 2.5 s.
const SCRIPT = [
  ["e12d2", 12, { state: "typing", bubble: "改 QuestionCard.tsx", task_id: "t6" }],
  ["e12q", 12, { state: "running", substate: "test", bubble: "跑 pytest tests/test_comms.py", task_id: "t4" }],
  ["e12d1", 12, { state: "waiting", substate: "review", bubble: "等审查：审批走 permission-prompt-tool" }],
  ["e14d", 14, { state: "reading", bubble: "看 Hero.vue", task_id: "t2" }],
  ["e12l", 12, { state: "reading", bubble: "审查 dev-1 的提交" }],
  ["e12d2", 12, { state: "raising_hand", bubble: "等你批准一条命令", bubble_kind: "ask", task_id: "t6" }],
  ["e0", null, { state: "thinking", bubble: "整理 #11 的总结" }],
  ["e14d", 14, { state: "idle", bubble: "" }],
  ["e0", null, { state: "idle", bubble: "" }],
];
let step = 0;
setInterval(() => {
  const [id, threadNo, status] = SCRIPT[step++ % SCRIPT.length];
  const full = { substate: "", bubble_kind: "", task_id: "", task_kind: "", since: now(), ...status, seq: seq + 1 };
  emit("status", { employee: { id, thread_no: threadNo }, status: full, seq: seq + 1, at: now() });
}, 2500);

// Live activity for thread #12, so the progress tab and chat chips have something to stream.
const LINES = [
  ["dev-2", "Bash pnpm vitest run src/components/cards.test.tsx"],
  ["qa-1", "Bash go test ./internal/approvals/..."],
  ["dev-2", "Edit web/src/components/app/cards.tsx"],
  ["lead-12", "Read server/internal/approvals/approvals.go"],
  ["qa-1", "PG 往返测试 12/14 通过"],
];
let line = 0;
setInterval(() => {
  const [employee, text] = LINES[line++ % LINES.length];
  const a = { thread_no: 12, employee, text, at: now() };
  (state.activity.t12 ??= []).push(a);
  emit("activity", a);
}, 4000);

const attachments = new Map();
/** Design comments by deliverable id. */
const comments = new Map();
// The screenshot the user pasted into thread #12 (fixtures: messages.t12).
attachments.set("img_seed", {
  ref: { id: "img_seed", name: "截图.png", content_type: "image/svg+xml", size: 0 },
  data: Buffer.from(`<svg xmlns="http://www.w3.org/2000/svg" width="240" height="180"><rect width="240" height="180" fill="#F7F6F3"/><rect x="16" y="16" width="208" height="56" rx="10" fill="#FFF9F4" stroke="#F0C9A8"/><rect x="30" y="32" width="96" height="9" rx="4" fill="#C8622A"/><rect x="30" y="48" width="160" height="7" rx="3" fill="#E2DFD8"/><rect x="16" y="86" width="64" height="24" rx="7" fill="#1F1E1C"/><rect x="88" y="86" width="64" height="24" rx="7" fill="#fff" stroke="#E2DFD8"/><rect x="16" y="124" width="208" height="40" rx="8" fill="none" stroke="#D93025" stroke-width="2"/></svg>`),
});

// #58: a PDF and a zip in thread #12, and one whose retention ran out (410).
attachments.set("img_spec", { ref: { id: "img_spec", name: "需求说明.pdf", content_type: "application/pdf", size: 18_874_368 }, data: Buffer.from("%PDF-1.4\n% mock\n") });
attachments.set("img_data", { ref: { id: "img_data", name: "日志与数据.zip", content_type: "application/zip", size: 157_286_400 }, data: Buffer.from("PK mock") });
attachments.set("img_old", { ref: { id: "img_old", name: "上周的导出.csv", content_type: "text/csv", size: 2_411_724 }, data: Buffer.alloc(0), expired: true });

// Direct multipart uploads (#58): the browser PUTs each part to /api/mock-s3/… (standing in for
// the presigned storage URLs). MOCK_UPLOAD_THROTTLE_MS slows reading each received chunk so the
// progress bar is visible (default 12 ms per 64 KB ≈ 5 MB/s); MOCK_STORAGE=off answers 503
// storage_unavailable (the old upload takes over).
const PART_SIZE = 16 << 20;
const STORAGE_BASE = process.env.MOCK_STORAGE_URL ?? `http://127.0.0.1:${process.env.MOCK_PORT ?? 3001}`;
const STORAGE_CORS = { "Access-Control-Allow-Origin": "*", "Access-Control-Allow-Methods": "PUT, GET, HEAD", "Access-Control-Allow-Headers": "*", "Access-Control-Expose-Headers": "ETag", "Access-Control-Max-Age": "3600" };
const uploads = new Map();
const THROTTLE_MS = Number(process.env.MOCK_UPLOAD_THROTTLE_MS ?? 12);
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
function beginUpload(res, pid, b) {
  if (process.env.MOCK_STORAGE === "off") return fail(res, 503, "没有配置对象存储，暂时不能直传文件", "storage_unavailable");
  const size = Number(b.size);
  if (!Number.isInteger(size) || size < 0) return fail(res, 422, "size 不正确", "validation");
  if (size > 200 << 20) return fail(res, 413, `附件不能超过 200 MB（这个文件 ${(size / 1048576).toFixed(1)} MB）`, "file_too_large");
  if (b.kind === "shared") {
    const path = b.path || b.name;
    const bad = sharedPathProblem(path);
    if (bad) return fail(res, 422, `参数不正确：路径 ${JSON.stringify(path)} ${bad}`, "validation");
    const list = sharedOf(pid);
    const old = list.find((f) => f.path === path);
    if (old && b.overwrite === false) return fail(res, 409, `共享文件里已经有 ${path}`, "file_exists");
    const used = list.reduce((n, f) => n + sharedSize(f), 0) - (old ? sharedSize(old) : 0);
    if (used + size > SHARED_LIMITS.project_bytes) {
      return fail(res, 409, `项目共享文件已用 ${(used / 1024 ** 3).toFixed(2)} GB / 5 GB，这个文件 ${(size / 1048576).toFixed(1)} MB 放不下；先删掉不再需要的共享文件`, "quota_exceeded");
    }
  }
  const id = b.kind === "shared" ? `up_${Date.now()}${Math.floor(Math.random() * 1000)}` : `img_${Date.now()}${Math.floor(Math.random() * 1000)}`;
  const parts = Math.max(1, Math.ceil(size / PART_SIZE));
  uploads.set(id, { id, pid, kind: b.kind, name: b.name, path: b.path || b.name, size, parts, data: new Map() });
  json(res, 201, { upload_id: id, kind: b.kind, id: b.kind === "shared" ? `sf_${id}` : id, part_size: PART_SIZE, parts, expires_at: new Date(Date.now() + 86_400_000).toISOString() });
}
function partUrls(res, uid, b) {
  const u = uploads.get(uid);
  if (!u) return fail(res, 404, "没有这个上传", "not_found");
  // Straight to the mock's own port, like presigned URLs point at the storage (not through the vite proxy).
  json(res, 200, { urls: (b.numbers ?? []).map((n) => ({ number: n, url: `${STORAGE_BASE}/api/mock-s3/${uid}/${n}?X-Amz-Signature=mock` })), expires_at: new Date(Date.now() + 3_600_000).toISOString() });
}
function completeUpload(res, uid, b) {
  const u = uploads.get(uid);
  if (!u) return fail(res, 404, "没有这个上传", "not_found");
  const got = b.parts ?? [];
  if (got.length !== u.parts || got.some((p) => !u.data.has(p.number))) return fail(res, 409, "还有分片没有传完", "upload_incomplete");
  const data = Buffer.concat([...u.data].sort((a, c) => a[0] - c[0]).map(([, d]) => d));
  if (data.length !== u.size) {
    uploads.delete(uid);
    return fail(res, 422, `文件大小和声明的不一致（${data.length} / ${u.size}）`, "size_mismatch");
  }
  uploads.delete(uid);
  if (u.kind === "shared") {
    const list = sharedOf(u.pid);
    const at = now();
    const old = list.find((f) => f.path === u.path);
    const f = { path: u.path, data: data.toString("base64"), uploaded_by: "user", created_at: old?.created_at ?? at, updated_at: at };
    if (old) list.splice(list.indexOf(old), 1, f);
    else list.push(f);
    emit("shared_file", { op: "write", path: f.path, by: "user" }, u.pid);
    return json(res, 200, { kind: "shared", shared_file: { ...sharedOut(f), overwritten: Boolean(old) } });
  }
  const types = { png: "image/png", jpg: "image/jpeg", jpeg: "image/jpeg", gif: "image/gif", webp: "image/webp", pdf: "application/pdf", zip: "application/zip", txt: "text/plain", md: "text/markdown" };
  const ext = u.name.includes(".") ? u.name.split(".").pop().toLowerCase() : "";
  const ref = { id: uid, name: u.name, content_type: types[ext] ?? "application/octet-stream", size: data.length };
  attachments.set(uid, { ref, data });
  json(res, 200, { kind: "attachment", attachment: { ...ref, sha256: "", created_at: now(), url: `/api/attachments/${uid}` } });
}

// Coordinator + thread leads; work is tracked by agent runs (#127/#128).
function officeRoster() {
  const live = threadsOf("p1").filter((t) => ["running", "waiting", "review", "queued"].includes(t.status)).sort((a, b) => a.no - b.no);
  const leads = live.flatMap((t) => t.members.filter((m) => m.tier === "lead").map((m) => ({ ...m, thread_no: t.no, sort: 1, instance: 1 })));
  return [{ ...state.coordinator, thread_no: null, sort: 0, instance: 1 }, ...leads];
}

function toRunView(r) {
  const { instruction: _i, inputs: _in, output_tail: _o, result: _res, timeline: _tl, files: _f, entries: _e, ...view } = r;
  return view;
}

function officeSnapshot() {
  return {
    threads: threadsOf("p1").filter((t) => !["done", "archived"].includes(t.status)),
    employees: officeRoster(),
    runs: (state.agentRuns ?? []).map(toRunView),
    nodes: state.nodes.map((n) => ({ id: n.id, name: n.name, online: n.online, isolation: n.isolation, slots: n.max_active_sessions, active_sessions: n.active_sessions, parked_sessions: n.parked_sessions, queued: n.queued })),
    ci: {},
    last_event_id: seq,
  };
}

function agentStats(days = 7) {
  const runs = state.agentRuns ?? [];
  const scale = days === 1 ? 1 : 3;
  const byStatus = {};
  for (const r of runs) byStatus[r.status] = (byStatus[r.status] ?? 0) + scale;
  const completed = byStatus.completed ?? 0;
  const finished = completed + (byStatus.failed ?? 0) + (byStatus.timed_out ?? 0) + (byStatus.cancelled ?? 0);
  const defMap = new Map();
  for (const r of runs) {
    const cur = defMap.get(r.def_name) ?? { def_kind: r.def_kind, def_name: r.def_name, total: 0, completed: 0, failed: 0, avg_duration_s: 680, cost_usd: 0, input_tokens: 0, output_tokens: 0 };
    cur.total += scale;
    if (r.status === "completed") cur.completed += scale;
    if (r.status === "failed" || r.status === "timed_out") cur.failed += scale;
    cur.cost_usd = Number((cur.cost_usd + (r.usage?.cost_usd ?? 0) * scale).toFixed(2));
    cur.input_tokens += (r.usage?.input_tokens ?? 0) * scale;
    cur.output_tokens += (r.usage?.output_tokens ?? 0) * scale;
    defMap.set(r.def_name, cur);
  }
  const threadMap = new Map();
  for (const r of runs) {
    const cur = threadMap.get(r.thread_no) ?? { thread_no: r.thread_no, thread_title: r.thread_title, total: 0, active: 0, completed: 0, failed: 0 };
    cur.total += scale;
    if (["queued", "running", "interrupted"].includes(r.status)) cur.active += 1;
    if (r.status === "completed") cur.completed += scale;
    if (r.status === "failed" || r.status === "timed_out") cur.failed += scale;
    threadMap.set(r.thread_no, cur);
  }
  return {
    from: ago(days * 24 * 60),
    to: now(),
    total: runs.length * scale,
    by_status: byStatus,
    completion_rate: finished > 0 ? completed / finished : 1,
    peak_concurrency: days === 1 ? 5 : 8,
    by_def: [...defMap.values()],
    by_thread: [...threadMap.values()].sort((a, b) => b.thread_no - a.thread_no),
  };
}

function page(items) {
  return { items, next_cursor: null };
}

// GET /turns: the user messages as the server's turn index (core.UserTurns).
function turnsOf(messages) {
  const firstLine = (s) => (s.split("\n").map((l) => l.trim().replace(/^[#> ]+/, "").replace(/^[-*+] /, "").trim()).find(Boolean) ?? "").slice(0, 120);
  return messages.flatMap((m, i) => {
    if (m.role !== "user") return [];
    const next = messages.findIndex((x, j) => j > i && x.role === "user");
    const reply = messages.slice(i + 1, next < 0 ? undefined : next).find((x) => x.role === "leader");
    return [{ id: Number(m.id), created_at: m.created_at, preview: [...m.content].slice(0, 120).join(""), attachments: m.meta?.attachments?.length ?? 0, interrupt: m.kind === "interrupt", reply_preview: reply ? firstLine(reply.content) : "" }];
  });
}

const storageBytes = () => state.deliverables.reduce((n, d) => n + (d.detail.size ?? 0), 0);

// Sending a message. Knobs to see the chat with a slow server (all default 0): MOCK_SEND_MS
// delays storing the message (and so the response), MOCK_SSE_MS delays its message frame after
// that, MOCK_REPLY_MS delays the response after storing (the frame then arrives first). A message containing "#fail" fails its first attempt (per
// Idempotency-Key) with a 503, so the retry path can be tried; a repeated key gets the first reply.
const sent = new Map();
const failedOnce = new Set();

// A session's sidebar status (ProjectView.session_status, server sessionStatusCol): done → resolved,
// its employee at work → working, else finished (replied and stopped).
const WORKING = new Set(["typing", "reading", "running", "thinking", "claiming", "walking_to_board", "returning", "waiting", "raising_hand"]);
function syncSession(t) {
  const p = state.projects.find((x) => x.id === t.project_id);
  if (!t.solo || !p) return;
  p.session_status = t.status === "done" ? "resolved" : WORKING.has(t.members[0]?.status?.state) ? "working" : "finished";
  p.updated_at = now();
  emit("thread", { thread: threadOut(t) }, t.project_id);
}
const setLead = (t, state, bubble = "") => t.members[0] && (t.members[0].status = { ...t.members[0].status, state, bubble, since: now() });

async function sendMessage(res, cid, req) {
  const pid = pidOf(cid);
  const solo = threadById(cid)?.solo ? threadById(cid) : null;
  const b = await body(req);
  const key = req.headers["idempotency-key"] ?? "";
  await sleep(Number(process.env.MOCK_SEND_MS ?? 0));
  if (key && sent.has(key)) return json(res, 202, sent.get(key));
  if ((b.content ?? "").includes("#fail") && !failedOnce.has(key)) {
    failedOnce.add(key);
    return fail(res, 503, "mock: 发送失败（#fail 的第一次）", "unavailable");
  }
  const images = (b.attachments ?? []).map((id) => attachments.get(id)?.ref).filter(Boolean);
  const meta = images.length ? { attachments: images } : {};
  const m = { id: String(Date.now()), role: "user", author: "lin", kind: b.interrupt ? "interrupt" : "chat", content: b.content ?? "", meta, created_at: now() };
  if (key) sent.set(key, m);
  (state.messages[cid] ??= []).push(m);
  const sseMs = Number(process.env.MOCK_SSE_MS ?? 0);
  if (sseMs > 0) setTimeout(() => emit("message", { conversation_id: cid, message: m }, pid), sseMs);
  else emit("message", { conversation_id: cid, message: m }, pid);
  // A session: a message reopens a resolved one and starts a round (进行中 until the reply).
  if (solo) {
    if (solo.status === "done") Object.assign(solo, { status: "running", finished_at: null, summary: "" });
    setLead(solo, "typing", "回复中");
    syncSession(solo);
  }
  if (!threadById(cid) && m.content.includes("里程碑")) homeView.split(pid);
  setTimeout(() => {
    const said = images.length ? `${images.length} 张图片${b.content ? `和「${b.content}」` : ""}` : `「${b.content}」`;
    const reply = { id: String(Date.now() + 1), role: "leader", author: !threadById(cid) ? "统筹" : threadById(cid)?.members[0]?.name ?? "lead", kind: "chat", content: `收到 ${said}。我来安排。`, meta: {}, created_at: now() };
    (state.messages[cid] ??= []).push(reply);
    emit("message", { conversation_id: cid, message: reply }, pid);
    if (solo) {
      solo.lead_last = { text: reply.content, at: reply.created_at };
      setLead(solo, "idle");
      syncSession(solo);
    }
  }, 1200 + sseMs);
  await sleep(Number(process.env.MOCK_REPLY_MS ?? 0));
  json(res, 202, m);
}

async function answer(res, cid, qid, req) {
  const b = await body(req);
  const list = state.questions[cid] ?? [];
  const q = list.find((x) => x.id === qid);
  if (!q) return fail(res, 404, "找不到这个提问", "question_not_found");
  const items = q.detail?.questions ?? [];
  const answers = Array.isArray(b.answers) ? items.map((it, i) => ({ question: it.question, header: it.header, selected: b.answers[i]?.selected ?? [], ...(b.answers[i]?.other ? { other: b.answers[i].other } : {}) })) : null;
  const text = answers ? answers.map((a) => [...a.selected, ...(a.other ? [a.other] : [])].join("、")).join("\n") : b.answer;
  Object.assign(q, { status: "answered", answer: text, answered_at: now(), decided_by: "lin", ...(answers ? { detail: { ...q.detail, answers } } : {}) });
  const t = threadById(cid);
  if (t) {
    t.counts.waiting = Math.max(0, t.counts.waiting - 1);
    emit("thread", { thread: threadOut(t) });
  }
  browserView.answered(q);
  emit("question", { thread_no: q.thread_no, question: q }, pidOf(cid));
  emit("project", { project_id: "p1", op: "waiting" }, "user"); // the sidebar badge refetches (#92)
  json(res, 200, q);
}

const routes = [
  ["POST", /^\/auth\/(login|register)$/, async (req, res) => {
    const b = await body(req);
    const user = { ...state.me, email: b.email || state.me.email };
    json(res, 200, user, { "Set-Cookie": ["agent_teams_session=mock; Path=/; HttpOnly; SameSite=Lax", "agent_teams_csrf=csrf-mock; Path=/; SameSite=Lax"] });
  }],
  ["POST", /^\/auth\/logout$/, (req, res) => json(res, 204, undefined, { "Set-Cookie": "agent_teams_session=; Path=/; Max-Age=0" })],
  ["GET", /^\/api\/me$/, (req, res) => json(res, 200, state.me)],
  ["GET", /^\/api\/me\/sessions$/, (req, res) => json(res, 200, [{ id: "s1", created_at: F.ago(600), current: true, expires_at: F.ago(-60000), last_seen_at: F.ago(0), user_agent: "Chrome · Linux" }, { id: "s2", created_at: F.ago(6000), current: false, expires_at: F.ago(-6000), last_seen_at: F.ago(3000), user_agent: "Safari · iPhone" }])],
  ["POST", /^\/api\/me\/password$/, (req, res) => json(res, 204)],
  ["GET", /^\/api\/me\/scheduling$/, (req, res) => json(res, 200, { ...(state.scheduling ?? { five_hour_pct: 85, weekly_pct: 95 }), defaults: { five_hour_pct: 85, weekly_pct: 95 } })],
  ["PUT", /^\/api\/me\/scheduling$/, async (req, res) => {
    const b = await body(req);
    const ok = (v) => Number.isInteger(v) && v >= 1 && v <= 100;
    if (!ok(b.five_hour_pct) || !ok(b.weekly_pct)) return json(res, 422, { detail: "阈值要在 1～100 之间", code: "validation" });
    state.scheduling = { five_hour_pct: b.five_hour_pct, weekly_pct: b.weekly_pct };
    json(res, 200, { ...state.scheduling, defaults: { five_hour_pct: 85, weekly_pct: 95 } });
  }],
  ["DELETE", /^\/api\/me\/sessions\/[^/]+$/, (req, res) => json(res, 204)],
  ["GET", /^\/api\/events$/, (req, res) => openStream(req, res, "user")],
  ["GET", /^\/api\/projects$/, (req, res) => json(res, 200, [...state.projects].sort(byOrder).map(homeView.projectOut))],
  ["PUT", /^\/api\/projects\/order$/, async (req, res) => {
    const { ids = [] } = await body(req);
    const moved = ids.map((id) => state.projects.find((p) => p.id === id));
    if (moved.some((p) => !p || p.archived)) return fail(res, 400, "只能给自己未归档的项目排序", "invalid");
    const slots = moved.map((p) => p.sort_order).sort((a, b) => a - b);
    moved.forEach((p, i) => (p.sort_order = slots[i]));
    json(res, 204);
  }],
  ["POST", /^\/api\/projects$/, async (req, res) => {
    const b = await body(req);
    const p = { ...state.projects[3], id: `p${Date.now()}`, name: b.name, goal: b.goal ?? "", context: b.context ?? "", repos: b.repos ?? [], observer: true, digest: true, roles_disabled: [], coordinator_pick: { agent: "", model: "", effort: "", ...b.coordinator_pick }, lead_pick: { agent: "", model: "", effort: "", ...b.lead_pick }, repo: b.repo ?? null, branch: b.branch ?? "main", git_connection_id: b.git_connection_id ?? null, pinned: false, archived: false, waiting: 0, sort_order: firstOrder(), created_at: now(), updated_at: now() };
    state.projects.unshift(p);
    if (p.goal) homeView.split(p.id);
    json(res, 201, homeView.projectOut(p));
  }],
  ["GET", /^\/api\/projects\/([^/]+)$/, (req, res, [pid]) => {
    const p = state.projects.find((x) => x.id === pid);
    return p ? json(res, 200, homeView.projectOut(p)) : fail(res, 404, "找不到项目", "project_not_found");
  }],
  ["PATCH", /^\/api\/projects\/([^/]+)$/, async (req, res, [pid]) => {
    const b = await body(req);
    const p = state.projects.find((x) => x.id === pid);
    if (b.delivery) b.delivery = { ...p.delivery, ...b.delivery };
    Object.assign(p, b, { updated_at: now() });
    json(res, 200, homeView.projectOut(p));
  }],
  ["DELETE", /^\/api\/projects\/([^/]+)$/, (req, res, [pid]) => {
    state.projects = state.projects.filter((x) => x.id !== pid);
    json(res, 204);
  }],
  ["GET", /^\/api\/projects\/([^/]+)\/events$/, (req, res, [pid]) => openStream(req, res, pid)],
  ["GET", /^\/api\/projects\/([^/]+)\/coordinator$/, (req, res, [pid]) => json(res, 200, { conversation_id: pid === "p1" ? "c0" : `c_${pid}`, employee: homeView.coordinatorOf(pid), session_state: "active" })],
  // MOCK_THREADS_MS delays the list (default 0), to see a thread opened at its address before the list arrives.
  ["GET", /^\/api\/projects\/([^/]+)\/threads$/, async (req, res, [pid], url) => {
    const mid = url.searchParams.get("milestone_id");
    const statuses = url.searchParams.get("status")?.split(",");
    const mine = (t) => !mid || (mid === "none" ? !t.milestone_id : t.milestone_id === mid);
    await sleep(Number(process.env.MOCK_THREADS_MS ?? 0));
    json(res, 200, threadsOf(pid).filter((t) => mine(t) && (!statuses || statuses.includes(t.status))).map(threadOut));
  }],
  ["GET", /^\/api\/projects\/([^/]+)\/threads\/(\d+)$/, (req, res, [pid, no]) => {
    const t = threadsOf(pid).find((x) => x.no === Number(no));
    return t ? json(res, 200, threadOut(t)) : fail(res, 404, "没有这个任务", "not_found");
  }],
  ["GET", /^\/api\/projects\/([^/]+)\/overview$/, (req, res, [pid]) => {
    const p = state.projects.find((x) => x.id === pid);
    json(res, 200, { project: homeView.projectOut(p), threads: threadsOf(pid).map(threadOut), waiting: waiting(pid), recent_deliverables: state.deliverables.filter((d) => d.project_id === pid).slice(0, 3), memory: memoryList(pid).slice(0, 6), usage_7d: { cost_usd_est: 12.4, by_day: [] }, nodes: [] });
  }],
  ["GET", /^\/api\/projects\/([^/]+)\/deliverables$/, (req, res, [pid], url) => {
    const kind = url.searchParams.get("kind");
    const q = url.searchParams.get("q") ?? "";
    // no_images=true: leave out hosted images (render=image), like the real server.
    const noImages = url.searchParams.get("no_images") === "true";
    const shown = (d) => !(noImages && d.detail?.hosted && d.detail?.render === "image");
    // ids=a,b (deliverable ids mentioned in a message) and thread=<no>, like the real server.
    const ids = url.searchParams.get("ids")?.split(",").filter(Boolean);
    const thread = Number(url.searchParams.get("thread") ?? 0);
    const picked = (d) => (!ids || ids.includes(d.id)) && (!thread || d.thread_no === thread);
    json(res, 200, { ...page(state.deliverables.filter((d) => d.project_id === pid && (!kind || d.kind === kind) && d.title.includes(q) && shown(d) && picked(d)).sort((a, b) => Date.parse(b.created_at) - Date.parse(a.created_at))), storage_bytes: storageBytes() });
  }],
  ["POST", /^\/api\/projects\/([^/]+)\/library$/, async (req, res, [pid]) => {
    const b = await body(req);
    const size = Math.floor((b.data?.length ?? 0) * 0.75);
    const name = String(b.name).split(/[\\/]/).pop();
    if (/\.(png|jpe?g|gif|webp|svg)$/i.test(name)) {
      // Same as the real server: 422 validation on the name field.
      const detail = `截图和图片（含 SVG）不是交付物：${name}。可以把图片直接内联进 HTML（data: 地址或内嵌 SVG）再上传，或作为附件发在任务消息里（支持 html、md、pdf、txt、json、csv）`;
      return json(res, 422, { detail, code: "validation", fields: [{ path: "name", message: detail }] });
    }
    const d = { id: `d${Date.now()}`, project_id: pid, thread_no: null, kind: /\.html?$/i.test(name) ? "design" : "doc", title: b.title || name, url: "", detail: { hosted: true, entry: name, size, version: 1, files: 1, by: "user" }, published_by: "user", created_at: now(), updated_at: now() };
    state.deliverables.unshift(d);
    json(res, 201, d);
  }],
  ["GET", /^\/api\/projects\/([^/]+)\/usage$/, (req, res, _m, url) => json(res, 200, { ...state.usage, days: Number(url.searchParams.get("days") ?? 7) })],
  ["GET", /^\/api\/projects\/([^/]+)\/schedules$/, (req, res, _m, url) => {
    const no = Number(url.searchParams.get("thread_no") ?? 0);
    json(res, 200, no ? state.schedules.filter((s) => s.thread_no === no) : state.schedules);
  }],
  ["POST", /^\/api\/projects\/([^/]+)\/schedules$/, async (req, res, [pid]) => {
    const b = await body(req);
    const s = { id: `sc${Date.now()}`, project_id: pid, enabled: true, last_run_at: null, last_error: "", next_run_at: ago(-60), created_at: now(), updated_at: now(), ...b };
    state.schedules.push(s);
    json(res, 201, s);
  }],
  ["PATCH", /^\/api\/schedules\/([^/]+)$/, async (req, res, [id]) => {
    const s = state.schedules.find((x) => x.id === id);
    Object.assign(s, await body(req), { updated_at: now() });
    s.next_run_at = s.enabled ? ago(-60) : null;
    json(res, 200, s);
  }],
  ["DELETE", /^\/api\/schedules\/([^/]+)$/, (req, res, [id]) => ((state.schedules = state.schedules.filter((s) => s.id !== id)), json(res, 204))],
  ["POST", /^\/api\/schedules\/([^/]+)\/run$/, (req, res, [id]) => {
    const s = state.schedules.find((x) => x.id === id);
    s.last_run_at = now();
    json(res, 202);
  }],
  ["POST", /^\/api\/projects\/([^/]+)\/deliverables\/request$/, async (req, res) => {
    const b = await body(req);
    req.body = b;
    const m = { id: String(Date.now()), role: "user", author: "lin", kind: "chat", content: `做一个${b.kind}：${b.brief}`, meta: { request_kind: b.kind }, created_at: now() };
    state.messages.c0.push(m);
    json(res, 202, m);
  }],
  ["GET", /^\/api\/projects\/([^/]+)\/shared-files$/, (req, res, [pid], url) => {
    const prefix = url.searchParams.get("prefix") ?? "";
    const all = sharedOf(pid);
    json(res, 200, { files: all.filter((f) => f.path.startsWith(prefix)).map(sharedOut), total_bytes: all.reduce((n, f) => n + sharedSize(f), 0), file_count: all.length, limits: SHARED_LIMITS });
  }],
  ["POST", /^\/api\/projects\/([^/]+)\/shared-files$/, async (req, res, [pid]) => {
    const raw = await rawBody(req);
    // The server's body limit of one upload request (orchapi.maxSharedUpload = 5 × 20 MB + 1 MB).
    if (raw.length > SHARED_MAX_REQUEST) return fail(res, 413, "请求体太大", "too_large");
    const form = parseMultipart(raw, req.headers["content-type"] ?? "");
    if (!form) return fail(res, 422, "参数不正确：不是 multipart/form-data", "validation");
    const parts = form.files.filter((f) => f.name === "file");
    if (parts.length === 0) return fail(res, 422, "没有文件：用 file 字段上传", "validation");
    const paths = form.fields.filter((f) => f.name === "path").map((f) => f.value);
    if (paths.length > 0 && paths.length !== parts.length) return fail(res, 422, "path 要么不给，要么每个文件给一个（按顺序）", "validation");
    const dir = (form.fields.find((f) => f.name === "dir")?.value ?? "").replace(/\/+$/, "");
    const list = sharedOf(pid);
    const out = [];
    let total = list.reduce((n, f) => n + sharedSize(f), 0);
    let count = list.length;
    const targets = parts.map((p, i) => (dir ? `${dir}/` : "") + (paths[i] ?? p.filename));
    for (const [i, p] of parts.entries()) {
      const bad = sharedPathProblem(targets[i]);
      if (bad) return fail(res, 422, `参数不正确：路径 ${JSON.stringify(targets[i])} ${bad}`, "validation");
      if (p.data.length > SHARED_LEGACY_FILE) return fail(res, 413, `shared file too large：单个文件不能超过 20 MB（这个文件 ${(p.data.length / 1048576).toFixed(1)} MB）`, "file_too_large");
      const old = list.find((f) => f.path === targets[i]);
      total += p.data.length - (old ? sharedSize(old) : 0);
      if (!old) count += 1;
    }
    if (total > SHARED_LIMITS.project_bytes) return fail(res, 409, "shared files quota exceeded：项目共享文件合计不能超过 5 GB，先删掉不用的", "quota_exceeded");
    if (count > SHARED_LIMITS.project_files) return fail(res, 409, "shared files quota exceeded：项目最多 1000 个共享文件，先删掉不用的", "quota_exceeded");
    for (const [i, p] of parts.entries()) {
      const at = now();
      const old = list.find((f) => f.path === targets[i]);
      const f = { path: targets[i], data: p.data.toString("base64"), uploaded_by: "user", created_at: old?.created_at ?? at, updated_at: at };
      if (old) list.splice(list.indexOf(old), 1, f);
      else list.push(f);
      out.push({ ...sharedOut(f), overwritten: Boolean(old) });
      emit("shared_file", { op: "write", path: f.path, by: "user" }, pid);
    }
    json(res, 201, { files: out, total_bytes: list.reduce((n, f) => n + sharedSize(f), 0) });
  }],
  ["GET", /^\/api\/projects\/([^/]+)\/shared-files\/download$/, (req, res, [pid], url) => {
    const f = sharedOf(pid).find((x) => x.path === url.searchParams.get("path"));
    if (!f) return fail(res, 404, "没有这个共享文件", "not_found");
    const name = f.path.split("/").pop();
    res.writeHead(200, { "Content-Type": "application/octet-stream", "Content-Disposition": `attachment; filename*=utf-8''${encodeURIComponent(name)}`,
      "X-Content-Type-Options": "nosniff", "Cache-Control": "private, no-store" });
    res.end(Buffer.from(f.data, "base64"));
  }],
  ["DELETE", /^\/api\/projects\/([^/]+)\/shared-files$/, (req, res, [pid], url) => {
    const list = sharedOf(pid);
    const i = list.findIndex((x) => x.path === url.searchParams.get("path"));
    if (i < 0) return fail(res, 404, "没有这个共享文件", "not_found");
    const [gone] = list.splice(i, 1);
    emit("shared_file", { op: "delete", path: gone.path, by: "user" }, pid);
    json(res, 204);
  }],
  ["GET", /^\/api\/projects\/([^/]+)\/memory$/, (req, res, [pid]) => json(res, 200, memoryList(pid))],
  ["GET", /^\/api\/projects\/([^/]+)\/memory\/([^/]+)$/, (req, res, [, , name]) => {
    const f = state.memory.find((x) => x.name === decodeURIComponent(name));
    return f ? json(res, 200, f) : json(res, 404, { title: "没有这个记忆文件" });
  }],
  ["PUT", /^\/api\/projects\/([^/]+)\/memory\/([^/]+)$/, async (req, res, [, , raw]) => {
    const b = await body(req);
    const name = decodeURIComponent(raw);
    const f = state.memory.find((x) => x.name === name) ?? { name, created_at: now() };
    Object.assign(f, { description: name === "MEMORY.md" ? "" : b.description ?? "", content: b.content ?? "", updated_by: "user", updated_at: now() });
    if (!state.memory.includes(f)) state.memory.push(f);
    json(res, 200, f);
  }],
  ["DELETE", /^\/api\/projects\/([^/]+)\/memory\/([^/]+)$/, (req, res, [, , name]) => {
    state.memory = state.memory.filter((x) => x.name !== decodeURIComponent(name));
    json(res, 204);
  }],
  ["GET", /^\/api\/projects\/([^/]+)\/office$/, (req, res) => json(res, 200, officeSnapshot())],
  ["GET", /^\/api\/projects\/([^/]+)\/agents$/, (req, res, _m, url) => {
    const defName = url.searchParams.get("def_name") ?? "";
    const threadNo = Number(url.searchParams.get("thread_no") ?? 0);
    const statuses = (url.searchParams.get("status") ?? "").split(",").filter(Boolean);
    const limit = Number(url.searchParams.get("limit") ?? 30);
    const filtered = (state.agentRuns ?? []).filter((r) => (!defName || r.def_name === defName) && (!threadNo || r.thread_no === threadNo) && (!statuses.length || statuses.includes(r.status)));
    json(res, 200, { runs: filtered.slice(0, limit).map(toRunView), next_before: null });
  }],
  ["GET", /^\/api\/projects\/([^/]+)\/agents\/stats$/, (req, res, _m, url) => {
    json(res, 200, agentStats(Number(url.searchParams.get("days") ?? 7)));
  }],
  ["GET", /^\/api\/threads\/([^/]+)\/agents$/, (req, res, [tid]) => {
    json(res, 200, { items: (state.agentRuns ?? []).filter((r) => r.thread_id === tid).map(toRunView) });
  }],
  ["GET", /^\/api\/threads\/([^/]+)\/agents\/([^/]+)\/files$/, (req, res, [tid, handle]) => {
    const r = (state.agentRuns ?? []).find((x) => x.thread_id === tid && x.handle === handle);
    if (!r) return fail(res, 404, "没有这个子代理", "not_found");
    json(res, 200, r.files ?? { base: "", head: r.branch ?? "", files: [], truncated: false });
  }],
  ["GET", /^\/api\/threads\/([^/]+)\/agents\/([^/]+)$/, (req, res, [tid, handle]) => {
    const r = (state.agentRuns ?? []).find((x) => x.thread_id === tid && x.handle === handle);
    if (!r) return fail(res, 404, "没有这个子代理", "not_found");
    const { files: _f, ...detail } = r;
    json(res, 200, { entries: null, ...detail });
  }],
  ["POST", /^\/api\/threads\/([^/]+)\/agents\/([^/]+)\/message$/, async (req, res, [tid, handle]) => {
    const r = (state.agentRuns ?? []).find((x) => x.thread_id === tid && x.handle === handle);
    if (!r) return fail(res, 404, "没有这个子代理", "not_found");
    const b = await body(req);
    (r.timeline ??= []).push({ at: now(), kind: "message", text: b.content ?? "", actor: "lin" });
    r.entries?.push({ id: r.entries.length + 1, kind: "message", role: "user", author: "lin", content: b.content ?? "", created_at: now() });
    json(res, 202, { ok: true });
  }],
  ["POST", /^\/api\/threads\/([^/]+)\/agents\/([^/]+)\/cancel$/, (req, res, [tid, handle]) => {
    const r = (state.agentRuns ?? []).find((x) => x.thread_id === tid && x.handle === handle);
    if (!r) return fail(res, 404, "没有这个子代理", "not_found");
    Object.assign(r, { status: "cancelled", finished_at: now() });
    emit("agent_run", { thread_no: r.thread_no, run: toRunView(r) });
    json(res, 200, toRunView(r));
  }],
  ["GET", /^\/api\/sessions\/([^/]+)\/stream$/, (req, res) => openStream(req, res, "session")],
  ["GET", /^\/api\/employees\/([^/]+)$/, (req, res, [id]) => {
    const e = [state.coordinator, ...state.threads.flatMap((t) => t.members)].find((x) => x.id === id);
    if (!e) return fail(res, 404, "找不到员工");
    json(res, 200, { ...e, current_task: state.tasks.t12.find((t) => t.claimed_by === e.name && t.status === "running") ?? null, recent_activity: state.activity.t12.slice(0, 3), session: { state: "active", node: e.node?.name ?? null } });
  }],
  ["GET", /^\/api\/conversations\/([^/]+)\/messages$/, (req, res, [cid]) => json(res, 200, page(state.messages[cid] ?? []))],
  ["POST", /^\/api\/conversations\/([^/]+)\/messages$/, (req, res, [cid]) => sendMessage(res, cid, req)],
  ["GET", /^\/api\/conversations\/([^/]+)\/turns$/, (req, res, [cid]) => json(res, 200, turnsOf(state.messages[cid] ?? []))],
  ["GET", /^\/api\/conversations\/([^/]+)\/model$/, (req, res, [cid]) => json(res, 200, conversationModel(cid))],
  ["PUT", /^\/api\/conversations\/([^/]+)\/model$/, (req, res, [cid]) => setConversationModel(req, res, cid)],
  ["POST", /^\/api\/conversations\/([^/]+)\/interrupt$/, (req, res) => json(res, 202)],
  ["GET", /^\/api\/conversations\/([^/]+)\/questions$/, (req, res, [cid]) => json(res, 200, state.questions[cid] ?? [])],
  ["POST", /^\/api\/conversations\/([^/]+)\/questions\/([^/]+)\/answer$/, (req, res, [cid, qid]) => answer(res, cid, qid, req)],
  ["GET", /^\/api\/threads\/([^/]+)$/, (req, res, [tid]) => (threadById(tid) ? json(res, 200, threadOut(threadById(tid))) : fail(res, 404, "没有这个任务", "not_found"))],
  // 已解决 (api.md: POST /api/threads/{tid}/complete); the next message reopens a session.
  ["POST", /^\/api\/threads\/([^/]+)\/complete$/, (req, res, [tid]) => {
    const t = threadById(tid);
    if (!t) return fail(res, 404, "找不到任务", "thread_not_found");
    Object.assign(t, { status: "done", finished_at: now(), updated_at: now() });
    if (t.solo) syncSession(t);
    else emit("thread", { thread: threadOut(t) }, t.project_id);
    json(res, 200, threadOut(t));
  }],
  // 重新打开 a done or failed thread (the toast's 撤销 after 标记为已解决).
  ["POST", /^\/api\/threads\/([^/]+)\/reopen$/, (req, res, [tid]) => {
    const t = threadById(tid);
    if (!t) return fail(res, 404, "找不到任务", "thread_not_found");
    if (["done", "failed"].includes(t.status)) Object.assign(t, { status: "running", finished_at: null, updated_at: now() });
    emit("thread", { thread: threadOut(t) }, t.project_id);
    json(res, 200, threadOut(t));
  }],
  ["POST", /^\/api\/threads\/([^/]+)\/(archive|unarchive)$/, (req, res, [tid, op]) => {
    const t = threadById(tid);
    CHANGES[op](t).forEach((x) => emit("thread", { thread: threadOut(x) }, x.project_id));
    json(res, 200, threadOut(t));
  }],
  // Each thread on its own; `done` has the subthreads archived along too.
  ["POST", /^\/api\/projects\/([^/]+)\/threads\/batch$/, async (req, res, [pid]) => {
    const { action, ids } = await body(req);
    const done = new Map();
    const skipped = [];
    for (const id of [...ids].sort()) {
      const t = threadsOf(pid).find((x) => x.id === id);
      const refusal = t ? refuses(action, t) : ["not_found", "没有这个任务"];
      if (refusal) skipped.push({ id, no: t?.no ?? 0, code: refusal[0], reason: refusal[1] });
      else for (const x of CHANGES[action](t)) done.set(x.id, x);
    }
    done.forEach((x) => emit("thread", { thread: threadOut(x) }, pid));
    json(res, 200, { done: [...done.values()].map(({ id, no }) => ({ id, no })), skipped: skipped.filter((x) => !done.has(x.id)) });
  }],
  ["DELETE", /^\/api\/threads\/([^/]+)$/, (req, res, [tid]) => {
    const t = threadById(tid);
    state.threads = state.threads.filter((x) => x.id !== tid);
    state.deliverables.forEach((d) => d.thread_no === t.no && (d.thread_no = null));
    emit("thread", { deleted: { id: t.id, no: t.no } });
    json(res, 204);
  }],
  ["POST", /^\/api\/projects\/([^/]+)\/attachments$/, async (req, res) => {
    const b = await body(req);
    const data = Buffer.from(b.data ?? "", "base64");
    const type = data[0] === 0x89 ? "image/png" : data[0] === 0xff ? "image/jpeg" : data.subarray(0, 3).toString() === "GIF" ? "image/gif" : data.subarray(8, 12).toString() === "WEBP" ? "image/webp" : "";
    if (!type) return fail(res, 422, "只支持 PNG、JPG、GIF、WebP 图片", "validation");
    const id = `img_${Date.now()}${Math.floor(Math.random() * 1000)}`;
    const ref = { id, name: b.name, content_type: type, size: data.length };
    attachments.set(id, { ref, data });
    json(res, 201, { ...ref, sha256: "", created_at: now(), url: `/api/attachments/${id}` });
  }],
  ["GET", /^\/api\/attachments\/([^/]+)$/, (req, res, [id], url) => {
    const a = attachments.get(id);
    if (!a) return fail(res, 404, "没有这个附件");
    if (a.expired) return fail(res, 410, `附件已过期：${a.ref.name} 超过保留期没有再使用，文件已删除`, "attachment_expired");
    const inline = ["image/png", "image/jpeg", "image/gif", "image/webp", "image/svg+xml", "application/pdf"].includes(a.ref.content_type) && !url.searchParams.has("download");
    res.writeHead(200, {
      "Content-Type": inline ? a.ref.content_type : "application/octet-stream",
      "Content-Disposition": `${inline ? "inline" : "attachment"}; filename*=UTF-8''${encodeURIComponent(a.ref.name)}`,
    });
    res.end(a.data);
  }],
  ["POST", /^\/api\/attachments\/([^/]+)\/save-shared$/, async (req, res, [id]) => {
    const b = await body(req);
    const a = attachments.get(id);
    if (!a) return fail(res, 404, "没有这个附件", "not_found");
    if (a.expired) return fail(res, 410, `附件已过期：${a.ref.name}`, "attachment_expired");
    const bad = sharedPathProblem(b.path ?? "");
    if (bad) return fail(res, 422, `参数不正确：路径 ${bad}`, "validation");
    const list = sharedOf("p1");
    const old = list.find((f) => f.path === b.path);
    if (old && !b.overwrite) return fail(res, 409, `共享文件里已经有 ${b.path}`, "file_exists");
    const at = now();
    const f = { path: b.path, data: a.data.toString("base64"), uploaded_by: "user", created_at: old?.created_at ?? at, updated_at: at };
    if (old) list.splice(list.indexOf(old), 1, f);
    else list.push(f);
    emit("shared_file", { op: "write", path: f.path, by: "user" }, "p1");
    json(res, 200, { ...sharedOut(f), overwritten: Boolean(old) });
  }],
  ["POST", /^\/api\/projects\/([^/]+)\/uploads$/, async (req, res, [pid]) => beginUpload(res, pid, await body(req))],
  ["POST", /^\/api\/uploads$/, async (req, res) => {
    const b = await body(req);
    if (b.kind !== "attachment") return fail(res, 422, "这里只能上传附件", "validation");
    beginUpload(res, "p1", b);
  }],
  ["POST", /^\/api\/(?:projects\/[^/]+\/)?uploads\/([^/]+)\/parts$/, async (req, res, [uid]) => partUrls(res, uid, await body(req))],
  ["POST", /^\/api\/(?:projects\/[^/]+\/)?uploads\/([^/]+)\/complete$/, async (req, res, [uid]) => completeUpload(res, uid, await body(req))],
  ["DELETE", /^\/api\/(?:projects\/[^/]+\/)?uploads\/([^/]+)$/, (req, res, [uid]) => {
    uploads.delete(uid);
    json(res, 204);
  }],
  ["PUT", /^\/api\/mock-s3\/([^/]+)\/(\d+)$/, async (req, res, [uid, n]) => {
    const u = uploads.get(uid);
    if (!u) return json(res, 404, { detail: "NoSuchUpload" }, STORAGE_CORS);
    const chunks = [];
    try {
      for await (const c of req) {
        chunks.push(c);
        if (THROTTLE_MS) await sleep(THROTTLE_MS);
      }
    } catch {
      return; // the browser went away mid-part (cancelled, page closed)
    }
    const data = Buffer.concat(chunks);
    u.data.set(Number(n), data);
    res.writeHead(200, { ...STORAGE_CORS, ETag: `"${createHash("md5").update(data).digest("hex")}"` });
    res.end();
  }],
  // Design comments (#58): attachments are refs of uploaded attachments; expired ones carry expired.
  ["GET", /^\/api\/deliverables\/([^/]+)\/comments$/, (req, res, [id]) => {
    const items = (comments.get(id) ?? []).map((c) => ({ ...c, attachments: c.attachments.map((r) => (attachments.get(r.id)?.expired ? { ...r, expired: true } : r)) }));
    json(res, 200, { items });
  }],
  ["POST", /^\/api\/deliverables\/([^/]+)\/comments$/, async (req, res, [id]) => {
    const b = await body(req);
    const refs = [];
    for (const aid of b.attachments ?? []) {
      const a = attachments.get(aid);
      if (!a) return fail(res, 422, `没有这个附件：${aid}`, "validation");
      if (a.expired) return fail(res, 410, `附件已过期：${a.ref.name}`, "attachment_expired");
      refs.push(a.ref);
    }
    const c = { id: `cm${Date.now()}`, version: b.version ?? null, text: b.text, sent_to: "dev-2", created_at: now(), attachments: refs };
    comments.set(id, [...(comments.get(id) ?? []), c]);
    json(res, 201, c);
  }],
  ["GET", /^\/api\/deliverables\/([^/]+)\/files$/, (req, res, [id]) => {
    const d = state.deliverables.find((x) => x.id === id);
    if (!d?.detail.hosted) return fail(res, 404, "没有文件");
    const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="320" height="240"><rect width="320" height="240" fill="#F4EFE8"/><rect x="24" y="28" width="272" height="64" rx="12" fill="#FFF9F4" stroke="#F0C9A8"/><rect x="40" y="48" width="120" height="10" rx="5" fill="#C8622A"/><rect x="40" y="66" width="200" height="8" rx="4" fill="#E2DFD8"/><rect x="24" y="108" width="80" height="28" rx="8" fill="#1F1E1C"/><rect x="112" y="108" width="80" height="28" rx="8" fill="#fff" stroke="#E2DFD8"/></svg>`;
    const html = `<!doctype html><meta charset="utf-8"><body style="margin:0;font-family:system-ui;background:#FBF8F4"><div style="padding:56px 64px"><div style="width:120px;height:18px;border-radius:9px;background:#C8622A"></div><h1 style="font-size:64px;margin:40px 0 16px;color:#1F1E1C">让 AI 团队替你交付</h1><p style="font-size:26px;color:#6B6862;margin:0 0 36px">在你自己的机器上运行 Claude Code 员工</p><div style="display:flex;gap:20px"><span style="padding:18px 34px;border-radius:14px;background:#1F1E1C;color:#fff;font-size:24px">开始使用</span><span style="padding:18px 34px;border-radius:14px;border:2px solid #E2DFD8;font-size:24px">看演示</span></div><div style="display:flex;gap:24px;margin-top:64px">${[1, 2, 3].map(() => '<div style="flex:1;height:220px;border-radius:20px;background:#fff;border:2px solid #EFEDE8"></div>').join("")}</div></div></body>`;
    const md = `# ${d.title.replace(/\.md$/, "")}\n\n控制台、节点和员工三部分组成。控制台负责项目、任务和交付物；节点在你自己的机器上运行员工。\n\n## 组成\n\n- server：Go，提供 API 和事件流\n- node：在机器上拉起 Claude Code\n- web：Vue 控制台\n`;
    const url = d.detail.render === "html" ? `data:text/html;base64,${Buffer.from(html).toString("base64")}` : d.detail.render === "markdown" ? `data:text/markdown;charset=utf-8;base64,${Buffer.from(md).toString("base64")}` : `data:image/svg+xml;base64,${Buffer.from(svg).toString("base64")}`;
    json(res, 200, { deliverable_id: id, version: 1, versions: [{ version: 1, created_at: d.created_at, by: d.published_by, files: 1, size: d.detail.size }], entry: d.detail.entry, render: d.detail.render ?? "image", files: [], base_url: "", entry_url: url, expires_at: ago(-120) });
  }],
  ["PATCH", /^\/api\/threads\/([^/]+)$/, async (req, res, [tid]) => {
    const t = threadById(tid);
    const b = await body(req);
    if (b.goal !== undefined && ["done", "failed", "archived"].includes(t.status)) return fail(res, 409, "任务已结束，不能改目标");
    Object.assign(t, b.status ? { status: b.status } : {}, b.auto_approve !== undefined ? { auto_approve: b.auto_approve } : {}, b.title ? { title: b.title } : {});
    if (b.pinned !== undefined) t.pinned_at = b.pinned ? now() : null;
    if (b.goal !== undefined) t.goal = b.goal;
    if (b.milestone_id !== undefined) t.milestone_id = b.milestone_id || null;
    emit("thread", { thread: threadOut(t) }, t.project_id);
    json(res, 200, threadOut(t));
  }],
  ["PUT", /^\/api\/threads\/([^/]+)\/reminder$/, async (req, res, [tid]) => {
    const t = threadById(tid);
    Object.assign(t, { remind_at: (await body(req)).at, reminded_at: null });
    emit("thread", { thread: threadOut(t) });
    json(res, 200, threadOut(t));
  }],
  ["DELETE", /^\/api\/threads\/([^/]+)\/reminder$/, (req, res, [tid]) => {
    const t = threadById(tid);
    Object.assign(t, { remind_at: null, reminded_at: null });
    emit("thread", { thread: threadOut(t) });
    json(res, 200, threadOut(t));
  }],
  ["POST", /^\/api\/threads\/([^/]+)\/feedback$/, async (req, res, [tid]) => {
    const t = threadById(tid);
    const b = await body(req);
    const f = { id: `fb_${Date.now()}`, user_id: "u1", user_email: "admin@example.com", project_id: t.project_id, thread_id: t.id, thread_no: t.no,
      thread_title: t.title, text: b.text, content: b.include_content ? `#${t.no} ${t.title}\n\n[对话内容]` : "", handled_at: null, handled_by: "", created_at: now() };
    state.feedback.unshift(f);
    json(res, 201, f);
  }],
  ["GET", /^\/api\/admin\/feedback$/, (req, res) => json(res, 200, state.feedback)],
  ["PATCH", /^\/api\/admin\/feedback\/([^/]+)$/, async (req, res, [id]) => {
    const f = state.feedback.find((x) => x.id === id);
    const b = await body(req);
    Object.assign(f, b.handled ? { handled_at: now(), handled_by: "admin@example.com" } : { handled_at: null, handled_by: "" });
    json(res, 200, f);
  }],
  ["PATCH", /^\/api\/threads\/([^/]+)\/main-tasks\/([^/]+)$/, async (req, res, [tid, mid]) => {
    const t = threadById(tid);
    const m = t.main_tasks.find((x) => x.id === mid);
    Object.assign(m, await body(req));
    emit("main_task", { thread_no: t.no, main_tasks: t.main_tasks });
    json(res, 200, m);
  }],
  ["GET", /^\/api\/threads\/([^/]+)\/tasks$/, (req, res, [tid]) => json(res, 200, state.tasks[tid] ?? [])],
  ["POST", /^\/api\/threads\/([^/]+)\/tasks\/([^/]+)\/(cancel|retry)$/, (req, res, [tid, id, op]) => {
    const task = (state.tasks[tid] ?? []).find((t) => t.id === id);
    task.status = op === "cancel" ? "cancelled" : "pending";
    const t = threadById(tid);
    t.counts.tasks_open = (state.tasks[tid] ?? []).filter((x) => !["done", "failed", "cancelled"].includes(x.status)).length;
    emit("task", { thread_no: t.no, task, counts: t.counts });
    json(res, 200, task);
  }],
  ["GET", /^\/api\/threads\/([^/]+)\/members$/, (req, res, [tid]) => json(res, 200, threadById(tid)?.members ?? [])],
  ["POST", /^\/api\/threads\/([^/]+)\/members\/([^/]+)\/message$/, async (req, res, [tid]) => {
    const b = await body(req);
    json(res, 202, { id: String(Date.now()), role: "user", author: "lin", kind: "chat", content: b.content, meta: {}, created_at: now(), tid });
  }],
  ["GET", /^\/api\/threads\/([^/]+)\/activity$/, (req, res, [tid]) => json(res, 200, page(state.activity[tid] ?? []))],
  ["GET", /^\/api\/threads\/([^/]+)\/mail$/, (req, res) => json(res, 200, page([]))],
  ["GET", /^\/api\/threads\/([^/]+)\/merge-queue$/, (req, res, [tid]) => json(res, 200, state.mergeQueue[tid] ?? [])],
  ["GET", /^\/api\/threads\/([^/]+)\/checks$/, (req, res, [tid]) => json(res, 200, state.checks[tid] ?? [])],
  ["POST", /^\/api\/threads\/([^/]+)\/(accept|reject|open-pr)$/, (req, res, [tid, op]) => {
    const t = threadById(tid);
    // Accept is asynchronous like the server: answer with pr_state accepting, merge in the background.
    // The first try of a thread fails (to show merge_error and 重试合并), a retry merges.
    if (op === "accept") {
      Object.assign(t, { pr_state: "accepting", merge_error: null });
      const failed = !mergeTried.has(tid);
      mergeTried.add(tid);
      setTimeout(() => {
        if (failed) Object.assign(t, { pr_state: "open", merge_error: "与基准分支 develop 有冲突，请让组长先解决冲突" });
        else Object.assign(t, { status: "done", pr_state: "merged", merge_error: null });
        emit("thread", { thread: threadOut(t) });
      }, Number(process.env.MOCK_MERGE_MS ?? 3000));
    }
    if (op === "reject") Object.assign(t, { status: "running", merge_error: null });
    if (op === "open-pr") Object.assign(t, { status: "review", pr_number: 42, pr_url: "https://github.com/acme/crew-console/pull/42" });
    emit("thread", { thread: threadOut(t) });
    json(res, 200, threadOut(t));
  }],
  ["GET", /^\/api\/nodes$/, (req, res) => json(res, 200, state.nodes)],
  ["POST", /^\/api\/nodes$/, async (req, res) => {
    const b = await body(req);
    const n = { ...state.nodes[0], id: `n${Date.now()}`, name: b.name, online: false, since: null, usage: null, usage_supported: false, active_sessions: 0, version: "" };
    state.nodes.push(n);
    json(res, 201, { node: n, token: "atn_mock", install: `curl -fsSL http://localhost:5173/install-node.sh | sh -s -- --token atn_mock` });
  }],
  ["PATCH", /^\/api\/nodes\/([^/]+)$/, async (req, res, [id]) => json(res, 200, Object.assign(state.nodes.find((n) => n.id === id), await body(req)))],
  ["DELETE", /^\/api\/nodes\/([^/]+)$/, (req, res, [id]) => ((state.nodes = state.nodes.filter((n) => n.id !== id)), json(res, 204))],
  ["POST", /^\/api\/nodes\/([^/]+)\/token$/, (req, res) => json(res, 200, { token: "atn_new", install: "curl -fsSL http://localhost:5173/install-node.sh | sh -s -- --token atn_new" })],
  // Fresh quota on hover: ~1 s like asking the node, 409 when offline, new fetched_at/received_at.
  ["POST", /^\/api\/nodes\/([^/]+)\/usage\/refresh$/, async (req, res, [id]) => {
    const n = state.nodes.find((x) => x.id === id);
    if (!n) return json(res, 404, { detail: "没有这个节点" });
    // Same shape as server/internal/httpapi/nodes_routes.go refreshNodeUsage.
    if (!n.online) return json(res, 409, { detail: "节点不在线", code: "node_offline" });
    if (!n.usage_supported) return json(res, 409, { detail: "节点的守护进程版本不支持查询余量", code: "usage_unsupported" });
    const last = Math.max(0, ...Object.values(n.usage ?? {}).map((u) => Date.parse(u?.received_at ?? "") || 0));
    if (Date.now() - last < 60_000) return json(res, 200, { usage: n.usage ?? null });
    await new Promise((r) => setTimeout(r, Number(process.env.MOCK_USAGE_MS ?? 1000)));
    const at = new Date().toISOString();
    if (n.usage) for (const u of Object.values(n.usage)) if (u) Object.assign(u, { fetched_at: at, received_at: at });
    json(res, 200, { usage: n.usage ?? null });
  }],
  // 重新检测 (#42): ~1.5 s like waiting on the node, 409 for an old daemon or an offline node, fresh checked_at.
  ["POST", /^\/api\/nodes\/([^/]+)\/recheck$/, async (req, res, [id]) => {
    const n = state.nodes.find((x) => x.id === id);
    if (!n) return json(res, 404, { detail: "没有这个节点" });
    // Same shape as server/internal/httpapi/nodes_routes.go recheckNode.
    if (!n.runtime_status) return json(res, 409, { detail: "节点的守护进程版本过旧，不支持重新检测，请先更新", code: "unsupported_daemon" });
    if (!n.online) return json(res, 409, { detail: "节点不在线", code: "node_offline" });
    await new Promise((r) => setTimeout(r, Number(process.env.MOCK_RECHECK_MS ?? 1500)));
    const at = new Date().toISOString();
    for (const c of n.clis ?? []) c.checked_at = at;
    json(res, 200, { node: n });
  }],
  ["POST", /^\/api\/nodes\/([^/]+)\/upgrade$/, (req, res) => json(res, 202)],
  ["GET", /^\/api\/nodes\/([^/]+)\/sessions$/, (req, res, [id]) => json(res, 200, state.nodeSessions[id] ?? [])],
  ["GET", /^\/api\/roles$/, (req, res) => json(res, 200, rolesBody())],
  ["PUT", /^\/api\/roles$/, async (req, res) => {
    const b = await body(req);
    // Every tier keeps its typed model and agents, deriving runtime/runtimes like the server.
    state.roles = b.roles.map((r, i) => {
      const agents = r.agents?.length ? r.agents.map((a, j) => ({ ...a, id: a.id || `a${j + 1}`, model: (a.model ?? "").trim() })) : undefined;
      const on = agents?.filter((a) => a.enabled);
      const first = on?.[0] ?? agents?.[0];
      return {
        ...r,
        ...(agents ? { agents, runtime: first.runtime, runtimes: [...new Set((on?.length ? on : agents).map((a) => a.runtime))], model: first.model ?? "" } : { model: (r.model ?? "").trim() }),
        id: r.id || `r${Date.now()}${i}`,
      };
    });
    if (b.defaults) state.roleDefaults = { compact_at_tokens: b.defaults.compact_at_tokens ?? null };
    json(res, 200, rolesBody());
  }],
  ["POST", /^\/api\/roles\/look\/random$/, (req, res) => {
    const colors = ["#4C7BD0", "#3F8F6B", "#C8622A", "#7A4FD1", "#B7413E", "#2F8F9D", "#C79A1E", "#4A4843"];
    const pick = (a) => a[Math.floor(Math.random() * a.length)];
    json(res, 200, { color: pick(colors), outfit: pick(["tee", "hoodie", "suit", "coat"]), accessory: pick(["none", "glasses", "headset", "cap"]), hair: null });
  }],
  ["GET", /^\/api\/roles\/yaml$/, (req, res) => json(res, 200, { yaml: state.roles.map((r) => `- role: ${r.role}\n  tier: ${r.tier}\n  title: ${r.title}\n  runtime: ${r.runtime}`).join("\n") + "\n" })],
  ["PUT", /^\/api\/roles\/yaml$/, (req, res) => json(res, 200, rolesBody())],
  ["GET", /^\/api\/git\/connections$/, (req, res) => json(res, 200, state.connections)],
  ["POST", /^\/api\/git\/connections$/, async (req, res) => json(res, 201, { ...state.connections[0], id: `g${Date.now()}`, kind: "token", installation_settings_url: null })],
  ["DELETE", /^\/api\/git\/connections\/([^/]+)$/, (req, res) => json(res, 204)],
  ["POST", /^\/api\/git\/connections\/([^/]+)\/refresh$/, (req, res) => json(res, 200, state.connections[0])],
  ["GET", /^\/api\/git\/connections\/([^/]+)\/repos$/, (req, res, _m, url) => {
    const q = url.searchParams.get("q") ?? "";
    json(res, 200, { items: state.repos.filter((r) => r.full_name.includes(q)), next_cursor: null });
  }],
  ["GET", /^\/api\/git\/connections\/([^/]+)\/branches$/, (req, res) => json(res, 200, ["main", "develop", "release/2.0"])],
  ["GET", /^\/api\/git\/github-app$/, (req, res) => json(res, 200, { configured: true, install_url: "https://github.com/apps/agent-teams-mock/installations/new", app: { slug: "agent-teams-mock", name: "Agent Teams (mock)", owner: "acme", html_url: "https://github.com/apps/agent-teams-mock", permissions: { contents: "write", pull_requests: "write", checks: "read" }, webhook_active: true } })],
  ["GET", /^\/api\/skills$/, (req, res) => json(res, 200, { skills: state.skills })],
  ["GET", /^\/api\/roles\/presets$/, (req, res) => json(res, 200, { roles: F.rolePresets })],
  ["GET", /^\/api\/plugins$/, (req, res) => json(res, 200, { plugins: state.plugins })],
  ["PATCH", /^\/api\/plugins\/([^/]+)$/, async (req, res, [id]) => json(res, 200, Object.assign(state.plugins.find((p) => p.id === id), await body(req)))],
  ["DELETE", /^\/api\/plugins\/([^/]+)$/, (req, res, [id]) => ((state.plugins = state.plugins.filter((p) => p.id !== id)), json(res, 204))],
  ["GET", /^\/api\/admin\/plugins$/, (req, res) => json(res, 200, { plugins: state.adminPlugins })],
  ["PATCH", /^\/api\/admin\/plugins\/([^/]+)$/, async (req, res, [id]) => json(res, 200, Object.assign(state.adminPlugins.find((p) => p.id === id), await body(req)))],
  ["GET", /^\/api\/admin\/users$/, (req, res) => json(res, 200, state.adminUsers)],
  ["POST", /^\/api\/admin\/users$/, async (req, res) => {
    // Like the server: normalised unique email, optional typed password, temp_password only when generated.
    const b = await body(req);
    const email = String(b.email ?? "").trim().toLowerCase();
    if (!/^[^@\s]+@[^@\s]+\.[^@\s]+$/.test(email)) return fail(res, 422, "请输入有效的邮箱地址", "invalid_email");
    if (b.password && [...b.password].length < 8) return fail(res, 422, "密码至少 8 位", "weak_password");
    if (state.adminUsers.some((u) => u.email === email)) return fail(res, 409, "这个邮箱已经注册过了", "email_taken");
    const user = { id: `u${Date.now()}`, email, display_name: String(b.display_name ?? "").trim(), role: b.role ?? "user", active: true, max_nodes: null,
      must_change_password: b.must_change_password ?? true, created_at: now(), nodes: 0, running_tasks: 0, last_login_at: null, max_running_threads: null };
    state.adminUsers.push(user);
    json(res, 201, b.password ? { user } : { user, temp_password: `init-${Math.random().toString(36).slice(2, 6)}-${Math.random().toString(36).slice(2, 6)}` });
  }],
  ["PATCH", /^\/api\/admin\/users\/([^/]+)$/, async (req, res, [id]) => json(res, 200, Object.assign(state.adminUsers.find((u) => u.id === id), await body(req)))],
  ["DELETE", /^\/api\/admin\/users\/([^/]+)$/, (req, res, [id]) => ((state.adminUsers = state.adminUsers.filter((u) => u.id !== id)), json(res, 204))],
  ["POST", /^\/api\/admin\/users\/([^/]+)\/password-reset$/, (req, res) => json(res, 200, { temp_password: "tmp-7f3k-9q2m" })],
  ["GET", /^\/api\/admin\/settings$/, (req, res) => json(res, 200, state.adminSettings)],
  ["PUT", /^\/api\/admin\/settings$/, async (req, res) => json(res, 200, Object.assign(state.adminSettings, await body(req)))],
  ["GET", /^\/api\/admin\/audit$/, (req, res) => json(res, 200, { items: [{ id: 1, action: "login", actor: "admin@example.com", created_at: F.ago(5), detail: {}, ip: "127.0.0.1", target_id: "u1", target_type: "user", user_id: "u1" }], next_cursor: null })],
];

// Reads the other pages make that have nothing special to show (they would answer 404 otherwise).
const zero = { input: 0, output: 0, cache_read: 0, cache_write: 0 };
const commandsBody = () => (state.commands ??= { commands: [], platform: ["stop", "compact", "model"] });
const fixed = (path, body) => ["GET", path, (req, res) => json(res, 200, typeof body === "function" ? body() : body)];
routes.push(
  fixed(/^\/api\/me\/memory$/, []),
  fixed(/^\/api\/git\/(repos|credentials)$/, []),
  fixed(/^\/api\/ssh-keys$/, []),
  fixed(/^\/api\/mcp-servers$/, { ready: true, servers: [] }),
  fixed(/^\/api\/commands$/, commandsBody),
  ["GET", /^\/api\/conversations\/([^/]+)\/commands$/, (req, res, [cid]) => json(res, 200, { commands: [], custom: commandsBody().commands, employee: threadById(cid)?.members[0]?.name ?? "统筹", from: "", hidden: [], runtime: "claude", tier: threadById(cid) ? "lead" : "coordinator" })],
  ["GET", /^\/api\/conversations\/([^/]+)\/context$/, (req, res, [cid]) => json(res, 200, { employee: threadById(cid)?.members[0]?.name ?? "统筹", instructions_chars: 1200, memory_files: 4, memory_index_chars: 640, message_chars: 18_400, messages: (state.messages[cid] ?? []).length, runtime: "claude",
    session: { cost_usd: 1.86, model: "claude-opus-5-6", state: "active", turns: 14, last_turn: { ...zero, input: 42_000, output: 1_900 }, total: { ...zero, input: 310_000, output: 26_000 } } })],
  fixed(/^\/api\/nodes\/guide$/, { url: "/node-docker.md" }),
  ["GET", /^\/api\/projects\/([^/]+)\/files$/, (req, res, [pid], url) => {
    const dir = url.searchParams.get("dir") ?? "";
    json(res, 200, { available: true, dir, reason: "", entries: pid === "p1" ? projectFiles.filter((f) => f.path.slice(0, Math.max(0, f.path.lastIndexOf("/"))) === dir) : [] });
  }],
  ["GET", /^\/api\/projects\/([^/]+)\/references$/, (req, res, [pid]) => json(res, 200, { items: threadsOf(pid).slice(0, 8).map((t) => ({ kind: "thread", id: t.id, no: t.no, label: `#${t.no} ${t.title}`, name: t.title })), files_note: "" })],
  ["GET", /^\/api\/projects\/([^/]+)\/search$/, (req, res, [pid], url) => {
    const s = url.searchParams.get("q") ?? "";
    json(res, 200, { threads: threadsOf(pid).filter((t) => t.title.includes(s)).map(threadOut), tasks: [], messages: [], deliverables: state.deliverables.filter((d) => d.project_id === pid && d.title.includes(s)) });
  }],
  fixed(/^\/api\/schedules\/[^/]+\/runs$/, []),
  fixed(/^\/api\/skill-files$/, { files: [] }),
  fixed(/^\/api\/storage\/fs$/, { configured: false, project_dir: "", shared_dir: "" }),
  ["GET", /^\/api\/threads\/([^/]+)\/main-tasks$/, (req, res, [tid]) => json(res, 200, threadById(tid)?.main_tasks ?? [])],
  fixed(/^\/api\/threads\/[^/]+\/usage$/, { cost_usd_est: 4.2, tokens: { input: 310_000, output: 26_000, cache_read: 930_000, cache_write: 77_000 }, by_employee: [] }),
  fixed(/^\/api\/voice\/config$/, { enabled: false, provider: "" }),
  fixed(/^\/api\/admin\/jobs$/, []),
  fixed(/^\/api\/admin\/push$/, { apns_enabled: false, bundle_id: "", default_env: "production", key_id: "", key_set: false, team_id: "", usable: false, vapid_public_key: "", updated_at: null }),
  fixed(/^\/api\/admin\/voice$/, { enabled: false, usable: false, channels: [], types: [], route: { channel_id: "", model: "" }, updated_at: null }),
);

routes.push(...homeView.routes);
// Remote servers (api.md §3.9.1): mock/servers.mjs.
routes.push(...settingsRoutes({ json, fail, body, unread: homeView.waitingTotal }));
// The employees' browsers (docs/v2/browser.md): mock/browser.mjs.
const browserView = browserMock({ state, json, fail, body, emit, now, ago, threadById, pidOf, port: PORT });
routes.push(...browserView.routes);
routes.push(...serverRoutes(state, { json, fail, body, roles: () => state.roles, projects: () => state.projects }));

// Sessions (多仓库会话, #53; sessions.md, api.md): session-controls, session-options, POST
// /api/sessions and the context breakdown. A switch answers after MOCK_SWITCH_MS (default 1500);
// MOCK_SWITCH=fail answers with an error (session_controls applied:false + error, as the server),
// MOCK_SWITCH=timeout never answers and after MOCK_SWITCH_TIMEOUT_MS (default 120000, the server's
// 2 minutes) the pending pick is dropped with the old values kept and the error 节点没有回应，切换未生效.
// MOCK_NODE_OUTDATED=1 serves the old daemon's menus. An old daemon never answers and a parked
// session has nothing to answer: their switches are in force at once (no pending), as on the server.
/** A role's runtimes (agents), its first first; the model of one of them (server Role.RuntimeList / ModelFor). */
const roleRuntimes = (r) => (r.runtimes?.length ? r.runtimes : [r.runtime ?? "claude"]);
/** session-options: a lead / coordinator role offers every agent's runtime (disabled ones too) for its switch menu. */
const optionRuntimes = (r) => (r.tier === "member" ? roleRuntimes(r) : [...new Set([...roleRuntimes(r), ...(r.agents ?? []).map((a) => a.runtime)])]);
const roleModel = (r, runtime) => (runtime === roleRuntimes(r)[0] ? r.model : (r.models?.[runtime] ?? ""));
const sessionThread = (pid) => state.sessionThreads.find((t) => t.project_id === pid);
const sessionPending = {};
const sessionErrors = {};
function controlsMenus(runtime, model) {
  const rt = state.sessionRuntimes[runtime] ?? state.sessionRuntimes.claude;
  const m = rt.models.find((x) => x.id === model);
  let modes = rt.modes.filter((x) => x.id !== "auto" || runtime !== "claude" || !m || m.supports_auto);
  const outdated = process.env.MOCK_NODE_OUTDATED === "1";
  if (outdated) modes = runtime === "claude" ? modes.filter((x) => ["default", "acceptEdits", "bypassPermissions"].includes(x.id)) : [];
  return { modes, models: rt.models, efforts: outdated ? [] : (m?.efforts ?? []), node_outdated: outdated };
}
function controlsView(pid) {
  const t = sessionThread(pid);
  const runtime = t.session?.runtime ?? "claude";
  const picks = state.sessionPicks[t.id];
  const p = sessionPending[pid];
  return {
    thread_id: t.id, runtime, live: t.session?.state === "active", ...picks,
    pending: p ? { ...p.body, since: p.since } : null, ...(sessionErrors[pid] ? { error: sessionErrors[pid] } : {}),
    ...controlsMenus(runtime, picks.model),
  };
}
function checkControls(runtime, model, b) {
  const menus = controlsMenus(runtime, b.model ?? model);
  if (b.permission_mode !== undefined && !menus.modes.some((x) => x.id === b.permission_mode)) return ["permission_mode", "这个会话不能用这个权限模式"];
  if (b.model !== undefined && b.model !== "" && !menus.models.some((x) => x.id === b.model)) return ["model", "这个会话没有这个模型"];
  if (b.effort !== undefined && b.effort !== "" && !menus.efforts.includes(b.effort)) return ["effort", "这个模型没有这个思考强度"];
  return null;
}
routes.push(
  ["GET", /^\/api\/projects\/([^/]+)\/session-controls$/, (req, res, [pid]) => {
    if (!sessionThread(pid)) return fail(res, 409, "这个项目不是会话", "not_session");
    json(res, 200, controlsView(pid));
  }],
  ["PUT", /^\/api\/projects\/([^/]+)\/session-controls$/, async (req, res, [pid]) => {
    const t = sessionThread(pid);
    if (!t) return fail(res, 409, "这个项目不是会话", "not_session");
    if (sessionPending[pid]) return fail(res, 409, "上一次切换还在等节点回音", "switch_pending");
    const b = await body(req);
    const picks = state.sessionPicks[t.id];
    const bad = checkControls(t.session?.runtime ?? "claude", picks.model, b);
    if (bad) return json(res, 422, { detail: bad[1], code: "invalid", field: bad[0] });
    // Switching to a model without the picked effort drops it (sessions.md).
    const next = { ...picks, ...b };
    if (b.model !== undefined && b.effort === undefined) {
      const m = controlsMenus(t.session?.runtime ?? "claude", next.model);
      if (next.effort && !m.efforts.includes(next.effort)) next.effort = "";
    }
    const how = process.env.MOCK_SWITCH ?? "";
    delete sessionErrors[pid];
    if (process.env.MOCK_NODE_OUTDATED === "1" || t.session?.state !== "active") {
      state.sessionPicks[t.id] = next;
      emit("session_controls", { thread_id: t.id, applied: true }, pid);
      return json(res, 200, controlsView(pid));
    }
    const answer = (error) => {
      delete sessionPending[pid];
      if (error) sessionErrors[pid] = error;
      else state.sessionPicks[t.id] = next;
      emit("session_controls", { thread_id: t.id, applied: !error, ...(error ? { error } : {}) }, pid);
    };
    const expire = () => {
      delete sessionPending[pid];
      sessionErrors[pid] = "节点没有回应，切换未生效";
    };
    const timer = how === "timeout"
      ? setTimeout(expire, Number(process.env.MOCK_SWITCH_TIMEOUT_MS ?? 120000))
      : setTimeout(() => answer(how === "fail" ? "mock: 节点拒绝了这次切换" : ""), Number(process.env.MOCK_SWITCH_MS ?? 1500));
    sessionPending[pid] = { body: b, since: now(), timer };
    emit("session_controls", { thread_id: t.id, applied: false }, pid);
    json(res, 200, controlsView(pid));
  }],
  ["GET", /^\/api\/session-options$/, (req, res, _m, url) => {
    const r = state.roles.find((x) => x.role === url.searchParams.get("role"));
    if (!r) return fail(res, 404, "没有这个岗位", "not_found");
    const runtime = url.searchParams.get("runtime") || roleRuntimes(r)[0];
    if (!optionRuntimes(r).includes(runtime)) return json(res, 422, { detail: `这个岗位没有配置这个 agent：${runtime}`, code: "invalid", field: "runtime" });
    const rt = state.sessionRuntimes[runtime] ?? state.sessionRuntimes.claude;
    const model = url.searchParams.get("model") || roleModel(r, runtime) || (rt.models.find((x) => x.default)?.id ?? "");
    const menus = controlsMenus(runtime, model);
    const m = rt.models.find((x) => x.id === model);
    const defaultMode = runtime === "claude" ? (m && !m.supports_auto ? "default" : "auto") : r.permission_mode === "ask" ? "default" : "bypassPermissions";
    json(res, 200, { runtime, default_mode: defaultMode, model, modes: menus.modes, models: menus.models, efforts: menus.efforts });
  }],
  ["POST", /^\/api\/sessions$/, async (req, res) => {
    const b = await body(req);
    const r = state.roles.find((x) => x.role === b.role && x.tier === "member") ?? state.roles.find((x) => x.tier === "member");
    // The agent: one of the role's runtimes (its first by default), fixed for the session.
    const runtime = b.runtime || roleRuntimes(r)[0];
    if (!roleRuntimes(r).includes(runtime)) return json(res, 422, { detail: `这个岗位没有配置这个 agent：${runtime}`, code: "invalid", field: "runtime" });
    const rt = state.sessionRuntimes[runtime] ?? state.sessionRuntimes.claude;
    const model = b.model || roleModel(r, runtime) || (rt.models.find((x) => x.default)?.id ?? "");
    const bad = checkControls(runtime, model, { permission_mode: b.permission_mode, effort: b.effort });
    if (bad) return json(res, 422, { detail: bad[1], code: "invalid", field: bad[0] });
    const pid = `s${Date.now()}`;
    const title = (b.title || b.message || "新会话").slice(0, 40);
    const repos = (b.repos ?? []).map((x) => ({ repo: x.repo, git_connection_id: x.git_connection_id ?? null }));
    const p = { ...structuredClone(state.projects.find((x) => x.id === "s1")), id: pid, name: title, title_source: b.title ? "manual" : "truncated", session_status: "working", repos, repo: repos[0]?.repo ?? null, sort_order: firstOrder(), created_at: now(), updated_at: now() };
    state.projects.unshift(p);
    const base = state.sessionThreads.find((x) => x.session?.runtime === runtime) ?? state.sessionThreads[0];
    const t = { ...structuredClone(base), id: `t${pid}`, project_id: pid, title, status: "running", branch: b.branch || `session/${pid}`, created_at: now(), updated_at: now() };
    t.session = { ...t.session, runtime, state: "active", context_used: null, context_max: null };
    t.members = t.members.map((m) => (m.tier === "lead" ? { ...m, runtime, title: r.title, role: r.role } : m));
    state.sessionThreads.push(t);
    const m = rt.models.find((x) => x.id === model);
    const mode = b.permission_mode || (runtime === "claude" ? (m && !m.supports_auto ? "default" : "auto") : r.permission_mode === "ask" ? "default" : "bypassPermissions");
    state.sessionPicks[t.id] = { permission_mode: mode, model, effort: b.effort ?? "" };
    const refs = (b.attachments ?? []).map((aid) => attachments.get(aid)?.ref).filter(Boolean);
    state.messages[t.id] = [{ id: String(Date.now()), role: "user", author: "lin", kind: "chat", content: b.message ?? "", meta: refs.length ? { attachments: refs } : {}, created_at: now() }];
    json(res, 201, { project: p, thread_id: t.id, thread_no: 1 });
  }],
  ["GET", /^\/api\/conversations\/([^/]+)\/context\/detail$/, (req, res, [cid]) => {
    const t = state.sessionThreads.find((x) => x.id === cid);
    if (!t) return fail(res, 404, "只有会话有上下文细分", "not_found");
    const runtime = t.session?.runtime ?? "claude";
    if (runtime !== "claude") return json(res, 200, { ...state.contextDetail, supported: false, runtime, detail: "", updated_at: null, total_tokens: 0, max_tokens: 0, raw_max_tokens: 0, categories: [], mcp_tools: [], mcp_servers: [], memory_files: [], skills: [] });
    const fresh = state.contextFor?.[cid];
    const base = cid === "ts1" ? state.contextDetail : { ...state.contextDetail, detail: "", updated_at: null, categories: [], mcp_tools: [], mcp_servers: [], memory_files: [], skills: [] };
    json(res, 200, { ...base, ...fresh, session_id: `as_${t.project_id}`, state: t.session.state, can_refresh: t.session.state === "active" });
  }],
  ["POST", /^\/api\/conversations\/([^/]+)\/context\/refresh$/, (req, res, [cid]) => {
    const t = state.sessionThreads.find((x) => x.id === cid);
    if (!t) return fail(res, 404, "只有会话有上下文细分", "not_found");
    if ((t.session?.runtime ?? "claude") !== "claude") return fail(res, 409, "只有 Claude 会话能刷新上下文", "unsupported");
    if (t.session.state !== "active") return fail(res, 409, "会话没有在运行", "session_not_running");
    const refreshId = `rf_${Date.now()}`;
    const sessionId = `as_${t.project_id}`;
    setTimeout(() => {
      const updated = now();
      // The precise count comes out a little higher (the last turn's messages): total, rows and the session's bar follow.
      const prev = { ...state.contextDetail, ...state.contextFor?.[cid] };
      const grow = 5200;
      const categories = prev.categories.map((c) => (c.id === "messages" ? { ...c, tokens: c.tokens + grow } : c.id === "free_space" ? { ...c, tokens: c.tokens - grow } : c));
      (state.contextFor ??= {})[cid] = { detail: "full", updated_at: updated, total_tokens: prev.total_tokens + grow, categories };
      t.session = { ...t.session, context_used: prev.total_tokens + grow, context_max: prev.max_tokens };
      emit("context", { thread_no: 1, conversation_id: cid, session_id: sessionId, reason: "refresh", refresh_id: refreshId, updated_at: updated }, t.project_id);
    }, Number(process.env.MOCK_REFRESH_MS ?? 1200));
    json(res, 202, { refresh_id: refreshId, session_id: sessionId });
  }],
);

/** p1's shared folder. */
const file = (path, size, min, content_type = "text/markdown") => ({ name: path.split("/").pop(), path, dir: size < 0, size: Math.max(0, size), mod_time: F.ago(min), ...(size < 0 ? {} : { content_type }) });
const projectFiles = [
  file("验收记录", -1, 60),
  file("参考资料", -1, 60 * 26),
  file("里程碑和目标.md", 3_180, 95),
  file("发布前检查.md", 1_940, 51),
  file("审批耗时统计.csv", 18_600, 60 * 20, "text/csv"),
  file("验收记录/项目菜单.md", 2_260, 60),
  file("验收记录/仓库下拉.md", 1_720, 60 * 5),
  file("参考资料/员工通信约定.md", 9_400, 60 * 26),
];

/** A project's open cards to the user and threads in review waiting on them (GET /waiting, for older clients). */
function waiting(pid) {
  return {
    questions: Object.entries(state.questions).filter(([cid]) => pidOf(cid) === pid).flatMap(([, list]) => list).filter((q) => q.status === "open" && q.audience === "user"),
    reviews: threadsOf(pid).map(threadOut).filter((t) => t.phase?.id === "acceptance"),
  };
}

/** One change of a thread (POST /threads/batch, archive, unarchive); returns every thread it changed. */
const CHANGES = {
  complete: (t) => [Object.assign(t, { status: "done", finished_at: now(), updated_at: now() })],
  reopen: (t) => [Object.assign(t, { status: "running", finished_at: null, updated_at: now() })],
  archive: (t) => {
    if (t.status === "archived") return [];
    Object.assign(t, { archived_from: t.status, status: "archived" });
    return [t, ...threadsOf(t.project_id).filter((x) => x.parent_no === t.no).flatMap((x) => CHANGES.archive(x))];
  },
  unarchive: (t) => [Object.assign(t, { status: ["done", "failed"].includes(t.archived_from) ? t.archived_from : "paused", archived_from: "" })],
  pin: (t) => [Object.assign(t, { pinned_at: now() })],
  unpin: (t) => [Object.assign(t, { pinned_at: null })],
};
/** Why a thread stays as it is, as the server says it ([code, reason]); null = the action applies. */
function refuses(action, t) {
  const ended = ["done", "failed"].includes(t.status);
  const same = { complete: t.status === "done", archive: t.status === "archived", unarchive: t.status !== "archived", reopen: !ended && t.status !== "archived", pin: Boolean(t.pinned_at), unpin: !t.pinned_at };
  if (same[action]) return ["unchanged", "任务已经是这个状态，没有改动"];
  if (action === "complete" && t.status === "review") return ["pr_awaiting", "任务还有等待合并的 PR"];
  if (action === "complete" && (ended || t.status === "archived")) return ["not_active", "任务已经结束"];
  if (action === "reopen" && t.status === "archived") return ["archived", "任务已归档"];
  return null;
}

const PUBLIC = new Set(["/auth/login", "/auth/register"]);

createServer(async (req, res) => {
  const url = new URL(req.url, "http://mock");
  // The stand-in storage: presigned-style URLs, no cookie or CSRF (CORS like the RustFS bucket).
  if (url.pathname.startsWith("/api/mock-s3/") && req.method === "OPTIONS") return void res.writeHead(204, STORAGE_CORS).end();
  if (url.pathname.startsWith("/api/mock-s3/") && req.method === "PUT") return routes.find(([m, re]) => m === "PUT" && re.test(url.pathname))[2](req, res, url.pathname.match(/^\/api\/mock-s3\/([^/]+)\/(\d+)$/).slice(1), url);
  // What the employees' browsers show (a real Chrome, MOCK_CDP).
  if (url.pathname.startsWith("/mock-site/")) return void res.writeHead(200, { "Content-Type": "text/html" }).end(sitePage(url.pathname.slice(11)));
  const c = cookies(req);
  if (!PUBLIC.has(url.pathname) && !c.agent_teams_session) return fail(res, 401, "请先登录", "unauthenticated");
  const write = !["GET", "HEAD"].includes(req.method);
  if (write && !PUBLIC.has(url.pathname) && req.headers["x-csrf-token"] !== c.agent_teams_csrf) return fail(res, 403, "安全校验失败，请刷新页面后重试", "csrf");
  for (const [method, re, handler] of routes) {
    const m = req.method === method && url.pathname.match(re);
    if (m) return handler(req, res, m.slice(1), url);
  }
  fail(res, 404, `mock: no route for ${req.method} ${url.pathname}`, "not_found");
}).on("upgrade", (req, socket, head) => browserView.upgrade(req, socket, head) || socket.destroy()).listen(PORT, () => console.log(`mock API on http://127.0.0.1:${PORT}`));

// Shared files (api.md §3.5.1): in memory per project, the server's limits and path rule.
const SHARED_LIMITS = { file_bytes: 200 << 20, project_bytes: 5 * 1024 ** 3, project_files: 1000 };
/** The old form upload still takes at most this per file. */
const SHARED_LEGACY_FILE = 20 << 20;
const SHARED_MAX_REQUEST = 5 * (20 << 20) + (1 << 20);
function sharedOf(pid) {
  return (state.sharedFiles[pid] ??= []);
}
function sharedSize(f) {
  return Buffer.from(f.data, "base64").length;
}
function sharedOut(f) {
  const data = Buffer.from(f.data, "base64");
  const ext = f.path.includes(".") ? f.path.split(".").pop().toLowerCase() : "";
  const types = { csv: "text/csv; charset=utf-8", json: "application/json; charset=utf-8", md: "text/markdown; charset=utf-8", txt: "text/plain; charset=utf-8", png: "image/png", html: "text/html; charset=utf-8" };
  const { data: _data, ...rest } = f;
  return { ...rest, size: data.length, sha256: createHash("sha256").update(data).digest("hex"), content_type: types[ext] ?? "application/octet-stream" };
}
function sharedPathProblem(p) {
  if (!p) return "是空的";
  if (Buffer.byteLength(p) > 255) return "超过 255 字节";
  if (p.startsWith("/")) return "不能是绝对路径";
  if (p.includes("\\")) return "不能有反斜杠";
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f-\u009f\u2028\u2029]/.test(p)) return "不能有控制字符";
  const segs = p.split("/");
  if (segs.length > 8) return "超过 8 层";
  for (const s of segs) {
    if (!s) return "有空的路径段";
    if (s === "." || s === "..") return "不能有 . 或 .. 段";
    if (s.startsWith(".")) return "路径段不能以 . 开头";
    if (s.startsWith(" ") || s.endsWith(" ")) return "路径段不能以空格开头或结尾";
  }
  return null;
}
function rawBody(req) {
  return new Promise((resolve) => {
    const chunks = [];
    req.on("data", (c) => chunks.push(c));
    req.on("end", () => resolve(Buffer.concat(chunks)));
  });
}
/** A minimal multipart/form-data parser: fields {name, value} and files {name, filename, data}. */
function parseMultipart(buf, contentType) {
  const m = /boundary=(?:"([^"]+)"|([^;]+))/i.exec(contentType);
  if (!m) return null;
  const sep = Buffer.from(`--${m[1] ?? m[2]}`);
  const fields = [];
  const files = [];
  let start = buf.indexOf(sep);
  while (start >= 0) {
    const next = buf.indexOf(sep, start + sep.length);
    if (next < 0) break;
    const part = buf.subarray(start + sep.length + 2, next - 2); // skip CRLF after the boundary and before the next
    const head = part.indexOf("\r\n\r\n");
    if (head >= 0) {
      const headers = part.subarray(0, head).toString("utf8");
      const data = part.subarray(head + 4);
      const name = /name="([^"]*)"/i.exec(headers)?.[1] ?? "";
      const filename = /filename="([^"]*)"/i.exec(headers)?.[1];
      if (filename !== undefined) files.push({ name, filename, data: Buffer.from(data) });
      else fields.push({ name, value: data.toString("utf8") });
    }
    start = next;
  }
  return { fields, files };
}

/** Memory files without content, MEMORY.md first (GET /memory, the overview box). */
function memoryList(pid) {
  if (pid !== "p1") return [];
  const brief = ({ name, description, content, updated_by, updated_at }) => ({ name, description, size: content.length, updated_by, updated_at });
  return [...state.memory].sort((a, b) => (a.name === "MEMORY.md" ? -1 : b.name === "MEMORY.md" ? 1 : a.name.localeCompare(b.name))).map(brief);
}
