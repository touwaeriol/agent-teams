// Picking tasks in the home's list, folding its finished ones, and its keys (#176).
import { describe, expect, it } from "vitest";
import { checkOf, clickMeans, extendTo, foldDone, NOTHING, rangeOf, setMany, stepFrom, taskKey, toggleOne } from "@/components/app/milestones/taskSelect";
import { thread } from "./fixtures";

const ORDER = [9, 7, 5, 3, 1];
const picked = (s: { picked: ReadonlySet<number> }) => [...s.picked].sort((a, b) => a - b);
const press = (key: string, over: Partial<KeyboardEvent> = {}) => ({ key, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, isComposing: false, ...over });

describe("selection", () => {
  it("a range follows the list's order, either way, and is the row alone when its other end is not shown", () => {
    expect(rangeOf(ORDER, 7, 3)).toEqual([7, 5, 3]);
    expect(rangeOf(ORDER, 1, 5)).toEqual([5, 3, 1]);
    expect(rangeOf(ORDER, 42, 5)).toEqual([5]);
    expect(rangeOf(ORDER, null, 5)).toEqual([5]);
  });
  it("Shift grows and shrinks from the anchor and keeps what was picked before", () => {
    const from = toggleOne(toggleOne(NOTHING, 9), 5);
    const wide = extendTo(from, ORDER, 1);
    expect(picked(wide)).toEqual([1, 3, 5, 9]);
    expect(picked(extendTo(wide, ORDER, 3))).toEqual([3, 5, 9]);
    expect(picked(extendTo(wide, ORDER, 7))).toEqual([5, 7, 9]);
  });
  it("Shift without an anchor picks the row and starts there", () => {
    expect(extendTo(NOTHING, ORDER, 5)).toMatchObject({ anchor: 5 });
  });
  it("toggles one, adds and removes many", () => {
    expect(picked(toggleOne(toggleOne(NOTHING, 5), 5))).toEqual([]);
    expect(picked(setMany(setMany(NOTHING, ORDER, true), [9, 1], false))).toEqual([3, 5, 7]);
  });
  it("a milestone's checkbox: none, some, all", () => {
    expect([checkOf([1, 2], new Set()), checkOf([1, 2], new Set([2, 8])), checkOf([1, 2], new Set([1, 2]))]).toEqual(["none", "some", "all"]);
    expect(checkOf([], new Set([1]))).toBe("none");
  });
  it("moves by one row and stops at the ends", () => {
    expect([stepFrom(ORDER, 5, 1), stepFrom(ORDER, 1, 1), stepFrom(ORDER, 9, -1), stepFrom(ORDER, null, 1), stepFrom([], 5, 1)]).toEqual([3, 1, 9, 9, null]);
  });
});

describe("foldDone", () => {
  it("shows every unfinished task first, then the five that ended last", () => {
    const tasks = [
      ...Array.from({ length: 8 }, (_, i) => thread(i + 1, { status: "done", finished_at: `2026-12-0${i + 1}T00:00:00Z` })),
      thread(20, { status: "running" }),
      thread(21, { status: "failed" }),
    ];
    const { rows, hidden } = foldDone(tasks, false);
    expect(rows.map((t) => t.no)).toEqual([20, 21, 8, 7, 6, 5, 4]);
    expect(hidden).toBe(3);
    expect(foldDone(tasks, true)).toMatchObject({ hidden: 0, rows: { length: 10 } });
  });
  it("keeps the pinned done ones first, newest pin first, even past the fold", () => {
    const done = (no: number, pinned_at: string | null = null) => thread(no, { status: "done", finished_at: `2026-12-0${no}T00:00:00Z`, pinned_at });
    const tasks = [done(1, "2026-12-20T00:00:00Z"), done(2, "2026-12-21T00:00:00Z"), ...[3, 4, 5, 6, 7].map((no) => done(no))];
    expect(foldDone(tasks, false).rows.map((t) => t.no)).toEqual([2, 1, 7, 6, 5]);
  });
  it("activity does not move a done task that has not ended (a session's between turns)", () => {
    const tasks = [1, 2, 3].map((no) => thread(no, { status: "done", finished_at: null, created_at: `2026-12-0${no}T00:00:00Z`, updated_at: `2026-12-1${9 - no}T00:00:00Z` }));
    expect(foldDone(tasks, false).rows.map((t) => t.no)).toEqual([3, 2, 1]);
  });
});

describe("keys and clicks", () => {
  it.each([
    [press("e"), "archive"], [press("x"), "toggle"], [press("Escape"), "clear"], [press("ArrowDown"), "down"], [press("ArrowUp", { shiftKey: true }), "extendUp"],
    [press("a", { ctrlKey: true }), "all"], [press("a", { metaKey: true }), "all"], [press("Enter", { ctrlKey: true, altKey: true }), "complete"],
    [press("e", { ctrlKey: true }), null], [press("ArrowDown", { altKey: true }), null], [press("a"), null], [press("e", { isComposing: true }), null], [press("E", { shiftKey: true }), null],
  ])("%j is %s", (e, action) => expect(taskKey(e as KeyboardEvent)).toBe(action));
  it("a click opens; Ctrl (Cmd on a Mac), Shift and a finger while picking pick", () => {
    const click = { ctrlKey: false, metaKey: false, shiftKey: false };
    expect(clickMeans(click, false, false)).toBe("open");
    expect(clickMeans(click, true, false)).toBe("toggle");
    expect([clickMeans({ ...click, ctrlKey: true }, false, false), clickMeans({ ...click, ctrlKey: true }, false, true), clickMeans({ ...click, metaKey: true }, false, true)]).toEqual(["toggle", "open", "toggle"]);
    expect(clickMeans({ ...click, shiftKey: true }, false, false)).toBe("extend");
  });
});
