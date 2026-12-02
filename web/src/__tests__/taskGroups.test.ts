import { describe, expect, it } from "vitest";
import { taskProgress } from "@/lib/live";
import { countable, groupStats, groupTimes, taskItems } from "@/lib/taskGroups";

import type { TaskStatus } from "@/api/views";

type T = { id: string; status: TaskStatus; kind: string; group?: string; meeting_id?: string; depends_on: string[] };
const t = (id: string, status: TaskStatus, more: Partial<T> = {}): T => ({ id, status, kind: "work", depends_on: [], ...more });

// The user's example (§8): 2 copies, 2 cross reviews, a meeting of the 2 reviewers, the landing task.
const tasks = [
  t("t1", "done"),
  t("t6", "done", { group: "g1" }),
  t("t7", "running", { group: "g1" }),
  t("t8", "done", { kind: "review", group: "g2", depends_on: ["t6"] }),
  t("t9", "pending", { kind: "review", group: "g2", depends_on: ["t7"] }),
  t("t10", "running", { kind: "meeting", meeting_id: "m3" }),
  t("t11", "running", { kind: "meeting", meeting_id: "m3" }),
  t("t12", "pending"),
];

describe("task view groups (#93)", () => {
  it("folds a group into one row and a meeting's attendee tasks under it, in the order they came", () => {
    expect(taskItems(tasks).map((i) => (i.kind === "task" ? i.task.id : i.kind === "group" ? `${i.group}:${i.tasks.map((x) => x.id)}` : `${i.meeting}:${i.tasks.map((x) => x.id)}`))).toEqual([
      "t1",
      "g1:t6,t7",
      "g2:t8,t9",
      "m3:t10,t11",
      "t12",
    ]);
  });

  it("counts copies, handed in and given up", () => {
    expect(groupStats([{ status: "done" }, { status: "running" }, { status: "failed" }])).toEqual({ copies: 3, delivered: 2, dropped: false });
    expect(groupStats([{ status: "done" }, { status: "cancelled" }])).toEqual({ copies: 1, delivered: 1, dropped: false });
    expect(groupStats([{ status: "cancelled" }, { status: "cancelled" }])).toEqual({ copies: 2, delivered: 0, dropped: true });
  });

  it("puts about 4× on the user's example and none on its review group", () => {
    expect(groupTimes("g1", tasks)).toBe(4);
    expect(groupTimes("g2", tasks)).toBe(1); // a review group shows no badge: the copies' badge counts it
  });

  it("counts a meeting once, not its attendees' tasks (§6.2)", () => {
    expect(countable(tasks)).toHaveLength(7);
    expect(taskProgress(tasks)).toMatchObject({ done: 3, total: 7, running: 2 });
    const ended = tasks.map((x) => (x.meeting_id ? { ...x, status: (x.id === "t10" ? "done" : "cancelled") as TaskStatus } : x));
    expect(taskProgress(ended)).toMatchObject({ done: 4, total: 7 });
    const gone = tasks.map((x) => (x.meeting_id ? { ...x, status: "cancelled" as TaskStatus } : x));
    expect(taskProgress(gone)).toMatchObject({ total: 6 });
  });
});
