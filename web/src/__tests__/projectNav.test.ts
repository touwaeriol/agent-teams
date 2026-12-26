// @vitest-environment jsdom
// Moving around a project: 首页 / 统筹, the project menu, and the events that refresh the home.
import { QueryClient } from "@tanstack/vue-query";
import { flushPromises } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { h } from "vue";
import { applyProjectEvent, applyUserEvent, PROJECT_EVENTS, WAITING_REFRESH_MS } from "@/api/events";
import { keys } from "@/api/queries";
import { projectMenuItems } from "@/components/shell/projectActions";
import ProjectTabs from "@/components/shell/ProjectTabs.vue";
import { resizeWindow } from "./fixtures";
import { mountPage } from "./mountPage";

afterEach(() => {
  vi.useRealTimers();
  document.body.innerHTML = "";
});

describe("ProjectTabs", () => {
  const Home = { render: () => h(ProjectTabs, { pid: "p1", current: "home" }) };
  async function toChat(width: number) {
    resizeWindow(width);
    const { w, router } = await mountPage(Home, "/projects/p1/overview", "/projects/:pid/overview");
    const replace = vi.spyOn(router, "replace");
    await w.findAll("button, [role=tab]").find((b) => b.text() === "统筹")!.trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/projects/p1");
    return replace.mock.calls.length;
  }
  it("replaces the page on phones, so 返回 leaves the project", async () => expect(await toChat(390)).toBe(1));
  it("gives each tab the width of its label on phones, no less than the Chinese pair takes, and may shrink", async () => {
    resizeWindow(390);
    const { w } = await mountPage(Home, "/projects/p1/overview", "/projects/:pid/overview");
    const classes = w.get("[data-project-tabs]").classes();
    expect(classes).toEqual(expect.arrayContaining(["min-w-[132px]", "max-w-full", "shrink"]));
    expect(classes.filter((c) => /^(w-\[|shrink-0)/.test(c))).toEqual([]);
  });
  it("adds a page on wider windows", async () => expect(await toChat(1440)).toBe(0));
});

describe("projectMenuItems", () => {
  const items = (p: Parameters<typeof projectMenuItems>[0]) => projectMenuItems(p).map((i) => i.label);
  it("starts with 项目设置, which a plain session does not have", () => {
    expect(items({ kind: "project", pinned: false, archived: false })).toEqual(["项目设置", "置顶", "重命名", "归档", "删除"]);
    expect(items({ kind: "session", pinned: true, archived: true })).toEqual(["取消置顶", "重命名", "恢复", "删除"]);
  });
});

describe("events", () => {
  /** The queries refetched after `apply`. */
  function refreshed(apply: (qc: QueryClient) => void): unknown[] {
    vi.useFakeTimers();
    const qc = new QueryClient();
    const spy = vi.spyOn(qc, "invalidateQueries");
    apply(qc);
    vi.advanceTimersByTime(WAITING_REFRESH_MS);
    return spy.mock.calls.map(([f]) => f?.queryKey);
  }
  it("milestones refresh the list, the home and the cards' progress", () => {
    expect(PROJECT_EVENTS).toEqual(expect.arrayContaining(["milestones", "observer"]));
    expect(refreshed((qc) => applyProjectEvent(qc, "p1", "milestones", {}))).toEqual(expect.arrayContaining([keys.milestones("p1"), keys.home("p1"), keys.projects]));
  });
  it("observer refreshes its page and the home", () => {
    expect(refreshed((qc) => applyProjectEvent(qc, "p1", "observer", {}))).toEqual(expect.arrayContaining([keys.observer("p1"), keys.home("p1")]));
  });
  it("the user's project and feed events refresh that project's home", () => {
    expect(refreshed((qc) => applyUserEvent(qc, "project", { op: "waiting", project_id: "p1" }))).toContainEqual(keys.home("p1"));
    expect(refreshed((qc) => applyUserEvent(qc, "feed", { project_id: "p1" }))).toContainEqual(keys.home("p1"));
  });
});
