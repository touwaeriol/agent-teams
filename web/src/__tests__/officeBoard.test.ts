// @vitest-environment jsdom
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { flushPromises, mount } from "@vue/test-utils";
import ElementPlus from "element-plus";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createMemoryHistory, createRouter, RouterView } from "vue-router";
import type { AgentRunDetailView, AgentRunEntryView, AgentRunView, NodeBrief, OfficeEmployeeView, RoleView } from "@/api/views";
import Office from "@/pages/Office.vue";
import { attentionTarget, buildOfficeFloor, defaultSelection, stepSelection } from "@/pages/office/floor";
import { MIN_RUN_DESKS, NARROW_WIDTH, planFloor, type FloorPlan } from "@/office/floorplan";
import { AGENT_DETAIL_REFRESH_MS, applyProjectEvent, PROJECT_EVENTS } from "@/api/events";
import { keys } from "@/api/queries";
import type { OfficeSnapshot } from "@/api/views";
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
  activeOfficeThreadNos,
  buildAttentionItems,
  buildNodeRacks,
  computeOfficeHeadline,
  filterRecentDoneRuns,
  listActiveOfficeRuns,
  questionForRun,
  roleTitleMap,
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
      entries: null,
      entries_source: "legacy",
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

describe("unified office seating, flat run sorting and headline active thread count", () => {
  const now = Date.parse("2026-12-06T10:55:00Z");
  // #129 is status=running on the thread record, but its lead is idle and it has 0 open runs -> omitted!
  const t129 = thread(129, { id: "th_129", title: "空闲讨论串", status: "running" });
  const t128 = thread(128, { id: "th_128", title: "办公室重设计", status: "running", branch: "thread/128-work" });
  const t127 = thread(127, { id: "th_127", title: "去掉项目编制", status: "running", pr_number: 170 });
  // #125 is in review (待验收) yet still has a lingering active run -> counted & drawn!
  const t125 = thread(125, { id: "th_125", title: "待验收仍有子代理", status: "review", pr_number: 169 });
  // #124 is in review with no active lead and no active run -> not drawn in office or counted as active!
  const t124 = thread(124, { id: "th_124", title: "容器升级文档", status: "review", pr_number: 166 });
  const t120 = thread(120, { id: "th_120", title: "已归档历史", status: "done" });

  const runs: AgentRunView[] = [
    makeRun("a1", "running", { thread_no: 128, started_at: "2026-12-06T10:20:00Z", progress: "编写组件" }),
    makeRun("a3", "queued", { thread_no: 128, created_at: "2026-12-06T10:35:00Z", queue_reason: "等待槽位" }),
    makeRun("a6", "queued", { thread_no: 127, created_at: "2026-12-06T10:45:00Z", queue_reason: "等待槽位" }),
    makeRun("a4", "running", { thread_no: 127, def_name: "dev", started_at: "2026-12-06T10:15:00Z" }),
    makeRun("a5", "running", { thread_no: 127, started_at: "2026-12-06T10:05:00Z", timeout_at: "2026-12-06T10:50:00Z", timeout_min: 120 }),
    makeRun("a2", "interrupted", { thread_no: 127, started_at: "2026-12-06T10:12:00Z" }),
    makeRun("a1", "running", { thread_no: 125, def_name: "qa", started_at: "2026-12-06T10:42:00Z", thread_title: "待验收仍有子代理" }),
    makeRun("a9", "completed", { thread_no: 128, merged: true, finished_at: "2026-12-06T10:40:00Z" }),
    makeRun("a8", "failed", { thread_no: 127, error_kind: "node_lost", finished_at: "2026-12-06T10:30:00Z" }),
  ];

  const questions = [
    question("q18", { thread_no: 127, kind: "approval", asker: "a4", status: "open", text: "请求执行测试" }),
    question("q19", { thread_no: 128, kind: "question", asker: "lead", status: "open", text: "窄屏默认折叠？" }),
  ];

  const employees: OfficeEmployeeView[] = [
    { id: "c1", name: "leader", tier: "coordinator", role: "coordinator", title: "统筹", runtime: "claude", node: null, look: { color: "#7A4FD1", outfit: "hoodie", accessory: "headset", hair: null }, status: null },
    { id: "l129", name: "lead-129", tier: "lead", role: "lead", title: "组长", runtime: "claude", node: { id: "n1", name: "ovh-node-1", online: true }, look: { color: "#C8622A", outfit: "suit", accessory: "none", hair: null }, status: { state: "idle", bubble: "", since: "" }, thread_no: 129 },
    { id: "l128", name: "lead-128", tier: "lead", role: "lead", title: "组长", runtime: "claude", node: { id: "n1", name: "ovh-node-1", online: true }, look: { color: "#C8622A", outfit: "suit", accessory: "none", hair: null }, status: { state: "waiting", bubble: "等子代理完成", since: "" }, thread_no: 128 },
    { id: "l127", name: "lead-127", tier: "lead", role: "lead", title: "组长", runtime: "claude", node: { id: "n1", name: "ovh-node-1", online: true }, look: { color: "#C8622A", outfit: "suit", accessory: "none", hair: null }, status: { state: "idle", bubble: "", since: "" }, thread_no: 127 },
    { id: "l125", name: "lead-125", tier: "lead", role: "lead", title: "组长", runtime: "claude", node: { id: "n1", name: "ovh-node-1", online: true }, look: { color: "#C8622A", outfit: "suit", accessory: "none", hair: null }, status: { state: "idle", bubble: "", since: "" }, thread_no: 125 },
  ];

  const roles: Pick<RoleView, "tier" | "role" | "title" | "look">[] = [
    { tier: "lead", role: "lead", title: "组长", look: { color: "#C8622A", outfit: "suit", accessory: "none", hair: null } },
    { tier: "member", role: "dev", title: "开发", look: { color: "#2F6FDB", outfit: "tee", accessory: "none", hair: null } },
    { tier: "member", role: "qa", title: "测试", look: { color: "#6E56CF", outfit: "coat", accessory: "glasses", hair: null } },
  ];

  const allThreads = [t129, t128, t127, t125, t124, t120];

  it("merges attention items and counts active threads consistently with drawn office seats (including review threads with runs)", () => {
    expect(questionForRun(questions, 127, "a4")?.id).toBe("q18");
    expect(questionForRun(questions, 128, "a1")).toBeUndefined();

    const attn = buildAttentionItems({ threads: allThreads, runs, questions, focusThread: null, now });
    expect(attn.map((x) => x.kind)).toEqual(["question", "question", "review", "review", "timeout_warn", "interrupted", "queued", "queued"]);
    expect(attn[0].kind === "question" && attn[0].run?.handle).toBe("a4");

    const scoped = buildAttentionItems({ threads: allThreads, runs, questions, focusThread: 128, now });
    expect(scoped.map((x) => x.kind)).toEqual(["question", "queued"]);

    // Active threads: #128 (active lead + runs), #127 (active runs), #125 (review with active run).
    // Excludes #129 (idle lead + 0 runs), #124 (review + 0 runs), #120 (done).
    expect(activeOfficeThreadNos({ threads: allThreads, runs, employees, questions })).toEqual([128, 127, 125]);
    expect(computeOfficeHeadline({ threads: allThreads, runs, employees, questions, now })).toEqual({
      running: 5,
      queued: 2,
      attention: 8,
      openQuestions: 2,
      activeThreads: 3,
    });
  });

  it("sorts flat active runs by status priority (attention -> running -> queued) and timestamp, and filters recent done runs", () => {
    const flat = listActiveOfficeRuns({
      runs,
      questions,
      now,
      roleTitles: roleTitleMap(roles),
    });
    // Expected order:
    // 1. Needs attention: 127/a4 (open approval) -> 127/a5 (timeout warn) -> 127/a2 (interrupted)
    // 2. Running (newest started_at first): 125/a1 (10:42) -> 128/a1 (10:20)
    // 3. Queued (newest created_at first): 127/a6 (10:45) -> 128/a3 (10:35)
    expect(flat.map((r) => `${r.thread_no}/${r.handle}`)).toEqual([
      "127/a4",
      "127/a5",
      "127/a2",
      "125/a1",
      "128/a1",
      "127/a6",
      "128/a3",
    ]);

    // Thread filter chip narrows the flat list while keeping priority order
    expect(listActiveOfficeRuns({ runs, questions, now, focusThread: 128 }).map((r) => r.handle)).toEqual(["a1", "a3"]);
    // Search matches role title or thread tag
    expect(listActiveOfficeRuns({ runs, questions, now, query: "测试", roleTitles: roleTitleMap(roles) }).map((r) => `${r.thread_no}/${r.handle}`)).toEqual(["125/a1"]);

    expect(filterRecentDoneRuns(runs, "all").map((r) => r.handle)).toEqual(["a9", "a8"]);
    expect(filterRecentDoneRuns(runs, "bad").map((r) => r.handle)).toEqual(["a8"]);
    expect(filterRecentDoneRuns(runs, "merged").map((r) => r.handle)).toEqual(["a9"]);
  });

  it("seats every active thread's lead, every open run at a stable desk, the lounge and all servers on the big office floor", () => {
    const nodes: NodeBrief[] = [
      { id: "n1", name: "ovh-1", online: true, active_sessions: 2, parked_sessions: 1, queued: 0, slots: 4 },
      { id: "n2", name: "dmit-1", online: true, active_sessions: 0, parked_sessions: 0, queued: 0, slots: 4 },
      { id: "n3", name: "mac", online: false, active_sessions: 0, parked_sessions: 0, queued: 0, slots: 2 },
    ];
    const floor = buildOfficeFloor({ threads: allThreads, runs, employees, roles: roles as RoleView[], questions, nodes, now });

    // 1180 × 860 with the base headcount: 4 lead desks and 3 × 6 open desks even when few people work
    expect(floor.plan.width).toBe(1180);
    expect(floor.plan.height).toBe(860);
    expect(floor.plan.leadDesks).toHaveLength(4);
    expect(floor.plan.runDesks).toHaveLength(MIN_RUN_DESKS);
    expect(floor.plan.rooms.map((r) => r.id)).toEqual(["dev", "coordinator", "lounge", "machine"]);

    // One lead desk per active thread (#129 idle, #124 review without runs, #120 done are not drawn)
    expect(floor.leads.map((p) => p.nametag)).toEqual(["#128 办公室重设计", "#127 去掉项目编制", "#125 待验收仍有子代理"]);
    const lead128 = floor.leads[0];
    expect(lead128.bubble).toBe("等你决定");
    expect(lead128.screen).toBe("waiting");
    expect(lead128.raised).toBe(true);
    expect(floor.leads[1].bubble).toBe("协调子代理");
    expect(floor.coordinator?.bubble).toBe("3 个活跃讨论串推进中");

    // Seats stay put: thread (newest first) then handle order, status never reshuffles them
    expect(floor.runs.map((p) => `${p.threadNo}/${p.run?.handle}`)).toEqual(["128/a1", "128/a3", "127/a2", "127/a4", "127/a5", "127/a6", "125/a1"]);
    expect(floor.runs.map((p) => p.desk?.key)).toEqual(["run0", "run1", "run2", "run3", "run4", "run5", "run6"]);
    expect(floor.runs[0].nametag).toBe("a1 · 开发 #128");
    const byHandle = (no: number, h: string) => floor.runs.find((p) => p.threadNo === no && p.run?.handle === h)!;
    expect(byHandle(128, "a1")).toMatchObject({ bubble: "编写组件", screen: "typing", anim: "typing", tone: "info" });
    expect(byHandle(128, "a3")).toMatchObject({ bubble: "等待槽位", screen: "waiting", tone: "warn" });
    expect(byHandle(127, "a4")).toMatchObject({ bubble: "等你审批", screen: "waiting", raised: true, tone: "warn" });
    expect(byHandle(127, "a5")).toMatchObject({ bubble: "超时预警", screen: "broken", tone: "error" });
    expect(byHandle(127, "a4").selection).toEqual({ kind: "run", tid: "th_127", handle: "a4", title: "任务 a4", threadNo: 127 });
    for (const p of [...floor.leads, ...floor.runs]) expect(p.nametag).not.toMatch(/[\r\n]/);

    // Painted scene: every occupied desk has a person, empty desks keep a dark screen
    expect(Object.keys(floor.scene.desks)).toHaveLength(3 + 7 + 1);
    expect(floor.scene.desks.run0.person).toBeDefined();
    expect(floor.scene.desks.run17).toBeUndefined();

    // Lounge: the latest finished runs with ✓ / ✕ badges
    expect(floor.done.map((p) => p.nametag)).toEqual(["✓ #128·a9", "✕ #127·a8"]);
    expect(floor.doneMore).toBe(0);

    // Machine room: every server, online or not, with how many of ours run there
    expect(floor.racks.map((r) => [r.name, r.online, r.members])).toEqual([
      ["ovh-1", true, 10],
      ["dmit-1", true, 0],
      ["mac", false, 0],
    ]);
    expect(floor.scene.racks[0].slots.map((s) => s.led)).toEqual(["on", "on", "parked", "off"]);
    expect(floor.scene.racks[2].slots.map((s) => s.led)).toEqual(["error", "off", "off", "off"]);

    // Clicking a rack filters: whoever is not on it is dimmed
    const filtered = buildOfficeFloor({ threads: allThreads, runs, employees, roles: roles as RoleView[], questions, nodes, now, nodeFilter: "n2" });
    expect(filtered.runs.every((p) => p.dim)).toBe(true);
    expect(filtered.racks.map((r) => r.dim)).toEqual([true, false, true]);

    const racks = buildNodeRacks(nodes);
    expect(racks[0].leds).toEqual(["on", "on", "off", "off"]);
    expect(racks[2].leds).toEqual(["offline", "offline"]);
  });

  it("grows rows for more leads, runs and servers and keeps every rack inside the machine room", () => {
    const big = planFloor({ leads: 6, runs: 25, racks: 16 });
    expect(big.leadDesks.length).toBeGreaterThanOrEqual(6);
    expect(big.leadDesks.length % 4).toBe(0);
    expect(big.runDesks.length).toBeGreaterThanOrEqual(25);
    expect(big.height).toBeGreaterThan(860);
    expect(big.rackSpots).toHaveLength(16);
    expectInside(big);
    const run = big.runDesks;
    expect(new Set(run.map((d) => `${d.x},${d.y}`)).size).toBe(run.length);
  });

  it("lays the office out for the viewport it gets: wider and taller screens get more desks, no 1180 cap, phones stack the rooms", () => {
    const sizes = [
      { width: 375, height: 720 },
      { width: 1180, height: 860 },
      { width: 1920, height: 1080 },
      { width: 2560, height: 1440 },
    ];
    const plans = sizes.map((v) => planFloor({ leads: 2, runs: 5, racks: 12, ...v }));
    const [phone, base, fhd, qhd] = plans;
    plans.forEach((p, i) => {
      // The canvas is exactly as wide as the container and at least as tall
      expect(p.width).toBe(sizes[i].width);
      expect(p.height).toBeGreaterThanOrEqual(sizes[i].height);
      // Rooms reach the right and bottom edges (16 px wall gap wide, 8 px on phones): no dead borders
      const pad = sizes[i].width < NARROW_WIDTH ? 8 : 16;
      expect(Math.max(...p.rooms.map((r) => r.rect[0] + r.rect[2]))).toBe(p.width - pad);
      expect(Math.max(...p.rooms.map((r) => r.rect[1] + r.rect[3]))).toBe(p.height - pad);
      if (sizes[i].width >= NARROW_WIDTH) expect(p.runDesks.length).toBeGreaterThanOrEqual(MIN_RUN_DESKS);
      expectInside(p);
    });
    expect(base.width).toBe(1180);
    expect(fhd.width).toBe(1920);
    expect(qhd.width).toBe(2560);
    expect(qhd.height).toBe(1440);
    // Columns follow the width, rows fill the height
    const perRow = (p: FloorPlan) => new Set(p.runDesks.map((d) => d.x)).size;
    const rows = (p: FloorPlan) => new Set(p.runDesks.map((d) => d.y)).size;
    expect(perRow(base)).toBe(6);
    expect(perRow(fhd)).toBeGreaterThan(perRow(base));
    expect(perRow(qhd)).toBeGreaterThan(perRow(fhd));
    expect(rows(qhd)).toBeGreaterThanOrEqual(rows(fhd));
    expect(qhd.runDesks.length).toBeGreaterThan(fhd.runDesks.length);
    expect(fhd.runDesks.length).toBeGreaterThan(base.runDesks.length);
    expect(new Set(qhd.leadDesks.map((d) => d.x)).size).toBeGreaterThan(new Set(base.leadDesks.map((d) => d.x)).size);
    const rackCols = (p: FloorPlan) => new Set(p.rackSpots.map((r) => r.x)).size;
    expect(rackCols(qhd)).toBeGreaterThan(rackCols(base));
    // Phone: rooms stacked full width (coordinator, dev, machine, lounge), the plan scrolls down
    const order = [...phone.rooms].sort((a, b) => a.rect[1] - b.rect[1]).map((r) => r.id);
    expect(order).toEqual(["coordinator", "dev", "machine", "lounge"]);
    for (const r of phone.rooms) expect(r.rect[2]).toBe(375 - 16);
    expect(perRow(phone)).toBe(3);
    expect(phone.height).toBeGreaterThan(720);
    // Phones draw no spare rows: two lead desks a row at 375 px, 5 runs fill two rows of 3
    expect(phone.leadDesks).toHaveLength(2);
    expect(phone.runDesks).toHaveLength(6);
    const narrowRuns = (runs: number) => planFloor({ leads: 0, runs, racks: 2, width: 375, height: 720 });
    expect(narrowRuns(0).runDesks).toHaveLength(3);
    expect(narrowRuns(6).runDesks).toHaveLength(6);
    expect(narrowRuns(7).runDesks).toHaveLength(9);
    expect(narrowRuns(0).leadDesks).toHaveLength(2);
    expect(new Set(phone.leadDesks.map((d) => d.y)).size).toBe(1);
    // …so the machine room starts within the first two screens
    const machine = phone.rooms.find((r) => r.id === "machine")!;
    expect(machine.rect[1]).toBeLessThan(900);
  });

  it("routes attention items, the default pane pick and ↑ ↓ to the right person", () => {
    const attn = buildAttentionItems({ threads: allThreads, runs, questions, focusThread: null, now });
    expect(attentionTarget(attn[0], allThreads)).toMatchObject({ kind: "run", handle: "a4", threadNo: 127 });
    expect(attentionTarget(attn[1], allThreads)).toEqual({ kind: "lead", threadNo: 128 });
    expect(attentionTarget(attn.find((a) => a.kind === "review")!, allThreads)).toMatchObject({ kind: "lead" });

    expect(defaultSelection({ runs, questions, threads: allThreads })).toMatchObject({ kind: "run", handle: "a4", threadNo: 127 });
    expect(defaultSelection({ runs: runs.filter((r) => r.status === "completed"), questions, threads: allThreads })).toBeNull();

    const list = listActiveOfficeRuns({ runs, questions, now });
    const cur = defaultSelection({ runs, questions, threads: allThreads });
    expect(stepSelection(list, cur, -1, allThreads)).toBeNull();
    expect(stepSelection(list, cur, 1, allThreads)).toMatchObject({ handle: "a5", threadNo: 127 });
    expect(stepSelection(list, { kind: "lead", threadNo: 128 }, 1, allThreads)).toBeNull();
  });
});

