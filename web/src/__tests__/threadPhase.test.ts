// threadPhase maps `ThreadView.phase` (computed once on the server in core/phase.go) to display
// properties so the panel list (group, row mark, row line), the open thread (header mark, bottom line)
// and the home / coordinator cards agree everywhere.
import { describe, expect, it } from "vitest";
import type { EmployeeBrief, ThreadPhase as ServerPhase, ThreadView } from "@/api/views";
import { typingLine } from "@/components/app/thread/detail";
import { LIST_GROUPS, MARK_LABEL, threadPhase, type ListGroupId } from "@/lib/phase";
import { INK, markTone, threadKind, threadLook, type ThreadKind } from "@/lib/present";
import { listGroupOf, rowLine, threadMark } from "@/lib/threadList";
import { question, thread } from "./fixtures";

const person = (name: string, state: string, patch: Partial<EmployeeBrief> = {}): EmployeeBrief =>
  ({ id: `e-${name}`, name, tier: name.startsWith("lead") ? "lead" : "member", status: { state, bubble: "", since: "" }, ...patch }) as unknown as EmployeeBrief;

const sp = (id: string, group: ServerPhase["group"], label: string, note = ""): ServerPhase => ({ id, group, label, note });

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
    headerLabel: p.mark === threadMark(t) ? p.label : MARK_LABEL[threadMark(t)],
    look: threadLook(t).label,
    kindGroup: GROUP_OF_KIND[threadKind(t)],
    typing: typingLine(t),
    line: rowLine(t),
  };
}

const CASES: [string, ThreadView, { phase: string; group: ListGroupId; label: string }][] = [
  ["archived", thread(1, { status: "archived", phase: sp("archived", "archived", "已归档") }), { phase: "archived", group: "archived", label: "已归档" }],
  ["done", thread(1, { status: "done", phase: sp("done", "done", "已完成") }), { phase: "done", group: "done", label: "已完成" }],
  ["failed", thread(1, { status: "failed", phase: sp("failed", "done", "失败") }), { phase: "failed", group: "done", label: "失败" }],
  ["fired reminder", thread(1, { phase: sp("reminded", "waiting", "等你处理", "提醒时间到了，等用户处理") }), { phase: "reminded", group: "waiting", label: "等你处理" }],
  ["acceptance (manual)", thread(1, { status: "review", phase: sp("acceptance", "waiting", "待验收", "等用户验收") }), { phase: "acceptance", group: "waiting", label: "待验收" }],
  ["merge failed (auto)", thread(1, { status: "review", merge_error: "冲突", phase: sp("acceptance", "waiting", "待验收", "合并没有完成，等用户处理：冲突") }), { phase: "acceptance", group: "waiting", label: "待验收" }],
  ["asking", thread(1, { status: "waiting", phase: sp("asking", "waiting", "等你处理", "有给用户的问题或审批卡片，等用户回答") }), { phase: "asking", group: "waiting", label: "等你处理" }],
  ["queued", thread(1, { status: "queued", phase: sp("queued", "active", "排队中", "等节点空出来") }), { phase: "queued", group: "active", label: "排队中" }],
  ["paused (server paused → UI idle group)", thread(1, { status: "paused", phase: sp("paused", "paused", "已暂停", "用户暂停了") }), { phase: "paused", group: "idle", label: "已暂停" }],
  ["review checks", thread(1, { status: "review", pr_number: 9, phase: sp("checks", "active", "进行中", "等 PR 检查通过") }), { phase: "checks", group: "active", label: "进行中" }],
  ["merged_waiting mapped to merging", thread(1, { phase: sp("merged_waiting", "active", "进行中", "PR 已合并，等组长收尾") }), { phase: "merging", group: "active", label: "进行中" }],
  ["working", thread(1, { members: [person("lead-1", "typing")], phase: sp("working", "active", "进行中", "有人在干活（lead-1）") }), { phase: "working", group: "active", label: "进行中" }],
  ["tasks", thread(1, { phase: sp("tasks", "active", "进行中", "等成员处理旧任务（2 个未完成）") }), { phase: "tasks", group: "active", label: "进行中" }],
  ["reading", thread(1, { phase: sp("reading", "active", "进行中", "组长正在阅读任务") }), { phase: "reading", group: "active", label: "进行中" }],
  ["lead queued for a slot", thread(1, { phase: sp("lead_queued", "active", "进行中", "等组长上线（节点工位已满，排队中）") }), { phase: "lead_queued", group: "active", label: "排队中" }],
  ["lead down", thread(1, { phase: sp("lead_down", "waiting", "等你处理", "组长离线：节点不在线，节点上线后才能继续") }), { phase: "lead_down", group: "waiting", label: "等你处理" }],
  ["lead waiting", thread(1, { phase: sp("lead_waiting", "active", "进行中", "组长在等别人回复") }), { phase: "lead_waiting", group: "active", label: "进行中" }],
  ["runs", thread(1, { phase: sp("runs", "active", "进行中", "等子代理完成（2 个在跑）") }), { phase: "runs", group: "active", label: "进行中" }],
  ["merging", thread(1, { phase: sp("merging", "active", "进行中", "等 CI / 合并") }), { phase: "merging", group: "active", label: "进行中" }],
  ["scheduled", thread(1, { phase: sp("scheduled", "active", "进行中", "组长在等定时唤醒") }), { phase: "scheduled", group: "active", label: "进行中" }],
  ["bg_tasks", thread(1, { phase: sp("bg_tasks", "active", "进行中", "组长在等后台命令，结束后会自动继续") }), { phase: "bg_tasks", group: "active", label: "进行中" }],
  ["finishing", thread(1, { phase: sp("finishing", "active", "进行中", "工作已完成，等组长写最终汇报并收尾") }), { phase: "finishing", group: "active", label: "进行中" }],
  ["lead_idle", thread(1, { phase: sp("lead_idle", "active", "进行中", "组长暂停了一下，平台会提醒它继续") }), { phase: "lead_idle", group: "active", label: "进行中" }],
  ["stalled", thread(1, { phase: sp("stalled", "waiting", "等你处理", "组长停下了，计划还没完成，需要你发条消息推一下") }), { phase: "stalled", group: "waiting", label: "等你处理" }],
  ["idle (awaiting wrap-up)", thread(20, { phase: sp("idle", "active", "等组长收尾", "组长这一轮做完了，等它收尾") }), { phase: "idle", group: "active", label: "等组长收尾" }],
  ["session finished", thread(1, { solo: true, phase: sp("finished", "done", "已完成", "员工这一轮做完了，等用户确认是否解决") }), { phase: "finished", group: "done", label: "已完成" }],
  ["session resolved", thread(1, { solo: true, status: "done", phase: sp("resolved", "done", "已解决", "用户确认问题已解决") }), { phase: "resolved", group: "done", label: "已解决" }],
];

