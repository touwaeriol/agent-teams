// The project home, milestones, changes, the observer, 等你处理 and 动态 (docs/v2/redesign.md §3), with made-up data:
// p1 has confirmed milestones, p2 a draft to confirm, p3 is an old project without any (让统筹整理里程碑 makes a draft),
// and a project created in the mock is split into milestones MOCK_SPLIT_MS after it was created (default 6 s).
import { said, serverPhase, serverWaiting } from "../src/__tests__/server/words.mjs";
import { ago } from "./fixtures.mjs";

const SPLIT_MS = Number(process.env.MOCK_SPLIT_MS ?? 6000);
const DAY = 60 * 24;

/** Exported for the static design demo, which adds its own project (src/design/demo/data.ts). */
export const GOALS = {
  p1: "让团队在网页上指挥一组 AI 员工干活：分派、审批、验收都在一个地方，手机上也能处理。",
  p2: "记一笔账只要三秒，月底一眼看清钱花在哪。",
  p3: "抬头就能看到今天的天气，不用打开手机。",
};
const milestone = (id, title, done_when, status, threads = [], done_at = null) => ({ id, title, done_when, status, threads, done_at, created_at: ago(DAY * 6), updated_at: ago(DAY) });
export const PLANS = {
  p1: { confirmed: true, items: [
    milestone("ms_1", "能建项目、能开工", "从新建项目到第一次分派不用离开网页", "done", [9, 10], ago(DAY * 4)),
    milestone("ms_2", "审批和验收都能在网页完成", "提问、权限请求、PR 验收都有卡片，答完马上继续", "doing", [11, 12, 13]),
    milestone("ms_3", "对外上线", "落地页可访问，正式环境跑通一次完整流程", "todo", [14, 15]),
  ] },
  p2: { confirmed: false, items: [
    milestone("ms_4", "能记账", "打开就能记一笔，金额、分类、备注三步以内", "todo"),
    milestone("ms_5", "看得懂", "按月、按分类看花销，一屏说清楚", "todo"),
    milestone("ms_6", "不丢数据", "换手机能接着用，误删 7 天内能恢复", "todo"),
  ] },
};
/** What the coordinator proposes when it splits a project that has none. */
const PROPOSALS = {
  p3: [
    ["预报看得准、看得全", "日期按城市时区算，一周预报能左右滑", [4, 5]],
    ["随时随地都好看", "深色下看得清；定位失败也能自己选城市", [6, 7]],
    ["出门提醒", "早上推一条：今天穿什么、带不带伞", []],
  ],
  other: [
    ["第一版能用起来", "最主要的一条流程从头到尾走得通", []],
    ["补齐常用功能", "日常会用到的都有，出错时说得清怎么办", []],
    ["上线给大家用", "正式环境可访问，完整流程跑通一次", []],
  ],
};
const change = (id, kind, no, title, detail, min) => ({ id, project_id: "p1", project_name: "小队指挥台", thread_no: no, kind, title, detail, url: no ? `/projects/p1/threads/${no}` : "", created_at: ago(min) });
/** A change in the server's own words. */
const told = (id, kind, no, key, params, detail, min) => ({ ...change(id, kind, no, "", detail, min), ...said("title", key, { no, ...params }) });
const FEED = [
  told(108, "deliverable", 14, "「{title}」发布了第 {n} 版", { title: "落地页改版", n: 2 }, "design", 2),
  told(107, "thread_review", 11, "#{no} {title} 等你验收", { title: "项目菜单（置顶 / 归档 / 删除）" }, "PR #41", 20),
  { ...told(106, "step_done", 12, "#{no} {title}：完成步骤「{step}」", { title: "员工通信与审批", step: "后端通信与审批" }, "", 35), ...said("detail", "进度 {done}/{total}", { done: 2, total: 4 }) },
  { ...told(105, "step_done", 15, "#{no} {title}：完成步骤「{step}」", { title: "部署正式环境", step: "跑通一次完整流程" }, "", 51), ...said("detail", "进度 {done}/{total}", { done: 1, total: 3 }) },
  change(104, "observer_finding", null, "“手机上也能处理”没有任务负责", "目标里写了手机，现有任务的步骤里都没有手机验证。", 60 * 6),
  { ...told(103, "digest", null, "每日摘要 · {n} 个项目", { n: 2 }, "小队指挥台：4 件事等你处理。天气卡片：1 个任务在推进。", 60 * 7), project_id: null, project_name: "", url: "/inbox" },
  told(102, "thread_done", 10, "#{no} {title} 已完成", { title: "新建项目的仓库和分支下拉框" }, "PR #39 已合并", DAY * 4 + 60),
  change(101, "milestone_done", null, "能建项目、能开工", "从新建项目到第一次分派不用离开网页", DAY * 4),
];
const finding = (id, severity, title, detail, no, min, status = "open") => ({ id, severity, source: no ? "rule" : "goal", title, detail, thread_no: no, status, created_at: ago(min), updated_at: ago(min) });
const OBSERVERS = {
  p1: {
    check: { id: "oc_1", trigger: "daily", status: "completed", summary: "6 项里有 1 项没有任务负责。", error: "", created_at: ago(60 * 6), finished_at: ago(60 * 6 - 1), items: [
      { title: "在网页上分派工作", threads: [9, 10], status: "done" },
      { title: "在网页上审批", threads: [12], status: "waiting" },
      { title: "在网页上验收", threads: [11], status: "review" },
      { title: "接入多种 AI 员工", threads: [13], status: "waiting" },
      { title: "对外上线", threads: [14, 15], status: "active" },
      { title: "手机上也能处理", threads: [], status: "missing" },
    ] },
    findings: [
      finding("of_1", "serious", "“手机上也能处理”没有任务负责", "目标里写了手机，现有任务的步骤里都没有手机验证。", null, 60 * 6),
      { ...finding("of_2", "normal", "", "节点用哪种登录方式？", 13, 60 * 25), ...said("title", "任务 {task}一直等你处理", { task: "#13「接入更多 AI 员工」" }) },
      finding("of_3", "normal", "#6 失败两天没有人接着处理", "两次重试都失败，没有新的安排。", 6, DAY, "handed"),
    ],
    digests: [
      { at: ago(60 * 7), text: "4 件事等你处理。落地页发布了第 2 版。有 1 处偏离目标：没有任务负责手机端。" },
      { at: ago(DAY + 60 * 7), text: "#11 项目菜单做完，等你验收。没有偏离目标的地方。" },
      { at: ago(DAY * 4 + 60 * 7), text: "里程碑“能建项目、能开工”完成。" },
    ],
  },
  p2: { check: null, latest: { id: "oc_2", trigger: "daily", status: "failed", summary: "", error: "检查超时", items: [], created_at: ago(25), finished_at: ago(10), next_try_at: ago(-50) }, findings: [], digests: [] },
};
const FLOWS = { feature: { id: "wf_feature", name: "功能开发", delivery: "follow" }, bugfix: { id: "wf_bugfix", name: "缺陷修复", delivery: "follow" } };
const THREAD_GOALS = {
  11: "项目能置顶、改名、归档和删除", 12: "提问和审批在网页上点一下就能答", 13: "Codex 员工能像 Claude 员工一样接活", 14: "访客十秒内看懂产品是干什么的", 15: "正式环境能访问，完整流程跑通一次",
};

