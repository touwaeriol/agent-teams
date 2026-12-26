// @vitest-environment jsdom
// #107 P1b: the shell's navigation by window (lib/navigation navModeOf): phones get the tab bar (none on chat and
// full-screen pages) and no drawer, medium windows a rail beside the list column, desktop keeps its sidebar as it was.
// Tabs replace rather than push, the current tab goes back to its first page, the inbox tab carries the waiting count,
// and the back button walks up to the parent page.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it } from "vitest";
import { defineComponent, h, onMounted } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { keys } from "@/api/queries";
import NavButton from "@/components/shell/NavButton.vue";
import ShellFrame from "@/components/shell/ShellFrame.vue";
import { settingsGroups } from "@/components/shell/settingsPages";
import SettingsNav from "@/components/shell/SettingsNav.vue";
import { largeTitleAt } from "@/lib/largeTitle";
import Me from "@/pages/Me.vue";
import { trackPane } from "@/lib/layout";

let mounts = 0;
const Page = defineComponent({
  setup: () => {
    onMounted(() => mounts++);
    return () => h("div", { "data-page": "" }, [h(NavButton)]);
  },
});

type Seg = { x: number; y: number; width: number; height: number };
function resize(width: number, height = 900, segments: Seg[] | null = null) {
  Object.assign(window, { innerWidth: width, innerHeight: height, viewport: { segments } });
  trackPane(window);
  window.dispatchEvent(new Event("resize"));
}

async function setup(path: string, width: number, page: unknown = Page) {
  resize(width);
  mounts = 0;
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: "/projects/:pid", component: Page, meta: { chat: true } },
      { path: "/projects/:pid/deliverables/:id", component: Page, meta: { full: true } },
      { path: "/:any(.*)", component: page as never },
    ],
  });
  await router.push(path);
  const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
  qc.setQueryData(keys.me, { id: "u1", email: "ann@example.com", display_name: "Ann", role: "admin" });
  qc.setQueryData(keys.nodes, []);
  qc.setQueryData(keys.sessions, []);
  qc.setQueryData(keys.projects, [
    { id: "p1", kind: "project", waiting: 2, archived: false },
    { id: "p2", kind: "project", waiting: 3, archived: false },
    { id: "p3", kind: "project", waiting: 9, archived: true },
  ]);
  const Host = defineComponent(() => () => h(ShellFrame, null, { nav: () => h("nav", { "data-list": "" }) }));
  const w = mount(Host, { global: { plugins: [router, [VueQueryPlugin, { queryClient: qc }], ElementPlus] as never[] }, attachTo: document.body });
  await flushPromises();
  return { w, router };
}

afterEach(() => {
  document.body.innerHTML = "";
  resize(1024, 768);
});

