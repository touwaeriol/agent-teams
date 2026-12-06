// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter, RouterView } from "vue-router";
import type { AgentRunDetailView, AgentRunView, NodeBrief, OfficeEmployeeView } from "@/api/views";
import AgentsView from "@/components/app/agents/AgentsView.vue";
import Office from "@/pages/Office.vue";
import {
  buildRunTranscript,
  cacheHitPercent,
  foldTimeline,
  formatClockTime,
  formatDurationSeconds,
  isTimeoutWarn,
  runTimeLabel,
  timeoutGraceText,
} from "@/components/app/agents/agents";
import {
  buildAttentionItems,
  buildNodeRacks,
  buildPixelWorkspaces,
  computeOfficeHeadline,
  defaultPixelExpanded,
  filterRecentDoneRuns,
  groupActiveRunsByThread,
  questionForRun,
} from "@/pages/office/logic";
import { question, thread } from "./fixtures";

function makeRun(handle: string, status: AgentRunView["status"], extra: Partial<AgentRunView> = {}): AgentRunView {
  return {
    id: `ar_${extra.thread_no ?? 128}_${handle}`,
    thread_id: extra.thread_id ?? `th_${extra.thread_no ?? 128}`,
    thread_no: extra.thread_no ?? 128,
    thread_title: extra.thread_title ?? "办公室重设计",
    handle,
    title: `任务 ${handle}`,
    def_kind: "role",
    def_name: "dev",
    runtime: "claude",
    model: "claude-opus-5-5",
    node_id: "n1",
    node_name: "ovh-node-1",
    status,
    queue_reason: "",
    group: "",
    branch: `thread/128/agent/${handle}`,
    merged: false,
    read_only: false,
    progress: "",
    session_id: `ses_${handle}`,
    timeout_min: 120,
    timeout_at: null,
    warned_at: null,
    attempts: 0,
    error_kind: "",
    created_at: "2026-12-06T10:00:00Z",
    started_at: status === "queued" ? null : "2026-12-06T10:01:00Z",
    finished_at: null,
    usage: { input_tokens: 0, output_tokens: 0, cache_read_tokens: 0, cache_write_tokens: 0, cost_usd: 0, turns: 0 },
    result: undefined,
    ...extra,
  };
}

