// Ported from web/src/__tests__/logic.test.ts (client, events, chat parts): the same API and
// cache logic must behave identically on vue-query.
import { QueryClient } from "@tanstack/vue-query";
import { describe, expect, it, vi } from "vitest";
import { isWrite, readCookie, toApiError } from "@/api/client";
import { appendMessage, applyProjectEvent, applyUserEvent, OFFICE_REFRESH_MS, statusLogKey, upsert, type StatusFrame } from "@/api/events";
import { flattenMessages, keys, type MessagePages } from "@/api/queries";
import { backoff, streamUrl } from "@/api/sse";
import type { CoordinatorView, OfficeSnapshot, QuestionView, TaskView, ThreadView } from "@/api/views";
import { typingLine } from "@/components/app/thread/detail";
import { runningText, summarizeNodes } from "@/components/shell/nodes";
import { matchesProject } from "@/components/shell/projects";
import { chatBlocks, interleave, threadChat, threadTalk } from "@/lib/chat";
import { listGroupOf } from "@/lib/threadList";
import { recentProject } from "@/pages/projects";
import { message, question, task, thread } from "./fixtures";

describe("client", () => {
  it("reads cookies and classifies writes", () => {
    expect(readCookie("a=1; agent_teams_csrf=x%3Dy; b=2", "agent_teams_csrf")).toBe("x=y");
    expect(readCookie("a=1", "nope")).toBe("");
    expect(isWrite("post")).toBe(true);
    expect(isWrite("GET")).toBe(false);
  });
  it("turns error bodies into ApiError", () => {
    const e = toApiError(422, { detail: "校验失败", code: "invalid", fields: [{ path: "name", message: "必填" }] });
    expect([e.status, e.message, e.code, e.fields.length]).toEqual([422, "校验失败：必填", "invalid", 1]);
    expect(toApiError(500, undefined, "Server Error").message).toBe("Server Error");
    expect(toApiError(502, "bad gateway").message).toBe("bad gateway");
    expect(toApiError(503, null).message).toBe("请求失败（503）");
  });
});

describe("sse helpers", () => {
  it("streamUrl adds last_event_id and params", () => {
    expect(streamUrl("/api/x", null)).toBe("/api/x");
    expect(streamUrl("/api/x", "42", { topics: "status" })).toBe("/api/x?topics=status&last_event_id=42");
    expect(streamUrl("/api/x?a=1", "7")).toBe("/api/x?a=1&last_event_id=7");
  });
  it("backoff doubles up to 30 s", () => {
    expect([0, 1, 2, 10].map(backoff)).toEqual([1000, 2000, 4000, 30000]);
  });
});

function seeded() {
  const qc = new QueryClient();
  qc.setQueryData(keys.threads("p1"), [thread(12, { members: [{ id: "e1", name: "dev-1", tier: "member", role: "dev", title: "", runtime: "claude", node: null, look: { color: "", outfit: "", accessory: "", hair: null }, status: null }] })]);
  qc.setQueryData(keys.coordinator("p1"), { conversation_id: "c0", employee: { id: "co", name: "coordinator", status: { state: "idle" } }, session_state: "active" });
  return qc;
}

