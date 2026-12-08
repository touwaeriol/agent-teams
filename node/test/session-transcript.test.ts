import { createHash } from "node:crypto";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { startHarness, type Harness } from "./helpers/daemon.js";
import { claudeProjectDirName } from "../src/move/transcripts.js";
import type { BlobUpload } from "../src/move/transfer.js";
import { agyEntries, agyReader } from "../src/transcript/antigravity.js";
import { claudeEntries } from "../src/transcript/claude.js";
import { codexEntries } from "../src/transcript/codex.js";
import { clipOutput, TOOL_OUTPUT_HEAD, TOOL_OUTPUT_MAX, TOOL_OUTPUT_TAIL } from "../src/transcript/entries.js";
import type { acp } from "../src/sessions/antigravity/acp.js";
import { silentLogger } from "../src/util/log.js";

const jsonl = (lines: unknown[]) => lines.map((l) => JSON.stringify(l)).join("\n") + "\n";
const big = "a".repeat(10_000) + "M".repeat(10_000) + "z".repeat(10_000);

describe("clipOutput", () => {
  it("keeps outputs up to the limit and the head and tail of longer ones", () => {
    expect(clipOutput("x".repeat(TOOL_OUTPUT_MAX))).toHaveLength(TOOL_OUTPUT_MAX);
    const c = clipOutput(big);
    expect(c.startsWith("a".repeat(TOOL_OUTPUT_HEAD))).toBe(true);
    expect(c.endsWith("z".repeat(TOOL_OUTPUT_TAIL))).toBe(true);
    expect(c).toContain(`…省略 ${big.length - TOOL_OUTPUT_HEAD - TOOL_OUTPUT_TAIL} 字…`);
  });
});

describe("claudeEntries", () => {
  const t = (n: number) => `2026-12-08T10:00:0${n}.000Z`;
  const lines = [
    { type: "user", timestamp: t(0), message: { role: "user", content: "before the compaction" } },
    { type: "system", subtype: "compact_boundary", timestamp: t(1) },
    { type: "user", isCompactSummary: true, timestamp: t(2), message: { role: "user", content: [{ type: "text", text: "Summary: did A" }] } },
    { type: "user", timestamp: t(3), message: { role: "user", content: "fix the bug" } },
    { type: "user", isMeta: true, message: { role: "user", content: "<command-caveat>" } },
    { type: "user", timestamp: t(3), message: { role: "user", content: "<command-name>/model</command-name>\n<command-message>model</command-message>\n<command-args>claude-sonnet-5-5</command-args>" } },
    { type: "user", timestamp: t(3), message: { role: "user", content: "<local-command-stdout>Set model to claude-sonnet-5-5</local-command-stdout>" } },
    { type: "user", timestamp: t(3), message: { role: "user", content: [{ type: "text", text: "<local-command-stderr>oops</local-command-stderr>" }] } },
    { type: "assistant", timestamp: t(4), message: { content: [{ type: "thinking", thinking: "look at main.go", signature: "sig" }, { type: "redacted_thinking", data: "xxx" }] } },
    { type: "assistant", timestamp: t(5), message: { content: [{ type: "tool_use", id: "tu1", name: "Bash", input: { command: "ls" } }] } },
    { type: "assistant", timestamp: t(5), message: { content: [{ type: "tool_use", id: "tu2", name: "mcp__platform__report_progress", input: { text: "hi" } }] } },
    { type: "user", timestamp: t(6), message: { content: [{ type: "tool_result", tool_use_id: "tu1", content: big }, { type: "tool_result", tool_use_id: "tu2", is_error: true, content: [{ type: "text", text: "denied" }] }] } },
    { type: "assistant", isSidechain: true, message: { content: [{ type: "text", text: "subagent" }] } },
    { type: "assistant", timestamp: t(7), message: { content: [{ type: "text", text: "done" }] } },
  ];

  it("starts at the last compaction, pairs tool calls with results and drops signatures, redacted thinking and local slash commands", () => {
    const e = claudeEntries(jsonl(lines) + "not json\n");
    expect(e.map((x) => x.role)).toEqual(["compact", "user", "thinking", "tool", "tool", "assistant"]);
    expect(e[0]).toEqual({ role: "compact", text: "Summary: did A", at: t(2) });
    expect(e[2]).toEqual({ role: "thinking", text: "look at main.go", at: t(4) });
    expect(e[3]).toMatchObject({ tool: "Bash", input: '{"command":"ls"}', ok: true, at: t(5) });
    expect(e[3]!.output).toBe(clipOutput(big));
    expect(e[4]).toMatchObject({ tool: "report_progress", output: "denied", ok: false });
    expect(JSON.stringify(e)).not.toMatch(/sig|xxx|subagent|before the compaction|command-caveat|command-name|local-command/);
  });

  it("keeps a user message that only mentions a command tag", () => {
    const e = claudeEntries(jsonl([{ type: "user", message: { content: "why does <command-name> show up?" } }]));
    expect(e).toEqual([{ role: "user", text: "why does <command-name> show up?" }]);
  });

  it("leaves a call without a result open", () => {
    const e = claudeEntries(jsonl([{ type: "assistant", message: { content: [{ type: "tool_use", id: "x", name: "Read", input: {} }] } }]));
    expect(e).toEqual([{ role: "tool", tool: "Read", input: "{}" }]);
  });
});

