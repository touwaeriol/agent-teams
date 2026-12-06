// Pure logic for the redesigned Office (/projects/:pid/office):
// live counts, attention queue merging, flat active run sorting, 24h done filtering,
// and unified data-driven pixel office seating.
import { $t } from "@/i18n";
import type {
  AgentRunView,
  EmployeeBrief,
  NodeBrief,
  OfficeEmployeeView,
  QuestionView,
  RoleView,
  ThreadView,
} from "@/api/views";
import {
  handleNo,
  isTimeoutWarn,
  runActive,
  runTimeLabel,
  sortRuns,
  timeoutGraceText,
} from "@/components/app/agents/agents";
import { statusBubble } from "@/lib/bubble";
import { memberDoing } from "@/lib/present";
import { roleName } from "@/lib/roles";
import {
  DEFAULT_LOOKS_LAYOUT,
  composeFrame,
  resolveLook,
  type OfficeLayout,
  type Pixel,
} from "@/office";

export type OfficeMainTab = "live" | "roles" | "summary";
export type DoneRunFilter = "all" | "bad" | "merged";

/** Pixel stage collapses into a one-line status bar by default on narrow screens (<700px). */
export const PIXEL_STAGE_BREAKPOINT = 700;
export const defaultPixelExpanded = (viewportWidth: number): boolean => viewportWidth >= PIXEL_STAGE_BREAKPOINT;

const LIVE_SCOPE_STATUSES = new Set(["queued", "running", "waiting", "review", "paused"]);
const ENDED_THREAD_STATUSES = new Set(["done", "archived", "failed", "paused"]);
const ACTIVE_LEAD_STATES = new Set([
  "typing",
  "reading",
  "running",
  "thinking",
  "waiting",
  "raising_hand",
  "queued",
  "broken",
  "claiming",
  "walking_to_board",
  "returning",
]);

export const isScopeThread = (t: Pick<ThreadView, "status">): boolean => LIVE_SCOPE_STATUSES.has(t.status);

/** Maps role slug -> human title from the user's role templates. */
export function roleTitleMap(roles: Pick<RoleView, "tier" | "role" | "title">[] = []): Map<string, string> {
  const out = new Map<string, string>();
  for (const r of roles) out.set(r.role, roleName(r));
  return out;
}

/** Maps thread number -> thread title for flat cross-thread cards. */
export function threadTitleMap(threads: Pick<ThreadView, "no" | "title">[] = []): Map<number, string> {
  const out = new Map<number, string>();
  for (const t of threads) out.set(t.no, t.title);
  return out;
}

const DEFAULT_ROLE_COLORS: Record<string, string> = {
  coordinator: "#7A4FD1",
  lead: "#C8622A",
  dev: "#2F6FDB",
  research: "#2E7D4F",
  qa: "#6E56CF",
  review: "#4A4843",
};

export function roleColorOf(defName: string, roles: Pick<RoleView, "role" | "look">[] = []): string {
  const hit = roles.find((r) => r.role === defName);
  return hit?.look?.color || DEFAULT_ROLE_COLORS[defName] || "#4C7BD0";
}

/** Finds an open question/approval raised by a specific sub-agent run (`asker === run.handle`). */
export function questionForRun(
  questions: QuestionView[],
  threadNo: number | null | undefined,
  handle: string,
): QuestionView | undefined {
  if (!threadNo) return undefined;
  return questions.find((q) => q.status === "open" && q.thread_no === threadNo && q.asker === handle);
}

function findLeadEmployee(
  threadNo: number,
  thread: Pick<ThreadView, "members"> | undefined,
  employees: OfficeEmployeeView[],
): EmployeeBrief | undefined {
  return (
    employees.find((e) => e.tier === "lead" && e.thread_no === threadNo) ??
    thread?.members?.find((m) => m.tier === "lead")
  );
}

function leadOpenQuestion(threadNo: number, questions: QuestionView[], runs: AgentRunView[]): QuestionView | undefined {
  return questions.find(
    (q) =>
      q.status === "open" &&
      q.thread_no === threadNo &&
      !runs.some((r) => r.thread_no === threadNo && r.handle === q.asker),
  );
}

