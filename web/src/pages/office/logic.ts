// Pure logic for the redesigned Office (/projects/:pid/office):
// live counts, attention queue merging, active thread grouping, 24h done filtering,
// and data-driven lightweight pixel workspace seating.
import { $t } from "@/i18n";
import type {
  AgentRunView,
  CheckView,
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
export type ActiveLayoutMode = "grouped" | "flat";
export type DoneRunFilter = "all" | "bad" | "merged";

/** Pixel stage collapses into a one-line status bar by default on narrow screens (<700px). */
export const PIXEL_STAGE_BREAKPOINT = 700;
export const defaultPixelExpanded = (viewportWidth: number): boolean => viewportWidth >= PIXEL_STAGE_BREAKPOINT;

const ACTIVE_THREAD_STATUSES = new Set(["running", "waiting"]);
const LIVE_SCOPE_STATUSES = new Set(["queued", "running", "waiting", "review", "paused"]);

export const isActiveWorkspaceThread = (t: Pick<ThreadView, "status">): boolean => ACTIVE_THREAD_STATUSES.has(t.status);
export const isScopeThread = (t: Pick<ThreadView, "status">): boolean => LIVE_SCOPE_STATUSES.has(t.status);

/** Maps role slug -> human title from the user's role templates. */
export function roleTitleMap(roles: Pick<RoleView, "tier" | "role" | "title">[] = []): Map<string, string> {
  const out = new Map<string, string>();
  for (const r of roles) out.set(r.role, roleName(r));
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

/** Case-insensitive search across run handle, title, role, node, progress and branch. */
export function matchesRunFilter(
  r: AgentRunView,
  opts: { focusThread?: number | null; query?: string; roleTitles?: Map<string, string> },
): boolean {
  if (opts.focusThread != null && r.thread_no !== opts.focusThread) return false;
  const q = (opts.query ?? "").trim().toLowerCase();
  if (!q) return true;
  const roleLabel = opts.roleTitles?.get(r.def_name) ?? "";
  return [r.handle, r.title, r.def_name, roleLabel, r.node_name, r.progress, r.branch, r.thread_title ?? ""]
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
  questions: QuestionView[];
  now: number;
}): OfficeHeadlineCounts {
  const openRuns = input.runs.filter(runActive);
  const running = openRuns.filter((r) => r.status !== "queued").length;
  const queued = openRuns.filter((r) => r.status === "queued").length;
  const attention = buildAttentionItems({ ...input, focusThread: null }).length;
  const openQuestions = input.questions.filter((q) => q.status === "open").length;
  const activeThreads = input.threads.filter(isActiveWorkspaceThread).length;
  return { running, queued, attention, openQuestions, activeThreads };
}

export type CiSummaryTone = "ok" | "running" | "bad" | "none";

export function summarizeThreadCi(checks: CheckView[] | null | undefined): { tone: CiSummaryTone; label: string } {
  if (!checks?.length) return { tone: "none", label: "" };
  const bad = checks.some((c) => c.status === "completed" && c.conclusion && !["success", "neutral", "skipped"].includes(c.conclusion));
  if (bad) return { tone: "bad", label: $t("CI 失败") };
  const pending = checks.some((c) => c.status !== "completed");
  if (pending) return { tone: "running", label: $t("CI 运行中") };
  return { tone: "ok", label: $t("CI 通过") };
}

export interface LeadBriefInfo {
  id: string;
  name: string;
  nodeName: string;
  doing: string;
  state: string;
}

export function resolveThreadLead(thread: ThreadView, employees: OfficeEmployeeView[]): LeadBriefInfo {
  const emp =
    employees.find((e) => e.tier === "lead" && e.thread_no === thread.no) ??
    thread.members?.find((m) => m.tier === "lead");
  const doing = emp ? memberDoing(emp) : thread.lead_last?.text ? $t("等待下一步") : $t("推进中");
  return {
    id: emp?.id ?? `lead-${thread.no}`,
    name: emp?.name ?? "lead",
    nodeName: emp?.node?.name ?? "",
    doing,
    state: emp?.status?.state ?? "idle",
  };
}

export interface ThreadRunGroup {
  threadId: string;
  threadNo: number;
  title: string;
  branch: string;
  prNumber: number | null;
  status: ThreadView["status"];
  lead: LeadBriefInfo;
  ci: { tone: CiSummaryTone; label: string };
  runs: AgentRunView[];
}

/**
 * Groups active/queued runs by thread, ordered by highest thread number first,
 * and includes active threads without current sub-agents when no text search is active.
 */
export function groupActiveRunsByThread(input: {
  threads: ThreadView[];
  runs: AgentRunView[];
  employees: OfficeEmployeeView[];
  ci: Record<string, CheckView[] | null>;
  focusThread: number | null;
  query: string;
  roleTitles?: Map<string, string>;
}): ThreadRunGroup[] {
  const { threads, runs, employees, ci, focusThread, query, roleTitles } = input;
  const activeRuns = runs.filter((r) => runActive(r) && matchesRunFilter(r, { focusThread, query, roleTitles }));
  const byNo = new Map<number, AgentRunView[]>();
  for (const r of activeRuns) {
    const no = r.thread_no ?? 0;
    const list = byNo.get(no) ?? [];
    list.push(r);
    byNo.set(no, list);
  }

  const candidateNos = new Set<number>(byNo.keys());
  if (!query.trim()) {
    for (const t of threads) {
      if (isActiveWorkspaceThread(t) && (focusThread === null || t.no === focusThread)) {
        candidateNos.add(t.no);
      }
    }
  }

  const sortedNos = [...candidateNos].filter((n) => n > 0).sort((a, b) => b - a);
  return sortedNos.map((no) => {
    const t = threads.find((x) => x.no === no);
    const list = sortRuns(byNo.get(no) ?? []);
    const fallbackTitle = list[0]?.thread_title || `#${no}`;
    const fallbackTid = list[0]?.thread_id || "";
    return {
      threadId: t?.id ?? fallbackTid,
      threadNo: no,
      title: t?.title ?? fallbackTitle,
      branch: t?.branch ?? "",
      prNumber: t?.pr_number ?? null,
      status: t?.status ?? "running",
      lead: t
        ? resolveThreadLead(t, employees)
        : { id: `lead-${no}`, name: "lead", nodeName: "", doing: $t("协调子代理"), state: "idle" },
      ci: summarizeThreadCi(ci[String(no)]),
      runs: list,
    };
  });
}

/** Filters recent finished runs (last 24h from OfficeSnapshot.runs), newest finished first. */
export function filterRecentDoneRuns(
  runs: AgentRunView[],
  filter: DoneRunFilter,
  opts: { focusThread?: number | null; query?: string; roleTitles?: Map<string, string> } = {},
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

// ---- Lightweight Data-Driven Pixel Workspace Seating ----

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

export interface PixelRoom {
  threadNo: number;
  threadId: string;
  title: string;
  activeRunCount: number;
  seats: PixelSeat[];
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
 * Generates non-overlapping grid workspaces for active threads:
 * - Only active threads (`running` / `waiting` or with open runs) get a room; no empty desks or idle benches.
 * - Seat 0 is the thread lead; Seats 1..N are active/queued runs in handle order (`def_name · aN`).
 */
export function buildPixelWorkspaces(input: {
  threads: ThreadView[];
  runs: AgentRunView[];
  employees: OfficeEmployeeView[];
  roles?: RoleView[];
  questions: QuestionView[];
  now: number;
  layout?: OfficeLayout;
}): {
  rooms: PixelRoom[];
  coordinator: { name: string; statusText: string; pixels: Pixel[]; artW: number; artH: number };
  racks?: NodeRackRow[];
} {
  const { threads, runs, employees, roles = [], questions, now, layout = DEFAULT_LOOKS_LAYOUT } = input;
  const roleLooks = new Map(roles.map((r) => [r.role, r.look]));

  const openRuns = runs.filter(runActive);
  const byThread = new Map<number, AgentRunView[]>();
  for (const r of openRuns) {
    const no = r.thread_no ?? 0;
    if (!no) continue;
    byThread.set(no, [...(byThread.get(no) ?? []), r]);
  }

  const roomNos = new Set<number>(byThread.keys());
  for (const t of threads) {
    if (isActiveWorkspaceThread(t)) roomNos.add(t.no);
  }

  const rooms: PixelRoom[] = [...roomNos]
    .filter((no) => no > 0)
    .sort((a, b) => b - a)
    .map((no) => {
      const t = threads.find((x) => x.no === no);
      const tRuns = sortRuns(byThread.get(no) ?? []);
      const threadId = t?.id ?? tRuns[0]?.thread_id ?? "";
      const title = t?.title ?? tRuns[0]?.thread_title ?? `#${no}`;
      const leadEmp = employees.find((e) => e.tier === "lead" && e.thread_no === no) ?? t?.members?.find((m) => m.tier === "lead");
      const leadQ = questions.find((q) => q.status === "open" && q.thread_no === no && q.asker !== "" && !tRuns.some((r) => r.handle === q.asker));
      const leadBubble = leadQ
        ? $t("✋ 等你决定")
        : leadEmp?.status?.bubble
          ? shortBubble(statusBubble(leadEmp.status.bubble))
          : tRuns.length > 0
            ? $t("协调子代理")
            : $t("推进中");
      const leadBusy = Boolean(leadEmp?.status && ["typing", "reading", "running", "thinking"].includes(leadEmp.status.state));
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
        leadBusy ? "typing" : "sit",
        Boolean(leadQ),
      );

      const leadSeat: PixelSeat = {
        key: `lead:${no}`,
        kind: "lead",
        threadNo: no,
        threadId,
        nametag: $t("组长 · lead"),
        bubble: leadBubble,
        bubbleTone: leadQ ? "warn" : leadBusy ? "info" : "default",
        subtext: leadEmp?.node?.name ?? "",
        pose: leadBusy ? "typing" : "sit",
        working: leadBusy,
        queued: false,
        warn: Boolean(leadQ),
        ...leadArt,
      };

      const runSeats: PixelSeat[] = tRuns.map((r) => {
        const openQ = questionForRun(questions, no, r.handle);
        const timeoutWarn = isTimeoutWarn(r, now);
        const queued = r.status === "queued";
        const working = r.status === "running" || r.status === "starting";
        const warn = Boolean(openQ) || timeoutWarn || r.status === "interrupted";
        const bubble = openQ
          ? openQ.kind === "approval"
            ? $t("✋ 等你审批")
            : $t("✋ 等你回复")
          : timeoutWarn
            ? $t("⏰ 超时预警")
            : r.status === "interrupted"
              ? $t("🔄 恢复中")
              : queued
                ? $t("⏳ 排队中")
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

        return {
          key: r.id,
          kind: "run",
          threadNo: no,
          threadId: r.thread_id ?? threadId,
          handle: r.handle,
          run: r,
          nametag: `${r.def_name} · ${r.handle}`,
          bubble,
          bubbleTone: warn ? "warn" : working ? "info" : "default",
          subtext: runTimeLabel(r, now) || r.node_name || "",
          pose,
          working,
          queued,
          warn,
          ...art,
        };
      });

      return {
        threadNo: no,
        threadId,
        title,
        activeRunCount: tRuns.length,
        seats: [leadSeat, ...runSeats],
      };
    });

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
    : rooms.length > 0
      ? $t("{n} 个活跃讨论串推进中", { n: rooms.length })
      : $t("待命中");

  return {
    rooms,
    coordinator: {
      name: coordEmp?.name ?? "coordinator",
      statusText: coordStatus,
      ...coordArt,
    },
  };
}
