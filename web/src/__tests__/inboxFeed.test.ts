// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import type { FeedEntry, WaitingItem } from "@/api/views";
import { compareIsoNano, feedEntryUrl, groupFeedDays, isFeedUnread } from "@/components/app/inbox/feed";
import { useInbox } from "@/components/app/inbox/useInbox";
import Inbox from "@/pages/Inbox.vue";
import { defineComponent } from "vue";
import { thread } from "./fixtures";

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
});
