// @vitest-environment jsdom
// The employees' browser in the app: when the window comes up by itself, goes away and stays away, also over an open
// dialog; the card of a phone; the request's card in the task; the live picture's keyboard; nothing without a service.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { createPinia, setActivePinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { h, nextTick, ref, shallowRef, watchEffect, type Component } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import { applyProjectEvent } from "@/api/events";
import * as sse from "@/api/sse";
import { keys } from "@/api/queries";
import type { QuestionView } from "@/api/views";
import BrowserAskCard from "@/components/browser/BrowserAskCard.vue";
import AgentBrowser from "@/components/browser/AgentBrowser.vue";
import BrowserSwitch from "@/components/browser/BrowserSwitch.vue";
import BrowserEntry from "@/components/browser/BrowserEntry.vue";
import BrowserGate from "@/components/browser/BrowserGate.vue";
import BrowserHost from "@/components/browser/BrowserHost.vue";
import BrowserPane from "@/components/browser/BrowserPane.vue";
import BrowserSection from "@/components/browser/BrowserSection.vue";
import LiveStage from "@/components/browser/LiveStage.vue";
import TypeBar from "@/components/browser/TypeBar.vue";
import type { LiveView } from "@/components/browser/useLiveView";
import { looked, viewer } from "@/components/browser/viewer";
import { useProjectUiStore } from "@/stores/projectUi";
import BottomSheet from "@/components/common/BottomSheet.vue";
import { CLOSED } from "@/lib/browser/requests";
import { service } from "@/lib/browser/service";
import { TYPE_PAD } from "@/lib/browser/keys";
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

  it("comes up whole after one that went while it was dragged", async () => {
    await put(BrowserHost);
    await waits(ask("drag1", "T3"));
    const down = new MouseEvent("pointerdown", { bubbles: true, button: 0, clientX: 900, clientY: 500 });
    HTMLElement.prototype.setPointerCapture ??= () => {};
    $("[data-view-bar]")!.dispatchEvent(down);
    await waits();
    expect($("[data-float-window]")).toBeNull();
    await waits(ask("drag2", "T4"));
    expect(parseFloat($("[data-float-window]")!.style.width)).toBeGreaterThanOrEqual(360);
  });

  it("goes when the user put its request away in another window, unless it was enlarged", async () => {
    await put(BrowserHost);
    const elsewhere = async (id: string) => {
      window.dispatchEvent(new StorageEvent("storage", { key: "at:project-ui:u1:p1", newValue: JSON.stringify({ browserDismissed: [id] }) }));
      await settle();
    };
    await waits(ask("two1", "T3"));
    await elsewhere("two1");
    expect($("[data-float-window]")).toBeNull();
    await waits(ask("two2", "T3"));
    await click("[data-float-large]");
    await elsewhere("two2");
    expect($("[data-float-window]")).not.toBeNull();
    expect(useProjectUiStore().of("u1", "p1").browserDismissed).toEqual(["two1", "two2"]);
  });

  it("gives the keyboard back to its header with Shift+Esc; Tab stays the page's", async () => {
    vi.stubGlobal("ResizeObserver", class {
      constructor(readonly tell: (e: unknown[]) => void) {}
      observe() { this.tell([{ contentRect: { width: 800, height: 500 } }]); }
      unobserve() {}
      disconnect() {}
    });
    await put(BrowserHost);
    await waits(ask("keys1", "T3"));
    const socket = Socket.all.at(-1)!;
    socket.onmessage?.({ data: JSON.stringify({ type: "state", url: "https://x.example/", title: "" }) });
    await settle();
    const field = $<HTMLTextAreaElement>("[data-stage-keys]")!;
    expect(field.getAttribute("aria-label")).toContain("Shift+Esc");
    field.focus();
    const tabKey = new KeyboardEvent("keydown", { key: "Tab", code: "Tab", bubbles: true, cancelable: true });
    field.dispatchEvent(tabKey);
    expect(tabKey.defaultPrevented).toBe(true);
    expect(socket.sent.join()).toContain('"Tab"');
    field.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", code: "Escape", shiftKey: true, bubbles: true, cancelable: true }));
    await settle();
    expect(socket.sent.join()).not.toContain('"Escape"');
    expect(document.activeElement).toBe($("[data-browser-switch]"));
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
  it("follows another project's browser while its picture has the screen", async () => {
    screen(390);
    const followed: (string | undefined)[] = [];
    vi.spyOn(sse, "useProjectEvents").mockImplementation(((pid: () => string | undefined) => {
      watchEffect(() => void followed.push(pid()));
    }) as unknown as typeof sse.useProjectEvents);
    await put(BrowserHost, {}, "/projects");
    await waits(ask("far", "T3"));
    expect(followed.at(-1)).toBeUndefined();
    await click("[data-help-go]");
    expect(followed.at(-1)).toBe("p1");
    await waits();
    expect(followed.at(-1)).toBeUndefined();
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
  it("the phone's bar shows only what an input method still composes", async () => {
    const w = mount(TypeBar, { attachTo: document.body });
    const bar = w.get<HTMLInputElement>("input");
    const sent = () => (w.emitted("send") ?? []).flatMap((e) => e[0] as ViewInput[]);
    const shown = () => bar.element.value.replace(TYPE_PAD, "");
    const compose = async (text: string) => {
      bar.element.value = TYPE_PAD + text;
      bar.element.dispatchEvent(new InputEvent("input", { isComposing: true }));
      await nextTick();
    };
    const text = () => sent().filter((m) => m.type === "text").map((m) => m.type === "text" && m.text);
    await bar.setValue(`${TYPE_PAD}user1`);
    expect([text(), shown()]).toEqual([["user1"], ""]);
    await compose("ni");
    expect([text(), shown()]).toEqual([["user1"], "ni"]);
    bar.element.value = `${TYPE_PAD}你`;
    await bar.trigger("compositionend");
    expect([text(), shown()]).toEqual([["user1", "你"], ""]);
    await bar.setValue("");
    expect(sent().at(-1)).toMatchObject({ type: "key", key: "Backspace" });
    // What is still composed goes first, then the Tab.
    await compose("pw");
    await w.get("[data-type-next]").trigger("click");
    expect([text().at(-1), shown()]).toEqual(["pw", ""]);
    expect(sent().at(-1)).toMatchObject({ type: "key", key: "Tab" });
    await compose("rest");
    await w.get("[data-type-close]").trigger("click");
    expect([text().at(-1), w.emitted("close")?.length]).toEqual(["rest", 1]);
    await w.get("[data-type-hide]").trigger("click");
    expect(bar.element.type).toBe("text");
    expect(bar.classes().join(" ")).not.toContain("text-security"); // the unseen character would show as a dot
    await compose("pw");
    expect(bar.classes().join(" ")).toContain("text-security");
  });
});

describe("the phone's bar and the picture", () => {
  it("a tap on another field sends what is composed to the old one first and leaves nothing in the bar", async () => {
    screen(390);
    await put(BrowserPane, { cid: "t14", at: "T3", phone: true });
    const socket = Socket.all.at(-1)!;
    await click("[data-browser-keyboard]");
    const bar = $<HTMLInputElement>("[data-browser-type] input")!;
    bar.value = `${TYPE_PAD}user1`;
    bar.dispatchEvent(new InputEvent("input", { isComposing: true }));
    $("[data-browser-screen]")!.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true }));
    await settle();
    expect(socket.sent.join()).toContain("user1");
    expect(bar.value).toBe(TYPE_PAD);
  });
});

