// Who sits where in the big office (office/floorplan.ts): one lead desk per active thread, the
// coordinator in its own room, every running or queued sub-agent at an open desk (seats stay put:
// thread then handle order), the last finished runs in the lounge, and one rack per server. Pure:
// OfficeFloor.vue paints it and lays the DOM bubbles / nametags / click targets on top.
import { $t } from "@/i18n";
import type { AgentRunView, NodeBrief, OfficeEmployeeView, QuestionView, RoleView, ThreadView } from "@/api/views";
import { formatDurationSeconds, handleNo, isTimeoutWarn, runActive, runTimeLabel } from "@/components/app/agents/agents";
import { statusBubble } from "@/lib/bubble";
import { coordinatorTitle } from "@/lib/people";
import { memberDoing } from "@/lib/present";
import { DEFAULT_LOOKS_LAYOUT, resolveLook, type ResolvedLook } from "@/office";
import { planFloor, RACK_SLOTS, type Desk, type FloorPlan, type LedColor, type ScreenState, type Spot } from "@/office/floorplan";
import type { PaintPerson, PaintScene, PersonAnim } from "@/office/paint";
import {
  activeOfficeThreadNos,
  buildNodeRacks,
  findLeadEmployee,
  leadOpenQuestion,
  questionForRun,
  roleTitleMap,
  type AttentionItem,
} from "./logic";

export type FloorTone = "default" | "info" | "warn" | "error";

/** What a click on the floor (or a chip, or the attention strip) opens in the detail pane. */
export type OfficeSelection =
  | { kind: "run"; tid: string; handle: string; title?: string; threadNo: number | null }
  | { kind: "lead"; threadNo: number }
  | { kind: "coordinator" };

export interface FloorPerson {
  key: string;
  kind: "lead" | "run" | "coordinator" | "done";
  threadNo: number | null;
  run?: AgentRunView;
  /** Under the desk: `#N 标题` for a lead, `a1 · dev #140` for a run, the badge for a finished one. */
  nametag: string;
  subtext: string;
  bubble: string;
  tone: FloorTone;
  screen: ScreenState;
  anim: PersonAnim;
  raised: boolean;
  nodeId: string | null;
  look: ResolvedLook;
  /** Desk anchor (desk people) or the sprite's top-left (lounge). */
  desk?: Desk;
  spot?: Spot;
  dim: boolean;
  selection: OfficeSelection;
}

export interface FloorRack {
  id: string;
  name: string;
  online: boolean;
  active: number;
  slots: number;
  /** Leads and runs of this project on the server. */
  members: number;
  x: number;
  y: number;
  k: number;
  dim: boolean;
}

export interface OfficeFloorModel {
  plan: FloorPlan;
  coordinator: FloorPerson | null;
  leads: FloorPerson[];
  runs: FloorPerson[];
  done: FloorPerson[];
  /** Finished runs that did not fit the lounge (listed in the 最近完成 bar). */
  doneMore: number;
  racks: FloorRack[];
  scene: PaintScene;
}

const STATE_SCREEN: Record<string, ScreenState> = {
  typing: "typing",
  reading: "reading",
  running: "running",
  thinking: "thinking",
  waiting: "waiting",
  raising_hand: "waiting",
  queued: "waiting",
  broken: "broken",
};

const SCREEN_ANIM: Record<ScreenState, PersonAnim> = {
  off: "sit",
  typing: "typing",
  reading: "typing",
  running: "typing",
  thinking: "thinking",
  waiting: "sit",
  broken: "sit",
};

const SCREEN_TONE: Record<ScreenState, FloorTone> = {
  off: "default",
  typing: "info",
  reading: "info",
  running: "info",
  thinking: "info",
  waiting: "warn",
  broken: "error",
};

const BAD_END = new Set(["failed", "timed_out", "cancelled"]);

const one = (text: string) => text.trim().replace(/\s+/g, " ");

function lookOf(subject: { id: string; name: string; tier: string; role: string; look?: RoleView["look"] | null; instance?: number }): ResolvedLook {
  return resolveLook(DEFAULT_LOOKS_LAYOUT, subject);
}