describe("codexEntries", () => {
  const ri = (payload: unknown, ts = "2026-12-08T10:00:00Z") => ({ timestamp: ts, type: "response_item", payload });
  const msg = (role: string, text: string) => ri({ type: "message", role, content: [{ type: role === "user" ? "input_text" : "output_text", text }] });
  const lines = [
    msg("user", "old question"),
    { type: "compacted", timestamp: "2026-12-08T10:01:00Z", payload: { message: "Earlier: set up repo", replacement_history: [{ type: "message", role: "user", content: [{ type: "input_text", text: "kept question" }] }] } },
    msg("user", "<environment_context>cwd</environment_context>"),
    msg("developer", "instructions"),
    msg("user", "<!-- m_01 -->run tests"),
    ri({ type: "reasoning", summary: [{ type: "summary_text", text: "**Plan** run npm test" }], encrypted_content: "gAAAA-secret" }),
    ri({ type: "function_call", name: "shell", call_id: "c1", arguments: '{"command":["bash","-lc","npm test"]}' }),
    ri({ type: "function_call_output", call_id: "c1", output: JSON.stringify({ output: "1 failed", metadata: { exit_code: 1 } }) }),
    ri({ type: "function_call", name: "mcp__platform__report_progress", call_id: "c2", arguments: '{"text":"x"}' }),
    ri({ type: "function_call_output", call_id: "c2", output: { content: "ok", success: true } }),
    ri({ type: "custom_tool_call", name: "apply_patch", call_id: "c3", input: "*** Begin Patch" }),
    ri({ type: "custom_tool_call_output", call_id: "c3", output: big }),
    ri({ type: "function_call", name: "exec_command", call_id: "c4", arguments: '{"cmd":"false"}' }),
    ri({ type: "function_call_output", call_id: "c4", output: "Chunk ID: 1\nProcess exited with code 2\nOutput:\n" }),
    msg("assistant", "tests fail"),
    { type: "event_msg", payload: { type: "agent_message", message: "tests fail" } },
  ];

  it("replaces the history at a compaction, keeps summaries only and pairs calls with outputs", () => {
    const e = codexEntries(jsonl(lines));
    expect(e.map((x) => x.role)).toEqual(["compact", "user", "user", "thinking", "tool", "tool", "tool", "tool", "assistant"]);
    expect(e[0]).toEqual({ role: "compact", text: "Earlier: set up repo", at: "2026-12-08T10:01:00Z" });
    expect(e[1]!.text).toBe("kept question");
    expect(e[2]!.text).toBe("run tests");
    expect(e[3]!.text).toBe("**Plan** run npm test");
    expect(e[4]).toMatchObject({ tool: "shell", output: "1 failed", ok: false });
    expect(e[5]).toMatchObject({ tool: "report_progress", output: "ok", ok: true });
    expect(e[6]).toMatchObject({ tool: "apply_patch", input: "*** Begin Patch", output: clipOutput(big), ok: true });
    expect(e[7]).toMatchObject({ tool: "exec_command", ok: false });
    expect(JSON.stringify(e)).not.toMatch(/gAAAA|old question|environment_context|instructions/);
  });
});