describe("a sub-agent's mark", () => {
  it("opens the picture with Enter, not the row it is in", async () => {
    let row = 0;
    const Row = { components: { AgentBrowser }, render: () => h("div", { onKeydown: () => row++ }, [h(AgentBrowser, { cid: "t14", pid: "p1", handle: "a3", mark: true })]) };
    await put(Row);
    $("[data-browser-mark]")!.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
    expect(row).toBe(0);
    await click("[data-browser-mark]");
    expect(viewer.value).toMatchObject({ on: true, key: "T3" });
  });
});

describe("the menu of browsers", () => {
  it("closes the one on screen from an item of its own, which the arrow keys reach", async () => {
    const own = { ...BROWSER(), id: "b2", kind: "task", tabs: [] };
    const w = mount(BrowserSwitch, { props: { list: [BROWSER(), own] as never, browser: own as never }, global: { plugins: [ElementPlus] as never[] }, attachTo: document.body });
    await w.get("[data-browser-switch]").trigger("click");
    await vi.waitFor(() => expect($("[data-browser-close-own]")).not.toBeNull());
    const item = $("[data-browser-close-own]")!.closest<HTMLElement>("[role=menuitem]")!;
    item.click();
    await settle();
    expect(w.emitted("remove")).toEqual([[expect.objectContaining({ id: "b2" })]]);
  });
});

describe("the picture's code", () => {
  it("is loaded only once there is something to show", async () => {
    const { w } = await put(BrowserGate);
    const host = () => w.findComponent(BrowserHost).exists();
    expect(host()).toBe(false);
    await waits(ask("gate", "T3"));
    await vi.waitFor(() => expect($("[data-float-window]")).not.toBeNull());
    expect(host()).toBe(true);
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
    await w.get("[data-external-edit]").trigger("click");
    expect(input().attributes("autocomplete")).toBe("new-password");
  });
});