describe("events → cache", () => {
  it("upsert replaces in place or appends", () => {
    expect(upsert([{ id: "a", v: 1 }], { id: "a", v: 2 })).toEqual([{ id: "a", v: 2 }]);
    expect(upsert(undefined, { id: "b" })).toEqual([{ id: "b" }]);
  });
  it("appends messages to the newest page once", () => {
    const data: MessagePages = { pages: [{ items: [message("1")], next_cursor: "c" }, { items: [message("0")], next_cursor: null }], pageParams: [undefined, "c"] };
    const next = appendMessage(data, message("2"))!;
    expect(flattenMessages(next).map((m) => m.id)).toEqual(["0", "1", "2"]);
    expect(appendMessage(next, message("2"))).toBe(next);
    expect(appendMessage(undefined, message("3"))).toBeUndefined();
    // Delivery stamps delivered_at on the same message: it is replaced, not skipped.
    const sent = appendMessage(data, message("2", { role: "user", meta: { msg_id: "m2" } }))!;
    const delivered = appendMessage(sent, message("2", { role: "user", meta: { msg_id: "m2" }, delivered_at: "2026-11-14T10:00:01Z" }))!;
    expect(delivered).not.toBe(sent);
    expect(flattenMessages(delivered).map((m) => [m.id, m.delivered_at])).toEqual([["0", undefined], ["1", undefined], ["2", "2026-11-14T10:00:01Z"]]);
  });
  it("thread events upsert the list sorted by number", () => {
    const qc = seeded();
    applyProjectEvent(qc, "p1", "thread", { thread: thread(13) });
    applyProjectEvent(qc, "p1", "thread", { thread: thread(12, { title: "新" }) });
    const list = qc.getQueryData<ThreadView[]>(keys.threads("p1"))!;
    expect(list.map((t) => [t.no, t.title])).toEqual([[13, "T13"], [12, "新"]]);
  });
  it("questions go to the thread's or the coordinator's conversation", () => {
    const qc = seeded();
    qc.setQueryData(keys.questions("t12"), []);
    qc.setQueryData(keys.questions("c0"), []);
    applyProjectEvent(qc, "p1", "question", { thread_no: 12, question: question("q1") });
    applyProjectEvent(qc, "p1", "question", { question: question("q2", { thread_no: null }) });
    expect(qc.getQueryData<QuestionView[]>(keys.questions("t12"))!.map((q) => q.id)).toEqual(["q1"]);
    expect(qc.getQueryData<QuestionView[]>(keys.questions("c0"))!.map((q) => q.id)).toEqual(["q2"]);
  });
  it("tasks, main tasks, memory, ci, merge", () => {
    const qc = seeded();
    qc.setQueryData(keys.tasks("t12"), [task("a")]);
    applyProjectEvent(qc, "p1", "task", { thread_no: 12, task: task("a", { status: "done" }) });
    expect(qc.getQueryData<TaskView[]>(keys.tasks("t12"))![0].status).toBe("done");
    applyProjectEvent(qc, "p1", "main_task", { thread_no: 12, main_tasks: [{ id: "m", pos: 1, title: "x", status: "doing", auto_done: false, tasks_total: 1, tasks_done: 0 }] });
    expect(qc.getQueryData<ThreadView[]>(keys.threads("p1"))![0].main_tasks).toHaveLength(1);
    qc.setQueryData(keys.memory("p1"), [{ name: "MEMORY.md", description: "", size: 1, updated_by: "user", updated_at: "" }]);
    qc.setQueryData(keys.memoryFile("p1", "MEMORY.md"), { name: "MEMORY.md", content: "x" });
    applyProjectEvent(qc, "p1", "memory", { op: "write", name: "MEMORY.md" });
    expect(qc.getQueryState(keys.memory("p1"))?.isInvalidated).toBe(true);
    expect(qc.getQueryState(keys.memoryFile("p1", "MEMORY.md"))?.isInvalidated).toBe(true);
    qc.setQueryData<Partial<OfficeSnapshot>>(keys.office("p1"), { threads: [], ci: {} });
    applyProjectEvent(qc, "p1", "ci", { thread_no: 12, checks: [{ name: "verify" }] });
    applyProjectEvent(qc, "p1", "merge", { thread_no: 12, entry: { id: "mq" } });
    const office = qc.getQueryData<OfficeSnapshot>(keys.office("p1"))!;
    expect(office.ci["12"]).toHaveLength(1);
    expect(qc.getQueryData(keys.checks("t12"))).toHaveLength(1);
  });
  it("task events refetch the office once per window, per project", () => {
    vi.useFakeTimers();
    try {
      const qc = seeded();
      const spy = vi.spyOn(qc, "invalidateQueries");
      const officeCalls = (pid: string) => spy.mock.calls.filter(([f]) => JSON.stringify(f?.queryKey) === JSON.stringify(keys.office(pid))).length;
      for (let i = 0; i < 20; i++) applyProjectEvent(qc, "p1", "task", { thread_no: 12, task: task(`t${i}`) });
      applyProjectEvent(qc, "p2", "node", {});
      expect(officeCalls("p1")).toBe(0);
      vi.advanceTimersByTime(OFFICE_REFRESH_MS);
      expect(officeCalls("p1")).toBe(1);
      expect(officeCalls("p2")).toBe(1);
      applyProjectEvent(qc, "p1", "task", { thread_no: 12, task: task("late") });
      vi.advanceTimersByTime(OFFICE_REFRESH_MS);
      expect(officeCalls("p1")).toBe(2);
    } finally {
      vi.useRealTimers();
    }
  });
  it("status frames update members and the status log", () => {
    const qc = seeded();
    const frame: StatusFrame = { seq: 5, at: "", employee: { id: "e1" }, status: { state: "typing" } };
    applyProjectEvent(qc, "p1", "status", frame);
    expect(qc.getQueryData<ThreadView[]>(keys.threads("p1"))![0].members[0].status?.state).toBe("typing");
    expect(qc.getQueryData<StatusFrame[]>(statusLogKey("p1"))).toHaveLength(1);
    const member = () => qc.getQueryData<ThreadView[]>(keys.threads("p1"))![0].members[0];
    applyProjectEvent(qc, "p1", "status", { ...frame, seq: 6, employee: { id: "e1", thread_no: 3 }, status: { state: "typing", task_id: "t1" } });
    expect(member()).toMatchObject({ thread_no: 3, busy_elsewhere: true });
    applyProjectEvent(qc, "p1", "status", { ...frame, seq: 7, employee: { id: "e1", thread_no: 3 }, status: { state: "idle" } });
    expect(member()).toMatchObject({ thread_no: 3, busy_elsewhere: false });
    applyProjectEvent(qc, "p1", "status", { ...frame, seq: 8, employee: { id: "e1", thread_no: 12 }, status: { state: "typing", task_id: "t2" } });
    expect(member().busy_elsewhere).toBe(false);
    applyProjectEvent(qc, "p1", "unknown", {});
  });
  it("status frames of the coordinator update the coordinator view (progress line, stop button)", () => {
    const qc = seeded();
    const coord = () => qc.getQueryData<CoordinatorView>(keys.coordinator("p1"))!;
    applyProjectEvent(qc, "p1", "status", { seq: 9, at: "", employee: { id: "co" }, status: { state: "thinking", cause: "tool_started:mcp__platform__open_thread" } } satisfies StatusFrame);
    expect(coord().employee.status).toEqual({ state: "thinking", cause: "tool_started:mcp__platform__open_thread" });
    const before = coord();
    applyProjectEvent(qc, "p1", "status", { seq: 10, at: "", employee: { id: "e1" }, status: { state: "typing" } } satisfies StatusFrame);
    expect(coord()).toBe(before);
  });
  it("live frames move a thread between list groups without a refetch (list item and open thread alike)", () => {
    const qc = new QueryClient();
    const lead = { id: "lead", name: "lead-20", tier: "lead", status: { state: "typing" } } as unknown as ThreadView["members"][number];
    const t20 = thread(20, { members: [lead], counts: { ...thread(20).counts, tasks_open: 0 }, lead_last: { text: "好了", at: "" } });
    qc.setQueryData(keys.threads("p1"), [t20]);
    qc.setQueryData(keys.thread(t20.id), { ...t20, questions: [] });
    const listed = () => qc.getQueryData<ThreadView[]>(keys.threads("p1"))![0];
    const opened = () => qc.getQueryData<ThreadView>(keys.thread(t20.id))!;
    const groups = () => [listGroupOf(listed()), listGroupOf(opened())];
    expect(groups()).toEqual(["active", "active"]);
    // The lead's turn ends with no card open: server thread frame carries phase=idle → stays in 进行中 (等组长收尾), not 等你处理.
    applyProjectEvent(qc, "p1", "status", { seq: 1, at: "", employee: { id: "lead", thread_no: 20 }, status: { state: "idle" } } satisfies StatusFrame);
    applyProjectEvent(qc, "p1", "thread", {
      thread: { ...listed(), phase: { id: "idle", group: "active", label: "等组长收尾", note: "组长这一轮做完了，等它收尾" } },
    });
    expect(groups()).toEqual(["active", "active"]);
    expect(typingLine(opened())).toEqual({ text: "组长这一轮做完了，等它收尾", spin: false });
    // A task frame carries the thread's counts: an open approval card moves it to 等你处理.
    applyProjectEvent(qc, "p1", "task", { thread_no: 20, task: task("t1"), counts: { ...t20.counts, tasks_total: 1, tasks_open: 1, approvals_open: 1, waiting: 1 } });
    expect(groups()).toEqual(["waiting", "waiting"]);
    expect(listed().counts.tasks_open).toBe(1);
    // ... and clearing the card moves it back to 进行中.
    applyProjectEvent(qc, "p1", "task", { thread_no: 20, task: task("t1", { status: "done" }), counts: { ...t20.counts, tasks_total: 1, tasks_done: 1, tasks_open: 0, approvals_open: 0, waiting: 0 } });
    expect(groups()).toEqual(["active", "active"]);
    // Older servers: a task frame without counts leaves them alone.
    applyProjectEvent(qc, "p1", "task", { thread_no: 20, task: task("t2") });
    expect(listed().counts.tasks_open).toBe(0);
    // A thread frame (status change) replaces the list item: paused → 已暂停.
    applyProjectEvent(qc, "p1", "thread", {
      thread: { ...listed(), status: "paused", phase: { id: "paused", group: "paused", label: "已暂停", note: "已暂停" } },
    });
    expect(groups()).toEqual(["idle", "idle"]);
  });
  it("user events invalidate and return notices", () => {
    const qc = new QueryClient();
    expect(applyUserEvent(qc, "notice", { text: "你好" })).toEqual({ text: "你好" });
    expect(applyUserEvent(qc, "project", {})).toBeUndefined();
    qc.setQueryData(keys.userMemory, []);
    applyUserEvent(qc, "memory", { op: "write", name: "MEMORY.md" });
    expect(qc.getQueryState(keys.userMemory)?.isInvalidated).toBe(true);
  });
});

