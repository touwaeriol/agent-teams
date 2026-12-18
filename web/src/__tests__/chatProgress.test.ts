// The progress line after the user's last message in a coordinator or lead chat (lib/chatProgress).
import { describe, expect, it } from "vitest";
import type { EmployeeBrief, EmployeeStatusView, MessageView } from "@/api/views";
import { chatProgress, toolName, unanswered } from "@/lib/chatProgress";
import { message } from "./fixtures";

const sent = message("1", { role: "user", meta: { msg_id: "m1" } });
const delivered = { ...sent, delivered_at: "2026-11-14T10:00:01Z" };
const reply = message("2", { role: "leader" });
const segment = message("4", { role: "leader", meta: { segment: true } });
const event = message("3", { role: "system", kind: "event" });

function emp(status: Partial<EmployeeStatusView> | null, online = true): Pick<EmployeeBrief, "status" | "node"> {
  return { status: status ? { state: "idle", ...status } : null, node: { id: "n", name: "n", online } };
}

describe("chat progress", () => {
  it.each<[string, MessageView[], ReturnType<typeof emp> | undefined, { text: string; spin: boolean } | null]>([
    ["no message", [], emp({ state: "thinking" }), null],
    ["answered", [sent, reply], emp({ state: "thinking" }), null],
    ["answered, a system event after", [delivered, reply, event], emp({ state: "idle" }), null],
    ["no employee yet", [sent], undefined, null],
    ["waiting for delivery", [sent], emp({ state: "idle" }), { text: "已发送，等待送达…", spin: true }],
    ["waiting, a system event after it", [reply, sent, event], emp({ state: "idle" }), { text: "已发送，等待送达…", spin: true }],
    ["waiting: node held for maintenance", [sent], emp({ state: "queued", substate: "maintenance", bubble: "节点维护中，结束后就送达" }), { text: "已发送，等待送达（节点维护中，结束后就送达）", spin: true }],
    ["waiting: no runtime", [sent], emp({ state: "queued", substate: "no_runtime", bubble: "没有能运行它的节点" }), { text: "已发送，等待送达（没有能运行它的节点）", spin: true }],
    ["waiting: queued for a slot", [sent], emp({ state: "queued" }), { text: "已发送，等待送达（会话排队中）", spin: true }],
    ["session starting", [sent], emp({ state: "thinking", substate: "waking" }), { text: "正在启动…", spin: true }],
    ["node offline", [sent], emp({ state: "idle" }, false), { text: "已发送，节点离线，恢复后送达", spin: false }],
    ["node offline after delivery", [delivered], emp({ state: "offline" }), { text: "节点离线，恢复后继续", spin: false }],
    ["broken", [delivered], emp({ state: "broken" }), { text: "会话出错了，平台会尝试恢复", spin: false }],
    ["thinking", [delivered], emp({ state: "thinking" }), { text: "正在思考…", spin: true }],
    ["delivered, turn not started", [delivered], emp({ state: "thinking", substate: "waking" }), { text: "正在思考…", spin: true }],
    ["platform tool", [delivered], emp({ state: "thinking", cause: "tool_started:mcp__platform__open_thread" }), { text: "正在调用工具：open_thread", spin: true }],
    ["shell tool", [delivered], emp({ state: "running", cause: "tool_started:Bash", bubble: "npm test" }), { text: "正在调用工具：Bash", spin: true }],
    ["tool cause left after the turn", [delivered], emp({ state: "idle", cause: "tool_started:Bash" }), null],
    ["delivered, turn over without a reply", [delivered], emp({ state: "idle" }), null],
    ["mid-turn paragraph, still thinking", [delivered, segment], emp({ state: "thinking" }), { text: "正在思考…", spin: true }],
    ["mid-turn paragraph, then a tool", [delivered, segment, event], emp({ state: "running", cause: "tool_started:Bash" }), { text: "正在调用工具：Bash", spin: true }],
    ["mid-turn paragraph, queued", [delivered, segment], emp({ state: "queued" }), { text: "排队中：会话排队中", spin: true }],
    ["mid-turn paragraph, turn over", [delivered, segment], emp({ state: "idle" }), null],
    ["mid-turn paragraph, node offline", [delivered, segment], emp({ state: "thinking" }, false), { text: "节点离线，恢复后继续", spin: false }],
    ["final reply while the turn ends", [delivered, segment, reply], emp({ state: "thinking" }), null],
    ["paragraph of a turn the user did not start", [delivered, reply, segment], emp({ state: "thinking" }), { text: "正在思考…", spin: true }],
    ["not sent to a session (no msg_id)", [message("1", { role: "user" })], emp({ state: "idle" }), null],
  ])("%s", (_, messages, e, want) => {
    expect(chatProgress(messages, e)).toEqual(want);
  });

  it("gives way to a streaming draft while thinking, not while a tool runs", () => {
    expect(chatProgress([delivered], emp({ state: "thinking" }), true)).toBeNull();
    expect(chatProgress([delivered, segment], emp({ state: "thinking" }), true)).toBeNull();
    expect(chatProgress([delivered], emp({ state: "running", cause: "tool_started:Bash" }), true)).toEqual({ text: "正在调用工具：Bash", spin: true });
    expect(chatProgress([sent], emp({ state: "idle" }), true)).toEqual({ text: "已发送，等待送达…", spin: true });
  });

  it("finds the unanswered user message and the tool name", () => {
    expect(unanswered([sent, reply, delivered])).toBe(delivered);
    expect(unanswered([delivered, segment])).toBeNull();
    expect(unanswered([sent, message("4", { role: "error" })])).toBeNull();
    expect(toolName("tool_started:mcp__platform__thread_status")).toBe("thread_status");
    expect(toolName("tool_started:mcp__my_server__query")).toBe("query");
    expect(toolName("tool_started:Read")).toBe("Read");
    expect(toolName("session.state:queued")).toBe("");
    expect(toolName(undefined)).toBe("");
  });
});