/** Every desk, rack and lounge spot lies inside its room. */
function expectInside(p: FloorPlan) {
  const rect = (id: string) => p.rooms.find((r) => r.id === id)!.rect;
  const inside = (id: string, x: number, y: number, w: number, h: number) => {
    const [rx, ry, rw, rh] = rect(id);
    expect(x).toBeGreaterThanOrEqual(rx);
    expect(y).toBeGreaterThanOrEqual(ry);
    expect(x + w).toBeLessThanOrEqual(rx + rw);
    expect(y + h).toBeLessThanOrEqual(ry + rh);
  };
  for (const d of p.leadDesks) inside("dev", d.x, d.y - 50, 112, 124);
  for (const d of p.runDesks) inside("dev", d.x, d.y - 50, 84, 112);
  for (const r of p.rackSpots) inside("machine", r.x, r.y, 56 * r.k, 120 * r.k + 34);
  for (const s of p.loungeSpots) inside("lounge", s.x, s.y, 33, 62);
  inside("coordinator", p.coordDesk.x, p.coordDesk.y - 50, 132, 124);
}

describe("office live status events", () => {
  it("writes status frames into the office snapshot so lead and coordinator bubbles follow at once", () => {
    const qc = new QueryClient();
    const snap: OfficeSnapshot = {
      threads: [],
      employees: [
        { id: "l128", name: "lead-128", tier: "lead", role: "lead", title: "组长", runtime: "claude", node: null, look: { color: "#C8622A", outfit: "suit", accessory: "none", hair: null }, status: { state: "idle" }, thread_no: 128 },
      ],
      nodes: [],
      ci: {},
      runs: [],
      last_event_id: 1,
    };
    qc.setQueryData(keys.office("p1"), snap);
    applyProjectEvent(qc, "p1", "status", { seq: 2, at: "", employee: { id: "l128", thread_no: 128 }, status: { state: "typing", substate: "edit", bubble: "改 Office.vue", bubble_kind: "tool", since: "2026-12-06T10:00:00Z" } });
    const after = qc.getQueryData<OfficeSnapshot>(keys.office("p1"))!;
    expect(after.employees[0].status).toEqual({ state: "typing", substate: "edit", bubble: "改 Office.vue", bubble_kind: "tool", since: "2026-12-06T10:00:00Z" });
    // Someone not in the snapshot leaves it as it was
    applyProjectEvent(qc, "p1", "status", { seq: 3, at: "", employee: "x", status: { state: "idle" } });
    expect(qc.getQueryData(keys.office("p1"))).toBe(after);
  });

  it("agent_run_entry refetches only that run's detail, once per burst, without touching the office", () => {
    vi.useFakeTimers();
    const qc = new QueryClient();
    const spy = vi.spyOn(qc, "invalidateQueries");
    expect(PROJECT_EVENTS).toContain("agent_run_entry");
    for (let i = 1; i <= 5; i++) applyProjectEvent(qc, "p1", "agent_run_entry", { thread_id: "th_128", handle: "a1", run_id: "ar_1", entry_id: i, kind: "text" });
    applyProjectEvent(qc, "p1", "agent_run_entry", { thread_id: "th_128", handle: "a2", run_id: "ar_2", entry_id: 1, kind: "tool_started" });
    expect(spy).not.toHaveBeenCalled();
    vi.advanceTimersByTime(AGENT_DETAIL_REFRESH_MS);
    expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toEqual([keys.agent("th_128", "a1"), keys.agent("th_128", "a2")]);
    // a later entry starts a new window
    applyProjectEvent(qc, "p1", "agent_run_entry", { thread_id: "th_128", handle: "a1", run_id: "ar_1", entry_id: 6, kind: "tool_ended" });
    vi.advanceTimersByTime(AGENT_DETAIL_REFRESH_MS);
    expect(spy).toHaveBeenCalledTimes(3);
    expect(spy.mock.calls.some((c) => JSON.stringify(c[0]?.queryKey) === JSON.stringify(keys.office("p1")))).toBe(false);
    vi.useRealTimers();
  });

  it("refreshes an open run detail on that sub-agent's activity (throttled), not other runs", async () => {
    vi.useFakeTimers();
    const qc = new QueryClient();
    qc.setQueryData(keys.threads("p1"), [thread(128, { id: "th_128" })]);
    qc.setQueryData(keys.agent("th_128", "a1"), { handle: "a1" });
    const spy = vi.spyOn(qc, "invalidateQueries");
    for (let i = 0; i < 3; i++) applyProjectEvent(qc, "p1", "activity", { thread_no: 128, employee: "a1", text: `tool ${i}`, at: "" });
    applyProjectEvent(qc, "p1", "activity", { thread_no: 128, employee: "a2", text: "tool", at: "" });
    vi.advanceTimersByTime(1000);
    expect(spy.mock.calls.map((c) => c[0]?.queryKey)).toEqual([keys.agent("th_128", "a1")]);
    vi.useRealTimers();
  });
});