/** Elapsed since an ISO time ('' when unknown). */
function since(iso: string | null | undefined, now: number): string {
  const t = iso ? Date.parse(iso) : NaN;
  return Number.isFinite(t) && now > t ? formatDurationSeconds((now - t) / 1000) : "";
}

function employeeScreen(e: OfficeEmployeeView | undefined): ScreenState {
  return STATE_SCREEN[e?.status?.state ?? ""] ?? "off";
}

function runScreen(r: AgentRunView, q: QuestionView | undefined, now: number): ScreenState {
  if (q || r.status === "queued") return "waiting";
  if (isTimeoutWarn(r, now) || r.status === "interrupted") return "broken";
  if (r.status === "starting") return "thinking";
  return "typing";
}

function runBubble(r: AgentRunView, q: QuestionView | undefined, now: number): string {
  if (q) return q.kind === "approval" ? $t("等你审批") : $t("等你回复");
  if (isTimeoutWarn(r, now)) return $t("超时预警");
  if (r.status === "interrupted") return $t("恢复中");
  if (r.status === "queued") return r.queue_reason ? one(r.queue_reason) : $t("排队中");
  if (r.status === "starting") return $t("启动中");
  return r.progress ? one(r.progress) : $t("运行中");
}

function leadBubble(e: OfficeEmployeeView | undefined, q: QuestionView | undefined, openRuns: number): string {
  if (q) return q.kind === "approval" ? $t("等你审批") : $t("等你决定");
  if (e?.status?.bubble) return one(statusBubble(e.status.bubble));
  if (e?.status?.state === "queued") return $t("排队中");
  if (openRuns > 0) return $t("协调子代理");
  return e ? one(memberDoing(e)) : $t("推进中");
}

function rackSlots(n: NodeBrief): PaintScene["racks"][number]["slots"] {
  return Array.from({ length: RACK_SLOTS }, (_, i): { led: LedColor; led2: LedColor; blink: boolean } => {
    if (!n.online) return { led: i === 0 ? "error" : "off", led2: "off", blink: false };
    if (i < n.active_sessions) return { led: "on", led2: "on", blink: true };
    if (i < n.active_sessions + n.parked_sessions) return { led: "parked", led2: "off", blink: false };
    if (i < n.active_sessions + n.parked_sessions + n.queued) return { led: "queued", led2: "queued", blink: true };
    return { led: "off", led2: "off", blink: false };
  });
}