describe("run duration, timeout warning, timeline folding and transcript", () => {
  const now = Date.parse("2026-12-06T10:25:00Z");

  it("formats elapsed running time, queued wait time and stats seconds", () => {
    expect(runTimeLabel(makeRun("a1", "running", { started_at: "2026-12-06T10:05:00Z" }), now)).toBe("20 分");
    expect(runTimeLabel(makeRun("a2", "queued", { created_at: "2026-12-06T10:21:00Z" }), now)).toBe("排队 4 分");
    expect(formatDurationSeconds(0)).toBe("—");
    expect(formatDurationSeconds(42)).toBe("42 秒");
    expect(formatDurationSeconds(840)).toBe("14 分");
    expect(formatDurationSeconds(554)).toBe("9 分 14 秒");
    expect(formatDurationSeconds(7500)).toBe("2 小时 5 分");
  });

  it("detects timeout warnings from warned_at or local timeout_at comparison", () => {
    const clean = makeRun("a1", "running", { timeout_at: "2026-12-06T11:00:00Z" });
    const localDue = makeRun("a2", "running", { timeout_at: "2026-12-06T10:20:00Z", timeout_min: 120 });
    const serverWarned = makeRun("a3", "running", { warned_at: "2026-12-06T10:22:00Z", timeout_at: "2026-12-06T11:00:00Z" });
    const finished = makeRun("a4", "completed", { warned_at: "2026-12-06T10:10:00Z" });
    expect(isTimeoutWarn(clean, now)).toBe(false);
    expect(isTimeoutWarn(localDue, now)).toBe(true);
    expect(isTimeoutWarn(serverWarned, now)).toBe(true);
    expect(isTimeoutWarn(finished, now)).toBe(false);
    expect(timeoutGraceText(localDue, now)).toBe("25 分后自动取消");
  });

  it("folds 2+ consecutive tool events into one group while preserving milestones", () => {
    const folded = foldTimeline([
      { actor: "", at: "2026-12-06T10:01:00Z", kind: "started", text: "ovh-node-1" },
      { actor: "", at: "2026-12-06T10:02:00Z", kind: "tool", text: "read_file Office.vue" },
      { actor: "", at: "2026-12-06T10:02:10Z", kind: "tool", text: "read_file logic.ts" },
      { actor: "", at: "2026-12-06T10:02:20Z", kind: "tool", text: "grep_search office" },
      { actor: "", at: "2026-12-06T10:05:00Z", kind: "progress", text: "已完成调研" },
      { actor: "", at: "2026-12-06T10:06:00Z", kind: "tool", text: "write_file Office.vue" },
      { actor: "", at: "2026-12-06T10:10:00Z", kind: "finished", text: "测试全绿" },
    ]);
    expect(folded.map((e) => e.kind)).toEqual(["started", "tool_group", "progress", "tool", "finished"]);
    expect(folded[1].title).toBe("连续工具调用 ×3");
    expect(folded[1].foldedTools).toHaveLength(3);
    expect(folded[1].detail).toContain("read_file Office.vue");
    expect(folded[3].title).toBe("write_file Office.vue");
  });

  it("computes cache hit percentage and builds stitched run transcript", () => {
    expect(cacheHitPercent({ input_tokens: 50_000, cache_read_tokens: 150_000 })).toBe(75);
    expect(cacheHitPercent(null)).toBe(0);
    expect(formatClockTime("10:41:05")).toBe("10:41:05");

    const detail: AgentRunDetailView = {
      ...makeRun("a4", "completed", { finished_at: "2026-12-06T10:20:00Z" }),
      instruction: "重写办公室页面",
      inputs: {},
      repos: null,
      output_tail: "vitest passed",
      timeline: [
        { actor: "", at: "2026-12-06T10:01:00Z", kind: "started", text: "分配节点" },
        { actor: "user", at: "2026-12-06T10:08:00Z", kind: "message", text: "记得加暗色截图" },
      ],
      result: { handle: "a4", status: "completed", summary: "已完成全部三标签页", checks: [{ command: "npm test", ok: true }] },
    };
    const blocks = buildRunTranscript(detail);
    expect(blocks.map((b) => b.kind)).toEqual(["instruction", "message", "timeline", "output", "summary"]);
    expect(blocks[1].author).toBe("user → a4");
    expect(blocks[4].checks).toHaveLength(1);
  });
});