describe("agyEntries", () => {
  const u = (x: Record<string, unknown>) => x as unknown as acp.SessionUpdate;
  const text = (t: string) => ({ type: "text", text: t });

  it("joins chunks, merges tool call updates and starts over at a compaction", () => {
    const updates = [
      u({ sessionUpdate: "user_message_chunk", content: text("old") }),
      u({ sessionUpdate: "compaction_update", compactionId: "k1", status: "completed", summary: [text("Summary of old")] }),
      u({ sessionUpdate: "user_message_chunk", content: text("list ") }),
      u({ sessionUpdate: "user_message_chunk", content: text("files") }),
      u({ sessionUpdate: "agent_thought_chunk", content: text("Let me ") }),
      u({ sessionUpdate: "agent_thought_chunk", content: text("look") }),
      u({ sessionUpdate: "tool_call", toolCallId: "t1", title: "ls", name: "run_command", status: "pending", rawInput: { CommandLine: "ls" } }),
      u({ sessionUpdate: "tool_call_update", toolCallId: "t1", status: "completed", content: [{ type: "content", content: text(big) }] }),
      u({ sessionUpdate: "tool_call", toolCallId: "t2", name: "mcp_platform_report_progress", status: "pending", rawInput: { text: "x" } }),
      u({ sessionUpdate: "tool_call_update", toolCallId: "t2", status: "failed", rawOutput: { error: "denied" } }),
      u({ sessionUpdate: "agent_message_chunk", content: text("a.txt"), messageId: "m1" }),
      u({ sessionUpdate: "agent_message_chunk", content: text("second"), messageId: "m2" }),
      u({ sessionUpdate: "usage_update", used: 1, size: 2 }),
    ];
    expect(agyEntries(updates)).toEqual([
      { role: "compact", text: "Summary of old" },
      { role: "user", text: "list files" },
      { role: "thinking", text: "Let me look" },
      { role: "tool", tool: "run_command", input: '{"CommandLine":"ls"}', output: clipOutput(big), ok: true },
      { role: "tool", tool: "report_progress", input: '{"text":"x"}', output: '{"error":"denied"}', ok: false },
      { role: "assistant", text: "a.txt" },
      { role: "assistant", text: "second" },
    ]);
  });
});

describe("agyReader", () => {
  const AGY = [process.execPath, join(import.meta.dirname, "helpers", "fake-agy.mjs")];
  const dirs: string[] = [];
  afterEach(() => dirs.splice(0).forEach((d) => rmSync(d, { recursive: true, force: true })));
  const req = (id: string) => ({ transcript_id: "tr_1", session_id: "s_agy", runtime: "antigravity" as const, resume: { sdk_session_id: id }, cwd: "x" });
  const reader = (running = false) => agyReader({ launch: () => ({ command: AGY, env: { PATH: process.env.PATH ?? "" } }), running: () => running, log: silentLogger });
  const cwd = () => {
    const d = mkdtempSync(join(tmpdir(), "at-agy-tr-"));
    dirs.push(d);
    return d;
  };

  it("reads the replay of session/load", async () => {
    expect(await reader()(req("agy-conv-1"), cwd())).toEqual([{ role: "assistant", text: "old answer" }]);
  });

  it("refuses a session whose driver still runs and reports a load failure", async () => {
    await expect(reader(true)(req("agy-conv-1"), cwd())).rejects.toThrow(/still running/);
    await expect(reader()(req("agy-missing-1"), cwd())).rejects.toThrow(/could not load session agy-missing-1/);
    await expect(agyReader({ launch: () => null, running: () => false, log: silentLogger })(req("a"), cwd())).rejects.toThrow(/not installed/);
  });
});