afterEach(() => {
  vi.restoreAllMocks();
  document.body.innerHTML = "";
});

describe("Office.vue big office, machine room and session pane", () => {
  const r1 = makeRun("a1", "running", { thread_id: "th_128", thread_no: 128, title: "重写办公室页面", progress: "正在运行单元测试", node_id: "n1" });
  const rOther = makeRun("a3", "running", { thread_id: "th_128", thread_no: 128, title: "机房", node_id: "n2", node_name: "dmit-1" });
  const rDone = makeRun("a2", "completed", { thread_id: "th_128", thread_no: 128, title: "完成设计交付物", merged: true, finished_at: "2026-12-06T10:20:00Z" });
  const look = { color: "#C8622A", outfit: "suit", accessory: "none", hair: null };
  const lead = { id: "l128", name: "lead-128", tier: "lead", role: "lead", title: "组长", runtime: "claude", node: { id: "n1", name: "ovh-node-1", online: true }, look, status: { state: "thinking", bubble: "审查改动", since: "" }, thread_no: 128 };
  const coord = { id: "c1", name: "leader", tier: "coordinator", role: "coordinator", title: "统筹", runtime: "claude", node: { id: "n1", name: "ovh-node-1", online: true }, look, status: { state: "idle" } };
  const entry = (id: number, e: Partial<AgentRunEntryView>): AgentRunEntryView => ({ id, kind: "message" as const, role: "assistant", author: "a1", content: "", created_at: "2026-12-06T10:00:00Z", ...e });
  const detail = (r: AgentRunView): AgentRunDetailView => ({
    ...r,
    entries_source: "archive",
    instruction: "按原型实现办公室",
    inputs: {},
    repos: null,
    output_tail: "",
    timeline: [],
    entries: [
      entry(1, { role: "lead", author: "lead-128", content: "按原型实现办公室" }),
      entry(2, { kind: "tool", tool: "Edit", category: "edit", summary: "web/src/pages/Office.vue", ok: true }),
      entry(3, { kind: "tool", tool: "Bash", category: "shell", input: "npm test", output: "passed", ok: true }),
    ],
  });

  function mockApi(): string[] {
    const seen: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = new URL(input instanceof Request ? input.url : String(input), "http://localhost");
      const p = url.pathname;
      seen.push(p);
      let body: unknown = {};
      if (p === "/api/projects/p1") body = { id: "p1", name: "agent-teams", repos: [], work_mode: "worktree" };
      else if (p === "/api/projects/p1/office") {
        body = {
          threads: [thread(128, { id: "th_128", project_id: "p1", title: "办公室重设计", status: "running" })],
          employees: [lead, coord],
          nodes: [
            { id: "n1", name: "ovh-node-1", online: true, active_sessions: 2, parked_sessions: 0, queued: 0, slots: 4 },
            { id: "n2", name: "dmit-1", online: true, active_sessions: 1, parked_sessions: 0, queued: 0, slots: 4 },
            { id: "n3", name: "mac-mini", online: false, active_sessions: 0, parked_sessions: 0, queued: 0, slots: 2 },
          ],
          ci: {},
          runs: [r1, rOther, rDone],
          last_event_id: 1,
        };
      } else if (p === "/api/projects/p1/waiting") body = { questions: [], reviews: [] };
      else if (p === "/api/projects/p1/coordinator") body = { conversation_id: "conv_c", employee: coord, session_state: "idle" };
      else if (p === "/api/roles") body = { roles: [{ id: "r_dev", tier: "member", role: "dev", title: "工程师", description: "写代码", look: { color: "#2F6FDB", outfit: "tee", accessory: "none", hair: null } }], warnings: [] };
      else if (p === "/api/projects/p1/agents/stats") body = { from: "", to: "", total: 3, by_status: { running: 2, completed: 1 }, completion_rate: 0.91, peak_concurrency: 2, by_def: [], by_thread: [] };
      else if (p === "/api/projects/p1/agents") body = { runs: [r1, rOther, rDone], next_before: null };
      else if (p === "/api/threads/th_128/agents") body = { items: [r1, rOther, rDone] };
      else if (p === "/api/threads/th_128/agents/a1") body = detail(r1);
      else if (p === "/api/threads/th_128/agents/a2") body = detail(rDone);
      else if (p === "/api/projects/p1/usage") body = { cost_usd_est: 4.5, turns: 20, tokens: { input: 50000, output: 12000, cache_read: 50000, cache_write: 5000 }, by_day: [], by_thread: [], by_employee: [] };
      else if (p.endsWith("/files")) body = { base: "", head: "", files: [], truncated: false };
      else if (p.endsWith("/questions") || p.endsWith("/turns")) body = [];
      else if (p.endsWith("/messages") || p.endsWith("/activity") || p.endsWith("/deliverables")) body = { items: [], next_cursor: null };
      return new Response(JSON.stringify(body), { status: 200, headers: { "Content-Type": "application/json" } });
    });
    return seen;
  }

  async function mountOffice() {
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
    await flushPromises();
    return { w, router };
  }

  it("draws the full floor with every server, opens runs, leads and the coordinator in the right pane", async () => {
    window.innerWidth = 1440;
    const seen = mockApi();
    const { w } = await mountOffice();

    // One big office, base desks drawn, never the retired headcount word or old layouts API
    expect(w.text()).not.toContain("编制");
    expect(w.findAll("[data-pixel-office]")).toHaveLength(1);
    expect(Number(w.get("[data-pixel-office]").attributes("data-desk-count"))).toBeGreaterThanOrEqual(22);
    expect(w.findAll("[data-office-room]").map((r) => r.attributes("data-office-room"))).toEqual(["dev", "coordinator", "lounge", "machine"]);
    expect(w.find("[data-attention-strip]").exists()).toBe(false);
    expect(w.get("[data-seat-nametag='lead:128']").text()).toBe("#128 办公室重设计");
    expect(w.get("[data-seat-bubble='lead:128']").text()).toContain("审查改动");
    expect(w.get(`[data-seat-nametag='${r1.id}']`).text()).toBe("a1 · 工程师 #128");
    expect(w.get(`[data-seat-bubble='${r1.id}']`).text()).toContain("正在运行单元测试");
    expect(w.find("[data-seat-kind='coordinator']").exists()).toBe(true);
    expect(w.findAll("[data-office-rack]")).toHaveLength(3);
    expect(w.get("[data-office-rack='n1']").text()).toContain("2/4");
    expect(w.get("[data-office-rack='n3']").text()).toContain("离线");
    expect(w.get("[data-office-nodes-link]").attributes("href")).toBe("/settings/nodes");
    expect(seen.some((p) => p.includes("/office/layouts"))).toBe(false);

    // Arriving: the first running sub-agent is already open in the pane
    expect(w.get("[data-office-pane] [data-detail-heading]").text()).toBe("#128 / a1");
    expect(seen).toContain("/api/threads/th_128/agents/a1");
    // …as the Claude Code style chat: the lead's instruction bubble, then folded tool rows
    expect(w.get("[data-office-pane] [data-inbound]").text()).toContain("按原型实现办公室");
    expect(w.findAll("[data-office-pane] [data-tool-row]")).toHaveLength(2);

    // Click the lead: its own chat and message box in the pane
    await w.get("[data-office-seat='lead:128']").trigger("click");
    await flushPromises();
    expect(w.get("[data-office-detail]").attributes("data-detail-kind")).toBe("lead");
    expect(w.get("[data-detail-heading]").text()).toBe("#128 · 组长");
    expect(w.get("[data-detail-open-thread]").attributes("href")).toBe("/projects/p1/threads/128");
    expect(seen).toContain("/api/conversations/th_128/messages");

    // Click the coordinator: its chat via the coordinator conversation
    await w.get("[data-seat-kind='coordinator']").trigger("click");
    await flushPromises();
    expect(w.get("[data-office-detail]").attributes("data-detail-kind")).toBe("coordinator");
    expect(seen).toContain("/api/conversations/conv_c/messages");

    // A finished run from the 最近完成 bar
    await w.get(`[data-done-run='${rDone.id}']`).trigger("click");
    await flushPromises();
    expect(w.get("[data-detail-heading]").text()).toBe("#128 / a2");

    // Racks filter who runs where; a second click clears it
    await w.get("[data-office-rack='n2']").trigger("click");
    expect(w.get("[data-office-rack='n2']").attributes("aria-pressed")).toBe("true");
    expect(w.get(`[data-office-seat='${r1.id}']`).classes()).toContain("opacity-40");
    expect(w.get(`[data-office-seat='${rOther.id}']`).classes()).not.toContain("opacity-40");
    await w.get("[data-office-rack='n2']").trigger("click");
    expect(w.get(`[data-office-seat='${r1.id}']`).classes()).not.toContain("opacity-40");

    // Collapse and reopen the pane; close it
    await w.get("[data-pane-toggle]").trigger("click");
    expect(w.find("[data-office-pane]").exists()).toBe(false);
    await w.get("[data-pane-toggle]").trigger("click");
    expect(w.find("[data-office-pane]").exists()).toBe(true);
    await w.get("[data-detail-close]").trigger("click");
    expect(w.find("[data-office-pane]").exists()).toBe(false);

    // The other views stay: 岗位与历史 and 项目汇总
    const mainTabs = w.findAll("[role='tablist'] [role='tab']");
    expect(mainTabs.map((t) => t.text())).toEqual(["办公室", "岗位与历史", "项目汇总"]);
    await mainTabs[1].trigger("click");
    await flushPromises();
    expect(w.text()).toContain("岗位模板与调用统计");
    await mainTabs[2].trigger("click");
    await flushPromises();
    expect(w.text()).toContain("91%");
    w.unmount();
  });

  it("keeps the floor visible on phones with quick-pick chips, and opens a lead's chat full screen", async () => {
    window.innerWidth = 390;
    mockApi();
    const { w } = await mountOffice();
    expect(w.find("[data-pixel-office]").exists()).toBe(true);
    expect(w.find("[data-office-pane]").exists()).toBe(false);
    expect(w.find("[data-office-quickpick]").exists()).toBe(true);
    await w.get("[data-quickpick='lead:128']").trigger("click");
    await flushPromises();
    const pane = document.body.querySelector("[data-office-detail]");
    expect(pane?.getAttribute("data-detail-kind")).toBe("lead");
    expect(pane?.textContent).toContain("返回");
    // A sub-agent opens in the same full-screen pane, showing its chat
    await w.get(`[data-office-seat='${r1.id}']`).trigger("click");
    await flushPromises();
    const runPane = document.body.querySelector("[data-office-detail]");
    expect(runPane?.getAttribute("data-detail-kind")).toBe("run");
    expect(runPane?.textContent).toContain("返回");
    expect(runPane?.querySelectorAll("[data-tool-row]")).toHaveLength(2);
    w.unmount();
    window.innerWidth = 1024;
  });
});
