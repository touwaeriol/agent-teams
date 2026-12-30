// @vitest-environment jsdom
// How a project's pages were left: reading a stored entry, what a visit leaves, where the links go, and the store's
// separation by user and project.
import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { projectUiKey, useProjectUiStore } from "@/stores/projectUi";
import { chatPlace, lastPlace, parseProjectUi, RESTORED, visitOf } from "@/stores/projectUiState";

const LIST = { filter: "all", expanded: {}, unfolded: {} };
const EMPTY = { thread: null, milestones: { home: LIST, panel: LIST }, foldedSubs: [], browserDismissed: [] };
const ui = (v: object) => parseProjectUi(JSON.stringify(v));

beforeEach(() => window.localStorage.clear());

describe("a stored entry", () => {
  it.each([null, "", "{", "null", "3", "[]", '"x"'])("reads %s as the defaults", (raw) => expect(parseProjectUi(raw)).toEqual(EMPTY));

  it("drops each broken field and keeps the others", () => {
    expect(ui({ page: "settings", thread: { no: -1 }, panelOpen: "no", panelView: "library", panelWidth: "wide", milestones: { home: 3, panel: { filter: "x", expanded: { a: 1, b: true }, unfolded: [] } }, foldedSubs: [1, "2", 0] })).toEqual({
      ...EMPTY,
      milestones: { home: LIST, panel: { ...LIST, expanded: { b: true } } },
      foldedSubs: [1],
    });
    expect(ui({ page: "office", thread: { no: 12, view: "nope" }, panelOpen: false, panelView: 7, panelWidth: 600 })).toEqual({ ...EMPTY, page: "office", thread: { no: 12, view: null }, panelOpen: false, panelWidth: 600 });
  });

  it("the employees' browser: where it floats, what it showed, what was put away", () => {
    const left = { browserWindow: { x: 1, y: 2, w: 500 }, browserIcon: { x: 3, y: 4 }, browserOpen: { cid: "t1", key: "T1", shape: "small" }, browserDismissed: ["q1"] };
    expect(ui(left)).toEqual({ ...EMPTY, ...left });
    expect(ui({ browserWindow: { x: "1" }, browserIcon: 3, browserOpen: { cid: 1 }, browserDismissed: [1, "q2"] })).toEqual({ ...EMPTY, browserDismissed: ["q2"] });
  });
});

describe("visitOf", () => {
  it.each([
    ["/projects/p1", { page: "chat", thread: null }],
    ["/projects/p1/", { page: "chat", thread: null }],
    ["/projects/p1/threads/12", { page: "chat", thread: { no: 12, view: null } }],
    ["/projects/p1/threads/12/members", { page: "chat", thread: { no: 12, view: "members" } }],
    ["/projects/p1/overview", { page: "overview" }],
    ["/projects/p1/observer", { page: "observer" }],
    ["/projects/p1/deliverables", { page: "deliverables" }],
    ["/projects/p1/office", { page: "office" }],
    ["/projects/p1/files", { page: "files" }],
  ])("%s", (path, change) => expect(visitOf(path)).toEqual({ pid: "p1", change }));

  it.each(["/projects", "/projects/new", "/projects/p1/settings", "/projects/p1/settings/repos", "/projects/p1/deliverables/d1", "/projects/p1/threads/12/full", "/projects/p1/chat", "/sessions/p1", "/inbox"])("%s is not kept", (path) => expect(visitOf(path)).toBeNull());
});

describe("where the links go", () => {
  const task = { path: "/projects/p1/threads/12/members", state: RESTORED };
  it("the last page, the project home the first time", () => {
    expect(lastPlace("p1", ui({}), true)).toBe("/projects/p1/overview");
    expect(lastPlace("p1", ui({ page: "files", thread: { no: 12 } }), true)).toBe("/projects/p1/files");
    expect(lastPlace("p1", ui({ page: "chat" }), true)).toBe("/projects/p1");
  });
  it("the open task only on wide screens", () => {
    const left = ui({ page: "chat", thread: { no: 12, view: "members" } });
    expect(lastPlace("p1", left, true)).toEqual(task);
    expect(chatPlace("p1", left, true)).toEqual(task);
    expect(lastPlace("p1", left, false)).toBe("/projects/p1");
    expect(chatPlace("p1", left, false)).toBe("/projects/p1");
  });
});