describe("session.transcript in the daemon", () => {
  let h: Harness | undefined;
  afterEach(async () => {
    if (!h) return;
    const invalid = [...h.console.invalid];
    await h.close();
    h = undefined;
    expect(invalid).toEqual([]);
  });

  function memoryUpload(): BlobUpload & { store: Map<string, Buffer> } {
    const store = new Map<string, Buffer>();
    return {
      store,
      async upload(id, data, sha) {
        expect(createHash("sha256").update(data).digest("hex")).toBe(sha);
        store.set(id, data);
      },
    };
  }

  const cwd = "projects/p1/threads/12/lead";
  const sid = "8d2f6c1e-0d6a-4f7e-9a11-5b2f3c4d5e6f";

  it("uploads a Claude transcript as JSONL and answers session.transcribed", async () => {
    const up = memoryUpload();
    h = await startHarness({ transcriptUpload: up });
    const dir = join(h.opts.claudeConfigDir, "projects", claudeProjectDirName(join(resolve(h.opts.root), cwd)));
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, `${sid}.jsonl`), jsonl([
      { type: "user", message: { content: "hello" } },
      { type: "assistant", message: { content: [{ type: "text", text: "hi" }] } },
    ]));
    h.console.command("session.transcript", { transcript_id: "tr_01JD3V0000000000000000", session_id: "s_old", runtime: "claude", resume: { sdk_session_id: sid }, cwd });
    const r = (await h.console.waitType("session.transcribed")).body;
    const data = up.store.get("tr_01JD3V0000000000000000")!;
    expect(data.toString()).toBe('{"role":"user","text":"hello"}\n{"role":"assistant","text":"hi"}\n');
    expect(r).toEqual({ transcript_id: "tr_01JD3V0000000000000000", session_id: "s_old", ok: true, size: data.length, sha256: createHash("sha256").update(data).digest("hex"), entries: 2 });
  });

  it("answers ok=false when the record is missing or the upload fails", async () => {
    const up = memoryUpload();
    up.upload = async () => { throw new Error("upload: HTTP 413 too large"); };
    h = await startHarness({ transcriptUpload: up });
    h.console.command("session.transcript", { transcript_id: "tr_01JD3V0000000000000001", session_id: "s_a", runtime: "codex", resume: { codex_thread_id: "0199a1b2" }, cwd });
    expect((await h.console.waitType("session.transcribed", (b) => b.session_id === "s_a")).body).toEqual({ transcript_id: "tr_01JD3V0000000000000001", session_id: "s_a", ok: false, error: "rollout of thread 0199a1b2 not found on this node" });

    const day = join(h.opts.codexHome, "sessions", "2026", "12", "08");
    mkdirSync(day, { recursive: true });
    writeFileSync(join(day, "rollout-2026-12-08T10-00-00-0199a1b2.jsonl"), jsonl([{ type: "response_item", payload: { type: "message", role: "user", content: [{ type: "input_text", text: "hi" }] } }]));
    h.console.command("session.transcript", { transcript_id: "tr_01JD3V0000000000000002", session_id: "s_b", runtime: "codex", resume: { codex_thread_id: "0199a1b2" }, cwd });
    expect((await h.console.waitType("session.transcribed", (b) => b.session_id === "s_b")).body).toMatchObject({ ok: false, error: "upload: HTTP 413 too large" });
  });

  it("advertises the transcript feature", async () => {
    h = await startHarness();
    expect(h.console.ofType("hello")[0]!.body.features).toContain("transcript");
  });
});
