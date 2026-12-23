// @vitest-environment jsdom
// "返回" (lib/back, BackLink): back where the user came from in this app, else up to the fallback page.
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h } from "vue";
import { createRouter, createWebHistory, type Router } from "vue-router";
import BackLink from "@/components/common/BackLink.vue";
import { cameFromApp, goBack, goBackIf } from "@/lib/back";

const stub = (state: unknown) => ({ back: vi.fn(), replace: vi.fn(async () => undefined), options: { history: { state } } }) as unknown as Router;

describe("goBack", () => {
  it("goes back one entry when the previous one is a page of this app", () => {
    const r = stub({ back: "/projects/p1/threads/3?panel=library", current: "/projects/p1/deliverables/d1" });
    goBack(r, "/projects/p1/deliverables");
    expect(r.back).toHaveBeenCalledOnce();
    expect(r.replace).not.toHaveBeenCalled();
  });
  it("replaces this page with the fallback when it was opened directly", () => {
    for (const state of [{ back: null, current: "/projects/p1/deliverables/d1" }, null, {}]) {
      const r = stub(state);
      goBack(r, "/projects/p1/deliverables");
      expect(r.back).not.toHaveBeenCalled();
      expect(r.replace).toHaveBeenCalledWith("/projects/p1/deliverables");
    }
  });
  it("reads vue-router's history.state.back", () => {
    expect(cameFromApp({ back: "/projects/p1" })).toBe(true);
    expect(cameFromApp({ back: null })).toBe(false);
    expect(cameFromApp(undefined)).toBe(false);
  });
});

describe("leaving a page whose iframe has navigated (a prototype in the deliverable viewer)", () => {
  const THREAD = "/projects/p1/threads/3?panel=library#m7";
  const PREVIEW = "/projects/p1/deliverables/d1";
  const Page = defineComponent({ render: () => h("div") });
  afterEach(() => {
    vi.unstubAllGlobals();
    document.body.innerHTML = "";
  });
  /** On the preview, opened from the thread. */
  async function setup(frame = "") {
    window.history.replaceState(null, "", "/");
    const router = createRouter({ history: createWebHistory(), routes: [{ path: "/:rest(.*)*", component: Page }] });
    for (const to of ["/projects/p1", THREAD, PREVIEW]) await router.push(to);
    document.body.innerHTML = frame;
    return { router, back: vi.spyOn(router, "back"), replace: vi.spyOn(router, "replace") };
  }
  const at = (router: Router, path: string) => vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe(path));
  const calls: [string, (router: Router, fallback: string) => void][] = [
    ["goBack", goBack],
    ["goBackIf", (router, fallback) => goBackIf(router, fallback, () => true)],
  ];

  describe.each(calls)("%s", (_name, go) => {
    it("walks this page's own entries with the Navigation API, whose rejections stay handled", async () => {
      const unhandled = vi.fn();
      process.on("unhandledRejection", unhandled);
      const nav = { canGoBack: true, back: vi.fn(() => ({ committed: Promise.reject(new Error("aborted")), finished: Promise.reject(new Error("aborted")) })) };
      vi.stubGlobal("navigation", nav);
      const { router, back, replace } = await setup("<iframe></iframe>");
      go(router, "/projects/p1/deliverables");
      await new Promise((r) => setTimeout(r, 10));
      process.off("unhandledRejection", unhandled);
      expect(nav.back).toHaveBeenCalledOnce();
      expect(back).not.toHaveBeenCalled();
      expect(replace).not.toHaveBeenCalled();
      expect(unhandled).not.toHaveBeenCalled();
    });
    it("without it, replaces the preview with the thread, whose own back then goes up and not to the preview", async () => {
      const { router, back } = await setup("<iframe></iframe>");
      go(router, "/projects/p1/deliverables");
      await at(router, THREAD);
      expect(back).not.toHaveBeenCalled();
      expect(cameFromApp(router.options.history.state)).toBe(false);
      document.body.innerHTML = "";
      go(router, "/projects/p1");
      await at(router, "/projects/p1");
    });
    it.each([["no iframe", ""], ["only an inert thumbnail", '<iframe aria-hidden="true"></iframe>']])("goes through the history with %s", async (_case, frame) => {
      const { router, back, replace } = await setup(frame);
      go(router, "/projects/p1/deliverables");
      expect(back).toHaveBeenCalledOnce();
      expect(replace).not.toHaveBeenCalled();
      await at(router, THREAD);
    });
  });
});

describe("BackLink", () => {
  const Page = defineComponent({ render: () => h("div") });
  async function setup(...visits: string[]) {
    window.history.replaceState(null, "", "/");
    const router = createRouter({ history: createWebHistory(), routes: [{ path: "/:rest(.*)*", component: Page }] });
    for (const to of visits) await router.push(to);
    const w = mount(BackLink, { props: { fallback: "/projects/p1/deliverables" }, slots: { default: "←" }, global: { plugins: [router] } });
    return { router, link: w.find("a") };
  }
  const settle = async (router: Router, path: string) => vi.waitFor(() => expect(router.currentRoute.value.fullPath).toBe(path));

  it("is a link to the fallback (middle click / new window open the parent page)", async () => {
    const { link } = await setup("/projects/p1/deliverables/d1");
    expect(link.attributes("href")).toBe("/projects/p1/deliverables");
  });
  it("goes back to the thread the user came from, with its panel", async () => {
    const { router, link } = await setup("/projects/p1/threads/3?panel=library", "/projects/p1/deliverables/d1");
    await link.trigger("click", { button: 0 });
    await settle(router, "/projects/p1/threads/3?panel=library");
  });
  it("opened directly: replaces it with the fallback", async () => {
    const { router, link } = await setup("/projects/p1/deliverables/d1");
    const length = window.history.length;
    await link.trigger("click", { button: 0 });
    await settle(router, "/projects/p1/deliverables");
    expect(window.history.length).toBe(length);
  });
  it("leaves modified clicks to the browser", async () => {
    const { router, link } = await setup("/projects/p1/threads/3", "/projects/p1/deliverables/d1");
    link.element.addEventListener("click", (e) => e.preventDefault()); // jsdom cannot open the new window
    await link.trigger("click", { button: 0, ctrlKey: true });
    await flushPromises();
    expect(router.currentRoute.value.fullPath).toBe("/projects/p1/deliverables/d1");
  });
});