/** Seats everybody (see the file comment); nodeFilter dims whoever is not on that server. */
export function buildOfficeFloor(input: {
  threads: ThreadView[];
  runs: AgentRunView[];
  employees: OfficeEmployeeView[];
  roles?: Pick<RoleView, "tier" | "role" | "title" | "look">[];
  questions: QuestionView[];
  nodes: NodeBrief[];
  now: number;
  nodeFilter?: string | null;
  /** The floor container's size (0 / absent: DEFAULT_VIEWPORT). */
  viewport?: { width: number; height: number };
}): OfficeFloorModel {
  const { threads, runs, employees, roles = [], questions, nodes, now, nodeFilter = null, viewport } = input;
  const roleLooks = new Map(roles.map((r) => [r.role, r.look]));
  const roleTitles = roleTitleMap(roles);
  const threadByNo = new Map(threads.map((t) => [t.no, t]));
  const dimmed = (nodeId: string | null) => nodeFilter !== null && nodeId !== nodeFilter;

  const open = runs
    .filter((r) => runActive(r) && (r.thread_no ?? 0) > 0)
    .sort((a, b) => (b.thread_no ?? 0) - (a.thread_no ?? 0) || handleNo(a.handle) - handleNo(b.handle));
  const finished = runs
    .filter((r) => !runActive(r))
    .sort((a, b) => (Date.parse(b.finished_at || b.created_at) || 0) - (Date.parse(a.finished_at || a.created_at) || 0));
  const threadNos = activeOfficeThreadNos({ threads, runs, employees, questions });
  const plan = planFloor({ leads: threadNos.length, runs: open.length, racks: nodes.length, width: viewport?.width, height: viewport?.height });
  const scene: PaintScene = { desks: {}, lounge: [], racks: [] };
  const paint = (p: FloorPerson): PaintPerson => ({ look: p.look, anim: p.anim, raised: p.raised, dim: p.dim });
  const seat = (p: FloorPerson) => {
    if (p.desk) scene.desks[p.desk.key] = { screen: p.screen, person: paint(p) };
    return p;
  };

  const leads = threadNos.map((no, i) => {
    const t = threadByNo.get(no);
    const emp = findLeadEmployee(no, t, employees) as OfficeEmployeeView | undefined;
    const q = leadOpenQuestion(no, questions, runs);
    const screen = q ? "waiting" : employeeScreen(emp);
    const nodeId = emp?.node?.id ?? null;
    const timer = since(emp?.status?.since || t?.started_at, now);
    return seat({
      key: `lead:${no}`,
      kind: "lead",
      threadNo: no,
      nametag: `#${no} ${t?.title ?? ""}`.trim(),
      subtext: [emp?.node?.name, timer].filter(Boolean).join(" · "),
      bubble: leadBubble(emp, q, open.filter((r) => r.thread_no === no).length),
      tone: SCREEN_TONE[screen],
      screen,
      anim: SCREEN_ANIM[screen],
      raised: Boolean(q) || emp?.status?.state === "raising_hand",
      nodeId,
      look: lookOf({ id: emp?.id ?? `lead-${no}`, name: emp?.name ?? "lead", tier: "lead", role: "lead", look: emp?.look ?? roleLooks.get("lead"), instance: 1 }),
      desk: plan.leadDesks[i],
      dim: dimmed(nodeId),
      selection: { kind: "lead", threadNo: no },
    });
  });

  const runPeople = open.map((r, i) => {
    const no = r.thread_no ?? 0;
    const q = questionForRun(questions, no, r.handle);
    const screen = runScreen(r, q, now);
    const nodeId = r.node_id || null;
    return seat({
      key: r.id,
      kind: "run",
      threadNo: no,
      run: r,
      nametag: `${r.handle} · ${roleTitles.get(r.def_name) || r.def_name} #${no}`,
      subtext: runTimeLabel(r, now) || r.node_name || "",
      bubble: runBubble(r, q, now),
      tone: SCREEN_TONE[screen],
      screen,
      anim: r.status === "queued" ? "sit" : SCREEN_ANIM[screen],
      raised: Boolean(q),
      nodeId,
      look: lookOf({ id: r.id, name: r.handle, tier: "member", role: r.def_name, look: roleLooks.get(r.def_name), instance: handleNo(r.handle) }),
      desk: plan.runDesks[i],
      dim: dimmed(nodeId),
      selection: { kind: "run", tid: r.thread_id || threadByNo.get(no)?.id || "", handle: r.handle, title: r.title, threadNo: no },
    });
  });

  const coordEmp = employees.find((e) => e.tier === "coordinator");
  const coordScreen = employeeScreen(coordEmp);
  const coordNode = coordEmp?.node?.id ?? null;
  const coordinator = coordEmp
    ? seat({
        key: "coordinator",
        kind: "coordinator",
        threadNo: null,
        nametag: coordinatorTitle(coordEmp.name),
        subtext: coordEmp.node?.name ?? "",
        bubble: coordEmp.status?.bubble
          ? one(statusBubble(coordEmp.status.bubble))
          : threadNos.length
            ? $t("{n} 个活跃任务推进中", { n: threadNos.length })
            : $t("待命中"),
        tone: SCREEN_TONE[coordScreen],
        screen: coordScreen,
        anim: SCREEN_ANIM[coordScreen],
        raised: coordEmp.status?.state === "raising_hand",
        nodeId: coordNode,
        look: lookOf({ id: coordEmp.id, name: coordEmp.name, tier: "coordinator", role: "coordinator", look: coordEmp.look ?? roleLooks.get("coordinator"), instance: 1 }),
        desk: plan.coordDesk,
        dim: dimmed(coordNode),
        selection: { kind: "coordinator" },
      })
    : null;

  const done = finished.slice(0, plan.loungeSpots.length).map((r, i): FloorPerson => {
    const no = r.thread_no ?? 0;
    const bad = BAD_END.has(r.status);
    const nodeId = r.node_id || null;
    return {
      key: r.id,
      kind: "done",
      threadNo: no,
      run: r,
      nametag: `${bad ? "✕" : "✓"} #${no}·${r.handle}`,
      subtext: "",
      bubble: "",
      tone: bad ? "error" : "default",
      screen: "off",
      anim: "stand",
      raised: false,
      nodeId,
      look: lookOf({ id: r.id, name: r.handle, tier: "member", role: r.def_name, look: roleLooks.get(r.def_name), instance: handleNo(r.handle) }),
      spot: plan.loungeSpots[i],
      dim: dimmed(nodeId),
      selection: { kind: "run", tid: r.thread_id || threadByNo.get(no)?.id || "", handle: r.handle, title: r.title, threadNo: no },
    };
  });
  scene.lounge = done.map(paint);

  const people = [...leads, ...runPeople, ...(coordinator ? [coordinator] : [])];
  const racks = buildNodeRacks(nodes).map((row, i): FloorRack => {
    const at = plan.rackSpots[i];
    scene.racks.push({ slots: rackSlots(nodes[i]), dim: nodeFilter !== null && row.id !== nodeFilter });
    return {
      id: row.id,
      name: row.name,
      online: row.online,
      active: row.active,
      slots: row.slots,
      members: people.filter((p) => p.nodeId === row.id).length,
      x: at.x,
      y: at.y,
      k: at.k,
      dim: nodeFilter !== null && row.id !== nodeFilter,
    };
  });

  return { plan, coordinator, leads, runs: runPeople, done, doneMore: Math.max(0, finished.length - done.length), racks, scene };
}

