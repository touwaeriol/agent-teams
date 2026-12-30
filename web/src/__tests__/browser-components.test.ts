// @vitest-environment jsdom
// The employees' browser in the app: when the window comes up by itself, goes away and stays away, also over an open
// dialog; the card of a phone; the request's card in the task; the live picture's keyboard; nothing without a service.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { ref, shallowRef, type Component } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { applyProjectEvent } from "@/api/events";
import { keys } from "@/api/queries";
import type { QuestionView } from "@/api/views";
import BrowserAskCard from "@/components/browser/BrowserAskCard.vue";
import BrowserEntry from "@/components/browser/BrowserEntry.vue";
import BrowserHost from "@/components/browser/BrowserHost.vue";
import BrowserSection from "@/components/browser/BrowserSection.vue";
import LiveStage from "@/components/browser/LiveStage.vue";
import TypeBar from "@/components/browser/TypeBar.vue";
import type { LiveView } from "@/components/browser/useLiveView";
import { looked, viewer } from "@/components/browser/viewer";
import BottomSheet from "@/components/common/BottomSheet.vue";
import { CLOSED } from "@/lib/browser/requests";
import { service } from "@/lib/browser/service";
import type { ViewInput } from "@/lib/browser/wire";

enableAutoUnmount(afterEach);

class Socket {
  static all: Socket[] = [];
  readyState = 1;
  onmessage: ((e: { data: unknown }) => void) | null = null;
  onclose: (() => void) | null = null;
  sent: string[] = [];
  closed = false;
  constructor(readonly url: string) {
    Socket.all.push(this);
  }
  send(text: string) {
    this.sent.push(text);
  }
  close() {
    this.closed = true;
  }
}

let seq = 0;
const tab = (id: string, who: string, own = {}) => ({ id, who, role_title: "测试", title: id, url: `https://${id.toLowerCase()}.example/`, doing: "", busy: false, asking: null, ...own });
const ask = (id: string, target: string, own = {}) => ({
  id: `q:${id}`, kind: "question", project_id: "p1", project_name: "P", thread_no: 14, thread_title: "落地页", conversation_id: "t14", question_id: id, title: `请处理 ${id}`, detail: "", url: "", at: `2026-12-30T01:00:0${++seq}Z`, asker: "a3",
  browser: { browser_id: "b1", target_id: target, what: "login" }, ...own,
});
let state: { waiting: unknown[]; down: boolean; phase: string; tabs: unknown[]; calls: string[]; bodies: unknown[]; settings: Record<string, unknown> };

const BROWSER = () => ({ id: "b1", kind: "project", conversation_id: null, name: "", phase: state.phase, error: "", external: false, setup: { device: "desktop", width: 1280, height: 800 }, tabs: state.tabs });

function serve() {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const path = new URL(req.url).pathname;
    state.calls.push(`${req.method} ${path}`);
    if (req.method !== "GET") state.bodies.push(await req.clone().json().catch(() => null));
    const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
    if (path === "/api/me") return json({ id: "u1" });
    if (path === "/api/me/waiting") return json({ items: state.waiting });
    if (/\/browsers?(\/|$)/.test(path)) {
      if (state.down) return json({ error: "没有启用", code: "browser_unavailable" }, 503);
      if (path.endsWith("/test")) return json({ ok: false, browser: "", error: "连不上：地址没有响应" });
      if (path.startsWith("/api/projects/")) return json(state.settings);
      if (path.endsWith("/open")) state.phase = "live";
      if (path.endsWith("/tabs")) {
        state.tabs = [tab("U1", "", { url: "about:blank" })];
        return json(state.tabs[0], 201);
      }
      if (path.endsWith("/open")) return json({ ...BROWSER(), tabs: state.tabs });
      return json({ default: "project", browsers: [BROWSER()] });
    }
    return json({});
  });
}