/** Whether a thread's lead is actively working, queued, or waiting on a question (idle/offline leads are omitted). */
export function isLeadActive(input: {
  threadNo: number;
  thread?: Pick<ThreadView, "status" | "members">;
  employees: OfficeEmployeeView[];
  questions: QuestionView[];
  runs: AgentRunView[];
}): boolean {
  const { threadNo, thread, employees, questions, runs } = input;
  if (threadNo <= 0) return false;
  if (thread && ENDED_THREAD_STATUSES.has(thread.status)) return false;
  if (leadOpenQuestion(threadNo, questions, runs)) return true;
  const emp = findLeadEmployee(threadNo, thread, employees);
  return Boolean(emp?.status?.state && ACTIVE_LEAD_STATES.has(emp.status.state));
}

/**
 * Returns thread numbers (highest first) that currently have an active lead or at least one active/queued run
 * (including `review` threads that still have a sub-agent running or queued).
 */
export function activeOfficeThreadNos(input: {
  threads: ThreadView[];
  runs: AgentRunView[];
  employees: OfficeEmployeeView[];
  questions: QuestionView[];
}): number[] {
  const { threads, runs, employees, questions } = input;
  const threadByNo = new Map(threads.map((t) => [t.no, t]));
  const activeRunNos = new Set<number>();
  for (const r of runs) {
    if (runActive(r) && r.thread_no && r.thread_no > 0) activeRunNos.add(r.thread_no);
  }

  const candidates = new Set<number>(activeRunNos);
  for (const t of threads) if (t.no > 0) candidates.add(t.no);
  for (const e of employees) if (e.tier === "lead" && e.thread_no && e.thread_no > 0) candidates.add(e.thread_no);
  for (const q of questions) if (q.status === "open" && q.thread_no && q.thread_no > 0) candidates.add(q.thread_no);

  return [...candidates]
    .filter((no) => activeRunNos.has(no) || isLeadActive({ threadNo: no, thread: threadByNo.get(no), employees, questions, runs }))
    .sort((a, b) => b - a);
}

/** Case-insensitive search across run handle, thread number/title, title, role, node, progress and branch. */
export function matchesRunFilter(
  r: AgentRunView,
  opts: { focusThread?: number | null; query?: string; roleTitles?: Map<string, string>; threadTitles?: Map<number, string> },
): boolean {
  if (opts.focusThread != null && r.thread_no !== opts.focusThread) return false;
  const q = (opts.query ?? "").trim().toLowerCase();
  if (!q) return true;
  const roleLabel = opts.roleTitles?.get(r.def_name) ?? "";
  const threadLabel = (r.thread_no ? opts.threadTitles?.get(r.thread_no) : undefined) ?? r.thread_title ?? "";
  const threadNoTag = r.thread_no ? `#${r.thread_no}` : "";
  return [r.handle, r.title, r.def_name, roleLabel, r.node_name, r.progress, r.branch, threadLabel, threadNoTag]
    .some((field) => field?.toLowerCase().includes(q));
}

export type AttentionItem =
  | { key: string; kind: "question"; question: QuestionView; run?: AgentRunView }
  | { key: string; kind: "review"; thread: ThreadView }
  | { key: string; kind: "timeout_warn"; run: AgentRunView; graceText: string }
  | { key: string; kind: "interrupted"; run: AgentRunView }
  | { key: string; kind: "queued"; run: AgentRunView };

/**
 * Merges everything waiting on the user or needing attention into a single prioritized list:
 * 1. Open questions & permission approvals (attached to their sub-agent run when `asker === handle`)
 * 2. Threads waiting for user acceptance (`status === "review"`)
 * 3. Active runs in timeout warning (`warned_at` or past `timeout_at`)
 * 4. Interrupted runs being resumed (`status === "interrupted"`)
 * 5. Queued runs waiting for concurrency/node slots (`status === "queued"`)
 */
export function buildAttentionItems(input: {
  threads: ThreadView[];
  runs: AgentRunView[];
  questions: QuestionView[];
  focusThread: number | null;
  now: number;
}): AttentionItem[] {
  const { threads, runs, questions, focusThread, now } = input;
  const inScope = (no: number | null | undefined) => focusThread === null || no === focusThread;
  const items: AttentionItem[] = [];

  for (const q of questions) {
    if (q.status !== "open" || !inScope(q.thread_no)) continue;
    const linkedRun = q.thread_no != null ? runs.find((r) => r.thread_no === q.thread_no && r.handle === q.asker) : undefined;
    items.push({ key: `q:${q.id}`, kind: "question", question: q, run: linkedRun });
  }

  for (const t of threads) {
    if (t.status === "review" && inScope(t.no)) {
      items.push({ key: `rev:${t.id}`, kind: "review", thread: t });
    }
  }

  const activeInScope = sortRuns(runs).filter((r) => runActive(r) && inScope(r.thread_no));
  for (const r of activeInScope) {
    if (isTimeoutWarn(r, now)) {
      items.push({ key: `warn:${r.id}`, kind: "timeout_warn", run: r, graceText: timeoutGraceText(r, now) });
    }
  }
  for (const r of activeInScope) {
    if (!isTimeoutWarn(r, now) && r.status === "interrupted") {
      items.push({ key: `int:${r.id}`, kind: "interrupted", run: r });
    }
  }
  for (const r of activeInScope) {
    if (r.status === "queued") {
      items.push({ key: `queue:${r.id}`, kind: "queued", run: r });
    }
  }

  return items;
}

