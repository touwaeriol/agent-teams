// @vitest-environment jsdom
// What is remembered of the task panel, per user and project: open or closed, and its tab.
import { beforeEach, describe, expect, it, vi } from "vitest";
import { ANON, panelKeyOf, panelMemory, rememberPanel, resetPanelMemory } from "@/pages/main/panelView";

beforeEach(() => {
  window.localStorage.clear();
  resetPanelMemory();
});

describe("panel memory", () => {
  it("is open with no tab picked until something is remembered", () => {
    expect(panelMemory("u1", "p1")).toEqual({ open: true });
  });

  it("keeps open and tab apart, across a reload", () => {
    rememberPanel("u1", "p1", { view: "milestones" });
    rememberPanel("u1", "p1", { open: false });
    resetPanelMemory();
    expect(panelMemory("u1", "p1")).toEqual({ open: false, view: "milestones" });
    rememberPanel("u1", "p1", { open: true });
    expect(panelMemory("u1", "p1")).toEqual({ open: true, view: "milestones" });
  });

  it("is separate for each user and project", () => {
    rememberPanel("u1", "p1", { open: false, view: "milestones" });
    expect(panelMemory("u2", "p1")).toEqual({ open: true });
    expect(panelMemory("u1", "p2")).toEqual({ open: true });
  });

  it.each(["{", "null", "3", "[]", '"x"', '{"open":"no","view":"library"}'])("reads junk (%s) as the default", (raw) => {
    window.localStorage.setItem(panelKeyOf("u1", "p1"), raw);
    expect(panelMemory("u1", "p1")).toEqual({ open: true });
  });

  it("keeps the good half of a half-broken entry", () => {
    window.localStorage.setItem(panelKeyOf("u1", "p1"), '{"open":false,"view":7}');
    expect(panelMemory("u1", "p1")).toEqual({ open: false });
  });

  it("does not open for a user not known yet, nor store under that name", () => {
    expect(panelMemory(ANON, "p1").open).toBe(false);
    rememberPanel(ANON, "p1", { open: true, view: "milestones" });
    expect(panelMemory(ANON, "p1").view).toBe("milestones");
    expect(window.localStorage.length).toBe(0);
  });

  it("works for the page when storage is blocked", () => {
    const blocked = vi.spyOn(window, "localStorage", "get").mockImplementation(() => {
      throw new Error("blocked");
    });
    expect(panelMemory("u1", "p1")).toEqual({ open: true });
    rememberPanel("u1", "p1", { open: false });
    expect(panelMemory("u1", "p1")).toEqual({ open: false });
    blocked.mockRestore();
  });
});
