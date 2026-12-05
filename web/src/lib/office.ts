// Maps the office snapshot / SSE status frames (api.md §3.11) onto the
// <Office/> renderer's props (web/src/office). Pure, unit-tested.
import { $t } from "@/i18n";
import type { StatusFrame } from "@/api/events";
import type { CheckView, NodeBrief, OfficeRunView, OfficeSnapshot, ReplayEvent, ThreadView } from "@/api/views";
import type { EmployeeStatus, OfficeEmployee, OfficeStatusEvent, OfficeThread, OfficeWidgetData } from "@/office";

export function toOfficeEmployees(s: Pick<OfficeSnapshot, "employees" | "runs">): OfficeEmployee[] {
  const runs = runTags(s.employees, s.runs ?? []);
  return s.employees.map((e) => ({
    id: e.id,
    name: e.name,
    tier: e.tier,
    role: e.role,
    title: e.title,
    thread_no: e.thread_no,
    look: e.look,
    status: (e.status as EmployeeStatus | null) ?? null,
    ...(e.sort === undefined ? {} : { sort: e.sort }),
    ...(e.instance ? { instance: e.instance } : {}),
    ...(e.staff !== undefined ? { staff: e.staff } : {}),
    ...(runs.has(e.id) ? { runs: runs.get(e.id) } : {}),
  }));
}

/**
 * Desk tags of the sub-agent runs (#119), by employee id: a run of an employee at that employee's
 * desk, a run of a role spread over that role's members in turn (by name), so `dev · a17` and
 * `dev · a18` sit at two dev desks. Runs of a role with no member stay off the desks.
 */
export function runTags(employees: Pick<OfficeEmployee, "id" | "name" | "role" | "tier">[], runs: OfficeRunView[]): Map<string, { thread_no: number; label: string }[]> {
  const out = new Map<string, { thread_no: number; label: string }[]>();
  const members = employees.filter((e) => e.tier === "member").sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true }));
  const turn = new Map<string, number>();
  for (const r of runs) {
    const pool = r.def_kind === "employee" ? members.filter((e) => e.name === r.def_name) : members.filter((e) => e.role === r.def_name);
    if (!pool.length) continue;
    const i = turn.get(r.def_name) ?? 0;
    turn.set(r.def_name, i + 1);
    const at = pool[i % pool.length];
    out.set(at.id, [...(out.get(at.id) ?? []), { thread_no: r.thread_no, label: `${r.def_name} · ${r.handle}` }]);
  }
  return out;
}

/**
 * The roster after the live status frames: a frame that names the employee's thread moves it
 * there (a member claiming a task in another thread), so its desk tag and table strip follow.
 */
export function rosterAfter(employees: OfficeEmployee[], frames: StatusFrame[], after: number): OfficeEmployee[] {
  const latest = new Map<string, number | null>();
  for (const f of frames) {
    if (f.seq <= after || typeof f.employee === "string" || f.employee.thread_no === undefined) continue;
    latest.set(f.employee.id, f.employee.thread_no);
  }
  if (!latest.size) return employees;
  return employees.map((e) => (latest.has(e.id) && e.tier === "member" ? { ...e, thread_no: latest.get(e.id)! } : e));
}

/** The office roster: the snapshot's employees after the status frames newer than the snapshot (older ones are in it already). */
export function officeRoster(s: Pick<OfficeSnapshot, "employees" | "last_event_id">, frames: StatusFrame[]): OfficeEmployee[] {
  return rosterAfter(toOfficeEmployees(s), frames, s.last_event_id);
}

export interface StaffSummary {
  headcount: number;
  working: number;
  idle: number;
  threads: number;
}

const RUNNING_THREAD = new Set(["running", "waiting", "review", "paused"]);

/**
 * The office top bar (shared-members.md §9): headcount = the project's members (the coordinator
 * and the leads are management, not counted); working = members holding a task; threads = threads
 * under way (queued ones not yet).
 */
/** Headcount member: a project-level member (older snapshots without `staff`: any member). */
export const isStaff = (e: Pick<OfficeEmployee, "tier" | "staff">): boolean => e.tier === "member" && e.staff !== false;