describe("ShellFrame by window", () => {
  it("phones: the tab bar under the page, no drawer, no list column", async () => {
    const { w } = await setup("/projects", 390);
    expect(w.find("[data-drawer]").exists()).toBe(false);
    expect(w.find("[data-list]").exists()).toBe(false);
    expect(w.find("[data-nav-rail]").exists()).toBe(false);
    expect(w.get("[data-main]").attributes()).not.toHaveProperty("data-single"); // the root carries it
    expect(w.find("[data-single]").exists()).toBe(true);
    const tabs = w.findAll("[data-tab-bar] [data-tab]");
    expect(tabs.map((t) => t.attributes("data-tab"))).toEqual(["projects", "inbox", "me"]);
    expect(w.get('[data-tab="projects"]').attributes("aria-current")).toBe("page");
    expect(w.get('[data-tab="inbox"] [data-nav-badge]').text()).toBe("5"); // archived projects do not count
    // The tab bar pads for the home indicator, so the page column does not.
    expect(w.get("[data-main]").classes()).not.toContain("pb-safe");
    expect(w.get("[data-tab-bar]").classes()).toContain("pb-safe");
    w.unmount();
  });

  it("a short (landscape) window puts the label beside the icon with room for the badge", async () => {
    const { w } = await setup("/projects", 667);
    resize(667, 375);
    await flushPromises();
    const inbox = w.get('[data-tab="inbox"]').classes();
    expect(inbox).toEqual(expect.arrayContaining(["flex-row", "gap-3.5"]));
    expect(inbox).not.toContain("gap-0.5"); // a merged later gap used to cancel the room
    expect(w.find('[data-tab="inbox"] [data-nav-badge]').exists()).toBe(true);
    w.unmount();
  });

  it("hides the tab bar on chat pages and full-screen pages", async () => {
    for (const path of ["/projects/p1", "/projects/p1/deliverables/d1"]) {
      const { w } = await setup(path, 390);
      expect(w.find("[data-tab-bar]").exists()).toBe(false);
      expect(w.get("[data-main]").classes()).toContain("pb-safe");
      w.unmount();
    }
  });

  it("medium: the rail, then the list column, then the page", async () => {
    const { w } = await setup("/inbox", 820);
    const columns = w.get("[data-main]").element.parentElement!.children;
    expect([...columns].map((c) => (c as HTMLElement).dataset)).toMatchObject([{ navRail: "" }, { shellNav: "" }, { main: "" }]);
    expect(w.get('[data-nav-rail] [data-tab="inbox"]').attributes("aria-current")).toBe("page");
    expect(w.find("[data-tab-bar]").exists()).toBe(false);
    expect(w.find("[data-single]").exists()).toBe(false);
    // The rail pads for the left inset; the list beside it does not pad again.
    expect(w.get("[data-shell-nav]").classes()).not.toContain("pl-safe");
    w.unmount();
  });

  it("desktop keeps its sidebar column exactly as before", async () => {
    const { w } = await setup("/projects", 1280);
    expect(w.find("[data-nav-rail]").exists()).toBe(false);
    expect(w.find("[data-tab-bar]").exists()).toBe(false);
    expect(w.get("[data-shell-nav]").classes()).toEqual(["flex", "h-full", "flex-col", "bg-sidebar", "pb-safe", "pt-safe", "pl-safe"]);
    expect(w.get("[data-shell-nav]").attributes("style")).toBeUndefined();
    expect(w.get("[data-main]").classes()).toEqual(expect.arrayContaining(["relative", "flex", "flex-1", "flex-col", "bg-background", "pb-safe", "pr-safe", "pt-safe"]));
    expect(w.get("[data-main]").classes()).not.toContain("pl-safe");
    w.unmount();
  });
});

describe("ShellFrame across a hinge", () => {
  const book: Seg[] = [{ x: 0, y: 0, width: 540, height: 720 }, { x: 574, y: 0, width: 540, height: 720 }];
  const tabletop: Seg[] = [{ x: 0, y: 0, width: 1104, height: 426 }, { x: 0, y: 458, width: 1104, height: 426 }];

  it("side by side: the list and the tab bar fill the left segment, the page starts after the hinge", async () => {
    const { w } = await setup("/projects/p1", 390);
    resize(1114, 720, book);
    await flushPromises();
    const nav = w.get("[data-shell-nav]");
    expect(nav.find("[data-list]").exists()).toBe(true);
    expect(nav.find("[data-tab-bar]").exists()).toBe(true); // under the list, even on a chat page
    expect(w.find("[data-nav-rail]").exists()).toBe(false);
    expect((nav.element as HTMLElement).style.width).toBe("540px");
    const main = w.get("[data-main]").element as HTMLElement;
    expect([main.style.width, main.style.marginLeft]).toEqual(["540px", "34px"]);
    expect(w.get("[data-main]").find("[data-tab-bar]").exists()).toBe(false);
    w.unmount();
  });

  it("stacked (table-top): the page on top, the list and the tab bar below the fold", async () => {
    const { w } = await setup("/projects/p1", 390);
    resize(1104, 884, tabletop);
    await flushPromises();
    const main = w.get("[data-main]").element as HTMLElement;
    expect([main.style.order, main.style.height]).toEqual(["-1", "426px"]);
    const nav = w.get("[data-shell-nav]").element as HTMLElement;
    expect([nav.style.height, nav.style.marginTop]).toEqual(["426px", "32px"]);
    expect(w.get("[data-shell-nav]").classes()).not.toContain("pt-safe"); // the bottom screen has no status bar
    expect(w.get("[data-shell-nav]").find("[data-tab-bar]").exists()).toBe(true);
    w.unmount();
  });

  it("folding, unfolding, rotating and resizing keep the page mounted, with its scroll and its input", async () => {
    const { w } = await setup("/projects/p1", 390);
    const input = document.createElement("textarea");
    w.get("[data-page]").element.append(input);
    input.value = "draft";
    const scroller = w.get("[data-scroller]").element;
    scroller.scrollTop = 120;
    for (const [width, height, segs] of [[884, 1104, null], [1114, 720, book], [1104, 884, tabletop], [1366, 1024, null], [660, 1024, null], [390, 844, null]] as const) {
      resize(width, height, segs as Seg[] | null);
      await flushPromises();
    }
    expect(mounts).toBe(1);
    expect(w.get("[data-page] textarea").element).toBe(input);
    expect(input.value).toBe("draft");
    expect(w.get("[data-scroller]").element).toBe(scroller);
    expect(scroller.scrollTop).toBe(120);
    w.unmount();
  });
});

