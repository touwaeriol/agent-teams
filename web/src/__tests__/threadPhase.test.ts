// threadPhase is the one source of a thread's state: the panel list (group, row mark, row line),
// the open thread (header mark, the bottom line) and the overview / coordinator cards must agree.
import { describe, expect, it } from "vitest";
import type { EmployeeBrief, ThreadView } from "@/api/views";
import { typingLine } from "@/components/app/thread/detail";
import { LIST_GROUPS, MARK_LABEL, threadPhase, type ListGroupId } from "@/lib/phase";
import { markTone, threadKind, threadLook, INK, type ThreadKind } from "@/lib/present";
import { listGroupOf, rowLine, threadMark } from "@/lib/threadList";
import { cardLook } from "@/pages/overview/logic";
import { question, thread } from "./fixtures";

const person = (name: string, state: string, patch: Partial<EmployeeBrief> = {}): EmployeeBrief =>
  ({ id: `e-${name}`, name, tier: name.startsWith("lead") ? "lead" : "member", status: { state, bubble: "", since: "" }, ...patch }) as unknown as EmployeeBrief;
const counts = (c: Partial<ThreadView["counts"]>) => ({ ...thread(1).counts, ...c });
const leadIdle = person("lead-20", "idle");
const replied = { text: "好了", at: "" };

/** The list group a card / chip kind belongs to. */
const GROUP_OF_KIND: Record<ThreadKind, ListGroupId> = {
  wait: "waiting",
  review: "waiting",
  doing: "active",
  idle: "active",
  queued: "active",
  paused: "idle",
  done: "done",
  failed: "done",
  archived: "archived",
  finished: "done",
  resolved: "done",
};

/** Every screen's verdict on one thread. */
function everywhere(t: ThreadView) {
  const p = threadPhase(t);
  const group = listGroupOf(t);
  return {
    phase: p.id,
    group,
    groupLabel: LIST_GROUPS.find((g) => g.id === group)!.label,
    rowMark: threadMark(t),
    headerLabel: threadPhase(t).mark === threadMark(t) ? threadPhase(t).label : MARK_LABEL[threadMark(t)],
    card: cardLook(t).label,
    look: threadLook(t).label,
    kindGroup: GROUP_OF_KIND[threadKind(t)],
    typing: typingLine(t),
    line: rowLine(t),
  };
}

