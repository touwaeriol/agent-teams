// @vitest-environment jsdom
// #107 P2c-2: the overview's segmented control per platform, the project switcher's list, and the medium window's
// list column (ProjectShell puts the project's overview there instead of the project list).
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, nextTick, ref } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { keys } from "@/api/queries";
import type { ProjectView } from "@/api/views";
import SegmentedTabs from "@/components/common/SegmentedTabs.vue";
import { switchableProjects } from "@/components/shell/projects";
import ProjectSwitcher from "@/components/shell/ProjectSwitcher.vue";
import { paneOf } from "@/lib/layout";
import { navModeOf } from "@/lib/navigation";
import { overviewPlace } from "@/lib/overviewTab";
import { initPlatform, type Platform } from "@/lib/platform";
import OverviewPane from "@/pages/main/OverviewPane.vue";
import { project } from "./fixtures";

vi.mock("@/api/sse", () => ({ useUserEvents: () => undefined, useProjectEvents: () => undefined }));

const UA: Record<Platform, string> = { ios: "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X)", android: "Mozilla/5.0 (Linux; Android 15; Pixel 9)", desktop: "Mozilla/5.0 (X11; Linux x86_64)" };
function asPlatform(p: Platform) {
  initPlatform({ navigator: { userAgent: UA[p], maxTouchPoints: p === "desktop" ? 0 : 5 }, matchMedia: () => ({ matches: false }), document } as unknown as Window);
}
const ITEMS = [
  { id: "threads", label: "任务" },
  { id: "library", label: "资料库" },
  { id: "schedules", label: "定时任务" },
] as const;

function mountTabs() {
  const value = ref<string>("threads");
  const w = mount(defineComponent(() => () => h(SegmentedTabs, { items: ITEMS, ariaLabel: "项目概览", modelValue: value.value, "onUpdate:modelValue": (v: string) => (value.value = v) })));
  return { w, value };
}

afterEach(() => {
  asPlatform("desktop");
  delete (window as { agentTeamsHost?: unknown }).agentTeamsHost;
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("SegmentedTabs", () => {
  it("iOS: a sliding thumb on the track and a selection tap", async () => {
    asPlatform("ios");
    const tap = vi.fn();
    (window as { agentTeamsHost?: unknown }).agentTeamsHost = { haptic: tap };
    const { w, value } = mountTabs();
    expect(w.get("[role=tablist]").attributes("data-segmented")).toBe("ios");
    const left = () => (w.get("[aria-hidden=true]").element as HTMLElement).style.left;
    const first = left();
    expect(first).toContain("2px");
    await w.findAll("[role=tab]")[2].trigger("click");
    expect(value.value).toBe("schedules");
    expect(tap).toHaveBeenCalledWith("selection");
    await nextTick();
    expect(left()).not.toBe(first);
    expect(w.findAll("[role=tab]").map((t) => t.attributes("aria-selected"))).toEqual(["false", "false", "true"]);
  });

  it("Android: Material tabs with an underline; tapping the active tab does nothing", async () => {
    asPlatform("android");
    const { w, value } = mountTabs();
    expect(w.get("[role=tablist]").attributes("data-segmented")).toBe("android");
    expect(w.get("[aria-hidden=true]").classes()).toContain("h-[3px]");
    await w.findAll("[role=tab]")[0].trigger("click");
    expect(value.value).toBe("threads");
    await w.findAll("[role=tab]")[1].trigger("click");
    expect(value.value).toBe("library");
  });

  it("desktop: the pill switch, no thumb", () => {
    const { w } = mountTabs();
    expect(w.get("[role=tablist]").attributes("data-segmented")).toBe("desktop");
    expect(w.find("[aria-hidden=true]").exists()).toBe(false);
    expect(w.findAll("[role=tab]")[0].classes()).toContain("bg-panel");
  });
});

describe("switchableProjects", () => {
  const p = (id: string, patch: Partial<ProjectView> = {}) => ({ id, name: id, description: "", repos: [], archived: false, pinned: false, created_at: "2026-12-01T00:00:00Z", ...patch }) as ProjectView;
  it("keeps the stable order, drops archived projects except the current one and filters by name / description / repo", () => {
    const list = [p("b", { sort_order: 2 }), p("old", { archived: true }), p("a", { sort_order: 1 }), p("pin", { pinned: true, sort_order: 9, description: "billing" })];
    expect(switchableProjects(list, "a", "").map((x) => x.id)).toEqual(["pin", "a", "b"]);
    expect(switchableProjects(list, "old", "").map((x) => x.id)).toEqual(["pin", "old", "a", "b"]);
    expect(switchableProjects(list, "a", "bill").map((x) => x.id)).toEqual(["pin"]);
  });
});

describe("SegmentedTabs fit", () => {
  it("draws the active tab itself instead of the thumb, whose place assumes equal shares", () => {
    for (const p of ["ios", "android"] as const) {
      asPlatform(p);
      const at = (fit: boolean) => mount(defineComponent(() => () => h(SegmentedTabs, { items: ITEMS, ariaLabel: "x", modelValue: "threads", fit })));
      expect(at(false).find("[aria-hidden=true]").exists()).toBe(true);
      expect(at(true).find("[aria-hidden=true]").exists()).toBe(false);
      expect(at(true).get("[role=tablist]").classes()).toContain("flex");
      expect(at(true).get("[role=tablist]").classes()).not.toContain("grid");
    }
  });
});

describe("ProjectSwitcher on a phone", () => {
  it("shows a project's goal under its name, the old one-line description only without one", async () => {
    vi.spyOn(window, "matchMedia").mockImplementation((q) => ({ matches: true, media: q, addEventListener: () => {}, removeEventListener: () => {} }) as unknown as MediaQueryList);
    const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity } } });
    const list = [project("p1", { goal: "按席位订阅", description: "旧简介" }), project("p2", { description: "只有简介" }), project("p3")];
    qc.setQueryData(keys.projects, list);
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
    const w = mount(ProjectSwitcher, { props: { project: list[0]! }, global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
    await w.get("[data-project-capsule]").trigger("click");
    await flushPromises();
    expect([...document.querySelectorAll("[data-project-about]")].map((e) => e.textContent)).toEqual(["按席位订阅", "只有简介"]);
    w.unmount();
  });
});

