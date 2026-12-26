// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter } from "vue-router";
import { CHAT_OPEN_KEY } from "@/components/app/thread/chatOpen";
import { deliveryOf, goalOf, milestoneOf, taskBranchesWithoutPr, taskState } from "@/components/app/thread/task";
import ThreadDetail from "@/components/app/thread/ThreadDetail.vue";
import { prLines } from "@/components/app/threadviews/delivery";
import { question, thread } from "./fixtures";
import { serverPhase } from "./server/words.mjs";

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
        phase: serverPhase("asking"),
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
        phase: serverPhase("merge error", { error: "存在冲突" }),
      }),
    );
    expect(mergeFailed).toMatchObject({ phase: "acceptance", tone: "bad", label: "合并失败", key: "卡点", text: "存在冲突" });

    const stalled = taskState(
      thread(15, {
        phase: serverPhase("stalled after the reminder"),
        counts: { ...thread(15).counts, main_total: 4, main_done: 1 },
      }),
    );
    expect(stalled).toMatchObject({ phase: "stalled", tone: "wait", label: "组长停下了", action: { id: "chat", label: "跟组长说" } });
    expect(stalled.text).toContain("剩 3 步没做完");

    const mergedWaiting = taskState(
      thread(16, {
        phase: serverPhase("merged ending"),
      }),
    );
    expect(mergedWaiting).toMatchObject({ phase: "merging", tone: "doing", label: "进行中", text: "PR 已合并，等组长收尾" });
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

    expect(deliveryOf(thread(12, { delivery: { value: "auto", source: "project" } }))).toMatchObject({
      mode: "auto",
      label: "检查通过后自动合并",
      from: "按项目默认",
      own: false,
    });

    const list = {
      state: "ready" as const,
      rev: "r1",
      archived: 0,
      done: 1,
      items: [{ id: "ms1", pos: 1, title: "第一阶段", done_when: "跑通", status: "doing" as const, done_at: null, tasks_total: 2, tasks_done: 1, tasks_archived: 0, created_at: "2026-12-25T00:00:00Z", updated_at: "2026-12-25T00:00:00Z" }],
    };
    expect(milestoneOf(thread(12, { milestone_id: "ms1" }), list)?.title).toBe("第一阶段");
    expect(milestoneOf(thread(12, { milestone_id: null }), list)).toBeUndefined();
  });

  it("lists repositories that created a task branch without opening a PR", () => {
    // Untouched repo (branch_created: false) -> not listed even though thread.branch is pre-filled
    expect(
      taskBranchesWithoutPr(
        thread(16, {
          branch: "thread/16",
          repos: [{ repo: "acme/console", base_branch: "main", branch_created: false, pr_number: null, pr_url: null, pr_state: "" }],
        }),
      ),
    ).toEqual([]);

    // Report task with branch changes and no PR -> listed in both TaskResults and finished prLines
    const reportWithBranch = thread(16, {
      status: "done",
      branch: "thread/16-audit",
      delivery: { value: "report", source: "thread" },
      repos: [
        { repo: "acme/console", base_branch: "main", branch_created: true, pr_number: null, pr_url: null, pr_state: "" },
        { repo: "acme/docs", base_branch: "main", branch_created: false, pr_number: null, pr_url: null, pr_state: "" },
      ],
    });
    expect(taskBranchesWithoutPr(reportWithBranch)).toEqual([
      { key: "branch:acme/console", repo: "acme/console", branch: "thread/16-audit", base: "main" },
    ]);
    expect(prLines(reportWithBranch)).toEqual([
      expect.objectContaining({
        key: "branch:acme/console",
        branch: "acme/console · thread/16-audit → main",
        what: "任务分支",
        look: expect.objectContaining({ label: "有改动，没开 PR" }),
      }),
    ]);

    // Repo that already opened a PR -> excluded from unmerged branches
    expect(
      taskBranchesWithoutPr(
        thread(11, {
          branch: "thread/11",
          pr_number: 41,
          repos: [{ repo: "acme/console", base_branch: "main", branch_created: true, pr_number: 41, pr_url: "https://github.com/acme/console/pull/41", pr_state: "open" }],
        }),
      ),
    ).toEqual([]);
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
          items: [{ id: "q12", kind: "question", project_id: "p1", project_name: "p", thread_no: 12, thread_title: "员工通信", conversation_id: "t12", question_id: "q12", title: "用哪个方案？", detail: "lead-1 提问", asker: "lead-1", url: "/projects/p1/threads/12?card=q12", at: "2026-12-25T10:00:00Z" }],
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

  it("colours a PR's state by its look, not by its words, and leaves the delivery row out when the server gives none", async () => {
    const t = thread(12, { id: "t12", pr_number: 41, pr_url: "https://github.com/acme/console/pull/41", pr_state: "merged" });
    const { w } = await mountTask("/projects/p1/threads/12", t);
    expect(w.get<HTMLElement>("[data-pr-state]").element.style.color).toBe("rgb(46, 125, 79)"); // INK.done
    expect(w.find("[data-task-delivery]").exists()).toBe(true);
    await w.setProps({ thread: { ...t, delivery: undefined } as never });
    expect(w.find("[data-task-delivery]").exists()).toBe(false);
    w.unmount();
  });

  it("shows task branch and repository with 有改动，没开 PR and copies branch name when no PR was opened", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });

    const reportTask = thread(16, {
      id: "t16",
      status: "done",
      title: "安全审计报告",
      branch: "thread/16-audit",
      repos: [{ repo: "acme/crew-console", base_branch: "develop", branch_created: true, pr_number: null, pr_url: null, pr_state: "" }],
    });
    const { w } = await mountTask("/projects/p1/threads/16", reportTask);
    const row = w.get("[data-task-branch]");
    expect(row.get("[data-branch-name]").text()).toBe("thread/16-audit");
    expect(row.get("[data-branch-repo]").text()).toBe("acme/crew-console");
    expect(row.text()).toContain("有改动，没开 PR");
    expect(w.find("[data-task-results]").text()).not.toContain("没有留下文件或 PR");

    await row.get("[data-copy-branch]").trigger("click");
    await flushPromises();
    expect(writeText).toHaveBeenCalledWith("thread/16-audit");
    w.unmount();
  });
});