const blank = { render: () => null };
let qc: QueryClient;
async function put(c: Component, props: Record<string, unknown> = {}, at = "/projects/p1/threads/14") {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/projects/:pid/:rest(.*)*", component: blank }, { path: "/:p(.*)*", component: blank }] });
  await router.push(at);
  qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const w = mount(c, { props, global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
  await settle();
  return { w, router };
}
async function settle() {
  for (let i = 0; i < 6; i++) await flushPromises();
}
async function waits(...items: unknown[]) {
  state.waiting = items;
  await qc.invalidateQueries({ queryKey: keys.myWaiting });
  await settle();
}
const $ = <T extends HTMLElement>(sel: string) => document.querySelector<T>(sel);
const click = async (sel: string) => {
  $(sel)!.click();
  await settle();
};
const current = () => $("[role=tab][aria-selected=true]")?.dataset.tab;
function screen(width: number) {
  Object.defineProperty(window, "innerWidth", { value: width, configurable: true });
  vi.stubGlobal("matchMedia", (q: string) => {
    const [, side, px] = /(min|max)-width: (\d+)/.exec(q) ?? [];
    return { matches: side === "min" ? width >= Number(px) : side === "max" ? width <= Number(px) : false, addEventListener() {}, removeEventListener() {} };
  });
}

beforeEach(() => {
  document.body.innerHTML = "";
  window.localStorage.clear();
  setActivePinia(createPinia());
  Socket.all = [];
  vi.stubGlobal("WebSocket", Socket);
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  viewer.value = CLOSED;
  looked.clear();
  service.heard();
  state = { waiting: [], down: false, phase: "live", tabs: [tab("T1", "a1"), tab("T3", "a3"), tab("T4", "a4")], calls: [], bodies: [], settings: { default: "project", external_saved: false, external_saved_at: null, sites: [] } };
  screen(1440);
  serve();
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("the window on wide screens", () => {
  it("comes up only when an employee asks, at its tab and without the focus, and goes once that is done", async () => {
    const field = document.createElement("input");
    document.body.append(field);
    await put(BrowserHost);
    expect($("[data-float-window]")).toBeNull();
    field.focus();
    await waits(ask("n1a", "T3"));
    expect($("[data-help]")?.textContent).toContain("请处理 n1a");
    expect(current()).toBe("T3");
    expect(document.activeElement).toBe(field);
    await click("[data-browser-done]");
    expect(state.calls.some((c) => /^POST .*\/questions\/n1a/.test(c))).toBe(true);
    expect(state.bodies).toContainEqual(expect.objectContaining({ answer: "done" }));
    expect($("[data-float-window]")).toBeNull();
  });

  it("one request at a time: the next follows the one that is done", async () => {
    await put(BrowserHost);
    await waits(ask("n2a", "T3"), ask("n2b", "T4"));
    expect(current()).toBe("T3");
    await click("[data-browser-skip]");
    expect(state.bodies).toContainEqual(expect.objectContaining({ answer: "skipped" }));
    expect(current()).toBe("T4");
  });

  it("closed, the same request stays away after a reload; a new one comes up", async () => {
    const { w } = await put(BrowserHost);
    await waits(ask("n3a", "T3"));
    await click("[data-float-window] [data-browser-close]");
    expect($("[data-float-window]")).toBeNull();
    w.unmount();
    setActivePinia(createPinia());
    viewer.value = CLOSED;
    await put(BrowserHost);
    expect($("[data-float-window]")).toBeNull();
    await waits(...state.waiting, ask("n3b", "T4"));
    expect(current()).toBe("T4");
  });

  it("opened by the user it keeps its picture: the request is only said, and stays open after it", async () => {
    await put(BrowserHost);
    viewer.value = { ...CLOSED, on: true, cid: "t14", pid: "p1", key: "T1", shape: "small" } as typeof viewer.value;
    await settle();
    await waits(ask("n4a", "T3"));
    expect(current()).toBe("T1");
    expect($("[data-help-other]")?.textContent).toContain("请处理 n4a");
    await click("[data-help-other]");
    expect(current()).toBe("T3");
    await click("[data-browser-done]");
    expect($("[data-float-window]")).not.toBeNull();
  });

  it("lets the old tab's connection go when another is shown", async () => {
    await put(BrowserHost);
    await waits(ask("n5a", "T3"));
    expect(Socket.all.map((s) => [/tabs\/(\w+)/.exec(s.url)?.[1], s.closed])).toEqual([["T3", false]]);
    await click('[data-tab="T1"]');
    expect(Socket.all.map((s) => [/tabs\/(\w+)/.exec(s.url)?.[1], s.closed])).toEqual([["T3", true], ["T1", false]]);
  });

  it("opens the project's browser nobody used yet, with a tab of the user's own", async () => {
    Object.assign(state, { phase: "idle", tabs: [] });
    await put(BrowserHost);
    viewer.value = { ...CLOSED, on: true, cid: "t14", pid: "p1", key: "", shape: "small" } as typeof viewer.value;
    await settle();
    expect($("[data-browser-note]")?.textContent).toContain("还没有打开网页");
    await click("[data-browser-note]");
    await vi.waitFor(() => expect(current()).toBe("U1"));
    expect(state.calls.filter((c) => c.startsWith("POST"))).toEqual(["POST /api/browsers/b1/open", "POST /api/browsers/b1/tabs"]);
  });

  it("stays usable over an open dialog, and its keys do not close that", async () => {
    await put(BrowserHost);
    const open = ref(true);
    const sheet = mount(BottomSheet, { props: { open: true, "onUpdate:open": (v: boolean) => (open.value = v) } as never, global: { plugins: [ElementPlus] as never[] }, attachTo: document.body });
    await settle();
    await waits(ask("n6a", "T3"));
    const win = $("[data-float-window]")!;
    for (let el: HTMLElement | null = win; el; el = el.parentElement) expect(el.inert ?? false).toBe(false);
    expect(win.classList).toContain("at-float");
    win.querySelector("[data-browser-done]")!.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true }));
    await settle();
    expect(open.value).toBe(true);
    sheet.unmount();
  });
});

describe("phones", () => {
  it("shows a card first; the picture takes the screen when it is tapped, and leaves it once done", async () => {
    screen(390);
    const { router } = await put(BrowserHost);
    await waits(ask("n7a", "T3"));
    expect($("[data-help-prompt]")?.textContent).toContain("请处理 n7a");
    expect($("[data-browser-page]")).toBeNull();
    await click("[data-help-go]");
    expect($("[data-browser-page]")).not.toBeNull();
    expect(router.currentRoute.value.query.browser).toBeTruthy();
    await click("[data-browser-done]");
    await vi.waitFor(() => expect($("[data-browser-page]")).toBeNull());
    expect(router.currentRoute.value.query.browser).toBeUndefined();
  });
  it("a closed card does not come again", async () => {
    screen(390);
    await put(BrowserHost);
    await waits(ask("n8a", "T3"));
    await click("[data-help-close]");
    await waits(...state.waiting);
    expect($("[data-help-prompt]")).toBeNull();
  });
});

describe("without a browser service", () => {
  it("shows no way in and asks once, until the service speaks up", async () => {
    state.down = true;
    const asked = () => state.calls.filter((c) => c.endsWith("/browsers")).length;
    const { w } = await put(BrowserEntry, { cid: "t14", pid: "p1", place: "header" });
    expect(w.find("[data-browser-entry]").exists()).toBe(false);
    await put(BrowserEntry, { cid: "t15", pid: "p1", place: "header" });
    expect(asked()).toBe(1);
    state.down = false;
    applyProjectEvent(qc, "p1", "browser", { conversation_id: "t15" });
    await vi.waitFor(() => expect($("[data-browser-entry]")).not.toBeNull());
  });
});

describe("the request's card in the task", () => {
  const question = (own = {}) => ({ id: "q1", conversation_id: "t14", asker: "a3", kind: "question", text: "请登录", options: [], answer: null, status: "open", detail: {}, ...own }) as unknown as QuestionView;
  const card = (q: QuestionView) => put(BrowserAskCard, { question: q, help: { browser_id: "b1", target_id: "T3", what: "login" }, variant: "panel", cid: "t14", pid: "p1" });
  it("goes to the tab first, then takes 完成了", async () => {
    const { w } = await card(question());
    await w.get("[data-ask-go]").trigger("click");
    expect(viewer.value).toMatchObject({ on: true, key: "T3", shape: "large" });
    await w.get("[data-ask-done]").trigger("click");
    await settle();
    expect(state.bodies).toContainEqual(expect.objectContaining({ answer: "done" }));
  });
  it("says how it went in words, not the stored answer", async () => {
    const { w } = await card(question({ status: "answered", answer: "skipped" }));
    expect(w.get("[data-ask-answer]").text()).toBe("跳过");
  });
});

describe("typing into the page", () => {
  function stage() {
    const sent: ViewInput[] = [];
    const view = { canvas: shallowRef(null), frame: shallowRef({ width: 100, height: 100, deviceWidth: 100, deviceHeight: 100, offsetTop: 0 }), send: (m: ViewInput) => sent.push(m), fit: () => {} } as unknown as LiveView;
    const w = mount(LiveStage, { props: { view, width: 100, height: 100 }, attachTo: document.body });
    return { sent, field: w.get<HTMLTextAreaElement>("[data-stage-keys]") };
  }
  it("sends nothing while an input method composes, then the words, and keeps none", async () => {
    const { sent, field } = stage();
    await field.trigger("keydown", { key: "Process", isComposing: true });
    field.element.value = "ni";
    field.element.dispatchEvent(new InputEvent("input", { isComposing: true }));
    expect(sent).toEqual([]);
    field.element.value = "你好";
    await field.trigger("compositionend");
    expect(sent).toEqual([{ type: "text", text: "你好" }]);
    expect(field.element.value).toBe("");
  });
  it("sends a paste as text", async () => {
    const { sent, field } = stage();
    await field.trigger("paste", { clipboardData: { getData: () => "一段文字" } });
    expect(sent).toEqual([{ type: "text", text: "一段文字" }]);
  });
  it("the phone's bar sends what changes, 下一项 starts it anew, and hides the text without being a password field", async () => {
    const w = mount(TypeBar, { attachTo: document.body });
    const bar = w.get<HTMLInputElement>("input");
    const sent = () => (w.emitted("send") ?? []).flatMap((e) => e[0] as ViewInput[]);
    await bar.setValue("ab");
    await bar.setValue("abc");
    expect(sent().filter((m) => m.type === "text").map((m) => m.type === "text" && m.text)).toEqual(["ab", "c"]);
    await w.get("[data-type-next]").trigger("click");
    expect(bar.element.value).toBe("");
    expect(sent().at(-1)).toMatchObject({ type: "key", key: "Tab" });
    await w.get("[data-type-hide]").trigger("click");
    expect(bar.element.type).toBe("text");
    expect(bar.classes().join(" ")).toContain("text-security");
  });
});

describe("项目设置 → 浏览器", () => {
  it("tests and saves the external link and never shows it again", async () => {
    const { w } = await put(BrowserSection, { project: { id: "p1" } });
    await w.get("[data-external-edit]").trigger("click");
    const input = () => w.get<HTMLInputElement>("input[type=password]");
    await input().setValue("not a link");
    expect(w.get<HTMLButtonElement>("[data-external-save]").element.disabled).toBe(true);
    await input().setValue("wss://b.example/x?token=abc");
    await w.get("[data-external-test]").trigger("click");
    await settle();
    expect(w.get("[data-external-result]").text()).toContain("地址没有响应");
    state.settings = { ...state.settings, external_saved: true, external_saved_at: new Date().toISOString() };
    await w.get("form").trigger("submit");
    await settle();
    expect(state.bodies).toContainEqual({ external_url: "wss://b.example/x?token=abc" });
    expect(w.find("[data-external-remove]").exists()).toBe(true);
    expect(w.html()).not.toContain("token=abc");
  });
});
