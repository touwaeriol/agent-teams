// The task view's rows (#93 design §6.2, §8): tasks of one group fold into one row, a meeting's
// attendee tasks hang under the meeting, the rest stay single; all in the order the tasks came.
// Pure, unit-tested in __tests__/taskGroups.test.ts.
import type { TaskView } from "@/api/views";

type Task = Pick<TaskView, "id" | "status" | "kind" | "group" | "meeting_id" | "depends_on">;

export type TaskItem<T extends Task = TaskView> =
  | { kind: "task"; task: T }
  | { kind: "group"; group: string; tasks: T[] }
  | { kind: "meeting"; meeting: string; tasks: T[] };

const isMeetingTask = (t: Pick<Task, "kind" | "meeting_id">) => t.kind === "meeting" && !!t.meeting_id;

/** The rows of a task list: one per group, one per meeting, one per other task, by first task. */
export function taskItems<T extends Task>(tasks: T[]): TaskItem<T>[] {
  const out: TaskItem<T>[] = [];
  const at = new Map<string, TaskItem<T> & { tasks: T[] }>();
  const fold = (key: string, make: () => TaskItem<T> & { tasks: T[] }, t: T) => {
    let item = at.get(key);
    if (!item) {
      item = make();
      at.set(key, item);
      out.push(item);
    }
    item.tasks.push(t);
  };
  for (const t of tasks) {
    const { meeting_id: meeting = "", group = "" } = t;
    if (isMeetingTask(t)) fold(`m:${meeting}`, () => ({ kind: "meeting", meeting, tasks: [] }), t);
    else if (group) fold(`g:${group}`, () => ({ kind: "group", group, tasks: [] }), t);
    else out.push({ kind: "task", task: t });
  }
  return out;
}

/** A group's line: how many copies, how many handed in, and whether the lead gave it up (all cancelled). */
export function groupStats(tasks: Pick<Task, "status">[]): { copies: number; delivered: number; dropped: boolean } {
  const live = tasks.filter((t) => t.status !== "cancelled");
  return { copies: live.length || tasks.length, delivered: live.filter((t) => t.status === "done" || t.status === "failed").length, dropped: live.length === 0 };
}

/**
 * About how many times a single member's work a group of copies costs (§8): its copies, the
 * review group checking them (each review and its meeting task), and the landing task with its
 * gate, against one task and its review. A group nobody reviews: its copies. A review group: 1
 * (no badge; its cost is counted on the copies it reviews).
 */
export function groupTimes(group: string, all: Task[]): number {
  if (all.some((t) => t.group === group && t.kind === "review")) return 1; // a review group's cost is on the copies' badge
  const copies = all.filter((t) => t.group === group && t.status !== "cancelled");
  const ids = new Set(copies.map((t) => t.id));
  const reviews = all.filter((t) => t.kind === "review" && t.group && t.group !== group && t.status !== "cancelled" && (t.depends_on ?? []).some((d) => ids.has(d)));
  if (!reviews.length) return copies.length;
  return Math.round((copies.length + reviews.length * 2 + 2) / 2);
}

/**
 * What the progress counts (§6.2): every task but the meeting attendees', with each meeting as
 * one: done once all its attendee tasks ended with one done, running while any still runs.
 */
export function countable(tasks: (Pick<Task, "status"> & Partial<Pick<Task, "kind" | "meeting_id">>)[]): { status: string }[] {
  const meetings = new Map<string, string[]>();
  const out: { status: string }[] = [];
  for (const t of tasks) {
    if (t.kind === "meeting" && t.meeting_id) meetings.set(t.meeting_id, [...(meetings.get(t.meeting_id) ?? []), t.status]);
    else out.push(t);
  }
  for (const states of meetings.values()) out.push({ status: meetingStatus(states) });
  return out;
}

const OPEN = ["pending", "claimed", "running", "review", "decision", "merging"];

function meetingStatus(states: string[]): string {
  const open = states.find((s) => OPEN.includes(s));
  if (open) return open === "pending" ? "pending" : "running";
  if (states.includes("done")) return "done";
  return states.includes("failed") ? "failed" : "cancelled";
}