const CASES: [string, ThreadView, { phase: string; group: ListGroupId; label: string }][] = [
  ["archived", thread(1, { status: "archived" }), { phase: "archived", group: "archived", label: "已归档" }],
  ["done", thread(1, { status: "done" }), { phase: "done", group: "done", label: "已完成" }],
  ["failed", thread(1, { status: "failed" }), { phase: "failed", group: "done", label: "失败" }],
  ["fired reminder", thread(1, { members: [person("lead-1", "typing")], reminded_at: "2026-11-19T00:00:00Z" }), { phase: "reminded", group: "waiting", label: "等你处理" }],
  ["acceptance (manual)", thread(1, { status: "review", merge_policy: "manual" }), { phase: "acceptance", group: "waiting", label: "待验收" }],
  ["merge failed (auto)", thread(1, { status: "review", merge_policy: "auto", merge_error: "冲突" }), { phase: "acceptance", group: "waiting", label: "待验收" }],
  ["status waiting", thread(1, { status: "waiting", members: [leadIdle] }), { phase: "asking", group: "waiting", label: "等你处理" }],
  ["open approval", thread(1, { members: [person("dev-1", "typing")], counts: counts({ approvals_open: 1, waiting: 1 }) }), { phase: "asking", group: "waiting", label: "等你处理" }],
  ["queued", thread(1, { status: "queued" }), { phase: "queued", group: "active", label: "排队中" }],
  ["paused", thread(1, { status: "paused", members: [leadIdle] }), { phase: "paused", group: "idle", label: "已暂停" }],
  ["review, pr checks", thread(1, { status: "review", merge_policy: "pr", pr_number: 9 }), { phase: "checks", group: "active", label: "进行中" }],
  ["review, auto merge", thread(1, { status: "review", merge_policy: "auto" }), { phase: "checks", group: "active", label: "进行中" }],
  ["lead working", thread(1, { members: [person("lead-1", "typing")] }), { phase: "working", group: "active", label: "进行中" }],
  ["member working", thread(1, { members: [leadIdle, person("dev-1", "running")] }), { phase: "working", group: "active", label: "进行中" }],
  ["tasks waiting for members", thread(1, { members: [leadIdle], counts: counts({ tasks_total: 2, tasks_open: 2 }) }), { phase: "tasks", group: "active", label: "进行中" }],
  [
    "member busy elsewhere, task open here",
    thread(1, { members: [leadIdle, person("dev-1", "typing", { busy_elsewhere: true, thread_no: 3 })], counts: counts({ tasks_total: 1, tasks_open: 1 }) }),
    { phase: "tasks", group: "active", label: "进行中" },
  ],
  ["new thread, lead has not spoken (reading the brief)", thread(1, { members: [leadIdle], lead_last: null }), { phase: "reading", group: "active", label: "进行中" }],
  ["lead queued for a slot", thread(1, { members: [person("lead-1", "queued")], lead_last: replied }), { phase: "lead_queued", group: "active", label: "排队中" }],
  ["lead offline", thread(1, { members: [person("lead-1", "offline")], lead_last: replied }), { phase: "lead_down", group: "waiting", label: "等你处理" }],
  ["lead crashed", thread(1, { members: [person("lead-1", "broken")] }), { phase: "lead_down", group: "waiting", label: "等你处理" }],
  ["lead waiting on others", thread(1, { members: [person("lead-1", "waiting")], lead_last: replied }), { phase: "lead_waiting", group: "active", label: "进行中" }],
  ["lead asked the coordinator (no card for the user)", thread(1, { members: [person("lead-1", "raising_hand")], lead_last: replied }), { phase: "lead_waiting", group: "active", label: "进行中" }],
  ["sub-agents still running after the lead's turn", thread(1, { members: [leadIdle], counts: counts({ runs_open: 2 }), lead_last: replied }), { phase: "runs", group: "active", label: "进行中" }],
  ["merge_branch waiting on CI", thread(1, { members: [leadIdle], counts: counts({ merges_open: 1 }), lead_last: replied }), { phase: "merging", group: "active", label: "进行中" }],
  ["lead has a scheduled wake-up", thread(1, { members: [leadIdle], counts: counts({ schedules_open: 1 }), lead_last: replied }), { phase: "scheduled", group: "active", label: "进行中" }],
  [
    "open card wins over runs, merges and wake-ups",
    thread(1, { members: [leadIdle], counts: counts({ questions_open: 1, waiting: 1, runs_open: 1, merges_open: 1, schedules_open: 1 }), lead_last: replied }),
    { phase: "asking", group: "waiting", label: "等你处理" },
  ],
  ["tasks claimed / in review / merging", thread(1, { members: [leadIdle, person("dev-1", "waiting")], counts: counts({ tasks_total: 3, tasks_open: 3 }), lead_last: replied }), { phase: "tasks", group: "active", label: "进行中" }],
  [
    "lead finished round, nothing running (#132)",
    thread(20, { members: [leadIdle, person("dev-1", "idle")], counts: counts({ tasks_total: 3, tasks_done: 2, tasks_open: 0 }), lead_last: { text: "改好了，你看看", at: "" } }),
    { phase: "idle", group: "active", label: "等组长收尾" },
  ],
  // Sessions (#53): a finished round is 已完成, not 等你处理; the user's 已解决 (done) reads 已解决.
  ["session replied and stopped", thread(1, { solo: true, members: [leadIdle], lead_last: replied }), { phase: "finished", group: "done", label: "已完成" }],
  ["session done (the user confirmed)", thread(1, { solo: true, status: "done" }), { phase: "resolved", group: "done", label: "已解决" }],
  ["session with an open card", thread(1, { solo: true, members: [leadIdle], lead_last: replied, counts: counts({ questions_open: 1, waiting: 1 }) }), { phase: "asking", group: "waiting", label: "等你处理" }],
  // The user stopped the turn before any reply (or it ended without one): not in a turn, nothing to answer — 已完成 too.
  ["session stopped by the user, no reply", thread(1, { solo: true, members: [leadIdle], lead_last: null }), { phase: "finished", group: "done", label: "已完成" }],
  ["session node offline", thread(1, { solo: true, members: [person("lead-1", "offline")], lead_last: replied }), { phase: "lead_down", group: "waiting", label: "等你处理" }],
  ["session crashed", thread(1, { solo: true, members: [person("lead-1", "broken")], lead_last: null }), { phase: "lead_down", group: "waiting", label: "等你处理" }],
  ["session waking for a message", thread(1, { solo: true, members: [person("lead-1", "thinking", { status: { state: "thinking", substate: "waking", bubble: "", since: "" } as never })], lead_last: replied }), { phase: "working", group: "active", label: "进行中" }],
  ["session still working", thread(1, { solo: true, members: [person("lead-1", "typing")], lead_last: replied }), { phase: "working", group: "active", label: "进行中" }],
];

