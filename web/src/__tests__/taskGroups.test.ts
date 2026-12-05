import { describe, expect, it } from "vitest";
import { taskProgress } from "@/lib/live";
import { groupStats, groupTimes, taskItems } from "@/lib/taskGroups";

import type { TaskStatus } from "@/api/views";

type T = { id: string; status: TaskStatus; kind: string; group?: string; depends_on: string[] };
const t = (id: string, status: TaskStatus, more: Partial<T> = {}): T => ({ id, status, kind: "work", depends_on: [], ...more });

// The user's example (§8): 2 copies, 2 cross reviews, the landing task.
const tasks = [
  t("t1", "done"),
  t("t6", "done", { group: "g1" }),
  t("t7", "running", { group: "g1" }),
  t("t8", "done", { kind: "review", group: "g2", depends_on: ["t6"] }),
  t("t9", "pending", { kind: "review", group: "g2", depends_on: ["t7"] }),
  t("t12", "pending"),
];

describe("task view groups (#93)", () => {
  it("folds a group into one row, in the order they came", () => {
    expect(taskItems(tasks).map((i) => (i.kind === "task" ? i.task.id : `${i.group}:${i.tasks.map((x) => x.id)}`))).toEqual(["t1", "g1:t6,t7", "g2:t8,t9", "t12"]);
  });

  it("counts copies and handed in", () => {
    expect(groupStats([{ status: "done" }, { status: "running" }, { status: "failed" }])).toEqual({ copies: 3, delivered: 2 });
    expect(groupStats([{ status: "done" }, { status: "cancelled" }])).toEqual({ copies: 1, delivered: 1 });
    expect(groupStats([{ status: "cancelled" }, { status: "cancelled" }])).toEqual({ copies: 2, delivered: 0 });
  });

  it("puts about 3× on the user's example and none on its review group", () => {
    expect(groupTimes("g1", tasks)).toBe(3);
    expect(groupTimes("g2", tasks)).toBe(1); // a review group shows no badge: the copies' badge counts it
  });

  it("counts every task but the cancelled ones", () => {
    expect(taskProgress(tasks)).toMatchObject({ done: 3, total: 6, running: 1 });
    expect(taskProgress([...tasks, t("t13", "cancelled")])).toMatchObject({ total: 6 });
  });
});