describe("office grouping, attention merging and lightweight pixel workspace", () => {
  const now = Date.parse("2026-12-06T10:55:00Z");
  const t128 = thread(128, { id: "th_128", title: "办公室重设计", status: "running", branch: "thread/128-work" });
  const t127 = thread(127, { id: "th_127", title: "去掉项目编制", status: "running", pr_number: 170 });
  const t124 = thread(124, { id: "th_124", title: "容器升级文档", status: "review", pr_number: 166 });
  const t120 = thread(120, { id: "th_120", title: "已归档历史", status: "done" });

  const runs: AgentRunView[] = [
    makeRun("a1", "running", { thread_no: 128, progress: "编写组件" }),
    makeRun("a3", "queued", { thread_no: 128, queue_reason: "等待槽位" }),
    makeRun("a4", "running", { thread_no: 127, def_name: "dev" }),
    makeRun("a5", "running", { thread_no: 127, timeout_at: "2026-12-06T10:50:00Z", timeout_min: 120 }),
    makeRun("a2", "interrupted", { thread_no: 127 }),
    makeRun("a9", "completed", { thread_no: 128, merged: true, finished_at: "2026-12-06T10:40:00Z" }),
    makeRun("a8", "failed", { thread_no: 127, error_kind: "node_lost", finished_at: "2026-12-06T10:30:00Z" }),
  ];

  const questions = [
    question("q18", { thread_no: 127, kind: "approval", asker: "a4", status: "open", text: "请求执行测试" }),
    question("q19", { thread_no: 128, kind: "question", asker: "lead", status: "open", text: "窄屏默认折叠？" }),
  ];

  const employees: OfficeEmployeeView[] = [
    { id: "c1", name: "leader", tier: "coordinator", role: "coordinator", title: "统筹", runtime: "claude", node: null, look: { color: "#7A4FD1", outfit: "hoodie", accessory: "headset", hair: null }, status: null },
    { id: "l128", name: "lead-128", tier: "lead", role: "lead", title: "组长", runtime: "claude", node: { id: "n1", name: "ovh-node-1", online: true }, look: { color: "#C8622A", outfit: "suit", accessory: "none", hair: null }, status: { state: "waiting", bubble: "等子代理完成", since: "" }, thread_no: 128 },
  ];

  it("merges questions, approvals, review threads, timeout warnings, interrupted and queued runs", () => {
    expect(questionForRun(questions, 127, "a4")?.id).toBe("q18");
    expect(questionForRun(questions, 128, "a1")).toBeUndefined();

    const attn = buildAttentionItems({ threads: [t128, t127, t124, t120], runs, questions, focusThread: null, now });
    expect(attn.map((x) => x.kind)).toEqual(["question", "question", "review", "timeout_warn", "interrupted", "queued"]);
    expect(attn[0].kind === "question" && attn[0].run?.handle).toBe("a4");

    const scoped = buildAttentionItems({ threads: [t128, t127, t124], runs, questions, focusThread: 128, now });
    expect(scoped.map((x) => x.kind)).toEqual(["question", "queued"]);

    expect(computeOfficeHeadline({ threads: [t128, t127, t124, t120], runs, questions, now })).toEqual({
      running: 4,
      queued: 1,
      attention: 6,
      openQuestions: 2,
      activeThreads: 2,
    });
  });

  it("groups active runs by thread and filters recent 24h finished runs", () => {
    const groups = groupActiveRunsByThread({
      threads: [t128, t127, t124, t120],
      runs,
      employees,
      ci: { "128": [{ name: "web", status: "completed", conclusion: "success", url: "", summary: "" }] },
      focusThread: null,
      query: "",
    });
    expect(groups.map((g) => g.threadNo)).toEqual([128, 127]);
    expect(groups[0].runs.map((r) => r.handle)).toEqual(["a1", "a3"]);
    expect(groups[0].ci.tone).toBe("ok");

    expect(filterRecentDoneRuns(runs, "all").map((r) => r.handle)).toEqual(["a9", "a8"]);
    expect(filterRecentDoneRuns(runs, "bad").map((r) => r.handle)).toEqual(["a8"]);
    expect(filterRecentDoneRuns(runs, "merged").map((r) => r.handle)).toEqual(["a9"]);
  });

  it("seats only active workspaces (lead + active/queued runs) with single-line non-overlapping nametags", () => {
    expect(defaultPixelExpanded(1440)).toBe(true);
    expect(defaultPixelExpanded(700)).toBe(true);
    expect(defaultPixelExpanded(699)).toBe(false);
    expect(defaultPixelExpanded(390)).toBe(false);

    const stage = buildPixelWorkspaces({
      threads: [t128, t127, t124, t120],
      runs,
      employees,
      questions,
      now,
    });
    // Only running threads #128 and #127 get rooms; review (#124) and done (#120) do not draw empty rooms.
    expect(stage.rooms.map((r) => r.threadNo)).toEqual([128, 127]);
    expect(stage.rooms[0].seats.map((s) => s.nametag)).toEqual(["组长 · lead", "dev · a1", "dev · a3"]);
    expect(stage.rooms[0].seats[2].queued).toBe(true);
    expect(stage.rooms[1].seats.map((s) => s.nametag)).toEqual(["组长 · lead", "dev · a2", "dev · a4", "dev · a5"]);
    // a4 has an open approval question -> raises hand & warn bubble
    const a4Seat = stage.rooms[1].seats.find((s) => s.handle === "a4")!;
    expect(a4Seat.warn).toBe(true);
    expect(a4Seat.bubble).toContain("等你审批");
    expect(a4Seat.pixels.length).toBeGreaterThan(20);

    const nodes: NodeBrief[] = [
      { id: "n1", name: "ovh-1", online: true, active_sessions: 2, parked_sessions: 0, queued: 0, slots: 4 },
      { id: "n2", name: "dmit-1", online: true, active_sessions: 4, parked_sessions: 0, queued: 1, slots: 4 },
      { id: "n3", name: "mac", online: false, active_sessions: 0, parked_sessions: 0, queued: 0, slots: 2 },
    ];
    const racks = buildNodeRacks(nodes);
    expect(racks[0].leds).toEqual(["on", "on", "off", "off"]);
    expect(racks[1].leds).toEqual(["warn", "warn", "warn", "warn"]);
    expect(racks[2].leds).toEqual(["offline", "offline"]);
  });
});

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("Office.vue and shared Run Detail Drawer", () => {
  it("renders the three office tabs, collapses empty attention bar, and shares the 4-tab drawer with AgentsView", async () => {
    const r1 = makeRun("a1", "running", {
      thread_id: "th_128",
      thread_no: 128,
      title: "重写办公室页面",
      progress: "正在运行单元测试",
      usage: { input_tokens: 12000, output_tokens: 1500, cache_read_tokens: 36000, cache_write_tokens: 2000, cost_usd: 0.42, turns: 4 },
    });
    const rDone = makeRun("a2", "completed", {
      thread_id: "th_128",
      thread_no: 128,
      title: "完成设计交付物",
      merged: true,
      finished_at: "2026-12-06T10:20:00Z",
    });
    const detail: AgentRunDetailView = {
      ...r1,
      instruction: "按原型实现办公室三标签页与共用抽屉",
      inputs: { files: ["web/src/pages/Office.vue"] },
      repos: [{ repo: "touwaeriol/agent-teams", base: "develop" }],
      output_tail: "✓ 56 tests passed",
      timeline: [
        { actor: "", at: "2026-12-06T10:01:00Z", kind: "started", text: "ovh-node-1" },
        { actor: "", at: "2026-12-06T10:02:00Z", kind: "tool", text: "read_file A" },
        { actor: "", at: "2026-12-06T10:02:05Z", kind: "tool", text: "read_file B" },
        { actor: "", at: "2026-12-06T10:10:00Z", kind: "progress", text: "正在运行单元测试" },
      ],
    };

    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = new URL(input instanceof Request ? input.url : String(input), "http://localhost");
      const p = url.pathname;
      let body: unknown = {};
      if (p === "/api/projects/p1") body = { id: "p1", name: "agent-teams", repos: [], work_mode: "worktree" };
      else if (p === "/api/projects/p1/office") {
        body = {
          threads: [thread(128, { id: "th_128", title: "办公室重设计", status: "running" })],
          employees: [],
          nodes: [{ id: "n1", name: "ovh-node-1", online: true, active_sessions: 2, parked_sessions: 0, queued: 0, slots: 4 }],
          ci: {},
          runs: [r1, rDone],
          last_event_id: 1,
        };
      } else if (p === "/api/projects/p1/waiting") body = { questions: [], reviews: [] };
      else if (p === "/api/roles") body = { roles: [{ id: "r_dev", tier: "member", role: "dev", title: "工程师", description: "写代码", look: { color: "#2F6FDB", outfit: "tee", accessory: "none", hair: null } }], warnings: [] };
      else if (p === "/api/projects/p1/agents/stats") {
        body = {
          from: "2026-11-30T00:00:00Z",
          to: "2026-12-06T12:00:00Z",
          total: 12,
          by_status: { running: 1, completed: 10, failed: 1 },
          completion_rate: 0.91,
          peak_concurrency: 4,
          by_def: [{ def_kind: "role", def_name: "dev", total: 12, completed: 10, failed: 1, avg_duration_s: 600, cost_usd: 4.5, input_tokens: 100000, output_tokens: 12000 }],
          by_thread: [{ thread_no: 128, thread_title: "办公室重设计", total: 4, active: 1, completed: 3, failed: 0 }],
        };
      } else if (p === "/api/projects/p1/agents") body = { runs: [r1, rDone], next_before: null };
      else if (p === "/api/projects/p1/usage") body = { cost_usd_est: 4.5, turns: 20, tokens: { input: 50000, output: 12000, cache_read: 50000, cache_write: 5000 }, by_day: [], by_thread: [], by_employee: [] };
      else if (p === "/api/threads/th_128/agents") body = { items: [r1, rDone] };
      else if (p === "/api/threads/th_128/agents/a1") body = detail;
      else if (p === "/api/threads/th_128/agents/a1/files") body = { base: "thread/128-work", head: "thread/128/agent/a1", files: [{ filename: "web/src/pages/Office.vue", status: "modified", additions: 120, deletions: 40 }], truncated: false };
      else if (p === "/api/projects/p1/deliverables") body = { items: [] };
      else if (p.endsWith("/activity")) body = { items: [], next_cursor: null };
      return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
    });

    const router = createRouter({
      history: createMemoryHistory(),
      routes: [
        { path: "/projects/:pid/office", component: Office },
        { path: "/:rest(.*)*", component: { render: () => null } },
      ],
    });
    await router.push("/projects/p1/office");
    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    const w = mount(RouterView, { global: { plugins: [router, [VueQueryPlugin, { queryClient: qc }], ElementPlus] as never[] }, attachTo: document.body });
    await flushPromises();

    // Never paints body dark, never shows "编制", collapses 0-item attention bar above pixel workspace
    expect(w.text()).not.toContain("编制");
    expect(w.find("[data-attention-empty]").exists()).toBe(true);
    const attNode = w.get("[data-attention-empty]").element;
    const pixelNode = w.get("[data-pixel-room='128']").element;
    expect(Boolean(attNode.compareDocumentPosition(pixelNode) & Node.DOCUMENT_POSITION_FOLLOWING)).toBe(true);
    expect(w.find("[data-thread-group='128']").exists()).toBe(true);

    // Click run card to open the shared 4-tab drawer
    await w.get("[data-agent='a1']").trigger("click");
    await flushPromises();
    const drawer = document.body.querySelector("[data-agent-output]")!;
    expect(drawer).not.toBeNull();
    expect(drawer.textContent).toContain("连续工具调用 ×2");

    // Switch drawer sub-tabs: files & usage
    document.body.querySelector<HTMLButtonElement>("[data-drawer-tab='files']")!.click();
    await flushPromises();
    expect(drawer.textContent).toContain("web/src/pages/Office.vue");
    expect(drawer.textContent).toContain("+120");

    document.body.querySelector<HTMLButtonElement>("[data-drawer-tab='usage']")!.click();
    await flushPromises();
    expect(drawer.textContent).toContain("$0.42");
    expect(drawer.textContent).toContain("75%");

    // Switch main office tabs: 岗位与历史 & 项目汇总
    const mainTabs = w.findAll("[role='tablist'] [role='tab']");
    await mainTabs[1].trigger("click");
    await flushPromises();
    expect(w.text()).toContain("岗位模板与调用统计");

    await mainTabs[2].trigger("click");
    await flushPromises();
    expect(w.text()).toContain("91%");
    expect(w.text()).toContain("ovh-node-1");
    w.unmount();

    // Thread panel AgentsView opens the exact same 4-tab drawer
    document.body.innerHTML = "";
    const av = mount(AgentsView, {
      props: { thread: thread(128, { id: "th_128", project_id: "p1" }) },
      global: { plugins: [router, [VueQueryPlugin, { queryClient: qc }], ElementPlus] as never[] },
      attachTo: document.body,
    });
    await flushPromises();
    await av.get("[data-agent='a1'] button").trigger("click");
    await flushPromises();
    expect(document.body.querySelectorAll("[data-drawer-tab]")).toHaveLength(4);
    av.unmount();
  });
});
