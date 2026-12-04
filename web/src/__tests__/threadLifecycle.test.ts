// @vitest-environment jsdom
// 标记为已解决 / 归档 without confirm (#102): the header ✓ resolves (POST /complete, not /archive),
// the ⋯ menu archives at once, a toast says so and its 撤销 calls the reverse endpoint
// (/reopen, /unarchive); a done thread's ✓ reads 已解决 and is disabled.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi, type MockInstance } from "vitest";
import type { Component } from "vue";
import type { ThreadStatus } from "@/api/views";
import { createMemoryHistory, createRouter } from "vue-router";
import ResolveButton from "@/components/app/ResolveButton.vue";
import ClosedBar from "@/components/app/thread/ClosedBar.vue";
import { closedBar } from "@/components/app/thread/detail";
import ThreadMenu from "@/components/app/ThreadMenu.vue";
import IconMenu from "@/components/common/IconMenu.vue";
import { thread } from "./fixtures";

const mounted: { unmount: () => void }[] = [];
function mountWith(c: Component, props: Record<string, unknown>) {
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: "/:p(.*)*", component: { render: () => null } }] });
  const w = mount(c, { props, global: { plugins: [[VueQueryPlugin, { queryClient: new QueryClient() }], router] as never[] }, attachTo: document.body });
  mounted.push(w);
  return w;
}
const ok = () => new Response(JSON.stringify({}), { status: 200, headers: { "Content-Type": "application/json" } });
type FetchSpy = MockInstance<typeof globalThis.fetch>;
const calls = (fetch: FetchSpy) => fetch.mock.calls.map((c) => new URL((c[0] as Request).url).pathname);
const toastText = () => document.body.querySelector(".el-message")?.textContent ?? "";
const undoButton = () => document.body.querySelector<HTMLButtonElement>(".el-message [data-toast-action]");
const noConfirm = () => expect(document.body.querySelector(".el-dialog, .el-overlay, [role=dialog]")).toBeNull();

let fetch: FetchSpy;
beforeEach(() => {
  document.cookie = "agent_teams_csrf=tok";
  fetch = vi.spyOn(globalThis, "fetch").mockImplementation(async () => ok());
});
afterEach(() => {
  mounted.splice(0).forEach((w) => w.unmount());
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("header ✓ (ResolveButton)", () => {
  it("marks the thread resolved (complete, not archive) at once, toasts, and 撤销 reopens it", async () => {
    const w = mountWith(ResolveButton, { thread: thread(2, { id: "th_2", status: "running" }) });
    const btn = w.get("button[data-resolve]");
    expect(btn.attributes("aria-label")).toBe("标记为已解决");
    await btn.trigger("click");
    await flushPromises();
    noConfirm();
    expect(calls(fetch)).toEqual(["/api/threads/th_2/complete"]);
    await vi.waitFor(() => expect(toastText()).toContain("#2 已标记为已解决"));

    undoButton()!.click();
    await flushPromises();
    expect(calls(fetch)).toEqual(["/api/threads/th_2/complete", "/api/threads/th_2/reopen"]);
    await vi.waitFor(() => expect(toastText()).toContain("#2 已重新打开"));
  });
  it("a double click sends one request", async () => {
    const w = mountWith(ResolveButton, { thread: thread(4, { id: "th_4", status: "waiting" }) });
    const btn = w.get("button[data-resolve]");
    await btn.trigger("click");
    await btn.trigger("click");
    await flushPromises();
    expect(calls(fetch)).toEqual(["/api/threads/th_4/complete"]);
  });
  it("a done thread shows 已解决, disabled; failed and archived threads have no ✓", () => {
    const done = mountWith(ResolveButton, { thread: thread(3, { status: "done" }) }).get("button[data-resolve]");
    expect([done.attributes("aria-label"), done.attributes("disabled")]).toEqual(["已解决", ""]);
    for (const status of ["failed", "archived"] as ThreadStatus[]) expect(mountWith(ResolveButton, { thread: thread(5, { status }) }).find("button[data-resolve]").exists()).toBe(false);
  });
  it("a failed request shows the error and no undo", async () => {
    fetch.mockImplementation(async () => new Response(JSON.stringify({ detail: "不行" }), { status: 409, headers: { "Content-Type": "application/json" } }));
    const w = mountWith(ResolveButton, { thread: thread(6, { id: "th_6", status: "running" }) });
    await w.get("button[data-resolve]").trigger("click");
    await flushPromises();
    await vi.waitFor(() => expect(document.body.querySelector(".el-message")).not.toBeNull());
    expect(undoButton()).toBeNull();
  });
});

describe("⋯ menu 归档 / 标记为已解决", () => {
  it("归档 an active thread applies at once, toasts, and 撤销 unarchives it", async () => {
    const w = mountWith(ThreadMenu, { thread: thread(7, { id: "th_7", status: "running" }) });
    w.findComponent(IconMenu).vm.$emit("command", "archive");
    await flushPromises();
    noConfirm();
    expect(calls(fetch)).toEqual(["/api/threads/th_7/archive"]);
    await vi.waitFor(() => expect(toastText()).toContain("#7 已归档"));
    undoButton()!.click();
    await flushPromises();
    expect(calls(fetch)).toEqual(["/api/threads/th_7/archive", "/api/threads/th_7/unarchive"]);
  });
  it("标记为已解决 applies at once with the same 撤销", async () => {
    const w = mountWith(ThreadMenu, { thread: thread(8, { id: "th_8", status: "paused" }) });
    w.findComponent(IconMenu).vm.$emit("command", "complete");
    await flushPromises();
    noConfirm();
    await vi.waitFor(() => expect(undoButton()).not.toBeNull());
    undoButton()!.click();
    await flushPromises();
    expect(calls(fetch)).toEqual(["/api/threads/th_8/complete", "/api/threads/th_8/reopen"]);
  });
});

describe("closed bar above the message box", () => {
  const bar = (no: number, status: ThreadStatus) => {
    const t = thread(no, { id: `th_${no}`, status });
    return mountWith(ClosedBar, { thread: t, bar: closedBar(t) });
  };
  it("已解决: 重新打开 reopens at once, once per double click", async () => {
    const w = bar(9, "done");
    expect(w.find("svg").exists()).toBe(true);
    const btn = w.get("button");
    await btn.trigger("click");
    await btn.trigger("click");
    await flushPromises();
    noConfirm();
    expect(calls(fetch)).toEqual(["/api/threads/th_9/reopen"]);
    await vi.waitFor(() => expect(toastText()).toContain("#9 已重新打开"));
  });
  it("已归档: 取消归档 unarchives", async () => {
    const w = bar(10, "archived");
    expect(w.text()).toBe("此讨论串已归档取消归档");
    await w.get("button").trigger("click");
    await flushPromises();
    expect(calls(fetch)).toEqual(["/api/threads/th_10/unarchive"]);
  });
  it("shows the given second line in place of its own", () => {
    const t = thread(11, { status: "archived" });
    expect(mountWith(ClosedBar, { thread: t, bar: closedBar(t), sub: "保留草稿" }).text()).toContain("保留草稿");
  });
});