export interface OfficeHeadlineCounts {
  running: number;
  queued: number;
  attention: number;
  openQuestions: number;
  activeThreads: number;
}

export function computeOfficeHeadline(input: {
  threads: ThreadView[];
  runs: AgentRunView[];
  employees?: OfficeEmployeeView[];
  questions: QuestionView[];
  now: number;
}): OfficeHeadlineCounts {
  const openRuns = input.runs.filter(runActive);
  const running = openRuns.filter((r) => r.status !== "queued").length;
  const queued = openRuns.filter((r) => r.status === "queued").length;
  const attention = buildAttentionItems({ ...input, focusThread: null }).length;
  const openQuestions = input.questions.filter((q) => q.status === "open").length;
  const activeThreads = activeOfficeThreadNos({
    threads: input.threads,
    runs: input.runs,
    employees: input.employees ?? [],
    questions: input.questions,
  }).length;
  return { running, queued, attention, openQuestions, activeThreads };
}

export interface LeadBriefInfo {
  id: string;
  name: string;
  nodeName: string;
  doing: string;
  state: string;
}

export function resolveThreadLead(thread: ThreadView, employees: OfficeEmployeeView[]): LeadBriefInfo {
  const emp = findLeadEmployee(thread.no, thread, employees);
  const doing = emp ? memberDoing(emp) : thread.lead_last?.text ? $t("等待下一步") : $t("推进中");
  return {
    id: emp?.id ?? `lead-${thread.no}`,
    name: emp?.name ?? "lead",
    nodeName: emp?.node?.name ?? "",
    doing,
    state: emp?.status?.state ?? "idle",
  };
}

function activeRunPriority(r: AgentRunView, questions: QuestionView[], now: number): number {
  if (questionForRun(questions, r.thread_no, r.handle)) return 0;
  if (isTimeoutWarn(r, now)) return 1;
  if (r.status === "interrupted") return 2;
  if (r.status === "queued") return 4;
  return 3;
}

/**
 * Filters and sorts active/queued runs into a flat list:
 * 1. Needs attention first (open question/approval -> timeout warning -> interrupted)
 * 2. Running / starting
 * 3. Queued
 * Within each status tier, ordered by start/creation timestamp (newest first).
 */
export function listActiveOfficeRuns(input: {
  runs: AgentRunView[];
  questions: QuestionView[];
  now: number;
  focusThread?: number | null;
  query?: string;
  roleTitles?: Map<string, string>;
  threadTitles?: Map<number, string>;
}): AgentRunView[] {
  const { runs, questions, now, focusThread = null, query = "", roleTitles, threadTitles } = input;
  return runs
    .filter((r) => runActive(r) && matchesRunFilter(r, { focusThread, query, roleTitles, threadTitles }))
    .sort((a, b) => {
      const pa = activeRunPriority(a, questions, now);
      const pb = activeRunPriority(b, questions, now);
      if (pa !== pb) return pa - pb;
      const ta = Date.parse(a.started_at || a.created_at) || 0;
      const tb = Date.parse(b.started_at || b.created_at) || 0;
      if (tb !== ta) return tb - ta;
      return (b.thread_no ?? 0) - (a.thread_no ?? 0) || handleNo(a.handle) - handleNo(b.handle);
    });
}

/** Filters recent finished runs (last 24h from OfficeSnapshot.runs), newest finished first. */
export function filterRecentDoneRuns(
  runs: AgentRunView[],
  filter: DoneRunFilter,
  opts: { focusThread?: number | null; query?: string; roleTitles?: Map<string, string>; threadTitles?: Map<number, string> } = {},
): AgentRunView[] {
  return runs
    .filter((r) => {
      if (runActive(r)) return false;
      if (!matchesRunFilter(r, opts)) return false;
      if (filter === "bad") return r.status === "failed" || r.status === "timed_out";
      if (filter === "merged") return r.merged;
      return true;
    })
    .sort((a, b) => {
      const ta = Date.parse(a.finished_at || a.created_at) || 0;
      const tb = Date.parse(b.finished_at || b.created_at) || 0;
      return tb - ta || handleNo(b.handle) - handleNo(a.handle);
    });
}