/** Which of the server's phases a thread of the mock is in. */
const PHASES = { done: "done", failed: "failed", archived: "archived", queued: "queued for a node", paused: "paused by the user", review: "checks pr", running: "working", waiting: "asking" };
function phaseOf(t, acceptance) {
  if (acceptance) return t.merge_error ? serverPhase("merge error", { error: t.merge_error }) : serverPhase("manual acceptance");
  return serverPhase(t.counts.waiting > 0 ? "asking" : PHASES[t.status]);
}
/** The server's item of a kind with the mock's own fields. */
const itemOf = (name, params, own) => ({ ...serverWaiting(name, params), ...own });

/** Adds the fields to the projects and threads, and returns { routes, projectOut, threadOut, coordinatorOf, waitingTotal, split }. */
export function home(state, { json, fail, body, emit, now, threadsOf, listThread, waiting, post }) {
  const plans = structuredClone(PLANS);
  const observers = structuredClone(OBSERVERS);
  const feed = structuredClone(FEED);
  const seen = { p1: ago(60 * 14), feed: ago(60 * 7) };
  const splitting = new Set();
  const planOf = (pid) => (plans[pid] ??= { confirmed: false, items: [] });
  const observerOf = (pid) => (observers[pid] ??= { check: null, findings: [], digests: [] });
  const projectOf = (pid) => state.projects.find((p) => p.id === pid);
  for (const p of state.projects) Object.assign(p, { goal: GOALS[p.id] ?? "", observer: ["p1", "p2"].includes(p.id), digest: true, roles_disabled: [] });
  for (const p of state.projects) for (const m of planOf(p.id).items) for (const no of m.threads) claim(p.id, no, m.id);
  for (const t of state.threads) Object.assign(t, { goal: THREAD_GOALS[t.no] ?? t.title, flows: t.no === 6 ? [FLOWS.bugfix] : t.no > 8 ? [FLOWS.feature] : [], set_delivery: "" });

  function claim(pid, no, id) {
    const t = threadsOf(pid).find((x) => x.no === no);
    if (t) t.milestone_id = id;
  }
  const stateOf = (plan) => (plan.items.length === 0 ? "none" : plan.confirmed ? "ready" : "draft");
  const revOf = (plan) => `${plan.items.length}-${Math.max(0, ...plan.items.map((m) => Date.parse(m.updated_at)))}`;
  function milestones(pid) {
    const plan = planOf(pid);
    const threads = threadsOf(pid);
    const items = plan.items.map(({ threads: _t, ...m }, pos) => {
      const mine = threads.filter((t) => t.milestone_id === m.id && (t.status !== "archived" || t.archived_from === "done"));
      // As proposed in #176: a task archived after it was done still counts (tasks_archived of them).
      const put = mine.filter((t) => t.status === "archived").length;
      return { ...m, pos, tasks_total: mine.length, tasks_done: mine.filter((t) => t.status === "done").length + put, tasks_archived: put };
    });
    return { state: stateOf(plan), rev: revOf(plan), items, archived: threads.filter((t) => t.status === "archived").length };
  }
  function brief(pid) {
    const { state: s, items } = milestones(pid);
    const next = items.find((m) => m.status === "doing") ?? items.find((m) => m.status === "todo");
    return { state: s, done: items.filter((m) => m.status === "done").length, total: items.length, current: next?.title ?? "" };
  }
  const changed = (pid) => {
    emit("milestones", { project_id: pid }, pid);
    emit("project", { project_id: pid, op: "waiting" }, "user");
  };

  const cardItem = (q, p) => {
    const t = threadsOf(p.id).find((x) => x.no === q.thread_no);
    const base = p.kind === "session" ? `/sessions/${p.id}` : t ? `/projects/${p.id}/threads/${t.no}` : `/projects/${p.id}`;
    return itemOf(q.kind, { asker: q.asker }, { id: `q:${q.conversation_id}:${q.id}`, asker: q.asker, question_id: q.id, conversation_id: q.conversation_id, thread_no: q.thread_no, thread_title: t?.title ?? "", project_id: p.id, project_name: p.name,
      title: q.text || q.detail.questions?.[0]?.question || "", url: `${base}?card=${q.id}`, at: q.created_at });
  };
  const threadItem = (t, p) => itemOf(t.merge_error ? "acceptance failed" : "acceptance", t.merge_error && { error: t.merge_error }, { id: `review:${t.id}`, question_id: null, conversation_id: t.id, thread_no: t.no, thread_title: t.title, project_id: p.id, project_name: p.name,
    title: t.title, url: `/projects/${p.id}/threads/${t.no}?card=review`, at: t.updated_at });
  const draftItem = (p) => itemOf("milestones coordinator", { n: planOf(p.id).items.length }, { id: `milestones:${p.id}`, question_id: null, conversation_id: "", thread_no: null, thread_title: "", project_id: p.id, project_name: p.name,
    url: `/projects/${p.id}/overview`, at: planOf(p.id).items[0].created_at });
  function waitingItems(pid) {
    const p = projectOf(pid);
    if (!p) return [];
    const { questions, reviews } = waiting(pid);
    return [...questions.map((q) => cardItem(q, p)), ...reviews.map((t) => threadItem(t, p)), ...(stateOf(planOf(pid)) === "draft" ? [draftItem(p)] : [])].sort((a, b) => b.at.localeCompare(a.at));
  }

  const HOME_ENDED = 20;
  const isEnded = (t) => t.status === "done" || t.status === "failed";
  function homeThreads(pid) {
    const live = threadsOf(pid).filter((t) => t.status !== "archived");
    const active = live.filter((t) => !isEnded(t));
    const ended = live.filter(isEnded).sort((a, b) => (b.finished_at ?? b.updated_at).localeCompare(a.finished_at ?? a.updated_at)).slice(0, HOME_ENDED);
    return [...active, ...ended];
  }
  function effectiveDelivery(t, policy) {
    if (t.set_delivery) return { value: t.set_delivery, source: "thread" };
    const rank = { report: 1, pr: 2, auto: 3, manual: 4 };
    const flowModes = (t.flows ?? []).map((f) => f.delivery).filter((d) => d && d !== "follow");
    if (flowModes.length) {
      const strictest = flowModes.slice().sort((a, b) => (rank[b] ?? 0) - (rank[a] ?? 0))[0];
      return { value: strictest, source: "flow" };
    }
    return { value: policy, source: "project" };
  }
  const projectOut = (p) => ({ ...p, waiting: waitingItems(p.id).length, milestones: brief(p.id) });
  function threadOut(t) {
    const { set_delivery: _sd, ...view } = t;
    const policy = projectOf(t.project_id)?.merge_policy ?? "pr";
    const delivery = effectiveDelivery(t, policy);
    const acceptance = t.status === "review" && (delivery.value === "manual" || Boolean(t.merge_error));
    return { ...view, merge_policy: delivery.value === "report" ? policy : delivery.value, phase: phaseOf(t, acceptance), status_since: t.finished_at ?? t.updated_at, goal: t.goal ?? t.title, milestone_id: t.milestone_id ?? null, flows: t.flows ?? [], delivery };
  }
  /** The coordinator of a project: busy while it splits the goal. */
  const coordinatorOf = (pid) => (splitting.has(pid) ? { ...state.coordinator, status: { ...state.coordinator.status, state: "thinking", bubble: "拆里程碑" } } : state.coordinator);

  /** The coordinator splits the project's goal into a draft, a moment later. */
  function split(pid) {
    if (splitting.has(pid) || planOf(pid).items.length > 0) return;
    const say = (busy) => emit("status", { employee: { id: state.coordinator.id, thread_no: null }, status: { ...state.coordinator.status, state: busy ? "thinking" : "idle", bubble: "" }, seq: 0, at: now() }, pid);
    splitting.add(pid);
    say(true);
    setTimeout(() => {
      splitting.delete(pid);
      planOf(pid).items = (PROPOSALS[pid] ?? PROPOSALS.other).map(([title, done_when, threads], i) => ({ ...milestone(`ms_${Date.now()}_${i}`, title, done_when, "todo", threads), created_at: now(), updated_at: now() }));
      for (const m of planOf(pid).items) for (const no of m.threads) claim(pid, no, m.id);
      say(false);
      changed(pid);
    }, SPLIT_MS);
  }

  function put(pid, b) {
    const plan = planOf(pid);
    const old = new Map(plan.items.map((m) => [m.id, m]));
    plan.items = (b.items ?? []).map((m, i) => ({ ...(old.get(m.id) ?? milestone(`ms_${Date.now()}_${i}`, "", "", "todo")), title: m.title.trim(), done_when: (m.done_when ?? "").trim(), updated_at: now() }));
    plan.confirmed = true;
    const kept = new Set(plan.items.map((m) => m.id));
    for (const t of threadsOf(pid)) if (t.milestone_id && !kept.has(t.milestone_id)) t.milestone_id = null;
  }

  const changesOf = (pid) => ({ seen_at: seen[pid] ?? null, items: feed.filter((f) => f.project_id === pid && (!seen[pid] || f.created_at > seen[pid])) });
  const later = (a, b) => (a && a > b ? a : b);
  const FEED_KINDS = ["thread_done", "thread_failed", "milestone_done", "observer_finding", "digest"];

  const routes = [
    ["GET", /^\/api\/projects\/([^/]+)\/home$/, (req, res, [pid]) => {
      const p = projectOf(pid);
      if (!p) return fail(res, 404, "没有这个项目", "not_found");
      json(res, 200, {
        project: projectOut(p), waiting: waitingItems(pid), milestones: milestones(pid), threads: homeThreads(pid).map(listThread), changes: changesOf(pid),
        findings: observerOf(pid).findings.filter((f) => f.status === "open"),
        recent_deliverables: state.deliverables.filter((d) => d.project_id === pid && d.detail?.render !== "image").sort((a, b) => b.updated_at.localeCompare(a.updated_at)).slice(0, 6),
      });
    }],
    ["GET", /^\/api\/projects\/([^/]+)\/changes$/, (req, res, [pid]) => json(res, 200, changesOf(pid))],
    ["POST", /^\/api\/projects\/([^/]+)\/seen$/, async (req, res, [pid]) => {
      seen[pid] = later(seen[pid], (await body(req)).at);
      json(res, 204);
    }],
    ["GET", /^\/api\/projects\/([^/]+)\/milestones$/, (req, res, [pid]) => json(res, 200, milestones(pid))],
    ["PUT", /^\/api\/projects\/([^/]+)\/milestones$/, async (req, res, [pid]) => {
      const b = await body(req);
      if (b.rev !== revOf(planOf(pid))) return fail(res, 409, "里程碑刚被改过，请刷新后再改", "stale");
      put(pid, b);
      changed(pid);
      json(res, 200, milestones(pid));
    }],
    ["PATCH", /^\/api\/projects\/([^/]+)\/milestones\/([^/]+)$/, async (req, res, [pid, mid]) => {
      const m = planOf(pid).items.find((x) => x.id === mid);
      if (!m) return fail(res, 404, "没有这个里程碑", "not_found");
      const b = await body(req);
      Object.assign(m, b, { updated_at: now() }, b.status ? { done_at: b.status === "done" ? (m.done_at ?? now()) : null } : {});
      changed(pid);
      json(res, 200, milestones(pid));
    }],
    ["GET", /^\/api\/projects\/([^/]+)\/observer$/, (req, res, [pid]) => json(res, 200, { enabled: projectOf(pid)?.observer ?? false, running: false, latest: observerOf(pid).check, ...observerOf(pid) })],
    ["PATCH", /^\/api\/projects\/([^/]+)\/observer\/findings\/([^/]+)$/, async (req, res, [pid, fid]) => {
      const f = observerOf(pid).findings.find((x) => x.id === fid);
      if (!f) return fail(res, 404, "没有这条提醒", "not_found");
      const { status } = await body(req);
      if (f.status !== (status === "open" ? "ignored" : "open")) return fail(res, 409, "这条提醒已经处理过了", "conflict");
      Object.assign(f, { status, updated_at: now() });
      if (status === "handed") post(pid, `观察员发现：${f.title}（${f.detail}）。请看下怎么安排。`);
      emit("observer", { project_id: pid }, pid);
      json(res, 200, f);
    }],
    ["GET", /^\/api\/projects\/([^/]+)\/waiting$/, (req, res, [pid]) => json(res, 200, { ...waiting(pid), items: waitingItems(pid) })],
    ["GET", /^\/api\/me\/waiting$/, (req, res) => json(res, 200, { items: state.projects.filter((p) => !p.archived).flatMap((p) => waitingItems(p.id)).sort((a, b) => b.at.localeCompare(a.at)) })],
    ["GET", /^\/api\/me\/feed$/, (req, res, _m, url) => {
      const before = Number(url.searchParams.get("before")) || Infinity;
      const limit = Number(url.searchParams.get("limit")) || 50;
      const all = feed.filter((f) => FEED_KINDS.includes(f.kind));
      const items = all.filter((f) => f.id < before).slice(0, limit);
      json(res, 200, { items, next_cursor: items.length === limit ? String(items.at(-1).id) : null, seen_at: seen.feed, unseen: all.filter((f) => f.created_at > seen.feed).length });
    }],
    ["POST", /^\/api\/me\/feed\/seen$/, async (req, res) => {
      seen.feed = later(seen.feed, (await body(req)).at);
      json(res, 204);
    }],
  ];
  const waitingTotal = () => state.projects.filter((p) => !p.archived).reduce((n, p) => n + waitingItems(p.id).length, 0);
  return { routes, projectOut, threadOut, coordinatorOf, waitingTotal, split };
}
