// @vitest-environment jsdom
// The timer pill and panel of a thread or session (WakeupButton / WakeupList): hidden without
// wake-ups, soonest first, cancelling asks first, a due run turns the pill orange and fetches the
// list again after a minute, and on phones the pill sits above the message box.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { enableAutoUnmount, flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Component } from "vue";
import { createMemoryHistory, createRouter } from "vue-router";
import ComposerTop from "@/components/app/outline/ComposerTop.vue";
import WakeupButton from "@/components/app/schedules/WakeupButton.vue";
import WakeupList from "@/components/app/schedules/WakeupList.vue";
import { activeWakeups, countdown, wakeupPhase } from "@/lib/schedules";
import { resizeWindow } from "./fixtures";

const NOW = Date.parse("2026-12-01T01:00:00Z");
const at = (ms: number) => new Date(NOW + ms).toISOString();
const base = {
  project_id: "p1", kind: "once", cron: "", run_at: null, timezone: "UTC", message: "m", target: "member", thread_id: "th1", thread_no: 7,
  thread_title: "回放", employee_id: "e1", employee: "dev-1", task_id: "t7", created_by: "lead", ends_at: null, max_runs: null, run_count: 0,
  enabled: true, status: "active", last_run_at: null, last_error: "", ended_at: null, created_at: at(-60_000), updated_at: at(-60_000),
};
const wake = (id: string, extra: Record<string, unknown>) => ({ ...base, id, name: `n-${id}`, next_run_at: at(120_000), ...extra });

let schedules: unknown[] = [];
function api() {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const req = input as Request;
    const path = new URL(req.url).pathname;
    const body = req.method === "GET" && /\/api\/projects\/p1\/schedules$/.test(path) ? schedules : req.method === "GET" ? [] : {};
    return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
  });
}
const calls = (spy: ReturnType<typeof api>, method: string, re: RegExp) => spy.mock.calls.map((c) => c[0] as Request).filter((r) => r.method === method && re.test(new URL(r.url).pathname));

function screen(phone: boolean) {
  vi.stubGlobal("matchMedia", (q: string) => ({ matches: q.includes("max-width") ? phone : !phone, addEventListener() {}, removeEventListener() {} }));
  resizeWindow(phone ? 390 : 1440);
}

function mountWith(c: Component, props: Record<string, unknown>) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return mount(c, { props, global: { plugins: [[VueQueryPlugin, { queryClient }], router, ElementPlus] as never[] }, attachTo: document.body });
}

beforeEach(() => {
  document.cookie = "agent_teams_csrf=tok";
  vi.useFakeTimers({ toFake: ["Date", "setInterval", "clearInterval"] });
  vi.setSystemTime(NOW);
  screen(false);
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});
enableAutoUnmount(afterEach);

describe("wake-up helpers", () => {
  it("keeps the active, enabled ones, soonest first, those without a next run last", () => {
    const list = [
      wake("none", { next_run_at: null, kind: "cron", cron: "0 9 * * *" }),
      wake("late", { next_run_at: at(3_600_000) }),
      wake("off", { enabled: false }),
      wake("done", { status: "done" }),
      wake("soon", { next_run_at: at(60_000) }),
    ];
    expect(activeWakeups(list).map((s) => s.id)).toEqual(["soon", "late", "none"]);
    expect(activeWakeups(undefined)).toEqual([]);
  });

  it("tells the phase by the local clock and formats the countdown", () => {
    expect(wakeupPhase({ next_run_at: null }, NOW)).toBe("none");
    expect(wakeupPhase({ next_run_at: at(1000) }, NOW)).toBe("pending");
    expect(wakeupPhase({ next_run_at: at(-59_000) }, NOW)).toBe("due");
    expect(wakeupPhase({ next_run_at: at(-60_000) }, NOW)).toBe("waiting");
    expect(countdown(130_000)).toBe("02:10");
    expect(countdown(3 * 3_600_000 + 5_000)).toBe("3:00:05");
    expect(countdown(2 * 86_400_000 + 1)).toBe("2 天");
  });
});

