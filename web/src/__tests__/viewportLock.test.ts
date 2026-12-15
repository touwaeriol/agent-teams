// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h, ref } from "vue";
import { createMemoryHistory, createRouter, START_LOCATION, type RouteLocationNormalized } from "vue-router";
import { keys } from "@/api/queries";
import ScrollPage from "@/components/shell/ScrollPage.vue";
import ShellFrame from "@/components/shell/ShellFrame.vue";
import { HOST_DISPLAY_EVENT } from "@/lib/host";
import { trackPane } from "@/lib/layout";
import { createMainScroll } from "@/lib/mainScroll";
import { applyViewportBox, keyboardBox, trackVisualViewport } from "@/lib/visualViewport";

function resize(width: number, height = 844) {
  Object.assign(window, { innerWidth: width, innerHeight: height, viewport: { segments: null } });
  trackPane(window);
  window.dispatchEvent(new Event("resize"));
}

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  applyViewportBox(document.documentElement, null);
  document.body.innerHTML = "";
  resize(1024, 768);
});

describe("root viewport and sheet CSS locks", () => {
  it("locks html, body and #app without creating a root scrollable #app container", () => {
    const base = readFileSync(resolve(__dirname, "../styles/base.css"), "utf8");
    expect(base).toMatch(/html,\s*body\s*\{[^}]*overflow:\s*hidden;[^}]*overscroll-behavior:\s*none;/);
    expect(base).toMatch(/#app\s*\{[^}]*overflow:\s*hidden;[^}]*overscroll-behavior:\s*none;/);
    expect(base).not.toMatch(/#app\s*\{[^}]*overflow-y:\s*auto/);
  });

  it("prevents horizontal drag in BottomSheet body and avoids min-h-full stacking in ProjectList", () => {
    const sheetCss = readFileSync(resolve(__dirname, "../components/common/BottomSheet.vue"), "utf8");
    expect(sheetCss).toMatch(/\.at-sheet-body\s*\{[^}]*overflow-x:\s*hidden;/);

    const projectList = readFileSync(resolve(__dirname, "../components/app/projects/ProjectList.vue"), "utf8");
    expect(projectList).toContain('class="flex flex-1 flex-col pb-6"');
    expect(projectList).not.toContain("min-h-full");
  });
});

describe("ScrollPage fixed header and inner scroller", () => {
  it("keeps [data-mobile-topbar] outside [data-page-scroller] while driving largeTitle opacity and pull-down scale from [data-page-scroller]", async () => {
    const frames: FrameRequestCallback[] = [];
    vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => frames.push(cb));

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/projects", component: { render: () => null } }],
    });
    await router.push("/projects");

    const w = mount(
      defineComponent({
        render: () =>
          h("div", { "data-single": "", "data-main": "" }, [
            h(ScrollPage, { title: "项目", large: true }, { default: () => h("div", { "data-body": "" }, "列表内容") }),
          ]),
      }),
      { global: { plugins: [router] }, attachTo: document.body },
    );
    await flushPromises();

    const bar = w.get("[data-mobile-topbar]").element as HTMLElement;
    const scroller = w.get("[data-page-scroller]").element as HTMLElement;
    const largeTitles = w.findAll("[data-large-title]");

    // Top bar sits above and outside [data-page-scroller]; only one large title is rendered inside [data-page-scroller].
    expect(bar.closest("[data-page-scroller]")).toBeNull();
    expect(Boolean(bar.compareDocumentPosition(scroller) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);
    expect(scroller.classList).toContain("overflow-y-auto");
    expect(scroller.classList).toContain("overflow-x-hidden");
    expect(scroller.classList).toContain("overscroll-y-contain");
    expect(largeTitles).toHaveLength(1);
    const largeTitle = largeTitles[0]!.element as HTMLElement;
    expect(scroller.contains(largeTitle)).toBe(true);

    const smallTitle = bar.querySelector("span") as HTMLElement;
    expect(smallTitle.style.opacity).toBe("0");
    expect(largeTitle.style.transform).toBe("");

    // Scroll down 20px -> small title opacity 0.5; scroll down 48px -> collapsed (opacity 1)
    let scrollTop = 20;
    Object.defineProperty(scroller, "scrollTop", { configurable: true, get: () => scrollTop });
    scroller.dispatchEvent(new Event("scroll"));
    while (frames.length) frames.shift()!(0);
    await flushPromises();
    expect(smallTitle.style.opacity).toBe("0.5");

    scrollTop = 48;
    scroller.dispatchEvent(new Event("scroll"));
    while (frames.length) frames.shift()!(0);
    await flushPromises();
    expect(smallTitle.style.opacity).toBe("1");

    // Negative rubber-band pull-down (-30px) -> largeTitle stretches inside scroller, topbar stays outside
    scrollTop = -30;
    scroller.dispatchEvent(new Event("scroll"));
    while (frames.length) frames.shift()!(0);
    await flushPromises();
    expect(smallTitle.style.opacity).toBe("0");
    expect(largeTitle.style.transform).toBe("scale(1.05)");
    expect(bar.closest("[data-page-scroller]")).toBeNull();

    w.unmount();
  });

  it("mainScroll remembers and restores [data-page-scroller] offset across history entries", () => {
    const state = { position: 0 };
    const s = createMainScroll(() => state);
    const outer = document.createElement("div");
    const inner = document.createElement("div");
    inner.setAttribute("data-page-scroller", "");
    outer.append(inner);

    mount(defineComponent({ setup: () => (s.useMainScroller(ref(outer)), () => h("div")) }));
    const at = (path: string) => ({ path, query: {}, hash: "" }) as unknown as RouteLocationNormalized;

    s.behavior(at("/me"), START_LOCATION, null);
    inner.scrollTop = 420;
    s.remember();
    state.position = 1;
    s.behavior(at("/settings/nodes"), at("/me"), null);
    expect(inner.scrollTop).toBe(0);

    inner.scrollTop = 90;
    s.remember();
    state.position = 0;
    s.behavior(at("/me"), at("/settings/nodes"), { left: 0, top: 0 });
    expect(inner.scrollTop).toBe(420);
  });
});