describe("chat blocks", () => {
  it("attaches opened-thread system lines to the speaker before them", () => {
    const blocks = chatBlocks([
      message("1", { role: "user" }),
      message("2", { meta: { opens_thread: 12 } }),
      message("3", { role: "system", meta: { opens_thread: 13 } }),
      message("4", { role: "error" }),
    ]);
    expect(blocks.map((b) => b.kind)).toEqual(["user", "speaker", "line"]);
    expect(blocks[1].kind === "speaker" && blocks[1].opens).toEqual([12, 13]);
  });
  it("thread chat keeps only you, the lead and errors", () => {
    const roles = ["user", "leader", "employee", "system", "error"] as const;
    expect(roles.filter((role) => threadTalk(message("x", { role })))).toEqual(["user", "leader", "error"]);
  });
  it("thread chat shows platform checks as events and hides the lead's short reply to them", () => {
    const check = (id: string) =>
      message(id, { role: "system", kind: "event", content: "（平台）节点守护进程重启后检查", meta: { stalled: true, event: { type: "check", title: "守护进程重启后检查" } } });
    const shown = threadChat([
      message("1", { role: "user", content: "我手动关闭线程" }),
      message("2", { content: "好的" }),
      check("3"),
      message("4", { content: "请在页面上关掉它" }),
      message("5", { content: "后面的汇报照常显示" }),
      check("6"),
      message("7", { role: "user", content: "还在吗" }),
      message("8", { content: "在" }),
      check("9"),
      message("10", { content: "全部完成。".repeat(60) }),
    ]).map((m) => m.id);
    expect(shown).toEqual(["1", "2", "3", "5", "6", "7", "8", "9", "10"]);
  });
  it("puts cards between the messages at the time they were asked", () => {
    const at = (min: number) => new Date(Date.UTC(2026, 10, 15, 10, min)).toISOString();
    const blocks = chatBlocks([message("1", { role: "user", created_at: at(1) }), message("2", { created_at: at(5) })]);
    const order = interleave(blocks, [
      { key: "late", at: at(9), node: null },
      { key: "mid", at: at(3), node: null },
      { key: "tie", at: at(5), node: null },
    ]).map((it) => (it.kind === "block" ? it.block.message.id : it.key));
    expect(order).toEqual(["1", "mid", "2", "tie", "late"]);
  });
});

