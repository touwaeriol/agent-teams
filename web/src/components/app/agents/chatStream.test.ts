import { describe, expect, it } from "vitest";
import type { AgentRunDetail, AgentRunEntry } from "./agents";
import {
  chatItems,
  followAfterScroll,
  formatToolDuration,
  isLongText,
  parseToolText,
  resolveEntries,
  streamRemainder,
  summaryEntry,
  synthesizeEntries,
  toolCategory,
  toolName,
} from "./chatStream";

let next = 0;
const entry = (e: Partial<AgentRunEntry>): AgentRunEntry => ({ id: ++next, kind: "message", role: "assistant", author: "a1", content: "", created_at: "2026-12-07T10:00:00Z", ...e });
const read = (path: string, extra: Partial<AgentRunEntry> = {}) => entry({ kind: "tool", tool: "Read", summary: path, ok: true, duration_ms: 200, ...extra });

const detail = (extra: Partial<AgentRunDetail> = {}): AgentRunDetail =>
  ({
    id: "ar_a1",
    handle: "a1",
    status: "completed",
    instruction: "做事",
    created_at: "2026-12-07T10:00:00Z",
    started_at: "2026-12-07T10:00:05Z",
    finished_at: "2026-12-07T10:10:00Z",
    node_name: "n1",
    timeline: null,
    output_tail: "",
    result: undefined,
    ...extra,
  }) as AgentRunDetail;

describe("tool naming", () => {
  it("drops the platform prefix and guesses the category from the name", () => {
    expect(toolName("mcp__platform__report_result")).toBe("report_result");
    expect(toolName("mcp_platform_ask_lead")).toBe("ask_lead");
    expect(toolCategory({ tool: "mcp__platform__report_result" })).toBe("platform");
    expect(toolCategory({ tool: "Grep" })).toBe("read");
    expect(toolCategory({ tool: "find_by_name" })).toBe("read");
    expect(toolCategory({ tool: "Edit" })).toBe("edit");
    expect(toolCategory({ tool: "Bash" })).toBe("shell");
    expect(toolCategory({ tool: "Bash", category: "read" })).toBe("read");
    expect(toolCategory({ tool: "Whatever" })).toBe("other");
  });

  it("formats durations and long text", () => {
    expect(formatToolDuration(null)).toBe("");
    expect(formatToolDuration(80)).toBe("");
    expect(formatToolDuration(1200)).toBe("1.2s");
    expect(formatToolDuration(12_400)).toBe("12s");
    expect(formatToolDuration(125_000)).toBe("2m5s");
    expect(isLongText("short")).toBe(false);
    expect(isLongText("x".repeat(281))).toBe(true);
    expect(isLongText("1\n2\n3\n4\n5\n6\n7")).toBe(true);
  });

  it("splits an activity line into tool and argument", () => {
    expect(parseToolText("read_file web/src/x.ts")).toEqual({ tool: "read_file", summary: "web/src/x.ts" });
    expect(parseToolText("运行测试")).toEqual({ tool: "", summary: "运行测试" });
  });
});

describe("chatItems", () => {
  it("folds 3+ consecutive finished reads into one explore row", () => {
    const items = chatItems([
      entry({ role: "lead", content: "go" }),
      read("web/src/a.ts"),
      read("web/src/b.ts", { tool: "Grep", summary: "pattern" }),
      read("web/src/a.ts"),
      entry({ kind: "tool", tool: "Edit", summary: "web/src/a.ts", ok: true }),
      entry({ content: "done" }),
    ]);
    expect(items.map((i) => i.type)).toEqual(["bubble", "explore", "tool", "reply"]);
    const x = items[1];
    expect(x.type === "explore" && x.tools.length).toBe(3);
    expect(x.type === "explore" && x.preview).toBe("a.ts, pattern");
    expect(x.type === "explore" && x.durationMs).toBe(600);
  });

  it("keeps two reads, failed, running and non-read tools on their own rows", () => {
    const two = chatItems([read("a"), read("b"), entry({ kind: "thinking", content: "hm" }), read("c")]);
    expect(two.map((i) => i.type)).toEqual(["tool", "tool", "thinking", "tool"]);
    const broken = chatItems([read("a"), read("b"), read("c", { ok: false }), read("d", { ok: undefined })]);
    expect(broken.map((i) => i.type)).toEqual(["tool", "tool", "tool", "tool"]);
    const mixed = chatItems([read("a"), read("b"), entry({ kind: "tool", tool: "Bash", ok: true }), read("c"), read("d"), read("e")]);
    expect(mixed.map((i) => i.type)).toEqual(["tool", "tool", "tool", "explore"]);
  });

  it("sorts messages by role: inbound bubbles (long ones flagged), replies, system lines", () => {
    const items = chatItems([
      entry({ role: "lead", content: "x".repeat(300) }),
      entry({ role: "user", content: "hi" }),
      entry({ role: "error", content: "boom" }),
      entry({ kind: "system", role: "system", content: "started" }),
    ]);
    expect(items.map((i) => i.type)).toEqual(["bubble", "bubble", "system", "system"]);
    expect(items[0].type === "bubble" && items[0].long).toBe(true);
    expect(items[1].type === "bubble" && items[1].long).toBe(false);
  });
});