describe("ShellFrame scroller overflow rules by route meta", () => {
  it("uses overflow-hidden on chat and full routes, and overflow-x-hidden + overscroll-none on regular routes; always opaque", async () => {
    resize(390, 844);
    const Dummy = defineComponent({ render: () => h("div") });
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: "/projects", component: Dummy },
        { path: "/projects/:pid", component: Dummy, meta: { chat: true } },
        { path: "/projects/:pid/deliverables/:id", component: Dummy, meta: { full: true } },
      ],
    });
    await router.push("/projects");
    const qc = new QueryClient({ defaultOptions: { queries: { staleTime: Infinity, retry: false } } });
    qc.setQueryData(keys.me, { id: "u1", email: "a@b.c", display_name: "A", role: "admin" });
    qc.setQueryData(keys.projects, []);

    const Host = defineComponent(() => () => h(ShellFrame, null, { nav: () => h("nav") }));
    const w = mount(Host, { global: { plugins: [router, [VueQueryPlugin, { queryClient: qc }], ElementPlus] as never[] }, attachTo: document.body });
    await flushPromises();

    expect(w.get("[data-main]").classes()).toContain("overflow-hidden");
    expect(w.get("[data-scroller]").classes()).toEqual(expect.arrayContaining(["overflow-y-auto", "overflow-x-hidden", "overscroll-none"]));
    // Opaque: the push / pop snapshot of the page must hide the page it slides over.
    expect(w.get("[data-scroller]").classes()).toContain("bg-background");

    await router.push("/projects/p1");
    await flushPromises();
    expect(w.get("[data-scroller]").classes()).toContain("overflow-hidden");
    expect(w.get("[data-scroller]").classes()).not.toContain("overflow-y-auto");

    await router.push("/projects/p1/deliverables/d1");
    await flushPromises();
    expect(w.get("[data-scroller]").classes()).toContain("overflow-hidden");
    expect(w.get("[data-scroller]").classes()).not.toContain("overflow-y-auto");

    w.unmount();
  });
});

describe("visualViewport iOS overlay lock and window scroll reset", () => {
  it("returns top: 0 when keyboard.overlays is true even if visualViewport.offsetTop > 0", () => {
    expect(keyboardBox(852, { height: 852, offsetTop: 54, scale: 1 }, { height: 336, overlays: true })).toEqual({
      top: 0,
      height: 516,
    });
  });

  it("resets window scrollTo(0, 0) when keyboard closes and after focusout settles", () => {
    vi.useFakeTimers();
    const vv = Object.assign(new EventTarget(), { height: 852, offsetTop: 0, scale: 1 });
    const keyboard = { height: 0, overlays: true };
    const scrollTo = vi.fn((x: number, y: number) => {
      win.scrollX = x;
      win.scrollY = y;
    });
    const win = Object.assign(new EventTarget(), {
      innerHeight: 852,
      scrollX: 0,
      scrollY: 0,
      scrollTo,
      visualViewport: vv,
      document,
      agentTeamsHost: { display: () => ({ keyboard }) },
    }) as unknown as Window & { scrollX: number; scrollY: number };

    const stop = trackVisualViewport(win);

    // Open overlay keyboard with transient offsetTop & accidental window scroll -> top stays 0 and window resets
    keyboard.height = 336;
    vv.offsetTop = 32;
    win.scrollY = 24;
    win.dispatchEvent(new Event(HOST_DISPLAY_EVENT));
    expect(document.documentElement.style.getPropertyValue("--vv-top")).toBe("0px");
    expect(document.documentElement.style.getPropertyValue("--vv-height")).toBe("516px");
    expect(scrollTo).toHaveBeenCalledWith(0, 0);
    scrollTo.mockClear();

    // Close keyboard while window scrolled -> resets to (0, 0)
    keyboard.height = 0;
    vv.offsetTop = 0;
    win.scrollY = 18;
    win.dispatchEvent(new Event(HOST_DISPLAY_EVENT));
    expect(document.documentElement.dataset.keyboard).toBeUndefined();
    expect(scrollTo).toHaveBeenCalledWith(0, 0);
    scrollTo.mockClear();

    // Mobile browser focusout leaves stray scrollY -> delayed update resets window scroll
    delete (win as { agentTeamsHost?: unknown }).agentTeamsHost;
    win.scrollY = 40;
    win.dispatchEvent(new Event("focusout"));
    expect(scrollTo).not.toHaveBeenCalled();
    vi.advanceTimersByTime(100);
    expect(scrollTo).toHaveBeenCalledWith(0, 0);

    stop();
  });
});
