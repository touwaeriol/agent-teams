// @vitest-environment jsdom
// 设置 → 返回项目: back to the last project (or session) page, else the projects page; and a page left
// open across a deploy reloads instead of stopping when a lazy chunk is gone.
import { QueryClient } from "@tanstack/vue-query";
import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory } from "vue-router";
import { keys } from "@/api/queries";
import SettingsNav from "@/components/shell/SettingsNav.vue";
import { backTarget, lastProject, nextLastProject, projectHome } from "@/components/shell/lastProject";
import { isChunkLoadError, reloadTo, shouldReload } from "@/lib/staleChunk";
import { makeRouter } from "@/router";

describe("projectHome / backTarget", () => {
  it("maps project and session pages to their home, anything else to null", () => {
    expect(projectHome("/projects/p1")).toBe("/projects/p1");
    expect(projectHome("/projects/p1/threads/3/tasks")).toBe("/projects/p1");
    expect(projectHome("/sessions/s1")).toBe("/sessions/s1");
    for (const path of ["/projects", "/projects/new", "/sessions/new", "/inbox", "/me", "/settings/team", "/"]) expect(projectHome(path)).toBeNull();
  });
  it("keeps the last project across other pages, drops it on the projects list", () => {
    expect(nextLastProject(null, "/projects/p1/threads/3")).toBe("/projects/p1");
    for (const path of ["/inbox", "/me", "/sessions/new", "/projects/new", "/settings/team", "/admin/users"]) expect(nextLastProject("/projects/p1", path)).toBe("/projects/p1");
    expect(nextLastProject("/projects/p1", "/sessions/s2")).toBe("/sessions/s2");
    expect(nextLastProject("/projects/p1", "/projects")).toBeNull();
  });
  it("goes to the last project, else the projects page", () => {
    expect(backTarget("/projects/p1")).toBe("/projects/p1");
    expect(backTarget(null)).toBe("/projects");
  });
});

describe("stale chunks", () => {
  it("recognises the browsers' failed dynamic import messages only", () => {
    for (const m of [
      "Failed to fetch dynamically imported module: https://x/assets/ProjectsIndex-abc.js",
      "error loading dynamically imported module: https://x/assets/a.js",
      "Importing a module script failed.",
      "Unable to preload CSS for /assets/a.css",
    ])
      expect(isChunkLoadError(new TypeError(m))).toBe(true);
    expect(isChunkLoadError(new Error("boom"))).toBe(false);
    expect(isChunkLoadError("Failed to fetch dynamically imported module")).toBe(false);
  });
  it("reloads once per target, again only after the window", () => {
    expect(shouldReload(null, "/projects", 1000)).toBe(true);
    expect(shouldReload({ path: "/projects", at: 1000 }, "/projects", 5000)).toBe(false);
    expect(shouldReload({ path: "/projects", at: 1000 }, "/projects/p1", 5000)).toBe(true);
    expect(shouldReload({ path: "/projects", at: 1000 }, "/projects", 20_000)).toBe(true);
  });
});

describe("reloadTo", () => {
  afterEach(() => vi.restoreAllMocks());
  it("still reloads, without throwing, when sessionStorage is unavailable", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => {
      throw new Error("SecurityError");
    });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => {
      throw new Error("QuotaExceededError");
    });
    expect(reloadTo("/#stale-1")).toBe(true);
    expect(reloadTo("/#stale-1")).toBe(true);
  });
  it("reloads a target once, then declines", () => {
    sessionStorage.clear();
    expect(reloadTo("/#stale-2")).toBe(true);
    expect(reloadTo("/#stale-2")).toBe(false);
  });
});

describe("router keeps the last project", { timeout: 30_000 }, () => {
  it("remembers project pages, forgets on the projects list, ignores settings", async () => {
    const qc = new QueryClient();
    qc.setQueryData(keys.me, { id: "u", email: "ann@b.c", role: "member", display_name: "Ann" });
    const router = makeRouter(qc, createMemoryHistory());
    lastProject.value = null;
    localStorage.clear();
    await router.push("/projects/p1/threads/3");
    await router.push("/sessions/new");
    await router.push("/settings/team");
    expect(lastProject.value).toBe("/projects/p1");
    const nav = mount(SettingsNav, { props: { me: { id: "u", email: "ann@b.c", role: "member" } as never }, global: { plugins: [router] } });
    // 返回项目 restores the board as it was left (lastBoard.ts): the open thread.
    expect(nav.get("a").attributes("href")).toBe("/projects/p1/threads/3");
    await router.push("/projects");
    expect(lastProject.value).toBeNull();
    await router.push("/settings/team");
    expect(nav.get("a").attributes("href")).toBe("/projects");
  });
});
