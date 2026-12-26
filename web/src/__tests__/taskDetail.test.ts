// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import { CHAT_OPEN_KEY } from "@/components/app/thread/chatOpen";
import { deliveryOf, goalOf, milestoneOf, taskState } from "@/components/app/thread/task";
import ThreadDetail from "@/components/app/thread/ThreadDetail.vue";
import { question, thread } from "./fixtures";

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });

beforeEach(() => {
  window.localStorage.clear();
  Element.prototype.scrollIntoView = vi.fn();
});

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("task.ts pure helpers", () => {
  it("maps server phase to TaskState with blocker, progress, result and actions", () => {
    const asking = taskState(
      thread(12, {
        phase: { id: "asking", group: "waiting", label: "等你回答", note: "有一张提问卡等你回答" },
        counts: { ...thread(12).counts, waiting: 1, questions_open: 1 },
        main_tasks: [{ id: "m1", pos: 1, title: "实现接口", status: "doing", auto_done: false, tasks_total: 0, tasks_done: 0 }],
      }),
    );
    expect(asking).toMatchObject({ phase: "asking", tone: "wait", label: "等你处理", key: "卡点", text: "组长有问题要你定", note: "停在第 1/1 步：实现接口" });

    const mergeFailed = taskState(
      thread(11, {
        status: "review",
        merge_policy: "manual",
        pr_number: 41,
        merge_error: "存在冲突",
        phase: { id: "acceptance", group: "waiting", label: "合并失败", note: "合并失败，等你处理" },
      }),
    );
    expect(mergeFailed).toMatchObject({ phase: "acceptance", tone: "bad", label: "合并失败", key: "卡点", text: "存在冲突" });

    const stalled = taskState(
      thread(15, {
        phase: { id: "stalled", group: "waiting", label: "停住了", note: "提醒后组长仍未继续" },
        counts: { ...thread(15).counts, main_total: 4, main_done: 1 },
      }),
    );
    expect(stalled).toMatchObject({ phase: "stalled", tone: "wait", label: "组长停下了", action: { id: "chat", label: "跟组长说" } });
    expect(stalled.text).toContain("剩 3 步没做完");

    const mergedWaiting = taskState(
      thread(16, {
        phase: { id: "merged_waiting", group: "active", label: "收尾中", note: "PR 已合并，等组长写总结" },
      }),
    );
    expect(mergedWaiting).toMatchObject({ phase: "merging", tone: "doing", label: "进行中", text: "PR 已合并，等组长写总结" });
  });

  it("resolves goal (with fallback to title), delivery source, and milestone", () => {
    expect(goalOf(thread(12, { title: "员工通信", goal: "提问与审批能在网页点" }))).toBe("提问与审批能在网页点");
    expect(goalOf(thread(12, { title: "员工通信", goal: "" }))).toBe("员工通信");

    expect(
      deliveryOf(
        thread(12, {
          delivery: { value: "manual", source: "flow" },
          flows: [{ id: "f1", name: "功能开发", delivery: "manual" }],
        }),
      ),
    ).toMatchObject({ mode: "manual", label: "等我验收", from: "按“功能开发”流程", own: false, hasFlowRule: true });

    expect(
      deliveryOf(
        thread(12, {
          delivery: { value: "report", source: "thread" },
          flows: [{ id: "f1", name: "功能开发", delivery: "manual" }],
        }),
      ),
    ).toMatchObject({ mode: "report", label: "交报告，不开 PR", from: "只改了这个任务", own: true, hasFlowRule: true });

    expect(deliveryOf(thread(12, { merge_policy: "auto" }))).toMatchObject({
      mode: "auto",
      label: "检查通过后自动合并",
      from: "按项目默认",
      own: false,
    });

    const list = {
      state: "ready" as const,
      rev: "r1",
      items: [{ id: "ms1", pos: 1, title: "第一阶段", done_when: "跑通", status: "doing" as const, done_at: null, tasks_total: 2, tasks_done: 1, created_at: "2026-12-25T00:00:00Z", updated_at: "2026-12-25T00:00:00Z" }],
    };
    expect(milestoneOf(thread(12, { milestone_id: "ms1" }), list)?.title).toBe("第一阶段");
    expect(milestoneOf(thread(12, { milestone_id: null }), list)).toBeUndefined();
  });
});