// ---- Unified Data-Driven Pixel Office Seating ----

export interface PixelSeat {
  key: string;
  kind: "lead" | "run";
  threadNo: number;
  threadId: string;
  handle?: string;
  run?: AgentRunView;
  nametag: string;
  bubble: string;
  bubbleTone: "default" | "info" | "warn";
  subtext: string;
  pose: "typing" | "sit" | "stand";
  working: boolean;
  queued: boolean;
  warn: boolean;
  pixels: Pixel[];
  artW: number;
  artH: number;
}

export interface NodeRackRow {
  id: string;
  name: string;
  online: boolean;
  active: number;
  slots: number;
  leds: ("on" | "warn" | "off" | "offline")[];
}

function spritePixels(
  layout: OfficeLayout,
  subject: { id: string; name: string; tier: string; role: string; look?: RoleView["look"] | null; instance?: number },
  pose: "typing" | "sit" | "stand",
  raised: boolean,
): { pixels: Pixel[]; artW: number; artH: number } {
  const resolved = resolveLook(layout, subject);
  const frame = pose === "typing" ? "typeA" : pose === "sit" ? "sit" : "stand";
  const pixels = composeFrame(layout, resolved, frame, { overlay: raised ? "raiseHand" : undefined });
  const artW = Math.max(11, ...pixels.map((p) => p.x + 1));
  const artH = Math.max(14, ...pixels.map((p) => p.y + 1));
  return { pixels, artW, artH };
}

function shortBubble(text: string, max = 10): string {
  const clean = text.trim().replace(/\s+/g, " ");
  return clean.length > max ? `${clean.slice(0, max - 1)}…` : clean;
}

/** Builds read-only node slot LED rows for the pixel workspace rack and summary tab. */
export function buildNodeRacks(nodes: NodeBrief[], maxLeds = 8): NodeRackRow[] {
  return nodes.map((n) => {
    const cap = Math.max(1, Math.min(maxLeds, n.slots || Math.max(1, n.active_sessions)));
    const leds: NodeRackRow["leds"] = [];
    for (let i = 0; i < cap; i++) {
      if (!n.online) {
        leds.push("offline");
      } else if (i < n.active_sessions) {
        leds.push(n.slots > 0 && n.active_sessions >= n.slots ? "warn" : "on");
      } else {
        leds.push("off");
      }
    }
    return { id: n.id, name: n.name, online: n.online, active: n.active_sessions, slots: n.slots, leds };
  });
}

/**
 * Generates a single unified office grid for all active leads and active/queued sub-agent runs:
 * - Idle/offline leads and finished runs are never drawn.
 * - People from the same thread sit next to each other (active lead `#N · 组长`, then runs `#N · 岗位 · aN`),
 *   with no room dividers or doorplates.
 */