describe("summary and stream", () => {
  it("adds the result summary unless the last reply says it", () => {
    const run = detail({ result: { handle: "a1", status: "completed", summary: "全部完成" } });
    expect(summaryEntry(run, [entry({ content: "别的" })])?.content).toBe("全部完成");
    expect(summaryEntry(run, [entry({ content: " 全部完成\n" })])).toBeNull();
    expect(summaryEntry({ ...run, status: "running" }, [])).toBeNull();
  });

  it("shows only the streamed text past the saved reply", () => {
    expect(streamRemainder("", "x")).toBe("");
    expect(streamRemainder("hello", "")).toBe("hello");
    expect(streamRemainder("lo wor", "hello world")).toBe("");
    expect(streamRemainder("hello world. next part", "hello world.")).toBe("next part");
    expect(streamRemainder("brand new", "old reply")).toBe("brand new");
  });

  it("follows near the bottom, pauses far from it, keeps its state in between", () => {
    expect(followAfterScroll(0, false)).toBe(true);
    expect(followAfterScroll(80, false)).toBe(true);
    expect(followAfterScroll(100, true)).toBe(true);
    expect(followAfterScroll(100, false)).toBe(false);
    expect(followAfterScroll(121, true)).toBe(false);
  });
});

describe("synthesizeEntries", () => {
  it("turns instruction, timeline and output tail into entries in time order", () => {
    const run = detail({
      output_tail: "最后的回复",
      timeline: [
        { actor: "", at: "2026-12-07T10:00:05Z", kind: "started", text: "" },
        { actor: "", at: "2026-12-07T10:01:00Z", kind: "tool", text: "read_file a.ts" },
        { actor: "user", at: "2026-12-07T10:02:00Z", kind: "message", text: "记得截图" },
        { actor: "", at: "2026-12-07T10:03:00Z", kind: "progress", text: "调研完成" },
        { actor: "", at: "2026-12-07T10:10:00Z", kind: "finished", text: "summary" },
      ],
    });
    const got = synthesizeEntries(run).map((e) => [e.kind, e.role, e.tool ?? e.content]);
    expect(got).toEqual([
      ["message", "lead", "做事"],
      ["system", "system", "分配至节点 n1"],
      ["tool", "assistant", "read_file"],
      ["message", "user", "记得截图"],
      ["system", "system", "调研完成"],
      ["message", "assistant", "最后的回复"],
    ]);
  });

  it("uses the activity lines when the timeline has no tools; a busy run's last tool is running and its tail is left to the stream", () => {
    const run = detail({ status: "running", finished_at: null, output_tail: "partial", timeline: [] });
    const got = synthesizeEntries(run, [
      { at: "2026-12-07T10:01:00Z", text: "Read a.ts" },
      { at: "2026-12-07T10:02:00Z", text: "Bash npm test" },
    ]);
    expect(got.filter((e) => e.kind === "tool").map((e) => [e.tool, e.summary, e.ok])).toEqual([
      ["Read", "a.ts", true],
      ["Bash", "npm test", undefined],
    ]);
    expect(got.some((e) => e.content === "partial")).toBe(false);
  });

  it("prefers the server's entries", () => {
    const saved = [entry({ content: "from server" })];
    expect(resolveEntries({ ...detail(), entries: saved } as AgentRunDetail)).toEqual({ entries: saved, synthesized: false });
    expect(resolveEntries(detail()).synthesized).toBe(true);
  });
});