describe("the store", () => {
  it("survives a reload, apart for each user and project", () => {
    useProjectUiStore().update("u1", "p1", { panelOpen: false });
    useProjectUiStore().visit("u1", "/projects/p1/threads/12");
    setActivePinia(createPinia());
    const store = useProjectUiStore();
    expect(store.of("u1", "p1")).toEqual({ ...EMPTY, page: "chat", thread: { no: 12, view: null }, panelOpen: false });
    expect(store.of("u2", "p1")).toEqual(EMPTY);
    expect(store.of("u1", "p2")).toEqual(EMPTY);
  });

  it("adds what was put away to what already was, the latest hundred", () => {
    const store = useProjectUiStore();
    for (let i = 0; i < 102; i++) store.update("u1", "p1", { browserDismissed: [`q${i}`] });
    store.update("u1", "p1", { browserDismissed: ["q101"] });
    const kept = store.of("u1", "p1").browserDismissed;
    expect([kept.length, kept[0], kept.at(-1)]).toEqual([100, "q2", "q101"]);
  });

  it("takes over what another window put away, and nothing else of it", () => {
    const store = useProjectUiStore();
    store.update("u1", "p1", { panelWidth: 500, browserDismissed: ["q1"] });
    const key = projectUiKey("u1", "p1");
    const newValue = JSON.stringify({ panelWidth: 700, browserDismissed: ["q2"] });
    window.dispatchEvent(new StorageEvent("storage", { key, newValue }));
    expect(store.of("u1", "p1")).toMatchObject({ panelWidth: 500, browserDismissed: ["q1", "q2"] });
    window.dispatchEvent(new StorageEvent("storage", { key: "other", newValue }));
    expect(store.of("u1", "p2").browserDismissed).toEqual([]);
  });

  it("other pages keep the open task; the bare chat and a gone task clear it", () => {
    const store = useProjectUiStore();
    const open = () => store.of("u1", "p1").thread?.no ?? null;
    store.visit("u1", "/projects/p1/threads/12");
    store.visit("u1", "/projects/p1/overview");
    expect(open()).toBe(12);
    store.forgetThread("u1", "p1", 13);
    expect(open()).toBe(12);
    store.forgetThread("u1", "p1", 12);
    expect(open()).toBeNull();
    store.visit("u1", "/projects/p1/threads/12");
    store.visit("u1", "/projects/p1");
    expect(open()).toBeNull();
  });

  it("stores nothing while the user is not known", () => {
    const store = useProjectUiStore();
    store.visit(undefined, "/projects/p1/files");
    store.update(undefined, "p1", { panelView: "milestones" });
    expect(store.of(undefined, "p1")).toEqual({ ...EMPTY, panelView: "milestones" });
    expect(store.of("u1", "p1")).toEqual(EMPTY);
    expect(window.localStorage.length).toBe(0);
  });

  it("two windows on one project keep each other's changes; each goes on showing its own", () => {
    const open = () => (setActivePinia(createPinia()), useProjectUiStore());
    const [a, b] = [open(), open()];
    a.visit("u1", "/projects/p1");
    b.visit("u1", "/projects/p1");
    b.update("u1", "p1", { panelOpen: false, milestones: { panel: { filter: "doing", expanded: { m1: true } } } });
    a.visit("u1", "/projects/p1/threads/12");
    a.update("u1", "p1", { milestones: { panel: { expanded: { m2: false } }, home: { unfolded: { m1: true } } } });
    expect(a.of("u1", "p1").panelOpen).toBeUndefined();
    expect(open().of("u1", "p1")).toEqual({
      ...EMPTY,
      page: "chat",
      thread: { no: 12, view: null },
      panelOpen: false,
      milestones: { home: { ...LIST, unfolded: { m1: true } }, panel: { filter: "doing", expanded: { m1: true, m2: false }, unfolded: {} } },
    });
  });

  it("when storage stops taking writes, this page's changes add up and are all stored once it does again", () => {
    const store = useProjectUiStore();
    store.update("u1", "p1", { panelWidth: 500 });
    const full = vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("full");
    });
    store.update("u1", "p1", { panelOpen: false });
    full.mockRestore();
    store.update("u1", "p1", { panelView: "milestones" });
    setActivePinia(createPinia());
    expect(useProjectUiStore().of("u1", "p1")).toEqual({ ...EMPTY, panelWidth: 500, panelOpen: false, panelView: "milestones" });
  });

  it("works for the page when storage is blocked", () => {
    const blocked = vi.spyOn(window, "localStorage", "get").mockImplementation(() => {
      throw new Error("blocked");
    });
    useProjectUiStore().update("u1", "p1", { panelOpen: false });
    expect(useProjectUiStore().of("u1", "p1").panelOpen).toBe(false);
    blocked.mockRestore();
    expect(window.localStorage.getItem(projectUiKey("u1", "p1"))).toBeNull();
  });
});