/** Same person? (selection equality for highlighting and prev/next). */
export function sameSelection(a: OfficeSelection | null, b: OfficeSelection | null): boolean {
  if (!a || !b || a.kind !== b.kind) return false;
  if (a.kind === "run" && b.kind === "run") return a.handle === b.handle && a.threadNo === b.threadNo;
  if (a.kind === "lead" && b.kind === "lead") return a.threadNo === b.threadNo;
  return true;
}

export function runSelection(r: AgentRunView, threads: Pick<ThreadView, "no" | "id">[]): OfficeSelection {
  return { kind: "run", tid: r.thread_id || threads.find((t) => t.no === r.thread_no)?.id || "", handle: r.handle, title: r.title, threadNo: r.thread_no ?? null };
}

/** The neighbour of a run selection in the list (dir -1 = ↑, 1 = ↓); null at either end or for a lead. */
export function stepSelection(list: AgentRunView[], cur: OfficeSelection | null, dir: -1 | 1, threads: Pick<ThreadView, "no" | "id">[]): OfficeSelection | null {
  if (cur?.kind !== "run") return null;
  const i = list.findIndex((r) => r.handle === cur.handle && (r.thread_no ?? null) === cur.threadNo);
  const next = i < 0 ? undefined : list[i + dir];
  return next ? runSelection(next, threads) : null;
}

/**
 * What the desktop pane shows on arrival: the first sub-agent waiting on the user, else the first
 * running one; null when nobody runs (the pane stays closed).
 */
export function defaultSelection(input: { runs: AgentRunView[]; questions: QuestionView[]; threads: Pick<ThreadView, "no" | "id">[] }): OfficeSelection | null {
  const open = input.runs.filter(runActive);
  const asking = open.find((r) => questionForRun(input.questions, r.thread_no, r.handle));
  const pick = asking ?? open.find((r) => r.status === "running") ?? open[0];
  return pick ? runSelection(pick, input.threads) : null;
}

/** Where an 等你处理 item opens: its run, else the asking lead (a thread) or the coordinator. */
export function attentionTarget(item: AttentionItem, threads: Pick<ThreadView, "no" | "id">[]): OfficeSelection {
  if (item.kind === "review") return { kind: "lead", threadNo: item.thread.no };
  if (item.kind !== "question") return runSelection(item.run, threads);
  if (item.run) return runSelection(item.run, threads);
  const no = item.question.thread_no;
  return no ? { kind: "lead", threadNo: no } : { kind: "coordinator" };
}