describe("threadPhase (server ThreadView.phase display mapping)", () => {
  it.each(CASES)("%s", (_, t, want) => {
    const v = everywhere(t);
    expect(v.phase).toBe(want.phase);
    expect(v.group).toBe(want.group);
    // List mark, header mark, task row and chip look all name the state the same way.
    expect(v.headerLabel).toBe(want.label);
    expect(v.look).toBe(want.label);
    expect(v.kindGroup).toBe(v.group);
  });

  it("a session's 已完成 and 已解决 look different (check vs double check, green vs grey) and have no bottom line", () => {
    const fin = thread(1, { solo: true, phase: sp("finished", "done", "已完成", "员工这一轮做完了") });
    const res = thread(1, { solo: true, status: "done", phase: sp("resolved", "done", "已解决") });
    expect(threadLook(fin)).toMatchObject({ label: "已完成", icon: "check", tone: INK.done });
    expect(threadLook(res)).toMatchObject({ label: "已解决", icon: "resolved", tone: INK.gray });
    expect(threadMark(fin)).toBe("finished");
    expect(threadMark(res)).toBe("resolved");
    expect(everywhere(fin).typing).toBeNull();
  });

  it("keeps idle (等组长收尾) in active with a quiet mark and no spinner", () => {
    const t = thread(20, { status: "running", phase: sp("idle", "active", "等组长收尾", "组长这一轮做完了，等它收尾") });
    const v = everywhere(t);
    expect(v.group).toBe("active");
    expect(v.groupLabel).toBe("进行中");
    expect(v.rowMark).toBe("idle");
    expect(v.headerLabel).toBe("等组长收尾");
    expect(v.look).toBe("等组长收尾");
    expect(markTone(t)).toBe(INK.gray);
    expect(threadLook(t).spin).toBeFalsy();
    expect(v.typing).toEqual({ text: "组长这一轮做完了，等它收尾", spin: false });
    expect(v.line).toBe("组长这一轮做完了，等它收尾");
  });

  it("maps server notes to phaseLine and rowLine consistently, and wakes/streams live lead state", () => {
    const runs = thread(1, { phase: sp("runs", "active", "进行中", "等子代理完成（2 个在跑）") });
    expect(everywhere(runs).typing).toEqual({ text: "等子代理完成（2 个在跑）", spin: true });
    expect(everywhere(runs).line).toBe("等子代理完成（2 个在跑）");

    const waking = thread(1, {
      members: [person("lead-1", "thinking", { status: { state: "thinking", substate: "waking", bubble: "", since: "" } as never })],
      phase: sp("working", "active", "进行中", "有人在干活"),
    });
    expect(typingLine(waking)).toEqual({ text: "正在唤醒组长…", spin: true });
  });

  it("promotes an active phase to waiting when the caller already received an open card for the thread", () => {
    const t = thread(1, { phase: sp("working", "active", "进行中", "有人在干活") });
    expect(threadPhase(t).group).toBe("active");
    expect(threadPhase(t, new Map([[1, question("q", { thread_no: 1 })]])).group).toBe("waiting");
  });

  it("falls back cleanly to basic status mapping when ThreadView.phase is omitted", () => {
    expect(threadPhase(thread(1, { status: "archived" })).id).toBe("archived");
    expect(threadPhase(thread(1, { status: "done" })).id).toBe("done");
    expect(threadPhase(thread(1, { status: "done", solo: true })).id).toBe("resolved");
    expect(threadPhase(thread(1, { status: "failed" })).id).toBe("failed");
    expect(threadPhase(thread(1, { status: "paused", pause_reason: "rate_limit" })).note).toBe("Claude 使用限额用完，已暂停");
    expect(threadPhase(thread(1, { status: "queued", queue_position: 2 })).note).toContain("2");
    expect(threadPhase(thread(1, { status: "review", merge_policy: "manual" })).id).toBe("acceptance");
    expect(threadPhase(thread(1, { status: "review", merge_policy: "pr" })).id).toBe("checks");
  });
});