describe("WakeupButton", () => {
  it("renders nothing without active wake-ups", async () => {
    schedules = [wake("a", { status: "done" })];
    api();
    const w = mountWith(WakeupButton, { pid: "p1", no: 7 });
    await flushPromises();
    expect(w.find("[data-wakeup-pill]").exists()).toBe(false);
  });

  it("shows how many and the next countdown, ticking", async () => {
    schedules = [wake("b", { next_run_at: at(3_600_000) }), wake("a", {}), wake("c", { next_run_at: null })];
    api();
    const w = mountWith(WakeupButton, { pid: "p1", no: 7 });
    await flushPromises();
    const pill = w.get("[data-wakeup-pill]");
    expect(pill.text()).toBe("3·02:00");
    vi.advanceTimersByTime(1000);
    await flushPromises();
    expect(w.get("[data-wakeup-left]").text()).toBe("01:59");
    // The narrow panel's header: just how many.
    const compact = mountWith(WakeupButton, { pid: "p1", no: 7, compact: true });
    await flushPromises();
    expect(compact.get("[data-wakeup-pill]").text()).toBe("3");
  });

  it("turns orange while a run is due, then fetches again after a minute and moves on to the next", async () => {
    schedules = [wake("a", { next_run_at: at(2000) }), wake("b", { next_run_at: at(600_000) })];
    const spy = api();
    const w = mountWith(WakeupButton, { pid: "p1", no: 7 });
    await flushPromises();
    expect(w.get("[data-wakeup-pill]").attributes("data-due")).toBeUndefined();
    vi.advanceTimersByTime(3000);
    await flushPromises();
    const pill = w.get("[data-wakeup-pill]");
    expect(pill.attributes("data-due")).toBe("");
    expect(pill.text()).toContain("到点");
    const gets = () => calls(spy, "GET", /\/schedules$/).length;
    const before = gets();
    vi.advanceTimersByTime(60_000);
    await flushPromises();
    expect(gets()).toBe(before + 1);
    // Still unchanged: no further fetches, and the pill counts down to the next one.
    vi.advanceTimersByTime(5000);
    await flushPromises();
    expect(gets()).toBe(before + 1);
    expect(w.get("[data-wakeup-pill]").attributes("data-due")).toBeUndefined();
    expect(w.get("[data-wakeup-left]").text()).toMatch(/^08:/);
  });
});

describe("WakeupList", () => {
  it("asks before cancelling, inline", async () => {
    schedules = [];
    const spy = api();
    const w = mountWith(WakeupList, { pid: "p1", items: [wake("a", {}), wake("b", {})], tasks: true });
    await w.get("button[aria-label='取消 n-a']").trigger("click");
    expect(w.get("[data-wakeup-confirm]").text()).toContain("确定取消？");
    expect(calls(spy, "DELETE", /schedules/)).toHaveLength(0);
    await w.findAll("[data-wakeup-confirm] button").find((b) => b.text() === "保留")!.trigger("click");
    expect(w.find("[data-wakeup-confirm]").exists()).toBe(false);
    await w.get("button[aria-label='取消 n-b']").trigger("click");
    await w.findAll("[data-wakeup-confirm] button").find((b) => b.text() === "取消")!.trigger("click");
    await flushPromises();
    expect(calls(spy, "DELETE", /\/api\/schedules\/b$/)).toHaveLength(1);
  });

  it("shows due and waiting rows, the rule of recurring ones, and the task as a link only where it opens", async () => {
    api();
    const items = [wake("due", { next_run_at: at(-1000) }), wake("wait", { next_run_at: at(-120_000) }), wake("cron", { next_run_at: null, kind: "cron", cron: "0 9 * * *", task_id: null, target: "lead" })];
    const w = mountWith(WakeupList, { pid: "p1", items, tasks: true });
    const rows = w.findAll("[data-wakeup-row]");
    expect(rows.map((r) => r.attributes("data-phase"))).toEqual(["due", "waiting", "none"]);
    expect(rows[0].text()).toContain("已到点 · 正在唤醒…");
    expect(rows[1].text()).toContain("已到点 · 等待结果");
    // The rule shows once, beside the name; nothing on the right without a next run.
    expect(rows[2].text().match(/每天 9:00/g)).toHaveLength(1);
    expect(rows[2].get("[data-wakeup-left]").text()).toBe("");
    expect(rows[0].text()).toContain("唤醒 dev-1");
    expect(rows[2].text()).toContain("唤醒 组长");
    await rows[0].get("[data-wakeup-task]").trigger("click");
    expect(w.emitted("task")).toHaveLength(1);
    const plain = mountWith(WakeupList, { pid: "p1", items, tasks: false });
    expect(plain.find("[data-wakeup-task]").exists()).toBe(false);
    expect(plain.text()).toContain("#7 旧任务 t7");
  });
});

describe("ComposerTop wake-ups", () => {
  it("puts the pill above the message box on phones", async () => {
    screen(true);
    schedules = [wake("a", {})];
    api();
    const w = mountWith(ComposerTop, { cid: "c1", wakeups: { pid: "p1", no: 7 } });
    await flushPromises();
    expect(w.get("[data-composer-top]").find("[data-wakeup-pill]").exists()).toBe(true);
  });

  it("adds no row from md up", async () => {
    schedules = [wake("a", {})];
    api();
    const w = mountWith(ComposerTop, { cid: "c1", wakeups: { pid: "p1", no: 7 } });
    await flushPromises();
    expect(w.find("[data-composer-top]").exists()).toBe(false);
    expect(w.find("[data-wakeup-pill]").exists()).toBe(false);
  });
});
