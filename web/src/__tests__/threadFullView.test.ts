// @vitest-environment jsdom
// A thread's full view (keys.thread) stays in step with what changes it (#75 t39): actions on a thread invalidate it
// beside the list row, events patch it also for a thread opened before the list arrived, and an address whose number
// names no thread asks the server for nothing.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { defineComponent, h } from "vue";
import { applyProjectEvent } from "@/api/events";
import { keys, useThreadByNo } from "@/api/queries";
import type { MainTaskView, ThreadView } from "@/api/views";
import { useAnswer } from "@/components/app/cards/useAnswer";
import OpenAsk from "@/components/app/chatcards/OpenAsk.vue";
import MainTaskLine from "@/components/app/threadviews/MainTaskLine.vue";
import { question, thread } from "./fixtures";

const t12 = thread(12, { id: "th12" });
const step: MainTaskView = { id: "m1", pos: 1, title: "x", status: "doing", auto_done: false, tasks_total: 1, tasks_done: 0 };

function stubFetch() {
  const log: string[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    log.push(new URL((input as Request).url).pathname);
    return new Response("{}", { status: 200, headers: { "Content-Type": "application/json" } });
  });
  return log;
}

function mountIn(qc: QueryClient, c: Parameters<typeof mount>[0], props: Record<string, unknown> = {}) {
  return mount(c, { props, global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] } });
}

/** The query keys a client was asked to invalidate. */
function invalidated(qc: QueryClient) {
  const spy = vi.spyOn(qc, "invalidateQueries");
  return () => spy.mock.calls.map(([f]) => JSON.stringify((f as { queryKey: unknown }).queryKey));
}

const client = () => new QueryClient({ defaultOptions: { queries: { retry: false } } });
const full = JSON.stringify(keys.thread("th12"));
const row = JSON.stringify(keys.threads("p1"));

afterEach(() => vi.restoreAllMocks());

describe("actions on a thread invalidate its full view", () => {
  it("checking off a plan step", async () => {
    stubFetch();
    const qc = client();
    const keysOf = invalidated(qc);
    const w = mountIn(qc, MainTaskLine, { thread: t12, id: "m1", title: "x", status: "doing" });
    await w.get("button").trigger("click");
    await flushPromises();
    expect(keysOf()).toEqual(expect.arrayContaining([row, full]));
  });

  it("answering an approval", async () => {
    stubFetch();
    const qc = client();
    const keysOf = invalidated(qc);
    let answer: ReturnType<typeof useAnswer> | undefined;
    mountIn(qc, defineComponent({ setup: () => ((answer = useAnswer(() => "th12", () => question("q1"), () => "p1")), () => h("div")) }));
    answer!.mutate({ answer: "allow" });
    await flushPromises();
    expect(keysOf()).toEqual(expect.arrayContaining([row, full]));
  });

  it("answering an open question with one click", async () => {
    stubFetch();
    const qc = client();
    const keysOf = invalidated(qc);
    const items = [{ question: "选哪个？", header: "方案", options: [{ label: "A" }, { label: "B" }] }];
    const w = mountIn(qc, OpenAsk, { cid: "th12", pid: "p1", question: question("q1"), items });
    await w.findAll("button").find((b) => b.text().includes("A"))!.trigger("click");
    await flushPromises();
    expect(keysOf()).toEqual(expect.arrayContaining([row, full]));
  });
});

describe("events patch the full view", () => {
  it("of a thread in the list", () => {
    const qc = client();
    qc.setQueryData(keys.threads("p1"), [t12]);
    qc.setQueryData(keys.thread("th12"), { ...t12, brief: "完整" });
    applyProjectEvent(qc, "p1", "main_task", { thread_no: 12, main_tasks: [step] });
    expect(qc.getQueryData<ThreadView>(keys.thread("th12"))).toMatchObject({ brief: "完整", main_tasks: [step] });
  });

  it("of a thread opened at its address before the list arrived", () => {
    const qc = client();
    qc.setQueryData(keys.threadNo("p1", 12), "th12");
    qc.setQueryData(keys.thread("th12"), t12);
    applyProjectEvent(qc, "p1", "main_task", { thread_no: 12, main_tasks: [step] });
    expect(qc.getQueryData<ThreadView>(keys.thread("th12"))?.main_tasks).toEqual([step]);
  });
});

describe("an address whose number names no thread", () => {
  it.each([Number.NaN, 0, -3, 1.5])("asks nothing for %s and is not loading", async (no) => {
    const log = stubFetch();
    const qc = client();
    qc.setQueryData(keys.threads("p1"), [t12]);
    let got: ReturnType<typeof useThreadByNo> | undefined;
    mountIn(qc, defineComponent({ setup: () => ((got = useThreadByNo("p1", no)), () => h("div")) }));
    await flushPromises();
    expect(log.filter((p) => p.startsWith("/api/projects/p1/threads/") || p.startsWith("/api/threads/"))).toEqual([]);
    expect(got!.thread.value).toBeUndefined();
    expect(got!.isLoading.value).toBe(false);
  });
});
