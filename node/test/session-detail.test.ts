import { describe, expect, it } from "vitest";
import { inputSnippet, outputSnippet, snippet, THINKING_MAX } from "../src/sessions/detail.js";
import { itemCompleted, itemStarted } from "../src/sessions/codex/mapper.js";
import { thinkingEvent, toolEnded, toolStarted } from "../src/sessions/antigravity/mapper.js";

describe("session event detail", () => {
  it("redacts, trims and truncates by bytes; empty is undefined", () => {
    expect(snippet("  token ghp_abcdefghijkl  ")).toBe("token ***");
    expect(snippet("")).toBeUndefined();
    expect(snippet(null)).toBeUndefined();
    expect(snippet({ a: 1 })).toBe('{\n  "a": 1\n}');
    expect(Buffer.byteLength(snippet("é".repeat(5000), THINKING_MAX)!)).toBeLessThanOrEqual(THINKING_MAX);
    expect(Buffer.byteLength(snippet("x".repeat(9000))!)).toBe(4096);
  });

  it("takes the command as a tool's input and the text of its result as output", () => {
    expect(inputSnippet({ command: "ls -la", description: "list" })).toBe("ls -la");
    expect(inputSnippet({ CommandLine: "go test ./..." })).toBe("go test ./...");
    expect(inputSnippet({ file_path: "/a" })).toBe('{\n  "file_path": "/a"\n}');
    expect(outputSnippet({ stdout: "ok", stderr: "warn", interrupted: false })).toBe("ok\nwarn");
    expect(outputSnippet([{ type: "text", text: "a" }, { type: "image" }, { type: "text", text: "b" }])).toBe("a\nb");
    expect(outputSnippet({ content: [{ type: "text", text: "mcp" }], isError: false })).toBe("mcp");
    expect(outputSnippet([{ type: "content", content: { type: "text", text: "acp" } }])).toBe("acp");
    expect(outputSnippet("Error: boom")).toBe("Error: boom");
    expect(outputSnippet(undefined)).toBeUndefined();
  });
});

describe("codex item detail", () => {
  it("reports the reasoning summary as thinking at item/completed", () => {
    expect(itemStarted({ type: "reasoning", id: "r1", summary: [], content: [] })).toEqual([{ kind: "thinking" }]);
    expect(itemCompleted({ type: "reasoning", id: "r1", summary: ["**Plan**", "read files"], content: ["raw"] }, undefined)).toEqual([{ kind: "thinking", text: "**Plan**\nread files" }]);
    expect(itemCompleted({ type: "reasoning", id: "r1", summary: [], content: [] }, undefined)).toEqual([]);
  });

  it("carries tool input at item/started and output at item/completed", () => {
    expect(itemStarted({ type: "commandExecution", id: "c1", command: "GH_TOKEN=ghs_abcdefghijk make" })[0]).toMatchObject({ kind: "tool_started", input: "GH_TOKEN=*** make" });
    expect(itemCompleted({ type: "commandExecution", id: "c1", status: "completed", aggregatedOutput: "built\n" }, Date.now())[0]).toMatchObject({ kind: "tool_ended", ok: true, output: "built" });
    expect(itemStarted({ type: "fileChange", id: "f1", changes: [{ path: "a.go", diff: "+x" }, { path: "b.go", diff: "" }] })[0]).toMatchObject({ summary: "a.go, b.go", input: "+x\nb.go" });
    expect(itemCompleted({ type: "fileChange", id: "f1", status: "completed", changes: [] }, undefined)[0]).not.toHaveProperty("output");
    expect(itemStarted({ type: "mcpToolCall", id: "m1", server: "platform", tool: "send_message", arguments: { to: "lead" } })[0]).toMatchObject({ category: "platform", input: '{\n  "to": "lead"\n}' });
    expect(itemCompleted({ type: "mcpToolCall", id: "m1", status: "completed", result: { content: [{ type: "text", text: "sent" }] }, error: null }, undefined)[0]).toMatchObject({ output: "sent" });
    expect(itemCompleted({ type: "mcpToolCall", id: "m1", status: "failed", result: null, error: { message: "no such lead" } }, undefined)[0]).toMatchObject({ ok: false, output: "no such lead" });
  });
});

describe("antigravity detail", () => {
  it("carries input, output and thinking text", () => {
    expect(toolStarted({ id: "c1", name: "run_command", kind: "execute", rawInput: { CommandLine: "ls" } }, [])).toMatchObject({ input: "ls" });
    expect(toolEnded("c1", true, 5, { toolCallId: "c1", rawOutput: { stdout: "a.txt" } })).toEqual({ kind: "tool_ended", tool_use_id: "c1", ok: true, duration_ms: 5, output: "a.txt" });
    expect(toolEnded("c1", false, 5)).toEqual({ kind: "tool_ended", tool_use_id: "c1", ok: false, duration_ms: 5 });
    expect(thinkingEvent("  ")).toBeNull();
    expect(thinkingEvent("hmm")).toEqual({ kind: "thinking", text: "hmm" });
  });
});
