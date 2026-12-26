// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import type { FeedEntry, WaitingItem } from "@/api/views";
import { compareIsoNano, feedEntryUrl, groupFeedDays, isFeedUnread } from "@/components/app/inbox/feed";
import { useInbox } from "@/components/app/inbox/useInbox";
import { toast } from "@/lib/toast";
import Inbox from "@/pages/Inbox.vue";
import { defineComponent } from "vue";
import { question, resizeWindow, thread } from "./fixtures";

const json = (body: unknown) => new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });

beforeEach(() => {
  window.localStorage.clear();
  Object.defineProperty(window, "innerWidth", { configurable: true, value: 1440 });
  vi.stubGlobal("matchMedia", (q: string) => ({
    matches: Number(/min-width:\s*(\d+)px/.exec(q)?.[1] ?? Infinity) <= 1440,
    addEventListener() {},
    removeEventListener() {},
  }));
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("feed.ts pure helpers", () => {
  it("compares RFC3339Nano timestamps accurately across trimmed trailing zeros and microseconds", () => {
    // Go RFC3339Nano omits `.000000` on exact seconds (`Z` > `.` in ASCII, so raw string comparison would invert this!)
    expect(compareIsoNano("2026-12-25T10:00:00.123456Z", "2026-12-25T10:00:00Z")).toBeGreaterThan(0);
    expect(compareIsoNano("2026-12-25T10:00:00.123457Z", "2026-12-25T10:00:00.123456Z")).toBeGreaterThan(0);
    expect(compareIsoNano("2026-12-25T10:00:00.5Z", "2026-12-25T10:00:00.123456Z")).toBeGreaterThan(0);
    expect(isFeedUnread({ created_at: "2026-12-25T10:00:00.123457Z" }, "2026-12-25T10:00:00.123456Z")).toBe(true);
    expect(isFeedUnread({ created_at: "2026-12-25T10:00:00.123456Z" }, "2026-12-25T10:00:00.123456Z")).toBe(false);
    expect(isFeedUnread({ created_at: "2026-12-25T10:00:00Z" }, null)).toBe(true);
  });

  it("groups entries into 今天 / 昨天 / 更早 and resolves fallback URLs", () => {
    const now = new Date("2026-12-25T15:00:00Z");
    const make = (id: number, created_at: string, kind: FeedEntry["kind"] = "thread_done"): FeedEntry => ({
      id,
      kind,
      project_id: "p1",
      project_name: "小队指挥台",
      thread_no: 10,
      title: `条目 ${id}`,
      detail: "",
      url: "",
      created_at,
    });
    const groups = groupFeedDays([make(1, "2026-12-25T13:00:00Z"), make(2, "2026-12-24T13:00:00Z"), make(3, "2026-12-20T13:00:00Z")], now);
    expect(groups.map((g) => [g.day, g.items.map((i) => i.id)])).toEqual([
      ["今天", [1]],
      ["昨天", [2]],
      ["更早", [3]],
    ]);
    expect(feedEntryUrl(make(1, "2026-12-25T13:00:00Z", "observer_finding"))).toBe("/projects/p1/observer");
    expect(feedEntryUrl(make(2, "2026-12-25T13:00:00Z", "milestone_done"))).toBe("/projects/p1/overview");
    expect(feedEntryUrl({ ...make(3, "2026-12-25T13:00:00Z", "digest"), project_id: null, thread_no: null })).toBe("");
  });
});

describe("Inbox.vue waiting & activity feed", () => {
  it("loads GET /api/me/waiting with inline acceptance accept/reject, and supports /inbox?tab=activity pagination + microsecond seen POST", async () => {
    const rawMicroAt = "2026-12-25T10:05:00.987654Z";
    const t11 = thread(11, {
      id: "t11",
      project_id: "p1",
      title: "项目菜单",
      status: "review",
      merge_policy: "manual",
      pr_number: 41,
      pr_url: "https://github.com/x/y/pull/41",
      pr_state: "open",
      summary: "全部测试通过",
    });
    const waitingList: WaitingItem[] = [
      {
        id: "acc:t11",
        kind: "acceptance",
        project_id: "p1",
        project_name: "小队指挥台",
        thread_no: 11,
        thread_title: "项目菜单",
        conversation_id: "t11",
        question_id: null,
        title: "项目菜单",
        detail: "等你验收",
        url: "/projects/p1/threads/11?card=review",
        at: "2026-12-25T10:00:00Z",
      },
      {
        id: "ms:p1",
        kind: "milestones",
        project_id: "p1",
        project_name: "小队指挥台",
        thread_no: null,
        thread_title: "",
        conversation_id: "",
        question_id: null,
        title: "里程碑草稿待确认",
        detail: "统筹拆好了 3 个里程碑",
        url: "/projects/p1/overview",
        at: "2026-12-25T09:50:00Z",
      },
    ];
    const page1 = {
      items: [
        {
          id: 102,
          kind: "observer_finding",
          project_id: "p1",
          project_name: "小队指挥台",
          thread_no: null,
          title: "发现未覆盖目标",
          detail: "手机端尚未建任务",
          url: "/projects/p1/observer",
          created_at: rawMicroAt,
        },
      ],
      next_cursor: "cur_101",
      seen_at: "2026-12-25T10:05:00.111111Z",
      unseen: 1,
    };
    const page2 = {
      items: [
        {
          id: 101,
          kind: "milestone_done",
          project_id: "p1",
          project_name: "小队指挥台",
          thread_no: null,
          title: "第一阶段完成",
          detail: "2 个任务已合并",
          url: "/projects/p1/overview",
          created_at: "2026-12-24T08:00:00.000001Z",
        },
      ],
      next_cursor: null,
      seen_at: "2026-12-25T10:05:00.111111Z",
      unseen: 1,
    };

    const calls: { method: string; url: string; body?: unknown }[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = input instanceof Request ? input.url : String(input);
      const method = input instanceof Request ? input.method : (init?.method ?? "GET");
      const rawBody = input instanceof Request ? await input.clone().text().catch(() => "") : String(init?.body ?? "");
      calls.push({ method, url, body: rawBody ? JSON.parse(rawBody) : undefined });

      if (url.includes("/api/me/waiting")) return json({ items: waitingList });
      if (url.includes("/api/me/feed/seen")) return json({ ok: true });
      if (url.includes("/api/me/feed")) return json(url.includes("before=cur_101") ? page2 : page1);
      if (url.includes("/api/threads/t11/accept")) return json({ ...t11, status: "done", pr_state: "merged" });
      if (url.includes("/api/threads/t11")) return json(t11);
      return json([]);
    });

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/inbox", component: Inbox }, { path: "/:p(.*)*", component: { render: () => null } }],
    });
    await router.push("/inbox");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(Inbox, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
    for (let i = 0; i < 6; i++) await flushPromises();

    // Tab counts show 2 waiting items and 1 unseen feed item
    expect(w.text()).toContain("等你处理 2");
    expect(w.text()).toContain("动态 1");
    expect(w.text()).toContain("全部测试通过");
    expect(w.text()).toContain("里程碑草稿待确认");

    // Inline acceptance card in Inbox can directly accept ("通过并合并")
    const acceptBtn = w.findAll("button").find((b) => b.text().includes("通过并合并"))!;
    await acceptBtn.trigger("click");
    await flushPromises();
    expect(calls.some((c) => c.method === "POST" && c.url.includes("/api/threads/t11/accept"))).toBe(true);

    // Navigate to /inbox?tab=activity -> renders unread dot, posts raw microsecond timestamp to /api/me/feed/seen, and loads page 2
    await router.push("/inbox?tab=activity");
    for (let i = 0; i < 6; i++) await flushPromises();
    expect(w.findAll("[data-activity]")).toHaveLength(1);
    expect(w.find("[data-feed-unread]").exists()).toBe(true);

    const seenCall = calls.find((c) => c.method === "POST" && c.url.includes("/api/me/feed/seen"));
    expect(seenCall?.body).toEqual({ at: rawMicroAt });

    // Click "加载更多" -> fetches next cursor page
    await w.get("[data-feed-more]").trigger("click");
    for (let i = 0; i < 5; i++) await flushPromises();
    expect(w.findAll("[data-activity]")).toHaveLength(2);
    expect(w.text()).toContain("第一阶段完成");

    // Click "全部标为已读" -> clears unread dot visually
    await w.get("[data-feed-mark-read]").trigger("click");
    await flushPromises();
    expect(w.find("[data-feed-unread]").exists()).toBe(false);
    w.unmount();
  });

  it("keeps inbox badge count equal to the full GET /api/me/waiting total across projects (including milestone drafts and non-thread items)", async () => {
    const items: WaitingItem[] = [
      { id: "q:c0:q8", kind: "question", project_id: "p1", project_name: "小队指挥台", thread_no: null, thread_title: "", conversation_id: "c0", question_id: "q8", title: "切掉旧令牌？", detail: "统筹 提问", asker: "统筹", url: "/projects/p1?card=q8", at: "2026-12-26T05:00:00Z" },
      { id: "q:t12:q1", kind: "approval", project_id: "p1", project_name: "小队指挥台", thread_no: 12, thread_title: "通信", conversation_id: "t12", question_id: "q1", title: "安装依赖", detail: "a2 请求确认", asker: "a2", url: "/projects/p1/threads/12?card=q1", at: "2026-12-26T04:55:00Z" },
      { id: "q:t13:q2", kind: "question", project_id: "p1", project_name: "小队指挥台", thread_no: 13, thread_title: "Codex", conversation_id: "t13", question_id: "q2", title: "登录方式", detail: "lead-13 提问", asker: "lead-13", url: "/projects/p1/threads/13?card=q2", at: "2026-12-26T04:50:00Z" },
      { id: "review:t11", kind: "acceptance", project_id: "p1", project_name: "小队指挥台", thread_no: 11, thread_title: "项目菜单", conversation_id: "t11", question_id: null, title: "项目菜单", detail: "PR 已就绪，等你验收合并", url: "/projects/p1/threads/11?card=review", at: "2026-12-26T04:40:00Z" },
      { id: "milestones:p2", kind: "milestones", project_id: "p2", project_name: "口袋记账", thread_no: null, thread_title: "", conversation_id: "", question_id: null, title: "里程碑草稿待确认", detail: "确认后按计划推进", url: "/projects/p2/overview", at: "2026-12-26T04:30:00Z" },
    ];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = input instanceof Request ? input.url : String(input);
      if (url.includes("/api/me/waiting")) return json({ items });
      if (url.includes("/api/projects")) return json([{ id: "p1", waiting: 4, archived: false }, { id: "p2", waiting: 1, archived: false }]);
      return json([]);
    });
    const Probe = defineComponent({
      setup() {
        const { count } = useInbox();
        return { count };
      },
      template: "<span data-badge>{{ count }}</span>",
    });
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(Probe, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }]] as never[] } });
    for (let i = 0; i < 4; i++) await flushPromises();
    // p1 (4) + p2 milestone draft (1) = 5, never dropping p2's milestone draft to 4
    expect(w.get("[data-badge]").text()).toBe("5");
    w.unmount();
  });

  it("M4: shows 读取失败 + 重试 instead of false empty states on both tabs (desktop and mobile)", async () => {
    let waitingOk = false;
    let feedOk = false;
    const errJson = (status: number, detail: string) =>
      new Response(JSON.stringify({ detail }), { status, headers: { "Content-Type": "application/json" } });
    const item: WaitingItem = {
      id: "q:c0:q1",
      kind: "question",
      project_id: "p1",
      project_name: "小队指挥台",
      thread_no: null,
      thread_title: "",
      conversation_id: "c0",
      question_id: "q1",
      title: "需要先备份吗？",
      detail: "统筹提问",
      url: "/projects/p1?card=q1",
      at: "2026-12-26T05:00:00Z",
    };
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = input instanceof Request ? input.url : String(input);
      if (url.includes("/api/me/waiting")) return waitingOk ? json({ items: [item] }) : errJson(500, "待办接口故障");
      if (url.includes("/api/me/feed/seen")) return json({ ok: true });
      if (url.includes("/api/me/feed")) {
        return feedOk
          ? json({ items: [{ id: 1, kind: "thread_done", project_id: "p1", project_name: "小队指挥台", thread_no: 1, title: "#1 已完成", detail: "", url: "/projects/p1/threads/1", created_at: "2026-12-26T05:00:00Z" }], next_cursor: null, seen_at: null, unseen: 0 })
          : errJson(500, "动态接口故障");
      }
      if (url.includes("/api/conversations/c0/questions")) return json([question("q1", { conversation_id: "c0", thread_no: null, text: "需要先备份吗？" })]);
      return json([]);
    });

    for (const width of [1440, 390]) {
      waitingOk = false;
      feedOk = false;
      resizeWindow(width, 844);
      const router = createRouter({
        history: createMemoryHistory(),
        routes: [{ path: "/inbox", component: Inbox }, { path: "/:p(.*)*", component: { render: () => null } }],
      });
      await router.push("/inbox");
      const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
      const w = mount(Inbox, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
      for (let i = 0; i < 6; i++) await flushPromises();

      expect(w.text()).toContain("读取失败");
      expect(w.text()).toContain("待办接口故障");
      expect(w.text()).not.toContain("没有等你处理的事");
      expect(w.text()).not.toContain("都处理完了");

      waitingOk = true;
      await w.get("[data-inbox-retry]").trigger("click");
      for (let i = 0; i < 6; i++) await flushPromises();
      expect(w.text()).toContain("需要先备份吗？");

      await router.push("/inbox?tab=activity");
      for (let i = 0; i < 6; i++) await flushPromises();
      expect(w.text()).toContain("读取失败");
      expect(w.text()).toContain("动态接口故障");
      expect(w.text()).not.toContain("还没有动态");

      feedOk = true;
      await w.get("[data-feed-retry]").trigger("click");
      for (let i = 0; i < 6; i++) await flushPromises();
      expect(w.text()).toContain("#1 已完成");
      w.unmount();
    }
    resizeWindow(1440, 900);
  });

  it("M4: falls back to per-project /waiting via useWaitingFor when /api/me/waiting returns 404 on an older server", async () => {
    const q12 = question("q12", { conversation_id: "t12", thread_no: 12, asker: "lead-12", text: "旧服务端上的提问" });
    // Old server ThreadView has neither `phase` nor `delivery`, only `status: "review"` and `merge_policy: "manual"`.
    const oldReview = { ...thread(11, { id: "t11", title: "旧服务端验收", status: "review", merge_policy: "manual", pr_number: 41, pr_state: "open" }), phase: undefined, delivery: undefined };
    const urls: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = input instanceof Request ? input.url : String(input);
      urls.push(url);
      if (url.includes("/api/me/waiting")) {
        return new Response(JSON.stringify({ detail: "Not Found" }), { status: 404, headers: { "Content-Type": "application/json" } });
      }
      if (url.includes("/api/projects/p1/waiting")) return json({ questions: [q12], reviews: [oldReview] });
      if (url.includes("/api/projects")) {
        return json([
          { id: "p1", name: "小队指挥台", kind: "project", waiting: 2, archived: false },
          { id: "p2", name: "无待办项目", kind: "project", waiting: 0, archived: false },
          { id: "p3", name: "已归档项目", kind: "project", waiting: 3, archived: true },
        ]);
      }
      if (url.includes("/api/conversations/t12/questions")) return json([q12]);
      if (url.includes("/api/threads/t11")) return json(oldReview);
      return json({ items: [], next_cursor: null, seen_at: null, unseen: 0 });
    });

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/inbox", component: Inbox }, { path: "/:p(.*)*", component: { render: () => null } }],
    });
    await router.push("/inbox");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(Inbox, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
    for (let i = 0; i < 8; i++) await flushPromises();

    expect(urls.some((u) => u.includes("/api/projects/p1/waiting"))).toBe(true);
    expect(urls.some((u) => u.includes("/api/projects/p2/waiting"))).toBe(false);
    expect(urls.some((u) => u.includes("/api/projects/p3/waiting"))).toBe(false);
    expect(w.text()).not.toContain("读取失败");
    expect(w.text()).toContain("旧服务端上的提问");
    expect(w.text()).toContain("旧服务端验收");
    expect(w.text()).toContain("等你处理 2");
    w.unmount();
  });

  it("S2: starts polling when 通过并合并 is clicked in Inbox and toasts '#11 已合并' once merge settles", async () => {
    vi.useFakeTimers();
    const okToast = vi.spyOn(toast, "success").mockImplementation(() => undefined as never);
    let state: "open" | "accepting" | "merged" = "open";
    const base11 = thread(11, {
      id: "t11",
      project_id: "p1",
      title: "项目菜单",
      status: "review",
      merge_policy: "manual",
      pr_number: 41,
      pr_url: "https://github.com/x/y/pull/41",
      pr_state: "open",
      summary: "全部测试通过",
    });
    const accItem: WaitingItem = {
      id: "acc:t11",
      kind: "acceptance",
      project_id: "p1",
      project_name: "小队指挥台",
      thread_no: 11,
      thread_title: "项目菜单",
      conversation_id: "t11",
      question_id: null,
      title: "项目菜单",
      detail: "等你验收",
      url: "/projects/p1/threads/11?card=review",
      at: "2026-12-25T10:00:00Z",
    };
    let waitingPolls = 0;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = input instanceof Request ? input.url : String(input);
      const method = input instanceof Request ? input.method : (init?.method ?? "GET");
      if (url.includes("/api/threads/t11/accept") && method === "POST") {
        state = "accepting";
        return json({ ...base11, pr_state: "accepting" });
      }
      if (url.includes("/api/me/waiting")) {
        waitingPolls++;
        return json({ items: state === "merged" ? [] : [accItem] });
      }
      if (url.includes("/api/threads/t11")) {
        return json(state === "merged" ? { ...base11, status: "done", pr_state: "merged" } : { ...base11, pr_state: state });
      }
      return json({ items: [], next_cursor: null, seen_at: null, unseen: 0 });
    });

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/inbox", component: Inbox }, { path: "/:p(.*)*", component: { render: () => null } }],
    });
    await router.push("/inbox");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(Inbox, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
    for (let i = 0; i < 6; i++) await flushPromises();

    const acceptBtn = w.findAll("button").find((b) => b.text().includes("通过并合并"))!;
    await acceptBtn.trigger("click");
    for (let i = 0; i < 4; i++) await flushPromises();
    const pollsAfterClick = waitingPolls;

    // Advance 2s: useMergeWatch's own 2s timer must actively poll while pr_state is "accepting"
    await vi.advanceTimersByTimeAsync(2100);
    for (let i = 0; i < 4; i++) await flushPromises();
    expect(waitingPolls).toBeGreaterThan(pollsAfterClick);

    // Backend finishes merging; next 2s poll settles it and triggers "#11 已合并" toast
    state = "merged";
    await vi.advanceTimersByTimeAsync(2100);
    for (let i = 0; i < 6; i++) await flushPromises();
    expect(okToast).toHaveBeenCalledWith("#11 已合并");

    w.unmount();
    vi.useRealTimers();
  });

  it("N2: does not toast '#11 已合并' while an auto/pr retry is still accepting or fails again, only once actually merged", async () => {
    vi.useFakeTimers();
    const okToast = vi.spyOn(toast, "success").mockImplementation(() => undefined as never);
    let phase: "failed" | "accepting" | "failed_again" | "merged" = "failed";
    const base11 = thread(11, {
      id: "t11",
      project_id: "p1",
      title: "自动合并任务",
      status: "review",
      merge_policy: "auto",
      delivery: { value: "auto", source: "project" },
      pr_number: 41,
      pr_url: "https://github.com/x/y/pull/41",
      pr_state: "open",
      merge_error: "合并冲突",
      summary: "等待重试合并",
    });
    const accItem: WaitingItem = {
      id: "acc:t11",
      kind: "acceptance",
      project_id: "p1",
      project_name: "小队指挥台",
      thread_no: 11,
      thread_title: "自动合并任务",
      conversation_id: "t11",
      question_id: null,
      title: "自动合并任务",
      detail: "合并未完成，等你处理：合并冲突",
      url: "/projects/p1/threads/11?card=review",
      at: "2026-12-25T10:00:00Z",
    };
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = input instanceof Request ? input.url : String(input);
      const method = input instanceof Request ? input.method : (init?.method ?? "GET");
      if (url.includes("/api/threads/t11/accept") && method === "POST") {
        phase = "accepting";
        return json({ ...base11, pr_state: "accepting", merge_error: null });
      }
      if (url.includes("/api/me/waiting")) {
        // Server clears merge_error on accept, so an auto/pr thread leaves /api/me/waiting immediately while still accepting!
        return json({ items: phase === "failed" || phase === "failed_again" ? [accItem] : [] });
      }
      if (url.includes("/api/threads/t11")) {
        if (phase === "accepting") return json({ ...base11, pr_state: "accepting", merge_error: null });
        if (phase === "failed_again") return json({ ...base11, pr_state: "open", merge_error: "CI 检查未通过" });
        if (phase === "merged") return json({ ...base11, status: "done", pr_state: "merged", merge_error: null });
        return json(base11);
      }
      return json({ items: [], next_cursor: null, seen_at: null, unseen: 0 });
    });

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/inbox", component: Inbox }, { path: "/:p(.*)*", component: { render: () => null } }],
    });
    await router.push("/inbox");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(Inbox, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
    for (let i = 0; i < 6; i++) await flushPromises();

    // 1. Click retry ("重试合并"): item leaves /api/me/waiting immediately, still accepting -> must NOT toast "#11 已合并"!
    const retryBtn = w.findAll("button").find((b) => b.text().includes("重试合并"))!;
    await retryBtn.trigger("click");
    for (let i = 0; i < 6; i++) await flushPromises();
    expect(okToast).not.toHaveBeenCalledWith("#11 已合并");

    await vi.advanceTimersByTimeAsync(2100);
    for (let i = 0; i < 6; i++) await flushPromises();
    expect(okToast).not.toHaveBeenCalledWith("#11 已合并");

    // 2. Merge fails again -> must NOT toast "#11 已合并", card reappears
    phase = "failed_again";
    await vi.advanceTimersByTimeAsync(2100);
    for (let i = 0; i < 6; i++) await flushPromises();
    expect(okToast).not.toHaveBeenCalledWith("#11 已合并");

    // 3. Retry again and eventually merge -> toasts "#11 已合并" only after pr_state === "merged"
    const retryBtn2 = w.findAll("button").find((b) => b.text().includes("重试合并"))!;
    await retryBtn2.trigger("click");
    for (let i = 0; i < 6; i++) await flushPromises();
    expect(okToast).not.toHaveBeenCalledWith("#11 已合并");

    phase = "merged";
    await vi.advanceTimersByTimeAsync(2100);
    for (let i = 0; i < 6; i++) await flushPromises();
    expect(okToast.mock.calls.filter(([msg]) => msg === "#11 已合并")).toHaveLength(1);

    w.unmount();
    vi.useRealTimers();
  });

  it("N2: does not toast '#11 已合并' and stops polling when an accepting task is sent back to running", async () => {
    vi.useFakeTimers();
    const okToast = vi.spyOn(toast, "success").mockImplementation(() => undefined as never);
    let phase: "review" | "accepting" | "rejected" = "review";
    const base11 = thread(11, {
      id: "t11",
      project_id: "p1",
      title: "项目菜单",
      status: "review",
      merge_policy: "manual",
      pr_number: 41,
      pr_url: "https://github.com/x/y/pull/41",
      pr_state: "open",
      summary: "全部测试通过",
    });
    const accItem: WaitingItem = {
      id: "acc:t11",
      kind: "acceptance",
      project_id: "p1",
      project_name: "小队指挥台",
      thread_no: 11,
      thread_title: "项目菜单",
      conversation_id: "t11",
      question_id: null,
      title: "项目菜单",
      detail: "等你验收",
      url: "/projects/p1/threads/11?card=review",
      at: "2026-12-25T10:00:00Z",
    };
    let threadPolls = 0;
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = input instanceof Request ? input.url : String(input);
      const method = input instanceof Request ? input.method : (init?.method ?? "GET");
      if (url.includes("/api/threads/t11/accept") && method === "POST") {
        phase = "accepting";
        return json({ ...base11, pr_state: "accepting" });
      }
      if (url.includes("/api/me/waiting")) {
        return json({ items: phase === "rejected" ? [] : [accItem] });
      }
      if (url.includes("/api/threads/t11")) {
        threadPolls++;
        if (phase === "accepting") return json({ ...base11, pr_state: "accepting" });
        if (phase === "rejected") return json({ ...base11, status: "running", pr_state: "open", merge_error: null });
        return json(base11);
      }
      return json({ items: [], next_cursor: null, seen_at: null, unseen: 0 });
    });

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [{ path: "/inbox", component: Inbox }, { path: "/:p(.*)*", component: { render: () => null } }],
    });
    await router.push("/inbox");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(Inbox, { global: { plugins: [[VueQueryPlugin, { queryClient: qc }], router, ElementPlus] as never[] }, attachTo: document.body });
    for (let i = 0; i < 6; i++) await flushPromises();

    const acceptBtn = w.findAll("button").find((b) => b.text().includes("通过并合并"))!;
    await acceptBtn.trigger("click");
    for (let i = 0; i < 4; i++) await flushPromises();

    // Sent back / reopened mid-merge -> leaves waiting list with status "running", pr_state "open", merge_error null
    phase = "rejected";
    await vi.advanceTimersByTimeAsync(2100);
    for (let i = 0; i < 6; i++) await flushPromises();
    expect(okToast).not.toHaveBeenCalledWith("#11 已合并");

    // Polling must also have stopped now that it is no longer accepting
    const pollsAfterStop = threadPolls;
    await vi.advanceTimersByTimeAsync(4500);
    for (let i = 0; i < 4; i++) await flushPromises();
    expect(threadPolls).toBe(pollsAfterStop);
    expect(okToast).not.toHaveBeenCalledWith("#11 已合并");

    w.unmount();
    vi.useRealTimers();
  });
});