describe("ThreadDetail progress-first & chat interactions", () => {
  async function mountTask(path: string, t = thread(12, { id: "t12", title: "员工通信", goal: "网页直接点卡片" }), extraFetch?: (url: string, init?: RequestInit) => Response | undefined) {
    const calls: { method: string; url: string; body?: unknown }[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = input instanceof Request ? input.url : String(input);
      const method = input instanceof Request ? input.method : (init?.method ?? "GET");
      const rawBody = input instanceof Request ? await input.clone().text().catch(() => "") : String(init?.body ?? "");
      calls.push({ method, url, body: rawBody ? JSON.parse(rawBody) : undefined });
      const custom = extraFetch?.(url, init);
      if (custom) return custom;
      if (url.includes("/milestones")) {
        return json({
          state: "ready",
          rev: "1",
          items: [{ id: "ms1", pos: 1, title: "审批在网页完成", done_when: "", status: "doing", done_at: null, tasks_total: 1, tasks_done: 0 }],
        });
      }
      if (url.includes("/messages")) return json({ items: [{ id: "m99", role: "leader", author: "lead-1", kind: "chat", content: "组长汇报", meta: {}, created_at: "2026-12-25T10:00:00Z" }], next_cursor: null });
      if (url.includes("/waiting")) return json({ questions: [], reviews: [], items: [] });
      if (url.includes("/deliverables")) return json({ items: [], storage_bytes: 0 });
      if (url.includes("/agents")) return json({ items: [] });
      if (url.includes("/questions") || url.includes("/checks") || url.includes("/schedules")) return json([]);
      return json(t);
    });
    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/projects/:pid/threads/:no", component: { render: () => null } }, { path: "/:p(.*)*", component: { render: () => null } }],
    });
    await router.push(path);
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(ThreadDetail, {
      props: { pid: "p1", thread: { ...t, milestone_id: "ms1", delivery: { value: "manual", source: "flow" }, flows: [{ id: "f1", name: "功能开发", delivery: "manual" }] }, view: null },
      global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] },
      attachTo: document.body,
    });
    for (let i = 0; i < 6; i++) await flushPromises();
    return { w, router, calls };
  }

  it("remembers expanding 和组长直接说 across tasks, folds back on 看进展, and patches per-task delivery", async () => {
    const { w, calls } = await mountTask("/projects/p1/threads/12");
    expect(w.find("[data-task-overview]").exists()).toBe(true);
    expect(w.text()).toContain("审批在网页完成");
    expect(w.text()).toContain("等我验收");
    expect(w.text()).toContain("按“功能开发”流程");

    // Change delivery for this task only via PATCH /api/threads/t12
    await w.get("[data-change-delivery]").trigger("click");
    await flushPromises();
    const autoBtn = document.body.querySelector<HTMLButtonElement>('[data-delivery-option="auto"]')!;
    autoBtn.click();
    await flushPromises();
    expect(calls.some((c) => c.method === "PATCH" && c.url.includes("/api/threads/t12") && (c.body as { delivery?: string })?.delivery === "auto")).toBe(true);

    // Expand chat -> remembered in localStorage
    await w.get("[data-open-chat]").trigger("click");
    await flushPromises();
    expect(window.localStorage.getItem(CHAT_OPEN_KEY)).toBe("1");
    expect(w.find("[data-task-brief]").exists()).toBe(true);
    expect(document.body.querySelector("textarea[placeholder^='回复组长']")).not.toBeNull();

    // Fold back via 看进展 -> clears localStorage
    await w.get("[data-show-progress]").trigger("click");
    await flushPromises();
    expect(window.localStorage.getItem(CHAT_OPEN_KEY)).toBeNull();
    expect(w.find("[data-task-overview]").exists()).toBe(true);
    w.unmount();
  });

  it("auto-expands chat for ?msg= without overwriting folded preference, and locates active ?card= in TaskOverview", async () => {
    const q12 = question("q12", { conversation_id: "t12", thread_no: 12, text: "用哪个方案？" });
    const { w, router } = await mountTask("/projects/p1/threads/12?card=q12", thread(12, { id: "t12", title: "员工通信" }), (url) => {
      if (url.includes("/waiting")) {
        return json({
          questions: [q12],
          reviews: [],
          items: [{ id: "q12", kind: "question", project_id: "p1", project_name: "p", thread_no: 12, thread_title: "员工通信", conversation_id: "t12", question_id: "q12", title: "用哪个方案？", detail: "组长提问", url: "/projects/p1/threads/12?card=q12", at: "2026-12-25T10:00:00Z" }],
        });
      }
      if (url.includes("/questions")) return json([q12]);
      return undefined;
    });
    // Active card stays in TaskOverview, ?card= query is consumed after revealing #q-q12
    expect(w.find("[data-task-overview]").exists()).toBe(true);
    expect(document.getElementById("q-q12")).not.toBeNull();
    expect(router.currentRoute.value.query.card).toBeUndefined();
    w.unmount();

    // ?msg=m99 opens directly into expanded chat without persisting CHAT_OPEN_KEY
    const { w: wMsg } = await mountTask("/projects/p1/threads/12?msg=m99");
    expect(wMsg.find("[data-task-brief]").exists()).toBe(true);
    expect(window.localStorage.getItem(CHAT_OPEN_KEY)).toBeNull();
    wMsg.unmount();
  });
});
