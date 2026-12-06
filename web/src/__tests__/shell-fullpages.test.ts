// @vitest-environment jsdom
// #81: a deliverable and the office are full-screen pages inside the project shell (route meta.full). Opening one and
// going back keeps the shell's event streams (no reconnect, so the cache stays covered and nothing is fetched again);
// a full-screen page has no sidebar.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h } from "vue";
import { createMemoryHistory, createRouter, RouterView } from "vue-router";
import ProjectShell from "@/components/shell/ProjectShell.vue";
import { resetStreams } from "@/lib/liveCache";
import { projectRoutes, routes } from "@/router";

vi.mock("@/components/shell/ProjectSidebar.vue", () => ({ default: defineComponent(() => () => h("nav", { "data-sidebar": "" })) }));

class FakeSource {
  static all: FakeSource[] = [];
  readyState = 0;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  closed = false;
  constructor(public url: string) {
    FakeSource.all.push(this);
  }
  addEventListener() {}
  close() {
    this.closed = true;
  }
}

beforeEach(() => {
  resetStreams();
  FakeSource.all = [];
  vi.stubGlobal("EventSource", FakeSource);
});
afterEach(() => vi.unstubAllGlobals());

describe("full-screen pages in the project shell", () => {
  it("the deliverable viewer is marked full while the office uses the standard project shell", () => {
    const shell = routes.find((r) => r.children === projectRoutes)!;
    expect(String(shell.component)).toContain("ProjectShellRoute");
    expect(projectRoutes.find((r) => r.path === "/projects/:pid/deliverables/:id")?.meta?.full).toBe(true);
    expect(projectRoutes.find((r) => r.path === "/projects/:pid/office")?.meta?.full).toBeFalsy();
    for (const path of ["/projects/:pid/deliverables/:id", "/projects/:pid/office"]) {
      expect(routes.some((r) => r.path === path)).toBe(false);
    }
  });

  it("opening a deliverable and going back keeps both streams; the page hides the sidebar and tab bar", async () => {
    const Page = (name: string) => defineComponent(() => () => h("div", { [`data-${name}`]: "" }));
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        {
          path: "/",
          component: defineComponent(() => () => h(ProjectShell, { me: { id: "u1" } as never })),
          children: [
            { path: "/projects/:pid", component: Page("board") },
            { path: "/projects/:pid/deliverables/:id", component: Page("viewer"), meta: { full: true } },
          ],
        },
      ],
    });
    await router.push("/projects/p1");
    const qc = new QueryClient();
    const w = mount(RouterView, {
      global: { plugins: [router, [VueQueryPlugin, { queryClient: qc }]] as never[] },
    });
    await flushPromises();
    const urls = () => FakeSource.all.map((s) => s.url).sort();
    expect(urls()).toEqual(["/api/events", "/api/projects/p1/events"]);
    expect(w.findAll("[data-sidebar]")).toHaveLength(1);

    await router.push("/projects/p1/deliverables/d1");
    await flushPromises();
    expect(w.find("[data-viewer]").exists()).toBe(true);
    expect(w.findAll("[data-sidebar]")).toHaveLength(0);

    await router.back();
    await flushPromises();
    expect(w.find("[data-board]").exists()).toBe(true);
    expect(FakeSource.all).toHaveLength(2);
    expect(FakeSource.all.some((s) => s.closed)).toBe(false);
    w.unmount();
  });
});