export function staffSummary(employees: OfficeEmployee[], statuses: Map<string, EmployeeStatus>, threads: { status: string }[]): StaffSummary {
  const members = employees.filter(isStaff);
  const working = members.filter((e) => Boolean((statuses.get(e.id) ?? e.status)?.task_id)).length;
  return { headcount: members.length, working, idle: members.length - working, threads: threads.filter((t) => RUNNING_THREAD.has(t.status)).length };
}

export function staffSummaryText(s: StaffSummary): string {
  return $t("编制 {headcount} 人 · 干活 {working} · 空闲 {idle} · 讨论串 {threads} 个进行中", { headcount: s.headcount, working: s.working, idle: s.idle, threads: s.threads });
}

export function toOfficeThreads(threads: ThreadView[]): OfficeThread[] {
  return threads.map((t) => ({ no: t.no, title: t.title, status: t.status, updated_at: t.updated_at, counts: { main_done: t.counts.main_done, main_total: t.counts.main_total } }));
}

/** Status frames after the snapshot position, in seq order, as renderer events. */
export function toOfficeEvents(frames: StatusFrame[], after: number): OfficeStatusEvent[] {
  return frames
    .filter((f) => f.seq > after)
    .sort((a, b) => a.seq - b.seq)
    .map((f) => ({ seq: f.seq, at: f.at, employee: typeof f.employee === "string" ? f.employee : f.employee.id, status: f.status as EmployeeStatus }));
}

/** Replay rows of type `status` as renderer events. */
export function replayEvents(rows: ReplayEvent[]): OfficeStatusEvent[] {
  return rows
    .filter((r) => r.type === "status")
    .map((r) => {
      const d = r.data as { employee: StatusFrame["employee"]; status: EmployeeStatus };
      return { seq: r.id, at: r.at, employee: typeof d.employee === "string" ? d.employee : d.employee.id, status: d.status };
    });
}

function toNode(n: NodeBrief) {
  return { id: n.id, name: n.name, online: n.online, capacity: n.slots ?? 0, active: n.active_sessions ?? 0, parked: n.parked_sessions, queued: n.queued };
}

/** CI lights: the focused thread's checks, else the latest thread that has any. */
export function pickChecks(ci: Record<string, CheckView[]>, focus: number | null): CheckView[] {
  if (focus !== null) return ci[String(focus)] ?? [];
  const nos = Object.keys(ci).map(Number).sort((a, b) => b - a);
  return nos.map((n) => ci[String(n)]).find((c) => c?.length) ?? [];
}

export function toWidgetData(s: OfficeSnapshot, focus: number | null): OfficeWidgetData {
  return {
    board: s.board,
    nodes: s.nodes.map(toNode),
    mergeQueue: s.merge_queue.map((m) => ({ thread_no: m.thread_no, employee: m.employee, task_id: m.task_id, status: m.status })),
    ci: pickChecks(s.ci, focus).map((c) => ({ name: c.name, status: c.status, conclusion: c.conclusion })),
  };
}

export interface BoardSummary {
  title: string;
  count: string;
  pct: string;
}

/** The “调度看板” header box: scope title and small-task progress. */
export function boardSummary(threads: ThreadView[], focus: number | null): BoardSummary {
  const live = threads.filter((t) => !["done", "archived"].includes(t.status));
  const scope = focus === null ? live : live.filter((t) => t.no === focus);
  const done = scope.reduce((n, t) => n + t.counts.tasks_done, 0);
  const total = scope.reduce((n, t) => n + t.counts.tasks_total, 0);
  const one = focus === null ? undefined : scope[0];
  return {
    title: one ? `#${one.no} ${one.title}` : $t("全项目 · {scopeCount} 个讨论串", { scopeCount: scope.length }),
    count: one ? `${done} / ${total}` : $t("小任务 {done} / {total}", { done, total }),
    pct: total ? `${Math.round((done / total) * 100)}%` : "0%",
  };
}