describe("shell", () => {
  it("projects", () => {
    const p = (id: string, extra: object) => ({ id, name: id, description: "", repos: [], pinned: false, archived: false, updated_at: "2026-01-01T00:00:00Z", ...extra }) as never;
    expect(recentProject([p("a", { updated_at: "2026-02-01T00:00:00Z" }), p("b", { pinned: true }), p("c", { archived: true })])!).toMatchObject({ id: "b" });
    expect(recentProject([p("c", { archived: true })])).toMatchObject({ id: "c" });
    expect(matchesProject({ name: "Agent", description: "", repos: [{ repo: "x/web", git_connection_id: "g" }, { repo: "x/sup2api", git_connection_id: "g" }] }, "SUP")).toBe(true);
    expect(matchesProject({ name: "Agent", description: "", repos: [] }, "zz")).toBe(false);
    expect(matchesProject({ name: "Agent", description: "", goal: "按席位订阅", repos: [] }, "席位")).toBe(true);
  });
  it("nodes", () => {
    const n = (online: boolean, active: number, max: number | null, cap?: number) => ({ online, active_sessions: active, max_active_sessions: max, capacity: { max_active_sessions: cap }, queued: 1 }) as never;
    expect(summarizeNodes([n(true, 2, 4), n(true, 1, null, 3), n(false, 0, 4)])).toEqual({ total: 3, online: 2, active: 3, slots: 7, unlimited: false, queued: 2 });
    // A node with no limit set (neither configured nor reported) has no total: "运行中 5", not "5 / 0".
    const open = summarizeNodes([n(true, 5, null), n(true, 0, 2)]);
    expect(open).toMatchObject({ active: 5, unlimited: true });
    expect(runningText(open)).toBe("运行中 5");
    expect(runningText(summarizeNodes([n(true, 2, 4)]))).toBe("运行中 2 / 4");
  });
});
