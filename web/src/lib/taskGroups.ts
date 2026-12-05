// The task view's rows (#93 design §6.2, §8): tasks of one group fold into one row, the rest stay
// single; all in the order the tasks came.
// Pure, unit-tested in __tests__/taskGroups.test.ts.
import type { TaskView } from "@/api/views";

type Task = Pick<TaskView, "id" | "status" | "kind" | "group" | "depends_on">;

export type TaskItem<T extends Task = TaskView> = { kind: "task"; task: T } | { kind: "group"; group: string; tasks: T[] };

/** The rows of a task list: one per group, one per other task, by first task. */
export function taskItems<T extends Task>(tasks: T[]): TaskItem<T>[] {
  const out: TaskItem<T>[] = [];
  const at = new Map<string, TaskItem<T> & { kind: "group" }>();
  for (const t of tasks) {
    if (!t.group) {
      out.push({ kind: "task", task: t });
      continue;
    }
    let item = at.get(t.group);
    if (!item) {
      item = { kind: "group", group: t.group, tasks: [] };
      at.set(t.group, item);
      out.push(item);
    }
    item.tasks.push(t);
  }
  return out;
}

/** A group's line: how many copies (all of them once every one was cancelled) and how many handed in. */
export function groupStats(tasks: Pick<Task, "status">[]): { copies: number; delivered: number } {
  const live = tasks.filter((t) => t.status !== "cancelled");
  return { copies: live.length || tasks.length, delivered: live.filter((t) => t.status === "done" || t.status === "failed").length };
}

/**
 * About how many times a single member's work a group of copies costs (§8): its copies, the
 * review group checking them, and the landing task with its
 * gate, against one task and its review. A group nobody reviews: its copies. A review group: 1
 * (no badge; its cost is counted on the copies it reviews).
 */
export function groupTimes(group: string, all: Task[]): number {
  if (all.some((t) => t.group === group && t.kind === "review")) return 1; // a review group's cost is on the copies' badge
  const copies = all.filter((t) => t.group === group && t.status !== "cancelled");
  const ids = new Set(copies.map((t) => t.id));
  const reviews = all.filter((t) => t.kind === "review" && t.group && t.group !== group && t.status !== "cancelled" && (t.depends_on ?? []).some((d) => ids.has(d)));
  if (!reviews.length) return copies.length;
  return Math.round((copies.length + reviews.length + 2) / 2);
}
