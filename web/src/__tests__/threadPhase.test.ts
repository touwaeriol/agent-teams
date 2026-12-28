// threadPhase maps `ThreadView.phase` (computed once on the server in core/phase.go) to display
// properties so the panel list (group, row mark, row line), the open thread (header mark, bottom line)
// and the home / coordinator cards agree everywhere.
import { describe, expect, it } from "vitest";
import type { EmployeeBrief, ThreadView } from "@/api/views";
import { filterTasks, taskLine } from "@/components/app/milestones/milestones";
import { taskState } from "@/components/app/thread/task";
import { typingLine } from "@/components/app/thread/detail";
import i18n from "@/i18n";
import { LIST_GROUPS, MARK_LABEL, threadPhase, type ListGroupId } from "@/lib/phase";
import { INK, markTone, threadKind, threadLook, type ThreadKind } from "@/lib/present";
import { listGroupOf, rowLine, stepAt, threadMark } from "@/lib/threadList";
import { question, thread } from "./fixtures";
import { serverPhase } from "./server/words.mjs";

const person = (name: string, state: string, patch: Partial<EmployeeBrief> = {}): EmployeeBrief =>
  ({ id: `e-${name}`, name, tier: name.startsWith("lead") ? "lead" : "member", status: { state, bubble: "", since: "" }, ...patch }) as unknown as EmployeeBrief;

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
  ["archived", thread(1, { status: "archived", phase: serverPhase("archived") }), { phase: "archived", group: "archived", label: "已归档" }],
  ["done", thread(1, { status: "done", phase: serverPhase("done") }), { phase: "done", group: "done", label: "已完成" }],
  ["failed", thread(1, { status: "failed", phase: serverPhase("failed") }), { phase: "failed", group: "done", label: "失败" }],
  ["fired reminder", thread(1, { phase: serverPhase("reminded") }), { phase: "reminded", group: "waiting", label: "等你处理" }],
  ["acceptance (manual)", thread(1, { status: "review", phase: serverPhase("manual acceptance") }), { phase: "acceptance", group: "waiting", label: "等你验收" }],
  ["merge failed (auto)", thread(1, { status: "review", merge_error: "冲突", phase: serverPhase("merge error") }), { phase: "acceptance", group: "waiting", label: "等你验收" }],
  ["asking", thread(1, { status: "waiting", phase: serverPhase("asking") }), { phase: "asking", group: "waiting", label: "等你处理" }],
  ["queued", thread(1, { status: "queued", phase: serverPhase("queued for a node") }), { phase: "queued", group: "active", label: "排队中" }],
  ["paused (server paused → UI idle group)", thread(1, { status: "paused", phase: serverPhase("paused by the user") }), { phase: "paused", group: "idle", label: "已暂停" }],
  ["review checks", thread(1, { status: "review", pr_number: 9, phase: serverPhase("checks pr") }), { phase: "checks", group: "active", label: "进行中" }],
  ["merged_waiting mapped to merging", thread(1, { phase: serverPhase("merged ending") }), { phase: "merging", group: "active", label: "进行中" }],
  ["working", thread(1, { members: [person("lead-1", "typing")], phase: serverPhase("lead working") }), { phase: "working", group: "active", label: "进行中" }],
  ["tasks", thread(1, { phase: serverPhase("tasks") }), { phase: "tasks", group: "active", label: "进行中" }],
  ["reading", thread(1, { phase: serverPhase("reading") }), { phase: "reading", group: "active", label: "进行中" }],
  ["lead queued for a slot", thread(1, { phase: serverPhase("lead queued") }), { phase: "lead_queued", group: "active", label: "排队中" }],
  ["lead down", thread(1, { phase: serverPhase("lead offline") }), { phase: "lead_down", group: "waiting", label: "等你处理" }],
  ["lead waiting", thread(1, { phase: serverPhase("lead waiting") }), { phase: "lead_waiting", group: "active", label: "进行中" }],
  ["runs", thread(1, { phase: serverPhase("runs") }), { phase: "runs", group: "active", label: "进行中" }],
  ["merging", thread(1, { phase: serverPhase("merging") }), { phase: "merging", group: "active", label: "进行中" }],
  ["scheduled", thread(1, { phase: serverPhase("scheduled") }), { phase: "scheduled", group: "active", label: "进行中" }],
  ["bg_tasks", thread(1, { phase: serverPhase("bg tasks, plan open") }), { phase: "bg_tasks", group: "active", label: "进行中" }],
  ["finishing", thread(1, { phase: serverPhase("finishing") }), { phase: "finishing", group: "active", label: "进行中" }],
  ["lead_idle", thread(1, { phase: serverPhase("idle, plan open") }), { phase: "lead_idle", group: "active", label: "进行中" }],
  ["stalled", thread(1, { phase: serverPhase("stalled after the reminder") }), { phase: "stalled", group: "waiting", label: "等你处理" }],
  ["idle (awaiting wrap-up)", thread(20, { phase: serverPhase("idle after lead spoke") }), { phase: "idle", group: "active", label: "等组长收尾" }],
  ["session finished", thread(1, { solo: true, phase: serverPhase("session replied") }), { phase: "finished", group: "done", label: "已完成" }],
  ["session resolved", thread(1, { solo: true, status: "done", phase: serverPhase("session done") }), { phase: "resolved", group: "done", label: "已解决" }],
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
    const fin = thread(1, { solo: true, phase: serverPhase("session replied") });
    const res = thread(1, { solo: true, status: "done", phase: serverPhase("session done") });
    expect(threadLook(fin)).toMatchObject({ label: "已完成", icon: "check", tone: INK.done });
    expect(threadLook(res)).toMatchObject({ label: "已解决", icon: "resolved", tone: INK.gray });
    expect(threadMark(fin)).toBe("finished");
    expect(threadMark(res)).toBe("resolved");
    expect(everywhere(fin).typing).toBeNull();
  });

  it("keeps idle (等组长收尾) in active with a quiet mark and no spinner", () => {
    const t = thread(20, { status: "running", phase: serverPhase("idle after lead spoke") });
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
    const runs = thread(1, { phase: serverPhase("runs") });
    expect(everywhere(runs).typing).toEqual({ text: "等子代理完成（2 个在跑）", spin: true });
    expect(everywhere(runs).line).toBe("等子代理完成（2 个在跑）");

    const waking = thread(1, {
      members: [person("lead-1", "thinking", { status: { state: "thinking", substate: "waking", bubble: "", since: "" } as never })],
      phase: serverPhase("lead working"),
    });
    expect(typingLine(waking)).toEqual({ text: "正在唤醒组长…", spin: true });
  });

  it("promotes an active phase to waiting when the caller already received an open card for the thread", () => {
    const t = thread(1, { phase: serverPhase("lead working") });
    expect(threadPhase(t).group).toBe("active");
    expect(threadPhase(t, new Map([[1, question("q", { thread_no: 1 })]])).group).toBe("waiting");
  });

  it("honors server group override when a failed thread enters waiting after WaitingGrace", () => {
    const t = thread(6, {
      status: "failed",
      phase: serverPhase("failed past the grace"),
    });
    expect(threadPhase(t)).toMatchObject({ id: "failed", group: "waiting", mark: "failed", label: "失败" });
  });

  it("a lead that just went down (server's grace) is 进行中 everywhere, 等你处理 only once the server says so", () => {
    const within = thread(7, { phase: serverPhase("lead offline within the grace") });
    const past = thread(7, { phase: serverPhase("lead offline") });
    const note = "组长离线：节点不在线，节点上线后才能继续";
    expect(everywhere(within)).toMatchObject({ phase: "lead_down", group: "active", rowMark: "working", headerLabel: "进行中", look: "进行中", kindGroup: "active", line: note });
    expect(markTone(within)).toBe(INK.doing);
    expect(filterTasks([within], "wait")).toEqual([]);
    expect(taskLine(within)).toEqual({ text: note, tone: "normal" });
    expect(taskState(within)).toMatchObject({ tone: "doing", label: "进行中", text: note });
    expect(taskState(within).action).toBeUndefined();

    expect(everywhere(past)).toMatchObject({ group: "waiting", rowMark: "wait", headerLabel: "等你处理", kindGroup: "waiting" });
    expect(filterTasks([past], "wait")).toEqual([past]);
    expect(taskLine(past)).toEqual({ text: note, tone: "warn" });
    expect(taskState(past)).toMatchObject({ tone: "wait", label: "做不下去", action: { id: "nodes" } });
    expect(taskState(thread(7, { phase: serverPhase("lead broken"), members: [person("lead-7", "broken")] })).action?.id).toBe("chat");
  });

  it("the server's words come from its message, in the interface's language, and speak to the user", () => {
    i18n.global.setLocaleMessage("en", { "{note}；还有 {work}没结束，结束后才会收尾": "{note}; {work} still open", "等 PR 检查通过，通过后由组长合并并收尾": "Merges once checks pass", "{n} 个子代理": "{n} sub-agents", "等子代理完成（{n} 个在跑）": "Waiting for sub-agents ({n} running)" } as never);
    const before = i18n.global.locale.value;
    i18n.global.locale.value = "en";
    try {
      const t = thread(1, { phase: serverPhase("runs", { n: 3 }) });
      expect(threadPhase(t).note).toBe("Waiting for sub-agents (3 running)");
      expect(rowLine(t)).toBe("Waiting for sub-agents (3 running)");
      const text = { key: "{note}；还有 {work}没结束，结束后才会收尾", params: { note: "x", work: "y" }, nested: { note: { key: "等 PR 检查通过，通过后由组长合并并收尾" }, work: { key: "{n} 个子代理", params: { n: "2" } } } };
      expect(threadPhase(thread(1, { phase: { ...serverPhase("checks auto"), note_text: text } })).note).toBe("Merges once checks pass; 2 sub-agents still open");
    } finally {
      i18n.global.locale.value = before;
    }
    // An older server of this version sends no message: its Chinese as it is.
    expect(threadPhase(thread(1, { phase: { ...serverPhase("runs"), note_text: undefined } })).note).toBe("等子代理完成（2 个在跑）");
    for (const [, t] of CASES) expect(threadPhase(t).note).not.toContain("用户");
  });

  it("stepAt is the one step number: the plan's current step, whatever is done after it", () => {
    const steps = ["doing", "done", "todo"].map((status, i) => ({ id: `m${i}`, title: `步骤 ${i + 1}`, status })) as ThreadView["main_tasks"];
    const t = thread(1, { main_tasks: steps, phase: serverPhase("lead working") });
    expect(taskLine(t).text).toBe("第 1/3 步：步骤 1");
    expect(taskState(t).text).toBe("第 1/3 步：步骤 1");
    expect(stepAt({ main_tasks: [], counts: { ...t.counts, main_done: 1, main_total: 3 } })).toEqual({ n: 2, total: 3, title: "" });
    expect(stepAt({ main_tasks: [], counts: { ...t.counts, main_done: 3, main_total: 3 } })).toBeNull();
  });
});
