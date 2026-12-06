// Office snapshot mapping and top-bar summary (lib/office.ts).
import { describe, expect, it } from "vitest";
import type { StatusFrame } from "@/api/events";
import type { EmployeeBrief, OfficeSnapshot } from "@/api/views";
import { officeRoster, rosterAfter, staffSummary, staffSummaryText, toOfficeEmployees, toWidgetData } from "@/lib/office";
import { thread } from "./fixtures";

function brief(name: string, tier: EmployeeBrief["tier"], role: string, patch: Partial<EmployeeBrief> = {}): EmployeeBrief & { thread_no: number | null } {
  return { id: name, name, tier, role, title: role, runtime: "claude", node: null, look: { color: "#4C7BD0", outfit: "tee", accessory: "none", hair: null }, status: null, thread_no: null, ...patch } as EmployeeBrief & { thread_no: number | null };
}

const busy = (task_id: string, bubble = "") => ({ state: "typing", substate: "", bubble, bubble_kind: "", task_id, task_kind: "", tier: "member", role: "dev", since: "", seq: 1 }) as EmployeeBrief["status"];

const employees = [
  brief("leader", "coordinator", "coordinator"),
  brief("lead-12", "lead", "lead", { thread_no: 12 }),
  brief("lead-13", "lead", "lead", { thread_no: 13 }),
  brief("dev-2", "member", "dev", { thread_no: 12, status: busy("t6", "改 QuestionCard.tsx"), sort: 2, instance: 2 }),
  brief("dev-1", "member", "dev", { thread_no: 13, status: busy("t3"), sort: 2, instance: 1 }),
  brief("qa-1", "member", "qa", { thread_no: 12, sort: 3, instance: 1 }),
];

const snapshot = {
  layout_id: "default", layout_version: "1", threads: [thread(12, { title: "员工通信与审批" }), thread(13, { title: "Codex 员工接入", status: "waiting" }), thread(14, { status: "queued" })],
  employees, board: { claimable: 1, by_thread: {}, queue: [{ thread_no: 12, id: "t7", role: "dev", assignee: "", locked: true, reserved_for: "" }] },
  nodes: [], merge_queue: [], ci: {}, last_event_id: 10,
} as unknown as OfficeSnapshot;

describe("office top bar", () => {
  it("counts working and idle members without headcount text; threads under way, not queued", () => {
    const roster = toOfficeEmployees(snapshot);
    const s = staffSummary(roster, new Map(), snapshot.threads);
    expect(s).toEqual({ working: 2, idle: 1, threads: 2 });
    expect(staffSummaryText(s)).toBe("干活 2 · 空闲 1 · 讨论串 2 个进行中");
    const later = new Map([["dev-1", { state: "idle" as const }]]);
    expect(staffSummary(roster, later, snapshot.threads)).toMatchObject({ working: 1, idle: 2 });
  });

  it("ignores legacy per-thread members (staff === false)", () => {
    const legacy = [1, 2].map((no) => brief(`dev-a-1@${no}`, "member", "dev", { name: "dev-a-1", thread_no: no, staff: false }));
    const staffed = employees.map((e) => (e.tier === "member" ? { ...e, staff: true } : e));
    const withLegacy = { ...snapshot, employees: [...staffed, ...legacy] } as unknown as OfficeSnapshot;
    expect(staffSummary(toOfficeEmployees(withLegacy), new Map(), snapshot.threads)).toEqual({ working: 2, idle: 1, threads: 2 });
  });

  it("maps the role order, instance and the queue for the office", () => {
    const dev2 = toOfficeEmployees(snapshot).find((e) => e.id === "dev-2")!;
    expect(dev2).toMatchObject({ sort: 2, instance: 2, title: "dev" });
    expect(toWidgetData(snapshot, null).board?.queue).toEqual([{ thread_no: 12, id: "t7", role: "dev", assignee: "", locked: true, reserved_for: "" }]);
  });

  it("moves a member to the thread a newer status frame names; leads and older frames stay", () => {
    const roster = toOfficeEmployees(snapshot);
    const frames: StatusFrame[] = [
      { seq: 9, at: "", employee: { id: "qa-1", thread_no: 13 }, status: busy("t1")! },
      { seq: 11, at: "", employee: { id: "dev-1", thread_no: 12 }, status: busy("t8")! },
      { seq: 12, at: "", employee: "qa-1", status: busy("t2")! },
      { seq: 13, at: "", employee: { id: "lead-12", thread_no: 13 }, status: busy("")! },
    ];
    const after = rosterAfter(roster, frames, 10);
    expect(after.find((e) => e.id === "dev-1")!.thread_no).toBe(12);
    expect(after.find((e) => e.id === "qa-1")!.thread_no).toBe(12);
    expect(after.find((e) => e.id === "lead-12")!.thread_no).toBe(12);
    expect(rosterAfter(roster, [], 10)).toBe(roster);
  });

  it("a refetched snapshot is not overlaid with frames older than it", () => {
    const frames: StatusFrame[] = [{ seq: 11, at: "", employee: { id: "dev-1", thread_no: 13 }, status: busy("t8")! }];
    const fresh = { ...snapshot, last_event_id: 20, employees: snapshot.employees.map((e) => (e.id === "dev-1" ? { ...e, thread_no: 12 } : e)) };
    expect(officeRoster({ ...snapshot, last_event_id: 10 }, frames).find((e) => e.id === "dev-1")!.thread_no).toBe(13);
    expect(officeRoster(fresh, frames).find((e) => e.id === "dev-1")!.thread_no).toBe(12);
  });
});
