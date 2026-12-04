import { describe, expect, it } from "vitest";
import { compileScene } from "../compile";
import { boardCounts, boardText, staffBubbleFit, token, upstreamLabel } from "../overlay";
import type { OfficeEmployee } from "../types";
import { defaultLayout } from "./fixtures";

describe("boardCounts", () => {
  const board = {
    claimable: 3,
    waiting: 4,
    by_thread: { "12": { pending: 5, done: 7 }, "13": { running: 1 } },
    pool: { "12": { claimable: 1, waiting: 4 } },
  };
  it("counts the focused thread's ready and waiting tasks", () => {
    expect(boardCounts(board, 12)).toEqual({ claimable: 1, waiting: 4 });
    expect(boardCounts(board, 13)).toEqual({ claimable: 0, waiting: 0 });
  });
  it("counts the whole project without focus", () => {
    expect(boardCounts(board, null)).toEqual({ claimable: 3, waiting: 4 });
    expect(boardCounts(undefined, null)).toEqual({ claimable: 0, waiting: 0 });
  });
  it("falls back to the pending count of an older server", () => {
    expect(boardCounts({ claimable: 5, by_thread: { "12": { pending: 2 } } }, 12)).toEqual({ claimable: 2, waiting: 0 });
    expect(boardCounts({ claimable: 5 }, null)).toEqual({ claimable: 5, waiting: 0 });
  });
});

describe("boardText", () => {
  it("appends the waiting tasks unless the template places them", () => {
    expect(boardText("任务板 可领 {claimable}", { claimable: 2, waiting: 0 })).toBe("任务板 可领 2");
    expect(boardText("任务板 可领 {claimable}", { claimable: 0, waiting: 3 })).toBe("任务板 可领 0 · 等依赖 3");
    expect(boardText("{claimable}/{waiting}", { claimable: 1, waiting: 3 })).toBe("1/3");
  });
});

describe("upstreamLabel", () => {
  it("names each unfinished dependency and where it stands", () => {
    expect(upstreamLabel([{ id: "t3", state: "reviewing" }])).toBe("等 t3（审查中）");
    expect(upstreamLabel([{ id: "t3", state: "awaiting_merge" }, { id: "t4", state: "merge_failed" }])).toBe("等 t3（等合并）、t4（合并失败）");
    expect(upstreamLabel([{ id: "t5", state: "someday" }])).toBe("等 t5（someday）");
  });
  it("says only 等依赖 without the list (older server)", () => {
    expect(upstreamLabel(undefined)).toBe("等依赖");
    expect(upstreamLabel([])).toBe("等依赖");
  });
});

describe("staff desk bubbles and overlay colours", () => {
  const member = (id: string, role: string, sort: number): OfficeEmployee => ({ id, name: id, tier: "member", role, sort, thread_no: null });
  const members = [member("dev-1", "dev", 2), member("dev-2", "dev", 2), member("qa-1", "qa", 3), member("qa-2", "qa", 3), member("qa-3", "qa", 3)];

  it("caps a desk bubble at about two cells and raises every other column; the first row stays low and one cell wide", () => {
    const scene = compileScene(defaultLayout(), { threads: [], employees: members });
    const desk = (id: string) => scene.staff.get(id)!;
    expect(members.map((e) => [desk(e.id).row, desk(e.id).col])).toEqual([[0, 0], [0, 1], [1, 0], [1, 1], [1, 2]]);
    const fits = members.map((e) => staffBubbleFit(scene, desk(e.id)));
    expect(fits).toEqual([{ maxWidth: 78, lift: 0 }, { maxWidth: 78, lift: 0 }, { maxWidth: 162, lift: 0 }, { maxWidth: 162, lift: 20 }, { maxWidth: 162, lift: 0 }]);
  });

  it("takes overlay colours from the palette, with built-in defaults", () => {
    const l = defaultLayout();
    expect(token(l, "labelDark")).toBe("#23262D");
    l.palette = { ...l.palette, labelDark: "#000000" };
    expect(token(l, "labelDark")).toBe("#000000");
    delete l.palette!.labelMuted;
    expect(token(l, "labelMuted")).toBe("#5C5F6B");
  });
});