describe("threadPhase", () => {
  it.each(CASES)("%s", (_, t, want) => {
    const v = everywhere(t);
    expect(v.phase).toBe(want.phase);
    expect(v.group).toBe(want.group);
    // List mark, header mark, overview card and chip look all name the state the same way.
    expect(v.headerLabel).toBe(want.label);
    expect(v.card).toBe(want.label);
    expect(v.look).toBe(want.label);
    // The card / chip kind lands in the same list group.
    expect(v.kindGroup).toBe(v.group);
  });

  it("a session's 已完成 and 已解决 look different (check vs double check, green vs grey) and have no bottom line", () => {
    const fin = thread(1, { solo: true, members: [leadIdle], lead_last: replied });
    const res = thread(1, { solo: true, status: "done" });
    expect(threadLook(fin)).toMatchObject({ label: "已完成", icon: "check", tone: INK.done });
    expect(threadLook(res)).toMatchObject({ label: "已解决", icon: "resolved", tone: INK.gray });
    expect(threadMark(fin)).toBe("finished");
    expect(threadMark(res)).toBe("resolved");
    expect(everywhere(fin).typing).toBeNull();
    // A thread (not a session) keeps 已完成 for done.
    expect(threadLook(thread(1, { status: "done" })).label).toBe("已完成");
  });

  it("running, lead idle, nothing running (#132): stays in 进行中 as 等组长收尾 with a quiet mark, never 等你处理", () => {
    const t = thread(20, { status: "running", members: [leadIdle], counts: counts({ tasks_total: 1, tasks_done: 1, tasks_open: 0 }), lead_last: { text: "改好了", at: "" } });
    const v = everywhere(t);
    expect(v.group).toBe("active");
    expect(v.groupLabel).toBe("进行中");
    expect(v.rowMark).toBe("idle");
    expect(v.headerLabel).toBe("等组长收尾");
    expect(v.card).toBe("等组长收尾");
    expect(markTone(t)).toBe(INK.gray);
    expect(threadLook(t).spin).toBeFalsy();
    expect(v.typing).toEqual({ text: "组长这一轮做完了，等它收尾", spin: false });
    expect(v.line).toBe("组长这一轮做完了，等它收尾");
    // Older servers omit schedules_open and merges_open: treated as 0.
    const legacy = counts({});
    delete legacy.schedules_open;
    delete legacy.merges_open;
    expect(threadPhase(thread(20, { status: "running", members: [leadIdle], counts: legacy, lead_last: replied })).id).toBe("idle");
  });

  it("by the lead's own state and open signals: the bottom line, the row line and the group agree", () => {
    const at = (state: string, lead_last: ThreadView["lead_last"] = replied) => thread(1, { members: [person("lead-1", state)], lead_last });
    const expectAll = (t: ThreadView, group: ListGroupId, text: string, spin: boolean) => {
      const v = everywhere(t);
      expect(v.group).toBe(group);
      expect(v.typing).toEqual({ text, spin });
      expect(v.line).toBe(text.replace(/…$/, ""));
      expect(v.kindGroup).toBe(group);
    };
    expectAll(at("queued"), "active", "等组长上线（节点工位已满，排队中）", true);
    // No node has the lead's runtime logged in (#42): waits on the user with the server's reason, like core/phase.go.
    const noRuntime = thread(1, { members: [person("lead-1", "queued", { status: { state: "queued", substate: "no_runtime", bubble: "没有已登录 Codex 的节点", since: "" } as never })], lead_last: replied });
    expectAll(noRuntime, "waiting", "组长排队中：没有已登录 Codex 的节点", false);
    expect(threadPhase(noRuntime)).toMatchObject({ id: "lead_down", mark: "wait" });
    expectAll(at("offline"), "waiting", "组长离线：节点不在线，节点上线后才能继续", false);
    expectAll(at("broken"), "waiting", "组长的会话出错了，需要你看一下", false);
    expectAll(at("waiting"), "active", "组长在等别人回复", true);
    // A new thread: the list says what the detail page says (组长正在阅读任务).
    expectAll(at("idle", null), "active", "组长正在阅读任务…", true);
    expectAll(thread(1, { lead_last: null }), "active", "组长正在阅读任务…", true);
    // Open tasks, sub-agents, merges and scheduled wake-ups all keep it 进行中.
    expectAll(thread(1, { members: [person("lead-1", "idle")], counts: counts({ tasks_open: 1 }), lead_last: replied }), "active", "等成员处理旧任务", true);
    expectAll(thread(1, { members: [person("lead-1", "idle")], counts: counts({ runs_open: 2 }), lead_last: replied }), "active", "等子代理完成（2 个在跑）", true);
    expectAll(thread(1, { members: [person("lead-1", "idle")], counts: counts({ merges_open: 1 }), lead_last: replied }), "active", "等 CI / 合并", true);
    expectAll(thread(1, { members: [person("lead-1", "idle")], counts: counts({ schedules_open: 1 }), lead_last: replied }), "active", "组长在等定时唤醒", true);
    // Once the lead spoke and nothing is running: 等组长收尾 in active, without a spinner.
    expectAll(at("idle"), "active", "组长这一轮做完了，等它收尾", false);
  });

  it("lead idle with the plan open (#155): 进行中 while the platform reminds it, 等你处理 once it stayed stopped", () => {
    const open = { members: [leadIdle], lead_last: replied, counts: counts({ main_total: 3, main_done: 1 }) };
    const paused = everywhere(thread(1, { ...open, stall_nudged_at: "2026-12-09T10:00:00Z" }));
    expect([paused.phase, paused.group, paused.kindGroup]).toEqual(["lead_idle", "active", "active"]);
    expect(paused.typing).toEqual({ text: "组长暂停了一下，平台会提醒它继续", spin: false });
    expect(paused.line).toBe("组长暂停了一下，平台会提醒它继续");
    const stalled = everywhere(thread(1, { ...open, stalled_at: "2026-12-09T10:10:00Z" }));
    expect([stalled.phase, stalled.group, stalled.kindGroup, stalled.headerLabel]).toEqual(["stalled", "waiting", "waiting", "等你处理"]);
    expect(stalled.line).toBe("组长停下了，计划还没完成，需要你发条消息推一下");
    // The plan done reads 等组长收尾; open work still comes first.
    expect(threadPhase(thread(1, { ...open, counts: counts({ main_total: 3, main_done: 3 }), stalled_at: "x" })).id).toBe("idle");
    expect(threadPhase(thread(1, { ...open, counts: counts({ main_total: 3, runs_open: 1 }), stalled_at: "x" })).id).toBe("runs");
  });

  it("lead waiting in background tasks (#155): 进行中, ahead of the stall phases, until they end", () => {
    const open = { members: [leadIdle], lead_last: replied, counts: counts({ main_total: 3, main_done: 1 }) };
    const bg = everywhere(thread(1, { ...open, lead_background_tasks: 1, stalled_at: "2026-12-09T10:10:00Z" }));
    expect([bg.phase, bg.group, bg.kindGroup]).toEqual(["bg_tasks", "active", "active"]);
    expect(bg.typing).toEqual({ text: "组长在等后台命令，结束后会自动继续", spin: true });
    expect(bg.line).toBe("组长在等后台命令，结束后会自动继续");
    expect(threadPhase(thread(1, { ...open, lead_background_tasks: 1, lead_last: null })).id).toBe("bg_tasks");
    expect(threadPhase(thread(1, { ...open, lead_background_tasks: 1, members: [person("lead-1", "offline")] })).id).toBe("lead_down");
    expect(threadPhase(thread(1, { ...open, lead_background_tasks: 0, stall_nudged_at: "x" })).id).toBe("lead_idle");
  });

  it("an open card the caller knows about (not yet in counts) also makes it 等你处理", () => {
    const t = thread(1, { members: [person("dev-1", "typing")] });
    expect(threadPhase(t).group).toBe("active");
    expect(threadPhase(t, new Map([[1, question("q", { thread_no: 1 })]])).group).toBe("waiting");
  });

  it("notes say what it waits on", () => {
    expect(threadPhase(thread(1, { status: "review", merge_policy: "pr" })).note).toBe("等检查通过");
    expect(threadPhase(thread(1, { status: "review", merge_policy: "auto" })).note).toBe("检查通过后自动合并");
    expect(threadPhase(thread(1, { status: "review", merge_policy: "pr", counts: counts({ tasks_open: 1 }) })).note).toBe("等检查通过，还有 1 个旧任务没结束");
    expect(threadPhase(thread(1, { status: "review", merge_policy: "pr", pr_state: "merged" })).note).toBe("已合并，等组长收尾");
    expect(threadPhase(thread(1, { counts: counts({ tasks_open: 1 }) })).note).toBe("等成员处理旧任务");
    expect(threadPhase(thread(1, { status: "review", merge_policy: "pr", counts: counts({ tasks_open: 1, runs_open: 2 }) })).note).toBe("等检查通过，还有 1 个旧任务、2 个子代理没结束");
    expect(threadPhase(thread(1, { counts: counts({ runs_open: 2 }), lead_last: replied })).note).toBe("等子代理完成（2 个在跑）");
    expect(threadPhase(thread(1, { counts: counts({ merges_open: 1 }), lead_last: replied })).note).toBe("等 CI / 合并");
    expect(threadPhase(thread(1, { counts: counts({ schedules_open: 1 }), lead_last: replied })).note).toBe("组长在等定时唤醒");
    expect(threadPhase(thread(1, { lead_last: { text: "好了", at: "" } })).note).toBe("组长这一轮做完了，等它收尾");
    expect(threadPhase(thread(1)).note).toBe("组长正在阅读任务");
    expect(threadPhase(thread(1, { status: "queued", queue_position: 2 })).note).toBe("排队中，前面还有 2 个");
    expect(threadPhase(thread(1, { status: "paused", pause_reason: "rate_limit" })).note).toBe("Claude 使用限额用完，已暂停");
  });

  it("work done and the lead reminded to finish (finish_ready_at) reads 进行中, waiting on the lead", () => {
    const ready = { finish_ready_at: "2026-12-03T10:00:00Z", lead_last: replied, members: [leadIdle] };
    for (const status of ["running", "waiting", "review"] as const) {
      const p = threadPhase(thread(1, { ...ready, status, merge_policy: "pr" }));
      expect([p.id, p.group, p.mark, p.note]).toEqual(["finishing", "active", "working", "工作已完成，等组长写最终汇报并收尾"]);
    }
    expect(threadKind(thread(1, ready))).toBe("doing");
    expect(typingLine(thread(1, ready))).toEqual({ text: "工作已完成，等组长写最终汇报并收尾", spin: true });
    // The list's row line says so too, also in review with a PR (not 「PR #N 等检查通过」) and instead of the lead's last words.
    expect(rowLine(thread(1, { ...ready, status: "review", merge_policy: "pr", pr_number: 7 }))).toBe("工作已完成，等组长写最终汇报并收尾");
    expect(rowLine(thread(1, ready))).toBe("工作已完成，等组长写最终汇报并收尾");
    // An acceptance or an open card still waits on the user first; finished threads stay finished.
    expect(threadPhase(thread(1, { ...ready, status: "review", merge_policy: "manual" })).id).toBe("acceptance");
    expect(threadPhase(thread(1, { ...ready, counts: counts({ waiting: 1 }) })).id).toBe("asking");
    expect(threadPhase(thread(1, ready), new Map([[1, question("q", { thread_no: 1 })]])).id).toBe("asking");
    expect(threadPhase(thread(1, { ...ready, status: "done" })).id).toBe("done");
    expect(threadPhase(thread(1, { ...ready, status: "paused" })).id).toBe("paused");
    // A lead that cannot move waits on the user even with the work done; sessions never read finishing.
    for (const lead of [person("lead-20", "offline"), person("lead-20", "broken"), person("lead-20", "queued", { status: { state: "queued", substate: "no_runtime", bubble: "没有节点登录了 Claude", since: "" } } as Partial<EmployeeBrief>)]) {
      for (const status of ["running", "review"] as const) {
        const p = threadPhase(thread(1, { ...ready, status, merge_policy: "pr", members: [lead] }));
        expect([p.id, p.group]).toEqual(["lead_down", "waiting"]);
      }
    }
    expect(threadPhase(thread(1, { ...ready, members: [person("lead-20", "queued")] })).id).toBe("finishing");
    expect(threadPhase(thread(1, { ...ready, solo: true } as Partial<ThreadView>)).id).toBe("finished");
  });

  it("without finish_ready_at nothing changes", () => {
    for (const finish_ready_at of [null, undefined]) {
      expect(threadPhase(thread(1, { finish_ready_at, lead_last: replied, members: [leadIdle] })).id).toBe("idle");
      expect(threadPhase(thread(1, { finish_ready_at, status: "waiting" })).id).toBe("asking");
      expect(threadPhase(thread(1, { finish_ready_at, status: "review", merge_policy: "pr" })).id).toBe("checks");
    }
  });
});