describe("overviewPlace", () => {
  const place = (width: number, height: number, platform: Platform, panelFits = width >= 1024, segments?: { x: number; y: number; width: number; height: number }[]) =>
    overviewPlace(navModeOf(paneOf({ width, height, segments }), platform), panelFits);
  it("follows the shell's navigation mode: column beside the rail, the desktop panel, else a sheet", () => {
    expect(place(402, 874, "ios")).toBe("sheet");
    expect(place(874, 402, "ios")).toBe("sheet"); // short landscape iPhone: one column, tab bar
    expect(place(915, 412, "android")).toBe("sheet"); // short landscape Android: rail without the list
    expect(place(820, 1180, "ios")).toBe("column");
    expect(place(1440, 900, "desktop")).toBe("panel");
    const book = [{ x: 0, y: 0, width: 420, height: 800 }, { x: 440, y: 0, width: 420, height: 800 }];
    expect(place(860, 800, "android", false, book)).toBe("column"); // across a hinge: the list segment, whatever the width
    const tabletop = [{ x: 0, y: 0, width: 1104, height: 426 }, { x: 0, y: 458, width: 1104, height: 426 }];
    expect(place(1104, 884, "android", false, tabletop)).toBe("column"); // below the fold
  });
});

describe("ProjectShell list column", () => {
  async function mountShell(width: number, path: string, height = 900) {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: width });
    Object.defineProperty(window, "innerHeight", { configurable: true, value: height });
    window.dispatchEvent(new Event("resize"));
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response("[]", { status: 200, headers: { "Content-Type": "application/json" } }));
    const { default: ProjectShell } = await import("@/components/shell/ProjectShell.vue");
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/projects/:pid", component: { render: () => null } }, { path: "/:p(.*)*", component: { render: () => null } }] });
    await router.push(path);
    const ShellFrame = defineComponent((_, { slots }) => () => h("div", slots.nav?.()));
    const w = mount(ProjectShell, {
      props: { me: { id: "u1" } as never, overview: OverviewPane },
      global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient({ defaultOptions: { queries: { retry: false } } }) }], router] as never[], stubs: { ShellFrame, ProjectSidebar: { template: "<nav data-project-sidebar />" } } },
    });
    await flushPromises();
    return { w, router };
  }

  it("medium windows show the project's overview (tab from ?sheet=) instead of the project list", async () => {
    const { w, router } = await mountShell(800, "/projects/p1?sheet=library");
    expect(w.find("[data-project-sidebar]").exists()).toBe(false);
    const column = w.get("[data-overview-column]");
    expect(column.find('[role=tab][aria-selected="true"]').text()).toBe("资料库");
    expect(column.find('header a[href="/projects"]').exists()).toBe(true);
    await router.push("/projects/p1?sheet=schedules");
    await flushPromises();
    expect(column.find('[role=tab][aria-selected="true"]').text()).toBe("定时任务");
  });

  it("a tab picked in the column moves ?sheet= once it is in the address (the header's 资料库 follows it), else leaves the address alone", async () => {
    const { w, router } = await mountShell(800, "/projects/p1?sheet=library");
    await w.get("[data-overview-column]").findAll("[role=tab]").find((t) => t.text() === "任务")!.trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.query).toEqual({ sheet: "threads" });
    const plain = await mountShell(800, "/projects/p1");
    await plain.w.get("[data-overview-column]").findAll("[role=tab]").find((t) => t.text() === "定时任务")!.trigger("click");
    await flushPromises();
    expect(plain.router.currentRoute.value.query).toEqual({});
    expect(plain.w.get('[data-overview-column] [role=tab][aria-selected="true"]').text()).toBe("定时任务");
  });

  it("wide windows and pages outside a project keep the project list; a short landscape phone has no column", async () => {
    expect((await mountShell(1280, "/projects/p1")).w.find("[data-project-sidebar]").exists()).toBe(true);
    expect((await mountShell(800, "/projects")).w.find("[data-project-sidebar]").exists()).toBe(true);
    asPlatform("ios");
    const short = (await mountShell(874, "/projects/p1", 402)).w;
    expect(short.find("[data-overview-column]").exists()).toBe(false);
  });
});