describe("tabs and back", () => {
  it("a tab opens its first page in place; the current tab returns to its first page", async () => {
    const { w, router } = await setup("/settings/team", 390);
    expect(w.get('[data-tab="me"]').attributes("aria-current")).toBe("page");
    await w.get('[data-tab="inbox"]').trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/inbox");
    await router.push("/settings/nodes");
    await w.get('[data-tab="me"]').trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/me");
    expect(mounts).toBeGreaterThan(0);
    w.unmount();
  });

  it("the back button goes up to the parent page and is absent on a tab's first page", async () => {
    const { w, router } = await setup("/projects/p1/threads/3/tasks", 390);
    const back = w.get("[data-page] [data-back-button]");
    expect(back.classes()).toEqual(expect.arrayContaining(["hidden", "single:flex"]));
    await back.trigger("click");
    await flushPromises();
    expect(router.currentRoute.value.path).toBe("/projects/p1/overview");
    await router.push("/projects");
    await flushPromises();
    expect(w.find("[data-back-button]").exists()).toBe(false);
    w.unmount();
  });
});

describe("largeTitleAt", () => {
  it("fades the small title in over 40px of scroll and stretches the large one when pulled down", () => {
    expect(largeTitleAt(0)).toEqual({ progress: 0, scale: 1 });
    expect(largeTitleAt(20).progress).toBe(0.5);
    expect(largeTitleAt(400).progress).toBe(1);
    expect(largeTitleAt(-30).scale).toBeCloseTo(1.05);
    expect(largeTitleAt(-500).scale).toBeCloseTo(1.1);
  });
});

describe("settings pages on phones", () => {
  it("我的 lists every settings and admin page in the one-column layout, from SettingsNav's own list", async () => {
    const pages = settingsGroups(true).flatMap((g) => g.items.map((i) => i.to));
    expect(settingsGroups(false).map((g) => g.title)).toEqual(["用户设置"]);
    const nav = mount(SettingsNav, { props: { me: { id: "u1", email: "a@b.c", role: "admin" } as never }, global: { plugins: [createRouter({ history: createMemoryHistory(), routes: [{ path: "/:a(.*)", component: Page }] })] } });
    expect(nav.findAll("a[title]").map((a) => a.attributes("href"))).toEqual(pages);

    const phone = await setup("/me", 390, Me);
    const listed = phone.w.findAll("[data-me-section] a").map((a) => a.attributes("href"));
    expect(listed).toEqual(pages);
    phone.w.unmount();

    const wide = await setup("/me", 1280, Me);
    expect(wide.w.findAll("[data-me-section] a").length).toBeLessThan(pages.length); // the short account list
    wide.w.unmount();
  });
});

describe("settings pages pushed from 我的 (t29)", () => {
  it("Appearance: NavBar back to 我的, grouped cards, text size and reduced motion", async () => {
    localStorage.clear();
    const { default: Appearance } = await import("@/pages/settings/Appearance.vue");
    const { w } = await setup("/settings/appearance", 390, Appearance);
    expect(w.get("main").classes()).toContain("at-settings");
    const bar = w.get("[data-mobile-topbar]");
    expect(bar.text()).toContain("外观与账号");
    expect(bar.get("[data-back-button]").attributes("aria-label")).toBe("我的");
    expect(w.get("main h1").classes()).toContain("single:hidden");

    await w.findAll("[data-font-scale] label").find((l) => l.text() === "特大")!.trigger("click");
    expect(localStorage.getItem("fontScale")).toBe("1.35");
    expect(document.documentElement.style.getPropertyValue("--fs-user")).toBe("1.35");
    await w.findAll("[data-font-scale] label").find((l) => l.text() === "标准")!.trigger("click");
    expect(localStorage.getItem("fontScale")).toBeNull();

    await w.findAll("[data-motion-choice] label").find((l) => l.text() === "开")!.trigger("click");
    expect(document.documentElement.dataset.motion).toBe("reduce");
    expect(localStorage.getItem("motion")).toBe("reduce");
    await w.findAll("[data-motion-choice] label").find((l) => l.text() === "跟随系统")!.trigger("click");
    expect(localStorage.getItem("motion")).toBeNull();
    w.unmount();
  });
});
