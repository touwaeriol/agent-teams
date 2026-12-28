// Picking several tasks in the home's list, and what the list shows of a long milestone. Pure: taskSelect.test.ts.
import type { ThreadView } from "@/api/views";
import { isMac } from "@/lib/shortcuts";
import { byPin } from "@/lib/threadList";
import { isDone } from "./milestones";

/** The picked task numbers. A range (Shift) runs from the anchor and replaces the previous range, on top of `base`. */
export interface Selection {
  picked: ReadonlySet<number>;
  anchor: number | null;
  base: ReadonlySet<number>;
}
export const NOTHING: Selection = { picked: new Set(), anchor: null, base: new Set() };

/** Ctrl / Cmd + click, X, the checkbox: this task alone changes; later ranges start from it. */
export function toggleOne(s: Selection, no: number): Selection {
  const picked = new Set(s.picked);
  if (!picked.delete(no)) picked.add(no);
  return { picked, anchor: no, base: picked };
}

/** The numbers between two rows, both included, in the list's order; the target alone when the other end is not shown. */
export function rangeOf(order: readonly number[], from: number | null, to: number): number[] {
  const [a, b] = [from === null ? -1 : order.indexOf(from), order.indexOf(to)];
  if (a < 0 || b < 0) return [to];
  return order.slice(Math.min(a, b), Math.max(a, b) + 1);
}

/** Shift + click, Shift + ↑ / ↓: everything from the anchor to this row. */
export function extendTo(s: Selection, order: readonly number[], no: number): Selection {
  const anchor = s.anchor !== null && order.includes(s.anchor) ? s.anchor : no;
  return { picked: new Set([...s.base, ...rangeOf(order, anchor, no)]), anchor, base: s.base };
}

/** Adds or removes many at once (a milestone's checkbox, 全选). */
export function setMany(s: Selection, nos: readonly number[], on: boolean): Selection {
  const picked = new Set(s.picked);
  for (const no of nos) if (on) picked.add(no);
  else picked.delete(no);
  return { picked, anchor: null, base: picked };
}

export type Check = "none" | "some" | "all";
export function checkOf(nos: readonly number[], picked: ReadonlySet<number>): Check {
  const n = nos.filter((no) => picked.has(no)).length;
  return n === 0 ? "none" : n === nos.length ? "all" : "some";
}

/** How many finished tasks an open milestone shows before 还有 N 个已完成. */
export const DONE_SHOWN = 5;
/** A session's task can be done between its turns without having ended: its creation stands in, which activity never moves. */
const endedAt = (t: ThreadView) => Date.parse(t.finished_at ?? t.created_at);

/** Every task that is not done first, then the done ones, pinned first, then the latest; `hidden` = the ones left out: folded, or not loaded (`total` is how many there are). */
export function foldDone(tasks: readonly ThreadView[], unfolded: boolean, total = tasks.length): { rows: ThreadView[]; hidden: number } {
  const done = tasks.filter(isDone).sort((a, b) => byPin(a, b) || endedAt(b) - endedAt(a) || b.no - a.no);
  const shown = unfolded ? done : done.slice(0, DONE_SHOWN);
  const rows = [...tasks.filter((t) => !isDone(t)), ...shown];
  return { rows, hidden: Math.max(total, tasks.length) - rows.length };
}

/** The row `by` places from this one; the first when this one is not shown; the same at either end. */
export function stepFrom(order: readonly number[], no: number | null, by: 1 | -1): number | null {
  const i = no === null ? -1 : order.indexOf(no);
  return i < 0 ? (order[0] ?? null) : (order[i + by] ?? order[i]);
}

export type TaskKey = "archive" | "complete" | "toggle" | "down" | "up" | "extendDown" | "extendUp" | "all" | "clear";
type KeyInput = Pick<KeyboardEvent, "key" | "ctrlKey" | "metaKey" | "altKey" | "shiftKey" | "isComposing">;
const PLAIN: Record<string, TaskKey> = { e: "archive", x: "toggle", arrowdown: "down", arrowup: "up", escape: "clear" };
const SHIFTED: Record<string, TaskKey> = { arrowdown: "extendDown", arrowup: "extendUp" };

/** What a key does in the list (null: nothing). */
export function taskKey(e: KeyInput): TaskKey | null {
  if (e.isComposing) return null;
  const key = e.key.toLowerCase();
  const mod = e.ctrlKey || e.metaKey;
  if (mod && e.altKey) return key === "enter" && !e.shiftKey ? "complete" : null;
  if (mod) return key === "a" && !e.shiftKey ? "all" : null;
  if (e.altKey) return null;
  return (e.shiftKey ? SHIFTED : PLAIN)[key] ?? null;
}

/** What a click on a row means: Shift = a range, Ctrl (Cmd on a Mac) = this one too, a finger while picking = this one, else open it. */
export function clickMeans(e: Pick<MouseEvent, "ctrlKey" | "metaKey" | "shiftKey">, touchPicking: boolean, mac = isMac): "open" | "toggle" | "extend" {
  if (e.shiftKey) return "extend";
  return touchPicking || (mac ? e.metaKey : e.ctrlKey) ? "toggle" : "open";
}