export function buildPixelOffice(input: {
  threads: ThreadView[];
  runs: AgentRunView[];
  employees: OfficeEmployeeView[];
  roles?: RoleView[];
  questions: QuestionView[];
  now: number;
  layout?: OfficeLayout;
}): {
  seats: PixelSeat[];
  activeThreadNos: number[];
  coordinator: { name: string; statusText: string; pixels: Pixel[]; artW: number; artH: number };
} {
  const { threads, runs, employees, roles = [], questions, now, layout = DEFAULT_LOOKS_LAYOUT } = input;
  const roleLooks = new Map(roles.map((r) => [r.role, r.look]));
  const roleTitles = roleTitleMap(roles);
  const leadRoleTitle = roleTitles.get("lead") || $t("组长");
  const threadByNo = new Map(threads.map((t) => [t.no, t]));

  const openRuns = runs.filter(runActive);
  const byThread = new Map<number, AgentRunView[]>();
  for (const r of openRuns) {
    const no = r.thread_no ?? 0;
    if (no > 0) byThread.set(no, [...(byThread.get(no) ?? []), r]);
  }

  const activeThreadNos = activeOfficeThreadNos({ threads, runs, employees, questions });
  const seats: PixelSeat[] = [];

  for (const no of activeThreadNos) {
    const t = threadByNo.get(no);
    const tRuns = sortRuns(byThread.get(no) ?? []);
    const threadId = t?.id ?? tRuns[0]?.thread_id ?? "";

    if (isLeadActive({ threadNo: no, thread: t, employees, questions, runs })) {
      const leadEmp = findLeadEmployee(no, t, employees);
      const leadQ = leadOpenQuestion(no, questions, runs);
      const leadState = leadEmp?.status?.state ?? "";
      const leadQueued = leadState === "queued";
      const leadBusy = ["typing", "reading", "running", "thinking"].includes(leadState);
      const leadWarn = Boolean(leadQ) || leadState === "raising_hand" || leadState === "broken";
      const leadBubble = leadQ
        ? leadQ.kind === "approval"
          ? $t("等你审批")
          : $t("等你决定")
        : leadEmp?.status?.bubble
          ? shortBubble(statusBubble(leadEmp.status.bubble))
          : leadQueued
            ? $t("排队中")
            : tRuns.length > 0
              ? $t("协调子代理")
              : leadEmp
                ? shortBubble(memberDoing(leadEmp))
                : $t("推进中");
      const leadPose: PixelSeat["pose"] = leadQueued ? "stand" : leadBusy ? "typing" : "sit";
      const leadArt = spritePixels(
        layout,
        {
          id: leadEmp?.id ?? `lead-${no}`,
          name: leadEmp?.name ?? "lead",
          tier: "lead",
          role: "lead",
          look: leadEmp?.look ?? roleLooks.get("lead"),
          instance: 1,
        },
        leadPose,
        Boolean(leadQ) || leadState === "raising_hand",
      );

      seats.push({
        key: `lead:${no}`,
        kind: "lead",
        threadNo: no,
        threadId,
        nametag: `#${no} · ${leadRoleTitle}`,
        bubble: leadBubble,
        bubbleTone: leadWarn ? "warn" : leadBusy ? "info" : "default",
        subtext: leadEmp?.node?.name ?? "",
        pose: leadPose,
        working: leadBusy,
        queued: leadQueued,
        warn: leadWarn,
        ...leadArt,
      });
    }

    for (const r of tRuns) {
      const openQ = questionForRun(questions, no, r.handle);
      const timeoutWarn = isTimeoutWarn(r, now);
      const queued = r.status === "queued";
      const working = r.status === "running" || r.status === "starting";
      const warn = Boolean(openQ) || timeoutWarn || r.status === "interrupted";
      const bubble = openQ
        ? openQ.kind === "approval"
          ? $t("等你审批")
          : $t("等你回复")
        : timeoutWarn
          ? $t("超时预警")
          : r.status === "interrupted"
            ? $t("恢复中")
            : queued
              ? $t("排队中")
              : r.progress
                ? shortBubble(r.progress, 9)
                : $t("运行中");
      const pose: PixelSeat["pose"] = queued ? "stand" : working ? "typing" : "sit";
      const art = spritePixels(
        layout,
        {
          id: r.id,
          name: r.handle,
          tier: "member",
          role: r.def_name,
          look: roleLooks.get(r.def_name),
          instance: handleNo(r.handle),
        },
        pose,
        Boolean(openQ),
      );
      const roleLabel = roleTitles.get(r.def_name) || r.def_name;

      seats.push({
        key: r.id,
        kind: "run",
        threadNo: no,
        threadId: r.thread_id ?? threadId,
        handle: r.handle,
        run: r,
        nametag: `#${no} · ${roleLabel} · ${r.handle}`,
        bubble,
        bubbleTone: warn ? "warn" : working ? "info" : "default",
        subtext: runTimeLabel(r, now) || r.node_name || "",
        pose,
        working,
        queued,
        warn,
        ...art,
      });
    }
  }

  const coordEmp = employees.find((e) => e.tier === "coordinator");
  const coordBusy = Boolean(coordEmp?.status && ["typing", "reading", "running", "thinking"].includes(coordEmp.status.state));
  const coordArt = spritePixels(
    layout,
    {
      id: coordEmp?.id ?? "coordinator",
      name: coordEmp?.name ?? "coordinator",
      tier: "coordinator",
      role: "coordinator",
      look: coordEmp?.look ?? roleLooks.get("coordinator"),
      instance: 1,
    },
    coordBusy ? "typing" : "stand",
    false,
  );
  const coordStatus = coordEmp?.status?.bubble
    ? statusBubble(coordEmp.status.bubble)
    : activeThreadNos.length > 0
      ? $t("{n} 个活跃讨论串推进中", { n: activeThreadNos.length })
      : $t("待命中");

  return {
    seats,
    activeThreadNos,
    coordinator: {
      name: coordEmp?.name ?? "coordinator",
      statusText: coordStatus,
      ...coordArt,
    },
  };
}
