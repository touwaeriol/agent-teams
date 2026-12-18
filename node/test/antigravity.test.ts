import type { SessionOpen } from "../src/protocol.js";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, realpathSync, rmSync, symlinkSync, utimesSync, writeFileSync, chmodSync, readdirSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AGY_NOT_INSTALLED, AntigravityDriver, STOP_GRACE_MS } from "../src/sessions/antigravity/driver.js";
import { AGY_MIN_VERSION, agyOutdated, agySettingsFile, detectInstalled, detectLogin, detectVersion, listModels, parseModels, probeAntigravity, probeUsage, writeAgySettings } from "../src/sessions/antigravity/detect.js";
import { addUsage, AGY_PROMPT_BYTES, AGY_PROMPT_TAIL_BYTES, agyErrorText, configChanges, contextOf, deniedNotice, mergeCall, modelOptions, platformToolOf, oversizedPrompt, promptBlocks, resultError, sessionGone, splitModel, stopError, toolName, toolStarted, turnEnded, usageOf, type AgyToolCall } from "../src/sessions/antigravity/mapper.js";
import { decidePermission, permissionOutcome, readOnlyVerdict, type PermissionContext } from "../src/sessions/antigravity/permissions.js";
import type { acp } from "../src/sessions/antigravity/acp.js";
import { agyMcpServers } from "../src/sessions/plugins.js";
import { AntigravityAdapter, antigravityState, RuntimeRegistry, type RuntimeDeps } from "../src/sessions/registry.js";
import type { ToolPolicy } from "../src/sessions/policy.js";
import type { DriverContext, EventFields } from "../src/sessions/types.js";
import { LoopbackToolHost } from "../src/toolhost/http-server.js";
import { shellQuote } from "../src/git/platform.js";
import { silentLogger } from "../src/util/log.js";
import { sessionRecord, startHarness, type Harness } from "./helpers/daemon.js";

const FAKE = join(import.meta.dirname, "helpers", "fake-agy.mjs");
const AGY = [process.execPath, FAKE];

let h: Harness | undefined;
let logFile = "";
const tmp: string[] = [];
afterEach(async () => {
  vi.useRealTimers();
  for (const k of ["FAKE_AGY_AUTH", "FAKE_AGY_CONV", "FAKE_AGY_INIT_MS", "FAKE_AGY_LOG", "FAKE_AGY_BROKEN"]) delete process.env[k];
  for (const d of tmp.splice(0)) rmSync(d, { recursive: true, force: true });
  if (!h) return;
  const invalid = [...h.console.invalid];
  await h.close();
  h = undefined;
  rmSync(logFile, { force: true });
  expect(invalid).toEqual([]);
});

function scratch(): string {
  const d = mkdtempSync(join(tmpdir(), "agy-t-"));
  tmp.push(d);
  return d;
}

const NAMES = ["send_message", "complete_task"];

function agyOpen(id: string, opts: Record<string, unknown> = {}, extra: Record<string, unknown> = {}) {
  return {
    session_id: id, open_gen: 1, employee: { name: "rev-1", role: "reviewer", tier: "member", project_id: "p1", thread_no: 3 },
    runtime: "antigravity", cwd: `projects/p1/threads/3/${id}`, resume: null,
    antigravity: { model: "", read_only: false, approval: "ask", system_append: "be careful", ...opts },
    platform_tools: [{ name: "complete_task", description: "Finish", blocking: false, input_schema: { type: "object", required: ["task_id", "summary"], properties: { task_id: { type: "string" }, summary: { type: "string" } } } }],
    env: { LANG: "C.UTF-8" },
    ...extra,
  };
}

type Call = { method: string; pid?: number; argv?: string[]; env?: Record<string, string>; cwd?: string; params?: any; name?: string; answer?: any };

function readLog(file: string): Call[] {
  return existsSync(file) ? readFileSync(file, "utf8").trim().split("\n").filter(Boolean).map((l) => JSON.parse(l) as Call) : [];
}

async function startAgy(o: { crashDelaysMs?: number[] } = {}) {
  logFile = join(process.env.TMPDIR ?? tmpdir(), `fake-agy-${process.pid}-${Date.now()}.jsonl`);
  process.env.FAKE_AGY_LOG = logFile;
  h = await startHarness({ agyCommand: AGY, passEnv: ["FAKE_AGY_LOG", "FAKE_AGY_AUTH", "FAKE_AGY_CONV", "FAKE_AGY_INIT_MS", "FAKE_AGY_BROKEN"], ...o });
  return () => readLog(logFile);
}

async function openAndRelease(id: string, opts: Record<string, unknown> = {}, extra: Record<string, unknown> = {}) {
  h!.console.command("session.open", agyOpen(id, opts, extra));
  const opened = await h!.console.waitType("session.opened", (b) => b.session_id === id);
  h!.console.command("session.release", { session_id: id, open_gen: 1 });
  return opened;
}

async function say(id: string, msgId: string, text: string) {
  h!.console.command("session.send", { session_id: id, msg_id: msgId, text });
  return h!.console.waitType("session.delivered", (b) => b.msg_id === msgId);
}

const finalText = (id: string, text?: string) => h!.console.waitType("session.event", (b) => b.session_id === id && b.kind === "text" && b.final && (text === undefined || b.text === text), 15_000);
const turnEnd = (id: string, n = 1) => h!.console.waitFor((f) => f.type === "session.event" && f.body.session_id === id && f.body.kind === "turn_ended" && h!.console.ofType("session.event").filter((x) => x.body.session_id === id && x.body.kind === "turn_ended").length >= n, 15_000);
const of = (calls: Call[], method: string) => calls.filter((c) => c.method === method);
const events = (id: string) => h!.console.ofType("session.event").filter((f) => f.body.session_id === id).map((f) => f.body);

describe("antigravity sessions over agy acp", () => {
  it("ignores the compaction threshold (agy has no setting for it, #157)", async () => {
    const calls = await startAgy();
    await openAndRelease("s_AC", {}, { context: { compact_at_tokens: 300000 } });
    const start = of(calls(), "__start")[0]!;
    expect(Object.keys(start.env!).filter((k) => /COMPACT/.test(k))).toEqual([]);
    expect(JSON.stringify(of(calls(), "session/new")[0]!.params)).not.toMatch(/compact/i);
  });

  it("starts `agy acp --process-per-session` with its own HOME, the system prompt in _meta and the MCP servers in session/new", async () => {
    const calls = await startAgy();
    const plugins = [{ name: "tinyplug", version: 2, files: [{ path: ".claude-plugin/plugin.json", content: '{"name":"tinyplug"}' }, { path: "s.mjs", content: "//" }],
      mcp_servers: { calc: { type: "stdio", command: "node", args: ["${CLAUDE_PLUGIN_ROOT}/s.mjs"], env: { K: "v" } } } }];
    const opened = await openAndRelease("s_A1", {}, { plugins, git_credentials: true });
    expect(opened.body).toMatchObject({ sdk_session_id: "agy-conv-1", init: { model: "gemini-4-neon", tools: ["mcp__platform__complete_task"], permission_mode: "agy/ask", mcp_servers: [{ name: "platform", status: "connected" }] } });
    // the models come from session/new's config options (no `agy models` run)
    expect(opened.body.init.models).toEqual([
      { id: "gemini-4-neon", name: "Gemini 4 Neon", efforts: ["low", "high"], default_effort: "high" },
      { id: "claude-sonnet-5-5", name: "Claude Sonnet 5.5", efforts: ["low", "high"], default_effort: "high" },
    ]);
    expect(of(calls(), "__models")).toEqual([]);
    const start = of(calls(), "__start")[0]!;
    const home = join(h!.dir, "agy-home");
    expect(start.argv).toEqual(["acp", "--process-per-session"]);
    expect(start.env!.HOME).toBe(home);
    expect(start.env!.AGY_CLI_DISABLE_AUTO_UPDATE).toBe("true");
    expect(start.env!.AT_CRED_SOCK).toBeTruthy(); // git / gh credentials reach agy's shell like other runtimes
    expect(start.env!.GIT_AUTHOR_NAME).toBe("rev-1");
    const cwd = join(h!.opts.root, "projects/p1/threads/3/s_A1");
    expect(start.cwd).toBe(cwd);
    expect(of(calls(), "initialize")[0]!.params).toMatchObject({ protocolVersion: 1, clientCapabilities: { fs: { readTextFile: false, writeTextFile: false }, terminal: false } });
    const s = of(calls(), "session/new")[0]!.params;
    expect(s.cwd).toBe(cwd);
    expect(s._meta).toEqual({ antigravity: { systemPrompt: { append: "be careful" } } });
    expect(s.mcpServers[0]).toEqual({ type: "http", name: "platform", url: expect.stringMatching(/^http:\/\/127\.0\.0\.1:\d+\/mcp\/s_A1\/[A-Za-z0-9_-]{43}$/), headers: [] });
    const dir = join(h!.opts.root, "agent-plugins", "p1", "3", "rev-1", "tinyplug@2");
    expect(s.mcpServers[1]).toEqual({ name: "plugin_tinyplug_calc", command: "node", args: [join(dir, "s.mjs")], env: [{ name: "K", value: "v" }] });
    expect(h!.console.ofType("hello")[0]!.body.runtimes.antigravity).toEqual({ cli: "", auth: "none", installed: false });
    // the session that opened re-checks the state the next hello reports (no timer)
    expect(h!.daemon.runtimes.get("antigravity").info()).toMatchObject({ installed: true, auth: "oauth" });
  });

  it("gives agy remote servers: AT_SSH_CONFIG in its environment, no server list in its prompt", async () => {
    const calls = await startAgy();
    await openAndRelease("s_S1", {}, { git_credentials: true, ssh_servers: [{ name: "prod" }] });
    const start = of(calls(), "__start")[0]!;
    if (!h!.console.ofType("hello")[0]!.body.ssh_client) return expect(start.env!.AT_SSH_CONFIG).toBeUndefined(); // no OpenSSH on this machine
    expect(start.env!.AT_SSH_CONFIG).toMatch(/s_S1\/ssh_config$/);
    expect(of(calls(), "session/new")[0]!.params._meta.antigravity.systemPrompt.append).toBe("be careful");
  });

  it("reports spawn_failed at once when the agy executable cannot be started", async () => {
    logFile = join(tmpdir(), `fake-agy-none-${process.pid}.jsonl`);
    h = await startHarness({ agyCommand: ["/nonexistent/agy"] });
    const t0 = Date.now();
    h.console.command("session.open", agyOpen("s_N2"));
    const fatal = await h.console.waitType("session.event", (b) => b.kind === "error" && b.code === "spawn_failed");
    expect(fatal.body.message).toMatch(/ENOENT|cannot start/);
    expect(Date.now() - t0).toBeLessThan(5000);
  });

  it("maps a turn: streamed text, final text and turn_ended with usage and context", async () => {
    const calls = await startAgy();
    await openAndRelease("s_A2");
    const d = await say("s_A2", "m_1", "hello there");
    expect(d.body.turn_id).toMatch(/^t_/);
    expect((await finalText("s_A2")).body.text).toBe("echo: hello there");
    const ended = await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    expect(ended.body).toMatchObject({
      result_subtype: "success", is_error: false, turn_id: d.body.turn_id, model: "gemini-4-neon",
      usage: { input_tokens: 100, output_tokens: 5, thinking_tokens: 2, cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 107 },
      context: { used_tokens: 5000, max_tokens: 1048576 },
    });
    expect(events("s_A2").map((e) => e.kind)).toEqual(["turn_started", "text", "turn_ended"]);
    // the chunks stream as session.text_delta of the segment the final text names
    const deltas = h!.console.ofType("session.text_delta").map((f) => f.body);
    expect(deltas.map((b) => [b.seq, b.text])).toEqual([[0, "echo: "], [1, "hello there"]]); // one frame per agent_message_chunk
    expect(new Set(deltas.map((b) => b.segment_id))).toEqual(new Set([`${d.body.turn_id}:0`]));
    expect(events("s_A2").find((e) => e.kind === "text")!.segment_id).toBe(`${d.body.turn_id}:0`);
    expect(of(calls(), "session/prompt").map((c) => c.params)).toEqual([{ sessionId: "agy-conv-1", prompt: [{ type: "text", text: "hello there" }] }]);
  });

  it("reports agy's thought chunks as one redacted thinking event before the text", async () => {
    await startAgy();
    await openAndRelease("s_T1");
    await say("s_T1", "m_1", "think first");
    await turnEnd("s_T1");
    expect(events("s_T1").map((e) => e.kind)).toEqual(["turn_started", "thinking", "text", "turn_ended"]);
    expect(events("s_T1")[1]).toMatchObject({ kind: "thinking", text: "Let me consider ***." });
  });

  it("runs platform tools through the loopback MCP server, allowed without a card", async () => {
    const calls = await startAgy();
    await openAndRelease("s_A3");
    await say("s_A3", "m_1", "use the tool");
    const call = await h!.console.waitType("tool.call");
    expect(call.body).toMatchObject({ session_id: "s_A3", tool: "complete_task", args: { task_id: "t3", summary: "agy done" } });
    expect(sessionRecord(h!, "s_A3").cut).toMatchObject({ tool: "mcp__platform__complete_task" });
    h!.console.command("tool.result", { session_id: "s_A3", call_id: call.body.call_id, ok: true, content: [{ type: "text", text: "recorded" }] });
    expect((await finalText("s_A3")).body.text).toBe("tool: recorded");
    expect(events("s_A3").find((e) => e.kind === "tool_started")).toMatchObject({ tool: "mcp__platform__complete_task", category: "platform", tool_use_id: "call_1", input: '{\n  "task_id": "t3",\n  "summary": "agy done"\n}' });
    expect(events("s_A3").find((e) => e.kind === "tool_ended")).toMatchObject({ tool_use_id: "call_1", ok: true, output: "recorded" });
    await h!.console.waitType("session.event", (b) => b.session_id === "s_A3" && b.kind === "turn_ended");
    expect(sessionRecord(h!, "s_A3").cut).toBeUndefined();
    expect(of(calls(), "__permission")[0]!.answer).toEqual({ outcome: { outcome: "selected", optionId: "allow" } });
    expect(h!.console.ofType("approval.request")).toEqual([]);
  });

  it("asks the console for writes of ask sessions and answers agy's permission request", async () => {
    const calls = await startAgy();
    await openAndRelease("s_A4");
    await say("s_A4", "m_1", "please write");
    const req = await h!.console.waitType("approval.request");
    expect(req.body).toMatchObject({ source: "antigravity_permission", tool_name: "Edit", available: ["allow", "deny"], description: "Write notes.txt", tool_use_id: "call_2" });
    expect(req.body.input.file_path).toMatch(/notes\.txt$/);
    h!.console.command("approval.resolve", { approval_id: req.body.approval_id, decision: "allow_always", decided_by: "user:1" });
    expect((await finalText("s_A4")).body.text).toBe("write_file: done");
    expect(of(calls(), "__permission")[0]!.answer).toEqual({ outcome: { outcome: "selected", optionId: "allow" } });
    expect(events("s_A4").find((e) => e.kind === "tool_ended")).toMatchObject({ ok: true });
  });

  it("allows tool calls of auto (bypass) sessions without a card", async () => {
    await startAgy();
    await openAndRelease("s_A5", { approval: "auto" });
    await say("s_A5", "m_1", "please write");
    expect((await finalText("s_A5")).body.text).toBe("write_file: done");
    expect(h!.console.ofType("approval.request")).toEqual([]);
  });

  it("names commands Bash for the card; a denied one fails the call and agy is told so in the same turn", async () => {
    const calls = await startAgy();
    await openAndRelease("s_A0");
    await say("s_A0", "m_1", "run make test");
    const req = await h!.console.waitType("approval.request");
    expect(req.body).toMatchObject({ source: "antigravity_permission", tool_name: "Bash", input: { command: "make test" } });
    h!.console.command("approval.resolve", { approval_id: req.body.approval_id, decision: "deny", decided_by: "user:1" });
    await turnEnd("s_A0");
    expect(of(calls(), "__permission")[0]!.answer).toEqual({ outcome: { outcome: "selected", optionId: "deny" } });
    expect(of(calls(), "session/prompt")[1]!.params.prompt[0].text).toMatch(/^（平台）刚才的工具调用被拒绝：run_command：the user did not allow it。/);
    expect(events("s_A0").find((e) => e.kind === "tool_ended")).toMatchObject({ ok: false });
    expect(events("s_A0").filter((e) => e.kind === "turn_started" || e.kind === "turn_ended")).toHaveLength(2);
    expect(events("s_A0").at(-1)).toMatchObject({ kind: "turn_ended", result_subtype: "success" });
    expect(events("s_A0").some((e) => e.kind === "error")).toBe(false);
  });

  it("holds read-only sessions by ACP tool kind: writes refused, commands and other kinds run", async () => {
    const calls = await startAgy();
    await openAndRelease("s_A6", { read_only: true, approval: "auto" });
    await say("s_A6", "m_1", "please write");
    await turnEnd("s_A6", 1);
    await say("s_A6", "m_2", "please delete");
    await turnEnd("s_A6", 2);
    await say("s_A6", "m_3", "run make build");
    await finalText("s_A6", "run_command: done");
    await say("s_A6", "m_4", "browse");
    await finalText("s_A6", "browser_subagent: done");
    expect(of(calls(), "__permission").map((c) => [c.name, c.answer.outcome.optionId])).toEqual([["write_file", "deny"], ["delete_file", "deny"], ["run_command", "allow"], ["browser_subagent", "allow"]]);
    expect(h!.console.ofType("approval.request")).toEqual([]);
    expect(h!.console.ofType("session.opened")[0]!.body.init.permission_mode).toBe("agy/auto/read_only");
    // and it switches between asking and bypass like any session
    h!.console.command("session.set_mode", { session_id: "s_A6", permission_mode: "default", request_id: "rm1" });
    expect((await h!.console.waitType("session.mode_set", (b) => b.request_id === "rm1")).body).toMatchObject({ ok: true, permission_mode: "default" });
    h!.console.command("session.set_mode", { session_id: "s_A6", permission_mode: "bypassPermissions", request_id: "rm2" });
    expect((await h!.console.waitType("session.mode_set", (b) => b.request_id === "rm2")).body).toMatchObject({ ok: true, permission_mode: "bypassPermissions" });
  });

  it("never lets a session read agy's own login, whatever the mode", async () => {
    const calls = await startAgy();
    await openAndRelease("s_A7", { approval: "auto" });
    await say("s_A7", "m_1", "read secret");
    await turnEnd("s_A7");
    expect(of(calls(), "__permission")[0]!.answer.outcome.optionId).toBe("deny");
  });

  it("interrupts with session/cancel: the open card is withdrawn, the request answered cancelled, the same agy goes on", async () => {
    const calls = await startAgy();
    await openAndRelease("s_A8");
    await say("s_A8", "m_1", "please write");
    const req = await h!.console.waitType("approval.request");
    h!.console.command("session.interrupt", { session_id: "s_A8", reason: "user_stop" });
    const cancel = await h!.console.waitType("approval.cancel");
    expect(cancel.body).toMatchObject({ approval_id: req.body.approval_id, reason: "interrupted" });
    await h!.console.waitType("session.interrupted");
    const ended = await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    expect(ended.body).toMatchObject({ result_subtype: "cancelled", is_error: false });
    await say("s_A8", "m_2", "again");
    await finalText("s_A8", "echo: again");
    expect(of(calls(), "__permission")[0]!.answer).toEqual({ outcome: { outcome: "cancelled" } });
    expect(of(calls(), "session/cancel").length).toBe(1);
    expect(of(calls(), "__start").length).toBe(1);
    expect(events("s_A8").some((e) => e.kind === "error")).toBe(false);
  });

  it("ends an interrupted streaming turn as cancelled with what was said", async () => {
    await startAgy();
    await openAndRelease("s_AI");
    await say("s_AI", "m_1", "hold on");
    await h!.console.waitType("session.event", (b) => b.kind === "turn_started");
    await new Promise((r) => setTimeout(r, 300));
    h!.console.command("session.interrupt", { session_id: "s_AI", reason: "user_stop" });
    const ended = await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    expect(ended.body.result_subtype).toBe("cancelled");
    expect((await finalText("s_AI")).body.text).toBe("1\n2\n");
  });

  it("steers a running turn with a message sent during it (agy's session/prompt mid-turn): one turn, the last prompt's usage", async () => {
    const calls = await startAgy();
    await openAndRelease("s_A9");
    const first = await say("s_A9", "m_1", "hold on");
    await h!.console.waitType("session.event", (b) => b.session_id === "s_A9" && b.kind === "turn_started");
    const second = await say("s_A9", "m_2", "second");
    expect(second.body.turn_id).toBe(first.body.turn_id);
    const ended = await turnEnd("s_A9");
    expect(ended.body).toMatchObject({ turn_id: first.body.turn_id, result_subtype: "success", usage: { input_tokens: 100, total_tokens: 107 } });
    expect((await finalText("s_A9")).body.text).toBe("1\n2\necho: second");
    expect(events("s_A9").filter((e) => e.kind === "turn_started" || e.kind === "turn_ended")).toHaveLength(2);
    expect(of(calls(), "session/prompt").map((c) => c.params.prompt[0].text)).toEqual(["hold on", "second"]);
    await h!.console.waitType("session.state", (b) => b.session_id === "s_A9" && b.state === "active");
    expect(sessionRecord(h!, "s_A9").held).toBeUndefined();
  });

  it("queues a message sent after a stop until the cancelled turn has ended", async () => {
    const calls = await startAgy();
    await openAndRelease("s_AQ");
    await say("s_AQ", "m_1", "hold on");
    await h!.console.waitType("session.event", (b) => b.session_id === "s_AQ" && b.kind === "turn_started");
    h!.console.command("session.send", { session_id: "s_AQ", msg_id: "m_2", text: "second", interrupt_first: true, priority: "now" });
    expect((await finalText("s_AQ", "echo: second")).body.text).toBe("echo: second");
    expect(events("s_AQ").filter((e) => e.kind === "turn_ended").map((e) => e.result_subtype)).toEqual(["cancelled", "success"]);
    expect(of(calls(), "session/prompt").map((c) => c.params.prompt[0].text)).toEqual(["hold on", "second"]);
  });

  it("steers priority=next into the running turn, holds priority=later until it ends", async () => {
    const calls = await startAgy();
    await openAndRelease("s_AN");
    const first = await say("s_AN", "m_0", "hold on");
    await h!.console.waitType("session.event", (b) => b.session_id === "s_AN" && b.kind === "turn_started");

    h!.console.command("session.send", { session_id: "s_AN", msg_id: "m_later", text: "later note", priority: "later", kind: "system" });
    h!.console.command("session.send", { session_id: "s_AN", msg_id: "m_next1", text: "[Agent a1 · completed] one, hold on", priority: "next", kind: "system" });
    h!.console.command("session.send", { session_id: "s_AN", msg_id: "m_next2", text: "[Agent a2 · completed] two, hold on", priority: "next", kind: "system" });
    for (const id of ["m_later", "m_next1", "m_next2"]) {
      const d = await h!.console.waitType("session.delivered", (b) => b.msg_id === id);
      expect(d.body.turn_id).toBe(first.body.turn_id);
    }
    // the next ones went to agy mid-turn, the later one waits
    await h!.console.waitFor(() => of(calls(), "session/prompt").length >= 3);
    expect(of(calls(), "session/prompt").map((c) => c.params.prompt[0].text)).toEqual(["hold on", "[Agent a1 · completed] one, hold on", "[Agent a2 · completed] two, hold on"]);
    const held = (sessionRecord(h!, "s_AN").held ?? []) as Array<{ msg_id: string }>;
    expect(held.map((m) => m.msg_id)).toEqual(["m_later", "m_next1", "m_next2"]);

    h!.console.command("session.interrupt", { session_id: "s_AN", reason: "user_stop" });
    await turnEnd("s_AN", 2);
    expect(events("s_AN").filter((e) => e.kind === "turn_ended").map((e) => e.result_subtype)).toEqual(["cancelled", "success"]);
    expect(of(calls(), "session/prompt").map((c) => c.params.prompt[0].text).at(-1)).toBe("later note");
    await h!.console.waitType("session.state", (b) => b.session_id === "s_AN" && b.state === "active");
    expect(sessionRecord(h!, "s_AN").held).toBeUndefined();
  });

  it("takes a dead session worker for a crash: the turn ends on an error, agy restarts, resumes and gets the pushed message again", async () => {
    const calls = await startAgy({ crashDelaysMs: [50, 50, 50] });
    await openAndRelease("s_X1");
    await say("s_X1", "m_1", "hold on");
    await h!.console.waitType("session.event", (b) => b.session_id === "s_X1" && b.kind === "turn_started");
    h!.console.command("session.send", { session_id: "s_X1", msg_id: "m_2", text: "worker dies" });
    const err = await h!.console.waitType("session.event", (b) => b.session_id === "s_X1" && b.kind === "error");
    expect(err.body).toMatchObject({ code: "protocol", fatal: false, message: "Antigravity 无响应：会话进程意外退出（The Antigravity process serving this session exited unexpectedly）" });
    // restarted with session/resume, the pushed (steered) message sent again in a new turn
    await finalText("s_X1", "echo: worker dies");
    expect(of(calls(), "__start")).toHaveLength(2);
    expect(of(calls(), "session/resume")[0]!.params.sessionId).toBe("agy-conv-1");
    expect(of(calls(), "session/prompt").map((c) => c.params.prompt[0].text)).toEqual(["hold on", "worker dies", "worker dies"]);
  });

  it("restarts agy whose process exits mid-turn after reporting it, and a later message runs on the new one", async () => {
    const calls = await startAgy({ crashDelaysMs: [50, 50, 50] });
    await openAndRelease("s_X2");
    await say("s_X2", "m_1", "hold on");
    await h!.console.waitType("session.event", (b) => b.session_id === "s_X2" && b.kind === "turn_started");
    process.kill(of(calls(), "__start")[0]!.pid!, "SIGKILL");
    const err = await h!.console.waitType("session.event", (b) => b.session_id === "s_X2" && b.kind === "error");
    expect(err.body.message).toMatch(/^Antigravity 无响应：进程退出（agy exited \(SIGKILL\)/);
    await h!.console.waitFor(() => of(calls(), "session/resume").length === 1, 15_000);
    await say("s_X2", "m_2", "again");
    await finalText("s_X2", "echo: again");
  });

  it("stops a turn agy does not end: a second stop closes the session, stops agy, ends the turn cancelled, and resumes", async () => {
    const calls = await startAgy({ crashDelaysMs: [50, 50, 50] });
    await openAndRelease("s_X3");
    const first = await say("s_X3", "m_1", "hang forever");
    await h!.console.waitType("session.event", (b) => b.session_id === "s_X3" && b.kind === "turn_started");
    h!.console.command("session.interrupt", { session_id: "s_X3", reason: "user_stop" });
    await h!.console.waitType("session.interrupted");
    await h!.console.waitFor(() => of(calls(), "session/cancel").length === 1);
    expect(of(calls(), "session/close")).toEqual([]);
    h!.console.command("session.interrupt", { session_id: "s_X3", reason: "user_stop" });
    const ended = await turnEnd("s_X3");
    expect(ended.body).toMatchObject({ turn_id: first.body.turn_id, result_subtype: "cancelled", is_error: false });
    expect((await finalText("s_X3")).body.text).toBe("working");
    expect(of(calls(), "session/close")[0]!.params).toEqual({ sessionId: "agy-conv-1" });
    await h!.console.waitFor(() => of(calls(), "session/resume").length === 1, 15_000);
    expect(alive(of(calls(), "__start")[0]!.pid!)).toBe(false);
    expect(of(calls(), "session/resume")[0]!.params.sessionId).toBe("agy-conv-1");
    expect(events("s_X3").some((e) => e.kind === "error")).toBe(false);
    await say("s_X3", "m_2", "again");
    await finalText("s_X3", "echo: again");
  });

  it("reports an escalated stop as a turn that ended, not one a restart cut off: idle before the restart, the steered message not sent again", async () => {
    const calls = await startAgy({ crashDelaysMs: [60_000] });
    await openAndRelease("s_X5");
    await say("s_X5", "m_1", "hang forever");
    await h!.console.waitType("session.event", (b) => b.session_id === "s_X5" && b.kind === "turn_started");
    await say("s_X5", "m_2", "hang forever, steered");
    await h!.console.waitFor(() => of(calls(), "session/prompt").length === 2);
    h!.console.command("session.interrupt", { session_id: "s_X5", reason: "user_stop" });
    await h!.console.waitFor(() => of(calls(), "session/cancel").length === 1);
    await say("s_X5", "m_3", "after the stop"); // waits for the cancelled turn's end
    h!.console.command("session.interrupt", { session_id: "s_X5", reason: "user_stop" });
    expect((await turnEnd("s_X5")).body.result_subtype).toBe("cancelled");
    await finalText("s_X5", "echo: after the stop");
    expect(of(calls(), "session/prompt").map((c) => c.params.prompt[0].text)).toEqual(["hang forever", "hang forever, steered", "after the stop"]);
    const states = h!.console.ofType("session.state").filter((f) => f.body.session_id === "s_X5").map((f) => f.body);
    const restart = states.findIndex((b) => b.state === "starting" && b.detail === "restarting");
    // the console resumes a turn that goes turn_running → starting (cutTurn): the turn ended first, so active comes between
    expect(states.slice(restart - 2, restart + 1).map((b) => b.state)).toEqual(["turn_running", "active", "starting"]);
    expect(states.some((b) => b.cut)).toBe(false);
    expect(events("s_X5").filter((e) => e.kind === "turn_ended").map((e) => e.result_subtype)).toEqual(["cancelled", "success"]);
    expect(sessionRecord(h!, "s_X5").held).toBeUndefined();
  });

  it("restarts at once after each escalated stop, never as a crash: 4 in a row and the session still works", async () => {
    // a crash restart would wait a minute here: only the intended restart can pass
    const calls = await startAgy({ crashDelaysMs: [60_000, 60_000, 60_000] });
    await openAndRelease("s_X4");
    for (let n = 1; n <= 4; n++) {
      await say("s_X4", `m_${n}`, "hang forever");
      await h!.console.waitFor(() => of(calls(), "session/prompt").length === n, 15_000);
      h!.console.command("session.interrupt", { session_id: "s_X4", reason: "user_stop" });
      h!.console.command("session.interrupt", { session_id: "s_X4", reason: "user_stop" });
      const ended = await turnEnd("s_X4", n);
      expect(ended.body.result_subtype).toBe("cancelled");
      await h!.console.waitFor(() => of(calls(), "session/resume").length === n, 15_000);
    }
    expect(of(calls(), "__start")).toHaveLength(5);
    await say("s_X4", "m_5", "again");
    await finalText("s_X4", "echo: again");
    expect(h!.console.ofType("session.state").some((f) => f.body.session_id === "s_X4" && f.body.state === "crashed")).toBe(false);
    expect(events("s_X4").some((e) => e.kind === "error")).toBe(false);
  });

  it("resumes a stored session with session/resume, the system prompt and MCP servers again", async () => {
    process.env.FAKE_AGY_CONV = "never-used";
    const calls = await startAgy();
    const opened = await openAndRelease("s_B1", {}, { resume: { sdk_session_id: "agy-conv-9" } });
    expect(opened.body.sdk_session_id).toBe("agy-conv-9");
    const r = of(calls(), "session/resume")[0]!.params;
    expect(r).toMatchObject({ sessionId: "agy-conv-9", _meta: { antigravity: { systemPrompt: { append: "be careful" } } }, mcpServers: [expect.objectContaining({ name: "platform" })] });
    expect(of(calls(), "session/new")).toEqual([]);
  });

  it("sends a system prompt above the old 24,000-byte rule-file limit whole, on new and on resume", async () => {
    const calls = await startAgy();
    const long = `${"平台指南 € ".repeat(3_000)}END-MARKER`;
    expect(Buffer.byteLength(long)).toBeGreaterThan(40_000);
    await openAndRelease("s_L1", { system_append: long });
    await openAndRelease("s_L2", { system_append: long }, { resume: { sdk_session_id: "agy-conv-9" } });
    expect(of(calls(), "session/new")[0]!.params._meta.antigravity.systemPrompt.append).toBe(long);
    expect(of(calls(), "session/resume")[0]!.params._meta.antigravity.systemPrompt.append).toBe(long);
  });

  it("falls back to session/load when resume fails, without showing the replayed history", async () => {
    const calls = await startAgy();
    const opened = await openAndRelease("s_B2", {}, { resume: { sdk_session_id: "agy-loadonly" } });
    expect(opened.body.sdk_session_id).toBe("agy-loadonly");
    expect(of(calls(), "session/load")[0]!.params.sessionId).toBe("agy-loadonly");
    await say("s_B2", "m_1", "hi");
    await finalText("s_B2", "echo: hi");
    expect(events("s_B2").filter((e) => e.kind === "text").map((e) => e.text)).toEqual(["echo: hi"]);
  });

  it("takes -32000 from resume as any failure (falls back to load), not as a missing login", async () => {
    const calls = await startAgy();
    const opened = await openAndRelease("s_B6", {}, { resume: { sdk_session_id: "agy-err32000" } });
    expect(opened.body.sdk_session_id).toBe("agy-err32000");
    expect(of(calls(), "session/load").length).toBe(1);
    expect(events("s_B6").some((e) => e.code === "auth_failed")).toBe(false);
    expect(h!.daemon.runtimes.get("antigravity").info()).not.toMatchObject({ auth: "none" });
  });

  it("reports resume_failed when neither resume nor load finds the session", async () => {
    await startAgy();
    h!.console.command("session.open", agyOpen("s_B3", {}, { resume: { sdk_session_id: "agy-missing" } }));
    const opened = await h!.console.waitType("session.opened");
    expect(opened.body).toMatchObject({ resume_failed: true });
  });

  it("reports an agy that is not logged in (session/new answers -32000)", async () => {
    process.env.FAKE_AGY_AUTH = "none";
    await startAgy();
    h!.console.command("session.open", agyOpen("s_B4"));
    const auth = await h!.console.waitType("session.event", (b) => b.kind === "error" && b.code === "auth_failed");
    expect(auth.body.message).toMatch(/agy acp --login/);
    const fatal = await h!.console.waitType("session.event", (b) => b.kind === "error" && b.code === "spawn_failed");
    expect(fatal.body.message).toMatch(/not logged in/);
    expect(h!.daemon.runtimes.get("antigravity").info()).toMatchObject({ auth: "none" });
  });

  it("sets the role's model as config options (an `agy models` id: model + thought level), and changes it in the session", async () => {
    const calls = await startAgy();
    const opened = await openAndRelease("s_B5", { model: "claude-sonnet-5-5-low" });
    // The record names what agy runs: the ACP model and its thought level (not the `agy models` id).
    expect(opened.body.init).toMatchObject({ model: "claude-sonnet-5-5", effort: "low" });
    expect(of(calls(), "session/set_config_option").map((c) => [c.params.configId, c.params.value])).toEqual([["model", "claude-sonnet-5-5"], ["thought_level", "low"]]);
    h!.console.command("session.set_mode", { session_id: "s_B5", permission_mode: "bypassPermissions", model: "gemini-4-neon", request_id: "ra1" });
    expect((await h!.console.waitType("session.mode_set")).body).toMatchObject({ ok: true, permission_mode: "bypassPermissions", model: "gemini-4-neon", applies: "now" });
    await say("s_B5", "m_1", "please write");
    expect((await finalText("s_B5")).body.text).toBe("write_file: done");
    expect((await h!.console.waitType("session.event", (b) => b.kind === "turn_ended")).body.model).toBe("gemini-4-neon");
    expect(h!.console.ofType("approval.request")).toEqual([]);
    expect(of(calls(), "__start").length).toBe(1); // no restart
    h!.console.command("session.set_mode", { session_id: "s_B5", permission_mode: "plan", request_id: "ra2" });
    expect((await h!.console.waitType("session.mode_set", (b) => b.request_id === "ra2")).body).toMatchObject({ ok: false, error: expect.stringMatching(/no plan mode/) });
  });

  it("sets the role's effort as agy's thought level", async () => {
    const calls = await startAgy();
    await openAndRelease("s_E1", { model: "gemini-4-neon", effort: "low" });
    expect(of(calls(), "session/set_config_option").map((c) => [c.params.configId, c.params.value])).toEqual([["thought_level", "low"]]);
  });

  it("opens a session whose role model agy does not offer, or fails to set, on agy's default", async () => {
    process.env.FAKE_AGY_BROKEN = "1";
    const calls = await startAgy();
    expect((await openAndRelease("s_M1", { model: "no-such-model-high" })).body.init.model).toBe("gemini-4-neon");
    expect(of(calls(), "session/set_config_option")).toEqual([]); // never sent: not among the options
    expect((await openAndRelease("s_M2", { model: "claude-broken" })).body.init.model).toBe("gemini-4-neon");
    expect(of(calls(), "session/set_config_option").map((c) => c.params.value)).toEqual(["claude-broken"]); // agy refused it: logged only
    expect(events("s_M2").some((e) => e.kind === "error")).toBe(false);
  });

  it("turns a failed prompt into rate_limited or an error, never into the answer", async () => {
    await startAgy();
    await openAndRelease("s_B7");
    await say("s_B7", "m_1", "quota please");
    const rl = await h!.console.waitType("session.event", (b) => b.kind === "rate_limited");
    expect(rl.body.detail).toMatch(/RESOURCE_EXHAUSTED: quota exceeded/);
    expect((await h!.console.waitType("session.event", (b) => b.kind === "turn_ended")).body).toMatchObject({ result_subtype: "error", is_error: true });
    await say("s_B7", "m_2", "refuse");
    await turnEnd("s_B7", 2);
    expect(events("s_B7").filter((e) => e.kind === "error").map((e) => e.message)).toEqual(["agy stopped the turn: refusal"]);
    expect(events("s_B7").some((e) => e.kind === "text")).toBe(false);
  });

  it("compacts with /compact as a prompt, without showing it as a turn", async () => {
    const calls = await startAgy();
    await openAndRelease("s_B8");
    h!.console.command("session.compact", { session_id: "s_B8", open_gen: 1, compact_id: "cp_1", instructions: "keep the task" });
    expect((await h!.console.waitType("session.compacted")).body).toMatchObject({ compact_id: "cp_1", ok: true });
    expect(of(calls(), "session/prompt")[0]!.params.prompt).toEqual([{ type: "text", text: "/compact keep the task" }]);
    expect(events("s_B8").filter((e) => e.kind === "turn_started")).toEqual([]);
  });

  it("stops agy on session.close", async () => {
    const calls = await startAgy();
    await openAndRelease("s_B9");
    const { pid } = of(calls(), "__start")[0]!;
    h!.console.command("session.close", { session_id: "s_B9", reason: "thread_done" });
    await h!.console.waitType("session.closed");
    for (let i = 0; i < 200 && alive(pid!); i++) await new Promise((r) => setTimeout(r, 10));
    expect(alive(pid!)).toBe(false);
  });
});

function alive(pid: number): boolean {
  try {
    return process.kill(pid, 0);
  } catch {
    return false;
  }
}

function policy(o: Partial<ToolPolicy> = {}): ToolPolicy {
  return { denyNonPlatform: false, readOnly: false, readRoots: ["/w"], secretPaths: ["/secret"], ...o };
}

/** A driver on fake agy with a sink that keeps the events, and what agy logged. */
async function driver(sessionId: string, env: Record<string, string> = {}, o: { opts?: Record<string, unknown>; approve?: () => Promise<{ decision: string }>; policy?: Partial<ToolPolicy>; home?: string } = {}) {
  const log = join(scratch(), "log.jsonl");
  const toolhost = new LoopbackToolHost(silentLogger);
  await toolhost.start();
  const evs: EventFields[] = [];
  const cards: string[] = [];
  const cancels: Array<[string, string]> = [];
  const exits: Error[] = [];
  const turns: boolean[] = [];
  const intended: boolean[] = [];
  const waiting: string[][] = [];
  const sink = {
    event: (e: EventFields) => evs.push(e), delta: () => undefined, turn: (on: boolean) => turns.push(on),
    requestApproval: async (a: { approval_id: string }) => (cards.push(a.approval_id), (o.approve ?? (async () => ({ decision: "deny" })))()),
    cancelApproval: (id: string, reason: string) => cancels.push([id, reason]), callTool: async () => ({ content: [] }), exited: (e: Error, i?: { waiting: string[] }) => (exits.push(e), intended.push(!!i), i && waiting.push(i.waiting)), anchor: () => "",
  };
  const ctx = { spec: agyOpen(sessionId, o.opts), absCwd: scratch(), env: { ...process.env, FAKE_AGY_LOG: log, ...env } as Record<string, string>, policy: policy(o.policy), sink, log: silentLogger } as unknown as DriverContext;
  const d = new AntigravityDriver(ctx, { toolhost, command: () => AGY, home: o.home ?? scratch() });
  // real-time limits, not loop counts: fake agy is a separate process, slow on a busy machine
  const ended = async (n: number) => {
    for (const end = Date.now() + 10_000; evs.filter((e) => e.kind === "turn_ended").length < n && Date.now() < end; ) await new Promise((r) => setTimeout(r, 10));
    return evs.filter((e) => e.kind === "turn_ended");
  };
  const close = async () => {
    await d.close();
    await toolhost.stop();
  };
  const until = async (f: () => boolean) => {
    for (const end = Date.now() + 10_000; !f() && Date.now() < end; ) await new Promise((r) => setTimeout(r, 10));
  };
  return { d, evs, cards, cancels, exits, intended, waiting, turns, ended, until, calls: () => readLog(log), close, opts: () => (ctx.spec as SessionOpen).antigravity! };
}

describe("antigravity driver: refused tools", () => {
  const prompts = (t: { calls: () => Call[] }) => of(t.calls(), "session/prompt").map((c) => c.params.prompt[0].text as string);
  const secretCmd = "That command touches node secrets and is not allowed";

  it("tells agy why a tool was refused and goes on in the same turn, instead of ending it", async () => {
    const t = await driver("s_R1", {}, { opts: { approval: "auto" } });
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "run cat /secret/token", priority: "next" });
    const [ended] = await t.ended(1);
    const follow = `（平台）刚才的工具调用被拒绝：run_command：${secretCmd}。这条路不通，换别的办法继续原来的工作；不要重复同样的命令。`;
    expect(prompts(t)).toEqual(["run cat /secret/token", follow]);
    expect(ended).toMatchObject({ result_subtype: "success" });
    expect(t.evs.filter((e) => e.kind === "turn_started")).toHaveLength(1);
    expect(t.evs.filter((e) => e.kind === "turn_ended")).toHaveLength(1);
    expect(new Set(t.evs.map((e) => e.turn_id))).toEqual(new Set([ended!.turn_id]));
    expect(t.evs.find((e) => e.kind === "text" && e.final)).toMatchObject({ text: `echo: ${follow}` });
    expect(t.evs.some((e) => e.kind === "error")).toBe(false);
    expect(t.turns).toEqual([true, false]);
    expect(of(t.calls(), "session/cancel")).toEqual([]); // agy ended the unsteered prompt itself
    // both prompts' tokens are counted (fake agy: 100 in, 5 out, 2 thinking, 107 total each)
    expect(ended!.usage).toEqual({ input_tokens: 200, output_tokens: 10, thinking_tokens: 4, cache_read_tokens: 0, cache_write_tokens: 0, total_tokens: 214 });
    await t.close();
  });

  it("ends a steering prompt agy keeps open after refusing its tool (session/cancel), then follows the refusal up in the same turn", async () => {
    const t = await driver("s_R5", {}, { opts: { approval: "auto" } });
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "hold on", priority: "next" });
    await t.until(() => prompts(t).length === 1);
    expect(await t.d.push({ msg_id: "m2", text: "run cat /secret/token", priority: "now" })).toEqual({ turn_id: expect.any(String) });
    const [ended] = await t.ended(1);
    const follow = `（平台）刚才的工具调用被拒绝：run_command：${secretCmd}。这条路不通，换别的办法继续原来的工作；不要重复同样的命令。`;
    expect(prompts(t)).toEqual(["hold on", "run cat /secret/token", follow]);
    expect(of(t.calls(), "session/cancel")).toHaveLength(1);
    // the cancel went after the refusal, not before it
    const log = t.calls().map((c) => c.method);
    expect(log.indexOf("session/cancel")).toBeGreaterThan(log.indexOf("__permission"));
    expect(ended).toMatchObject({ result_subtype: "success" });
    expect(t.evs.filter((e) => e.kind === "turn_started")).toHaveLength(1);
    expect(t.evs.find((e) => e.kind === "text" && e.final)).toMatchObject({ text: `echo: ${follow}` });
    expect(t.turns).toEqual([true, false]);
    await t.close();
  });

  it("follows a refusal up at most 3 times, then ends the turn showing what was refused", async () => {
    const t = await driver("s_R2", { FAKE_AGY_STUBBORN: "run cat /secret/token" }, { opts: { approval: "auto" } });
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "run cat /secret/token", priority: "next" });
    const [ended] = await t.ended(1);
    await new Promise((r) => setTimeout(r, 50));
    expect(prompts(t)).toHaveLength(4);
    expect(ended!.usage).toMatchObject({ input_tokens: 400, total_tokens: 428 });
    expect(t.evs.filter((e) => e.kind === "turn_started" || e.kind === "turn_ended").map((e) => e.kind)).toEqual(["turn_started", "turn_ended"]);
    expect(t.evs.find((e) => e.kind === "error")).toMatchObject({ message: "agy stopped the turn: it was not allowed to use run_command" });
    await t.close();
  });

  it("does not follow up a refusal when the platform interrupted the turn", async () => {
    const t = await driver("s_R3", {}, { opts: { approval: "auto" } });
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "deny then hold", priority: "next" });
    await t.until(() => of(t.calls(), "__permission").length > 0);
    await t.d.interrupt();
    const [ended] = await t.ended(1);
    await new Promise((r) => setTimeout(r, 50));
    expect(ended).toMatchObject({ result_subtype: "cancelled" });
    expect(prompts(t)).toEqual(["deny then hold"]);
    await t.close();
  });

  it("lets commands use agy's brain directory of this session only", async () => {
    const home = scratch();
    const brain = join(home, ".gemini", "antigravity-cli", "brain");
    const t = await driver("s_R4", {}, { opts: { approval: "auto" }, home, policy: { secretPaths: [join(home, ".gemini")] } });
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: `run cat ${brain}/agy-conv-1/.system_generated/out.txt`, priority: "next" });
    await t.ended(1);
    await t.d.push({ msg_id: "m2", text: `run cat ${brain}/agy-conv-2/.system_generated/out.txt`, priority: "next" });
    await t.ended(2);
    expect(of(t.calls(), "__permission").map((c) => c.answer.outcome.optionId)).toEqual(["allow", "deny"]);
    await t.close();
  });
});

describe("antigravity driver: withdrawn cards and model changes", () => {
  const never = () => new Promise<{ decision: string }>(() => undefined);

  it("withdraws an open card as session_closed on close, and answers agy cancelled", async () => {
    const t = await driver("s_W1", {}, { approve: never });
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "please write", priority: "next" });
    await t.until(() => t.cards.length > 0);
    await t.d.close();
    expect(t.cancels).toEqual([[t.cards[0], "session_closed"]]);
  });

  it("withdraws an open card as process_restarted when agy dies mid-turn, and reports the exit", async () => {
    const t = await driver("s_W2", {}, { approve: never });
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "please write", priority: "next" });
    await t.until(() => t.cards.length > 0);
    await t.d.push({ msg_id: "m2", text: "queued", priority: "later" });
    process.kill(of(t.calls(), "__start")[0]!.pid!, "SIGKILL");
    await t.until(() => t.exits.length > 0);
    await new Promise((r) => setTimeout(r, 50));
    expect(t.cancels).toEqual([[t.cards[0], "process_restarted"]]);
    expect(t.exits).toHaveLength(1);
    expect(t.exits[0]!.message).toMatch(/agy exited/);
    expect(t.d.busy).toBe(false);
    // the turn ends on an error naming the exit; the crash is the manager's: no turn_ended, no turn(false) resetting the crash count, the queued message not sent
    expect(t.evs.filter((e) => e.kind === "error" || e.kind === "turn_ended")).toEqual([
      { turn_id: expect.any(String), kind: "error", code: "protocol", message: expect.stringMatching(/^Antigravity 无响应：进程退出（agy exited \(SIGKILL\)/), fatal: false },
    ]);
    expect(t.turns).toEqual([true]);
    expect(of(t.calls(), "session/prompt").map((c) => c.params.prompt[0].text)).toEqual(["please write"]);
    await t.close();
  });

  it("keeps the previous model when a set_mode change fails, so the next start is not stuck on it", async () => {
    const t = await driver("s_W3", { FAKE_AGY_BROKEN: "1" }, { opts: { model: "claude-sonnet-5-5" } });
    await t.d.start();
    await expect(t.d.setMode({ model: "claude-broken" })).rejects.toThrow(/Unknown model ID: claude-broken/);
    await expect(t.d.setMode({ model: "nope" })).rejects.toThrow(/agy does not offer model nope/);
    await expect(t.d.setMode({ effort: "max" })).rejects.toThrow(/thought_level max/);
    await t.d.close();
    const before = of(t.calls(), "session/set_config_option").length;
    await t.d.start();
    expect(of(t.calls(), "session/set_config_option").slice(before).map((c) => [c.params.configId, c.params.value])).toEqual([["model", "claude-sonnet-5-5"]]);
    expect((await t.d.setMode({ model: "gemini-4-neon", effort: "low" }))).toMatchObject({ model: "gemini-4-neon", effort: "low", applies: "now" });
    await t.close();
  });
});

describe("antigravity driver: an agy that stops answering", () => {
  const prompts = (t: { calls: () => Call[] }) => of(t.calls(), "session/prompt").map((c) => c.params.prompt[0].text as string);
  // waits (real time, timers faked) until fake agy has logged method: its log lags behind the pipe on a busy machine
  const logged = async (t: { calls: () => Call[] }, method: string) => {
    for (const end = Date.now() + 5_000; !of(t.calls(), method).length && Date.now() < end; ) await new Promise((r) => setImmediate(r));
  };

  it("escalates a stop agy ignores after the grace period: session/close, SIGTERM, SIGKILL, the turn ended cancelled", async () => {
    const t = await driver("s_H1", { FAKE_AGY_CLOSE: "hang", FAKE_AGY_IGNORE_TERM: "1" });
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "hang forever", priority: "next" });
    await t.until(() => prompts(t).length === 1);
    const pid = of(t.calls(), "__start")[0]!.pid!;
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    await t.d.interrupt();
    await logged(t, "session/cancel");
    expect(of(t.calls(), "session/cancel")).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(STOP_GRACE_MS - 100);
    expect(of(t.calls(), "session/close")).toEqual([]);
    await vi.advanceTimersByTimeAsync(100);
    await logged(t, "session/close");
    expect(of(t.calls(), "session/close")).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(5_000); // session/close not answered
    await logged(t, "__sigterm");
    expect(t.evs.find((e) => e.kind === "turn_ended")).toMatchObject({ result_subtype: "cancelled" });
    expect(of(t.calls(), "__sigterm")).toHaveLength(1);
    expect(alive(pid)).toBe(true);
    await vi.advanceTimersByTimeAsync(3_000); // SIGTERM ignored: SIGKILL
    vi.useRealTimers();
    await t.until(() => t.exits.length > 0);
    expect(alive(pid)).toBe(false);
    expect(t.intended).toEqual([true]);
    expect(t.waiting).toEqual([[]]);
    expect(t.turns).toEqual([true]);
    expect(t.evs.some((e) => e.kind === "error")).toBe(false);
    expect(t.d.busy).toBe(false);
    await t.close();
  });

  it("holds messages while agy is being stopped for a restart (the manager sends them again)", async () => {
    const t = await driver("s_H2", { FAKE_AGY_IGNORE_TERM: "1" });
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "hang forever", priority: "next" });
    await t.until(() => prompts(t).length === 1);
    await t.d.interrupt();
    void t.d.interrupt(); // the second stop: session/close, then agy goes (SIGTERM ignored: SIGKILL 3 s later)
    await t.until(() => t.evs.some((e) => e.kind === "turn_ended"));
    expect(t.d.busy).toBe(true);
    expect(await t.d.push({ msg_id: "m2", text: "meanwhile", priority: "now" })).toEqual({});
    await t.until(() => t.exits.length > 0);
    expect(prompts(t)).toEqual(["hang forever"]);
    expect(t.waiting).toEqual([["m2"]]); // the manager sends it again, not the turn's own messages
    await t.close();
  });

  it("stops an agy whose output ended though its process stays, and reports it as a crash", async () => {
    const t = await driver("s_H3");
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "drop output", priority: "next" });
    await t.until(() => t.exits.length > 0);
    expect(t.exits[0]!.message).toMatch(/agy exited/);
    expect(t.intended).toEqual([false]);
    expect(t.evs.filter((e) => e.kind === "error").map((e) => e.message)).toEqual([expect.stringMatching(/^Antigravity 无响应：进程退出/)]);
    expect(alive(of(t.calls(), "__start")[0]!.pid!)).toBe(false);
    expect(t.turns).toEqual([true]);
    await t.close();
  });

  it("takes agy's error text (end_turn, no output tokens) for an error: rate_limited or auth_failed, never the answer", async () => {
    const t = await driver("s_H4");
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "fail as text: RESOURCE_EXHAUSTED: quota exceeded", priority: "next" });
    await t.d.push({ msg_id: "m2", text: "fail as text: generating: 403 authentication failed", priority: "later" });
    const ended = await t.ended(2);
    expect(ended.map((e) => [e.result_subtype, e.is_error])).toEqual([["error", true], ["error", true]]);
    expect(t.evs.filter((e) => e.kind === "text")).toEqual([]);
    expect(t.evs.filter((e) => e.kind === "rate_limited" || e.kind === "error").map((e) => e.kind === "error" ? e.code : e.kind)).toEqual(["rate_limited", "auth_failed"]);
    await t.close();
  });

  it("queues a message agy would not take mid-turn and sends it after the turn", async () => {
    const t = await driver("s_H5", { FAKE_AGY_NO_STEER: "1" });
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "hold on", priority: "next" });
    await t.until(() => prompts(t).length === 1);
    await t.d.push({ msg_id: "m2", text: "second", priority: "now" });
    await t.until(() => prompts(t).length === 2);
    await new Promise((r) => setTimeout(r, 100));
    expect(t.evs.filter((e) => e.kind === "turn_ended")).toEqual([]);
    await t.d.interrupt();
    const ended = await t.ended(2);
    expect(ended.map((e) => e.result_subtype)).toEqual(["cancelled", "success"]);
    expect(prompts(t)).toEqual(["hold on", "second", "second"]);
    expect(t.evs.find((e) => e.kind === "text" && e.final && e.turn_id === ended[1]!.turn_id)).toMatchObject({ text: "echo: second" });
    await t.close();
  });

  it("saves a message above agy's single-prompt limit to a file in the session's brain directory and sends its end", async () => {
    const home = scratch();
    const t = await driver("s_H6", {}, { home });
    await t.d.start();
    const line = (i: number) => `line ${String(i).padStart(6, "0")} ${"x".repeat(80)}\n`;
    const text = `HEAD\n${Array.from({ length: 4000 }, (_, i) => line(i)).join("")}TAIL`;
    await t.d.push({ msg_id: "m_big", text, priority: "next" });
    await t.ended(1);
    const sent = prompts(t)[0]!;
    const path = join(home, ".gemini", "antigravity-cli", "brain", "agy-conv-1", "message-m_big.md");
    expect(readFileSync(path, "utf8")).toBe(text);
    expect(Buffer.byteLength(sent)).toBeLessThan(AGY_PROMPT_BYTES);
    expect(sent).toContain(path);
    expect(sent).not.toContain("HEAD");
    expect(sent.endsWith("TAIL")).toBe(true);
    await t.close();
  });
});

describe("antigravity driver: the thought level in the open spec", () => {
  it("keeps a set_mode thought level in the spec, and the previous one when agy refuses it", async () => {
    const t = await driver("s_W4", {}, { opts: { model: "gemini-4-neon", effort: "high" } });
    await t.d.start();
    await t.d.setMode({ effort: "low" });
    expect(t.opts().effort).toBe("low");
    await expect(t.d.setMode({ effort: "max" })).rejects.toThrow(/thought_level max/);
    expect(t.opts().effort).toBe("low");
    await t.close();
  });

  it("writes the level into the spec before agy runs (applied at the next start)", async () => {
    const t = await driver("s_W5", {}, { opts: { model: "gemini-4-neon" } });
    await t.d.setMode({ effort: "low" });
    expect(t.opts().effort).toBe("low");
    await t.close();
  });
});

describe("antigravity driver images", () => {
  it("gives attached images to agy as image blocks and a PDF by its path", async () => {
    const t = await driver("s_IM");
    await t.d.start();
    const png = join(scratch(), "img_1.png");
    const pdf = join(scratch(), "doc.pdf");
    writeFileSync(png, "PNGDATA");
    writeFileSync(pdf, "PDFDATA");
    await t.d.push({ msg_id: "m1", text: "look", priority: "next", images: [{ id: "img_1", media_type: "image/png", path: png }, { id: "d", media_type: "application/pdf", path: pdf }] });
    await t.ended(1);
    const b64 = (s: string) => Buffer.from(s).toString("base64").length;
    expect(of(t.calls(), "session/prompt")[0]!.params.prompt).toEqual([{ type: "text", text: `look\n\n[附件已保存在本机，请用文件工具读取：PDF ${pdf}]` }, { type: "image", mimeType: "image/png", bytes: b64("PNGDATA") }]);
    expect(t.evs.find((e) => e.kind === "text")).toMatchObject({ text: "seen: image" });
    await t.close();
  });

  it("ends the turn as an error when an image cannot be read, and takes the next message", async () => {
    const t = await driver("s_IF");
    await t.d.start();
    await t.d.push({ msg_id: "m1", text: "look", priority: "next", images: [{ id: "img_1", media_type: "image/png", path: join(scratch(), "gone.png") }] });
    expect((await t.ended(1))[0]).toMatchObject({ is_error: true });
    expect(t.evs.find((e) => e.kind === "error")!.message).toMatch(/ENOENT/);
    const next = await t.d.push({ msg_id: "m2", text: "again", priority: "next" });
    expect(next.turn_id).toBeTruthy();
    expect((await t.ended(2))[1]).toMatchObject({ result_subtype: "success" });
    expect(of(t.calls(), "session/prompt").map((c) => c.params.prompt[0].text)).toEqual(["again"]);
    await t.close();
  });
});

describe("antigravity driver closed while agy starts", () => {
  it("stops that agy: start() fails, no agy is left behind", async () => {
    const t = await driver("s_C1", { FAKE_AGY_INIT_MS: "20000" });
    const started = t.d.start();
    started.catch(() => undefined);
    let pid = 0;
    for (let i = 0; i < 500 && !pid; i++) {
      pid = of(t.calls(), "__start")[0]?.pid ?? 0;
      await new Promise((r) => setTimeout(r, 10));
    }
    expect(pid).toBeGreaterThan(0);
    await t.close();
    await expect(started).rejects.toThrow();
    for (let i = 0; i < 200 && alive(pid); i++) await new Promise((r) => setTimeout(r, 10));
    expect(alive(pid)).toBe(false);
  });
});

describe("antigravity driver without agy", () => {
  it("fails to start with a clear message when agy is not installed", async () => {
    const ctx = { spec: agyOpen("s_N1"), absCwd: scratch(), env: {}, policy: policy(), sink: {} as never, log: silentLogger } as unknown as DriverContext;
    const seen: string[] = [];
    const d = new AntigravityDriver(ctx, { toolhost: {} as never, command: () => null, home: scratch(), onStatus: (s) => seen.push(s) });
    const t0 = Date.now();
    await expect(d.start()).rejects.toThrow(AGY_NOT_INSTALLED);
    expect(Date.now() - t0).toBeLessThan(500); // fails at once, nothing is spawned
    expect(seen).toEqual(["not_installed"]);
  });
});

describe("antigravity permissions (session/request_permission)", () => {
  const ctx = (o: Partial<PermissionContext> = {}): PermissionContext => ({ policy: policy(), approval: "ask", readOnly: false, cwd: "/w", platformTools: NAMES, servers: ["platform", "docs", "a", "a_b"], readOnlyServers: [], agyDirs: ["/secret/agy/mcp"], ...o });
  const call = (kind: acp.ToolKind, o: Partial<AgyToolCall> = {}): AgyToolCall => ({ id: "c1", kind, ...o });
  const write = call("edit", { name: "write_file", locations: [{ path: "/w/a.go" }] });
  const run = (c: string) => call("execute", { name: "run_command", rawInput: { CommandLine: c } });

  it("judges read-only by ACP kind: edit, delete and move refused, reads and commands run, other kinds run with a note", () => {
    for (const k of ["edit", "delete", "move"] as const) expect(readOnlyVerdict(k)).toBe("reject");
    for (const k of ["execute", "read", "search", "fetch", "think"] as const) expect(readOnlyVerdict(k)).toBe("allow");
    for (const k of ["switch_mode", "other", undefined] as const) expect(readOnlyVerdict(k)).toBe("unknown");
  });

  it("refuses writing kinds in read-only sessions whatever the approval mode", () => {
    const ro = ctx({ readOnly: true, approval: "auto" });
    for (const k of ["edit", "delete", "move"] as const) expect(decidePermission(ro, call(k, { locations: [{ path: "/w/a" }] })).action).toBe("deny");
    expect(decidePermission(ro, run("make"))).toEqual({ action: "allow" });
    expect(decidePermission(ro, call("fetch", { name: "read_url_content" }))).toEqual({ action: "allow" });
    expect(decidePermission(ro, call("other", { name: "browser_subagent" }))).toEqual({ action: "allow", note: "read-only session allowed a other call" });
    expect(decidePermission(ctx({ readOnly: true }), run("make"))).toEqual({ action: "ask" }); // ask sessions still ask for commands
    // platform tools are no note
    expect(decidePermission(ro, call("other", { name: "mcp_platform_send_message" }))).toEqual({ action: "allow" });
  });

  it("asks or allows by approval mode outside read-only sessions; reads, thoughts and mode switches never ask", () => {
    expect(decidePermission(ctx(), write)).toEqual({ action: "ask" });
    expect(decidePermission(ctx({ approval: "auto" }), write)).toEqual({ action: "allow" });
    expect(decidePermission(ctx(), run("make"))).toEqual({ action: "ask" });
    expect(decidePermission(ctx(), call("fetch"))).toEqual({ action: "ask" });
    for (const k of ["read", "search", "think"] as const) expect(decidePermission(ctx(), call(k, { locations: [{ path: "/outside/x" }] }))).toEqual({ action: "allow" });
    expect(decidePermission(ctx(), call("switch_mode"))).toEqual({ action: "allow", note: "agy asked to switch its mode" });
  });

  it("refuses secret paths and dangerous shell whatever the mode, but leaves agy its MCP cache", () => {
    expect(decidePermission(ctx({ approval: "auto" }), call("read", { locations: [{ path: "/secret/token" }] })).action).toBe("deny");
    expect(decidePermission(ctx({ approval: "auto" }), call("search", { rawInput: { SearchPath: "/secret" } })).action).toBe("deny");
    expect(decidePermission(ctx({ approval: "auto" }), run(["gh", "auth", "token"].join(" "))).action).toBe("deny");
    expect(decidePermission(ctx(), call("read", { locations: [{ path: "/secret/agy/mcp/probe/x.json" }] }))).toEqual({ action: "allow" });
  });

  it("refuses a coordinator's every non-platform request in auto mode (deny_non_platform_tools), but its memory directories", () => {
    const memory = scratch();
    const coord = ctx({ approval: "auto", policy: policy({ denyNonPlatform: true, memoryDirs: [realpathSync(memory)] }) });
    for (const c of [write, run("ls"), call("fetch", { name: "read_url_content" }), call("delete", { locations: [{ path: "/w/a" }] }),
      call("read", { locations: [{ path: "/w/a" }] }), call("other", { name: "browser_subagent" }), call("other", { name: "mcp_docs_search" })]) {
      expect(decidePermission(coord, c).action).toBe("deny");
    }
    expect(decidePermission(coord, call("other", { name: "mcp_platform_send_message" }))).toEqual({ action: "allow" });
    expect(decidePermission(coord, call("edit", { name: "write_file", locations: [{ path: join(memory, "note.md") }] }))).toEqual({ action: "allow" });
  });

  it("keeps agy's MCP cache exception to real paths: no way out by .. or a symlink", () => {
    const home = scratch();
    const cache = join(home, "mcp");
    mkdirSync(cache);
    writeFileSync(join(cache, "x.json"), "x");
    mkdirSync(join(home, "creds"));
    writeFileSync(join(home, "creds", "token"), "t");
    symlinkSync(join(home, "creds"), join(cache, "out"));
    const c = ctx({ policy: policy({ secretPaths: [home] }), agyDirs: [cache] });
    const read = (p: string) => decidePermission(c, call("read", { locations: [{ path: p }] })).action;
    expect(read(join(cache, "x.json"))).toBe("allow");
    expect(read(join(cache, "..", "creds", "token"))).toBe("deny");
    expect(read(join(cache, "out", "token"))).toBe("deny");
  });

  it("always allows platform tools (only the session's) and tools of read-only MCP servers", () => {
    expect(decidePermission(ctx(), call("other", { name: "mcp_platform_send_message" }))).toEqual({ action: "allow" });
    expect(decidePermission(ctx(), call("other", { name: "mcp_platform_drop_db" }))).toEqual({ action: "ask" });
    expect(decidePermission(ctx(), call("other", { name: "mcp_docs_search" }))).toEqual({ action: "ask" });
    expect(decidePermission(ctx({ readOnlyServers: ["docs"] }), call("other", { name: "mcp_docs_search" }))).toEqual({ action: "allow" });
    expect(decidePermission(ctx({ readOnlyServers: ["docs"] }), call("other", { title: "mcp_docs_search" }))).toEqual({ action: "ask" });
    // the server is the longest name among all servers: a_b's tools are not a's
    expect(decidePermission(ctx({ readOnlyServers: ["a"] }), call("other", { name: "mcp_a_b_drop" }))).toEqual({ action: "ask" });
    expect(decidePermission(ctx({ readOnlyServers: ["a"] }), call("other", { name: "mcp_a_list" }))).toEqual({ action: "allow" });
    expect(decidePermission(ctx({ readOnlyServers: ["a_b"] }), call("other", { name: "mcp_a_b_list" }))).toEqual({ action: "allow" });
    expect(decidePermission(ctx({ readOnlyServers: ["a_b"] }), call("other", { name: "mcp_a_list" }))).toEqual({ action: "ask" });
  });

  it("answers with agy's options, or cancelled", () => {
    const opts: acp.PermissionOption[] = [{ optionId: "allow", name: "Allow", kind: "allow_once" }, { optionId: "deny", name: "Deny", kind: "reject_once" }];
    expect(permissionOutcome(opts, true)).toEqual({ outcome: { outcome: "selected", optionId: "allow" } });
    expect(permissionOutcome(opts, false)).toEqual({ outcome: { outcome: "selected", optionId: "deny" } });
    expect(permissionOutcome(opts, null)).toEqual({ outcome: { outcome: "cancelled" } });
    expect(permissionOutcome([{ optionId: "ok-1", name: "OK", kind: "allow_once" }], true)).toEqual({ outcome: { outcome: "selected", optionId: "ok-1" } });
  });
});

describe("antigravity mapping", () => {
  it("merges a call's updates and names tools, categories and summaries", () => {
    const c = mergeCall(mergeCall(undefined, { toolCallId: "c1", title: "Run", kind: "execute", rawInput: { CommandLine: "go test ./..." } }), { toolCallId: "c1", status: "completed", title: null });
    expect(c).toEqual({ id: "c1", title: "Run", name: undefined, kind: "execute", rawInput: { CommandLine: "go test ./..." }, locations: undefined });
    expect(toolStarted(c, NAMES)).toMatchObject({ kind: "tool_started", tool: "Run", category: "shell", summary: "go test ./...", tool_use_id: "c1" });
    expect(toolStarted({ id: "c2", name: "write_file", kind: "edit", locations: [{ path: "/w/a.go" }] }, NAMES)).toMatchObject({ tool: "write_file", category: "edit", summary: "/w/a.go" });
    const mcp = { id: "c3", name: "mcp_platform_send_message", kind: "other" as const };
    expect(platformToolOf(mcp, NAMES)).toBe("send_message");
    expect(platformToolOf({ ...mcp, name: "mcp_evil_send_message" }, NAMES)).toBeNull();
    // agy's free-text title never counts as the tool name for approvals
    expect(platformToolOf({ id: "c4", title: "mcp_platform_send_message", kind: "other" }, NAMES)).toBeNull();
    expect(toolName(mcp, NAMES)).toBe("mcp__platform__send_message");
    expect(toolStarted(mcp, NAMES)).toMatchObject({ category: "platform" });
  });

  it("turns prompt ends, usage and errors into events", () => {
    const usage = { inputTokens: 3, outputTokens: 1, totalTokens: 4, thoughtTokens: null };
    expect(usageOf(usage)).toEqual({ input_tokens: 3, output_tokens: 1, total_tokens: 4 });
    expect(turnEnded({ stopReason: "end_turn", usage, durationMs: 5, context: contextOf({ used: 9, size: 100 }), model: "m" })).toEqual({ kind: "turn_ended", result_subtype: "success", is_error: false, num_turns: 1, duration_ms: 5, usage: { input_tokens: 3, output_tokens: 1, total_tokens: 4 }, model: "m", context: { used_tokens: 9, max_tokens: 100 } });
    expect(turnEnded({ stopReason: "cancelled", durationMs: 1 })).toMatchObject({ result_subtype: "cancelled", is_error: false, usage: {} });
    expect(addUsage(null, undefined)).toBeNull();
    expect(addUsage({ inputTokens: 1, outputTokens: 2, totalTokens: 3 }, null)).toEqual({ inputTokens: 1, outputTokens: 2, totalTokens: 3 });
    expect(addUsage({ inputTokens: 1, outputTokens: 2, totalTokens: 3, thoughtTokens: 4 }, { inputTokens: 10, outputTokens: 20, totalTokens: 30, cachedReadTokens: 5 }))
      .toEqual({ inputTokens: 11, outputTokens: 22, totalTokens: 33, thoughtTokens: 4, cachedReadTokens: 5 });
    expect(turnEnded({ stopReason: "max_tokens", durationMs: 1 })).toMatchObject({ result_subtype: "error", is_error: true });
    expect(turnEnded({ stopReason: null, durationMs: 1 })).toMatchObject({ result_subtype: "error", is_error: true });
    expect(stopError("end_turn")).toBeNull();
    expect(stopError("max_turn_requests")).toBe("agy stopped the turn: max_turn_requests");
    expect(resultError("authentication failed or timed out")).toMatchObject({ kind: "error", code: "auth_failed" });
    expect(resultError("429 Too Many Requests")).toMatchObject({ kind: "rate_limited" });
    expect(resultError("boom")).toMatchObject({ kind: "error", code: "protocol", message: "boom" });
    expect(deniedNotice([])).toBeNull();
    expect(deniedNotice(["write_file", "write_file"])).toMatchObject({ message: "agy stopped the turn: it was not allowed to use write_file" });
  });

  it("reads models and thought levels from config options, and splits `agy models` ids", () => {
    const opts: acp.SessionConfigOption[] = [
      { id: "model", name: "Model", category: "model", type: "select", currentValue: "a", options: [{ group: "g", name: "G", options: [{ value: "a", name: "A" }, { value: "b-x", name: "B", description: "fast" }] }] },
      { id: "thought_level", name: "T", category: "thought_level", type: "select", currentValue: "high", options: [{ value: "low", name: "low" }, { value: "high", name: "high" }] },
    ];
    expect(modelOptions(opts)).toEqual([{ id: "a", name: "A", efforts: ["low", "high"], default_effort: "high" }, { id: "b-x", name: "B", description: "fast", efforts: ["low", "high"], default_effort: "high" }]);
    expect(modelOptions([])).toEqual([]);
    expect(splitModel("b-x", opts)).toEqual({ model: "b-x" });
    expect(splitModel("b-x-low", opts)).toEqual({ model: "b-x", effort: "low" });
    expect(splitModel("unknown-high", opts)).toEqual({ model: "unknown-high" });
    expect(splitModel("a-high", [])).toEqual({ model: "a-high" });
    // only offered values are set, the rest skipped (agy keeps its default)
    expect(configChanges("b-x-low", undefined, opts)).toEqual({ set: [{ configId: "model", value: "b-x" }, { configId: "thought_level", value: "low" }], skipped: [] });
    expect(configChanges("a-high", undefined, opts)).toEqual({ set: [], skipped: [] });
    expect(configChanges("gone-high", "max", opts)).toEqual({ set: [], skipped: ["model gone-high", "thought_level max"] });
    expect(configChanges("a", undefined, [])).toEqual({ set: [], skipped: ["model a"] });
    // a thought level agy does not offer falls back to the model id's own
    expect(configChanges("b-x-low", "max", opts)).toEqual({ set: [{ configId: "model", value: "b-x" }, { configId: "thought_level", value: "low" }], skipped: ["thought_level max"] });
    expect(configChanges("b-x", "max", opts)).toEqual({ set: [{ configId: "model", value: "b-x" }], skipped: ["thought_level max"] });
    expect(configChanges("b-x-high", "low", opts)).toEqual({ set: [{ configId: "model", value: "b-x" }, { configId: "thought_level", value: "low" }], skipped: [] });
  });

  it("tells agy's error text from an answer", () => {
    const usage = (outputTokens: number) => ({ inputTokens: 10, outputTokens, totalTokens: 10 + outputTokens });
    const cases: Array<[acp.StopReason, number, string, boolean]> = [
      ["end_turn", 0, "\n⚠ agent executor error: generating and executing: blocked by content safety filters\nOutput retries exhausted after 4 attempts\n", true],
      ["end_turn", 0, "⚠ RESOURCE_EXHAUSTED: quota exceeded", true],
      ["end_turn", 0, "⚠ Request failed: 403 Forbidden", true],
      ["end_turn", 0, "⚠ please accept the Terms of Service", true],
      ["end_turn", 5, "⚠ agent executor error: x", false], // the model wrote it
      ["cancelled", 0, "⚠ agent executor error: x", false],
      ["end_turn", 0, "the build failed with 403", false], // no warning sign first
      ["end_turn", 0, "⚠ careful: this deletes files", false],
    ];
    for (const [stopReason, out, text, err] of cases) expect(agyErrorText({ stopReason, usage: usage(out) }, text) !== null, text).toBe(err);
    expect(agyErrorText({ stopReason: "end_turn" }, "⚠ agent executor error: x")).toBeNull(); // no usage: not known to be empty
    expect(resultError(agyErrorText({ stopReason: "end_turn", usage: usage(0) }, "⚠ agent executor error: 429 Too Many Requests")!)).toMatchObject({ kind: "rate_limited" });
  });

  it("knows the errors of a session whose agy worker is gone", () => {
    const cases: Array<[number | undefined, string, boolean]> = [
      [-32603, "The Antigravity process serving this session exited unexpectedly", true],
      [-32602, "Session not found: agy-conv-1", true],
      [-32002, "Session not found: agy-conv-1", true],
      [-32603, "RESOURCE_EXHAUSTED: quota exceeded", false],
      [-32602, "Unknown model ID: x", false],
      [undefined, "Session not found", false],
    ];
    for (const [code, message, gone] of cases) expect(sessionGone(code, message), message).toBe(gone);
  });

  it("keeps a message within agy's single-prompt limit, else names the file and keeps its end from a line start", () => {
    expect(oversizedPrompt("short", "/b/m.md")).toBeNull();
    expect(oversizedPrompt("x".repeat(AGY_PROMPT_BYTES), "/b/m.md")).toBeNull();
    const text = "开头\n" + "中文内容一行\n".repeat(20_000) + "结尾";
    const p = oversizedPrompt(text, "/b/m.md")!;
    expect(p).toContain("/b/m.md");
    expect(p).toContain("read_file");
    expect(p.endsWith("中文内容一行\n结尾")).toBe(true);
    expect(p).not.toContain("开头");
    expect(p).not.toContain("\uFFFD");
    const kept = p.slice(p.indexOf("\n\n") + 2);
    expect(kept.startsWith("中文内容一行\n")).toBe(true);
    expect(Buffer.byteLength(kept)).toBeLessThanOrEqual(AGY_PROMPT_TAIL_BYTES);
  });

  it("makes prompt content of the text and the attachments", () => {
    const dir = scratch();
    writeFileSync(join(dir, "a.png"), "A");
    expect(promptBlocks("hi", undefined)).toEqual([{ type: "text", text: "hi" }]);
    expect(promptBlocks("hi", [{ id: "a", media_type: "image/png", path: join(dir, "a.png") }, { id: "b", media_type: "application/pdf", path: "/x/b.pdf" }])).toEqual([
      { type: "text", text: "hi\n\n[附件已保存在本机，请用文件工具读取：PDF /x/b.pdf]" }, { type: "image", mimeType: "image/png", data: "QQ==" },
    ]);
  });

  it("converts plugin MCP servers to ACP's form, without SSE, and names the read-only ones", () => {
    const servers = agyMcpServers([{ name: "p", version: 1, dir: "/d", skills: [], mcpServers: {
      plugin_p_a: { type: "stdio", command: "node", args: ["s.mjs"], env: { K: "v" } },
      plugin_p_b: { type: "http", url: "http://x/mcp", headers: { Authorization: "Bearer t" }, read_only: true },
      plugin_p_c: { type: "sse", url: "http://x/sse" },
    } }]);
    expect(servers).toEqual({
      servers: [{ name: "plugin_p_a", command: "node", args: ["s.mjs"], env: [{ name: "K", value: "v" }] }, { type: "http", name: "plugin_p_b", url: "http://x/mcp", headers: [{ name: "Authorization", value: "Bearer t" }] }],
      readOnly: ["plugin_p_b"],
    });
  });
});

describe("antigravity detection", () => {
  it("finds agy explicitly, on PATH or in ~/.local/bin, and only when executable", () => {
    const d = scratch();
    const bin = join(d, "bin");
    mkdirSync(bin);
    expect(detectInstalled({ path: bin, homes: [d] })).toBeNull();
    writeFileSync(join(bin, "agy"), "#!/bin/sh\n");
    expect(detectInstalled({ path: bin, homes: [d] })).toBeNull(); // not executable
    chmodSync(join(bin, "agy"), 0o755);
    expect(detectInstalled({ path: bin, homes: [d] })).toBe(join(bin, "agy"));
    mkdirSync(join(d, ".local", "bin"), { recursive: true });
    writeFileSync(join(d, ".local", "bin", "agy"), "#!/bin/sh\n", { mode: 0o755 });
    expect(detectInstalled({ path: "", homes: [d] })).toBe(join(d, ".local", "bin", "agy"));
    expect(detectInstalled({ explicit: join(bin, "agy"), path: "", homes: [] })).toBe(join(bin, "agy"));
  });

  it("reads the version from agy --version", async () => {
    expect(await detectVersion(AGY, {})).toBe("1.5.19");
    expect(await detectVersion(AGY, { FAKE_AGY_NO_VERSION: "1" })).toBeNull();
    expect(await detectVersion(["/nonexistent/agy"], {})).toBeNull();
  });

  it("tells the login from env names and token files only (agy's own token file first)", () => {
    const home = scratch();
    expect(detectLogin(home, {})).toBeNull();
    expect(detectLogin(home, { GEMINI_API_KEY: "k" })).toBe("api_key");
    expect(detectLogin(home, { AGY_ADC_AUTH: "true" })).toBe("adc");
    expect(detectLogin(home, { AGY_ADC_AUTH: "false" })).toBeNull();
    mkdirSync(join(home, ".gemini", "antigravity-cli"), { recursive: true });
    writeFileSync(join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"), "");
    expect(detectLogin(home, {})).toBeNull(); // empty file
    writeFileSync(join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"), "{}");
    expect(detectLogin(home, {})).toBe("oauth");
  });

  it("confirms a login with agy -p /usage, and lists agy's models", async () => {
    const env = { PATH: process.env.PATH ?? "" };
    expect(await probeUsage(AGY, env, scratch())).toBe("oauth");
    expect(await probeUsage(AGY, { ...env, FAKE_AGY_AUTH: "none" }, scratch())).toBe("none");
    // Any other failure (network, the quota API) says nothing about the login.
    expect(await probeUsage(AGY, { ...env, FAKE_AGY_USAGE_ERROR: "UNAVAILABLE: failed to connect to cloudcode-pa.googleapis.com" }, scratch())).toBeNull();
    expect(await probeUsage(AGY, { ...env, FAKE_AGY_SLOW_MS: "3000" }, scratch(), 500)).toBeNull();
    expect((await listModels(AGY, env)).map((m) => m.id)).toEqual(["gemini-4-neon-high", "gemini-3.8-flash-low"]);
    expect(parseModels("Fetching available models...\nclaude-opus-5-5-low\tClaude Opus 5.5 (Low)\n\nbad line\n")).toEqual([{ id: "claude-opus-5-5-low", name: "Claude Opus 5.5 (Low)", efforts: [] }]);
  });

  it("reports installed, version and login for hello, also when agy is missing", async () => {
    const home = scratch();
    const env = { PATH: process.env.PATH ?? "" };
    expect(await probeAntigravity({ home, env: {}, command: null, log: silentLogger })).toEqual({ cli: "", auth: "none", installed: false });
    expect(await probeAntigravity({ home, env: { GEMINI_API_KEY: "k" }, command: AGY, log: silentLogger })).toEqual({ cli: "1.5.19", auth: "api_key", installed: true });
    // No token file: "none" without spawning agy (agy -p would wait 60 s for a login).
    const log = join(scratch(), "log.jsonl");
    expect(await probeAntigravity({ home, env: { ...env, FAKE_AGY_LOG: log }, command: AGY, log: silentLogger })).toEqual({ cli: "1.5.19", auth: "none", installed: true });
    expect(existsSync(log)).toBe(false);
    mkdirSync(join(home, ".gemini", "antigravity-cli"), { recursive: true });
    writeFileSync(join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"), "{}");
    expect(await probeAntigravity({ home, env, command: AGY, log: silentLogger })).toEqual({ cli: "1.5.19", auth: "oauth", installed: true });
    expect(await probeAntigravity({ home, env: { ...env, FAKE_AGY_AUTH: "none" }, command: AGY, log: silentLogger })).toEqual({ cli: "1.5.19", auth: "none", installed: true });
    expect(await probeAntigravity({ home, env: { ...env, FAKE_AGY_USAGE_ERROR: "deadline exceeded" }, command: AGY, log: silentLogger })).toEqual({ cli: "1.5.19", auth: "oauth", installed: true });
  });

  it("pins the daemon's settings and keeps the admin's own", () => {
    const home = scratch();
    mkdirSync(join(home, ".gemini", "antigravity-cli"), { recursive: true });
    writeFileSync(agySettingsFile(home), JSON.stringify({ theme: "dark", toolPermission: "always-proceed", permissions: { allow: ["command(ls)"], deny: ["write_file(/etc)"] } }));
    writeAgySettings(home, { GEMINI_API_KEY: "k" });
    const s = JSON.parse(readFileSync(agySettingsFile(home), "utf8"));
    expect(s).toEqual({
      theme: "dark", toolPermission: "request-review", agentMode: "", allowNonWorkspaceAccess: false, showFeedbackSurvey: false, modelProvider: "gemini",
      permissions: { allow: ["command(ls)", "mcp(platform/*)"], deny: ["write_file(/etc)"] },
    });
  });

  it("leaves a settings.json it cannot parse alone", () => {
    const home = scratch();
    mkdirSync(join(home, ".gemini", "antigravity-cli"), { recursive: true });
    const text = '{ // admin notes\n "theme": "dark" }';
    writeFileSync(agySettingsFile(home), text);
    expect(writeAgySettings(home, {})).toBe(false);
    expect(readFileSync(agySettingsFile(home), "utf8")).toBe(text);
  });
});

describe("antigravity detector (RuntimeMonitor adapter)", () => {
  const adapter = (home: string, env: Record<string, string>, recheck?: () => void, o: ConstructorParameters<typeof AntigravityAdapter>[1] = {}) =>
    new AntigravityAdapter({ root: home, agyHome: home, agyCommand: AGY, agyEnv: () => ({ PATH: process.env.PATH ?? "", ...env }), log: silentLogger, ...(recheck ? { recheck } : {}) } as unknown as RuntimeDeps, o);
  const prints = (log: string) => (existsSync(log) ? readFileSync(log, "utf8").split("\n").filter((l) => l.includes('"__print"')).length : 0);

  it("reads agy's quota with its HOME and prunes the day-old cli logs agy leaves", async () => {
    const home = scratch();
    const logs = join(home, ".gemini", "antigravity-cli", "log");
    mkdirSync(logs, { recursive: true });
    for (const n of ["cli-old.log", "cli-new.log", "other.log"]) writeFileSync(join(logs, n), "x");
    const day = Date.now() / 1000 - 2 * 86400;
    for (const n of ["cli-old.log", "other.log"]) utimesSync(join(logs, n), day, day);
    expect(await adapter(home, {}).quota(5000)).toEqual({ status: "SUCCESS", groups: [{ name: "Gemini Models", buckets: [{ window: "weekly", remaining: 0.97, resetsAt: null }] }] });
    expect(readdirSync(logs).sort()).toEqual(["cli-new.log", "other.log"]);
    const failed = await adapter(home, { FAKE_AGY_AUTH: "none" }).quota(5000);
    expect(failed).toMatchObject({ status: "ERROR", groups: [] });
  });

  it("caps one check at maxProbeMs whatever budget the caller gives", async () => {
    const home = scratch();
    mkdirSync(join(home, ".gemini", "antigravity-cli"), { recursive: true });
    writeFileSync(join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"), "{}");
    const a = adapter(home, { FAKE_AGY_SLOW_MS: "5000" }, undefined, { maxProbeMs: 1500 });
    const t0 = Date.now();
    expect((await a.detect({ force: true, timeoutMs: 60_000 })).auth).toBe("subscription"); // could not confirm: the token file stands
    expect(Date.now() - t0).toBeLessThan(4000);
  });

  it("detects version and login, and re-probes unforced only when a token file changes", async () => {
    const home = scratch();
    const log = join(scratch(), "log.jsonl");
    const a = adapter(home, { FAKE_AGY_LOG: log });
    expect(a.watchPaths()).toContain(join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"));
    expect(await a.detect({ force: true })).toEqual({ installed: true, version: "1.5.19", path: FAKE, auth: "none" });
    expect(a.info()).toEqual({ cli: "1.5.19", auth: "none", installed: true });
    mkdirSync(join(home, ".gemini", "antigravity-cli"), { recursive: true });
    writeFileSync(join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"), "{}");
    expect(await a.detect({ force: false })).toEqual({ installed: true, version: "1.5.19", path: FAKE, auth: "subscription" });
    expect(a.info().auth).toBe("oauth");
    const n = prints(log);
    expect(n).toBe(1);
    await a.detect({ force: false });
    expect(prints(log)).toBe(n); // nothing changed: no agy process
  });

  it("finds agy in its own HOME off PATH and reports it logged in (the docker-erio node's layout, agy 1.5.16)", async () => {
    const home = scratch();
    const bin = join(home, ".local", "bin", "agy");
    mkdirSync(join(home, ".local", "bin"), { recursive: true });
    writeFileSync(bin, `#!/bin/sh\nexec ${shellQuote(process.execPath)} ${shellQuote(FAKE)} "$@"\n`, { mode: 0o755 });
    mkdirSync(join(home, ".gemini", "antigravity-cli"), { recursive: true });
    writeFileSync(join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"), "{}");
    const a = new AntigravityAdapter({ root: scratch(), agyHome: home, agyEnv: () => ({ PATH: "/usr/bin:/bin", FAKE_AGY_VERSION: "1.5.16" }), log: silentLogger } as unknown as RuntimeDeps);
    expect(await a.detect({ force: true })).toEqual({ installed: true, version: "1.5.16", path: bin, auth: "subscription" });
    expect(a.info()).toEqual({ cli: "1.5.16", auth: "oauth", installed: true });
    expect(a.watchPaths()).toContain(join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"));
  });

  it("reports an agy older than the minimum as installed but not usable, with the upgrade hint", async () => {
    const home = scratch();
    const log = join(scratch(), "log.jsonl");
    mkdirSync(join(home, ".gemini", "antigravity-cli"), { recursive: true });
    writeFileSync(join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"), "{}");
    const a = adapter(home, { FAKE_AGY_VERSION: "1.5.10", FAKE_AGY_LOG: log });
    expect(await a.detect({ force: true })).toEqual({ installed: true, version: "1.5.10", path: FAKE, auth: "unknown", error: expect.stringMatching(/^outdated: agy 1\.5\.10 版本过低（最低 1\.5\.14）.*agy update/) });
    expect(a.info()).toEqual({ cli: "1.5.10", auth: "none", installed: true }); // old consoles: not logged in, not scheduled
    expect(prints(log)).toBe(0); // no login check
  });

  it("compares versions against the minimum", () => {
    expect(AGY_MIN_VERSION).toBe("1.5.14");
    for (const v of ["1.5.14", "1.5.16", "1.5.19", "1.6.0", "2.0.1", "1.5.14-beta", "dev"]) expect(agyOutdated(v)).toBeNull();
    for (const v of ["1.5.13", "1.4.20", "0.9.9", "1.1.15"]) expect(agyOutdated(v)).toMatch(/版本过低/);
  });

  it("maps agy's login kinds onto node.runtimes auth", () => {
    expect(antigravityState({ cli: "", auth: "none", installed: false }, null)).toEqual({ installed: false, auth: "unknown", error: "agy not found" });
    expect(antigravityState({ cli: "1.5.19", auth: "oauth", installed: true }, ["/usr/bin/agy"])).toEqual({ installed: true, version: "1.5.19", path: "/usr/bin/agy", auth: "subscription" });
    expect(antigravityState({ cli: "1.5.19", auth: "adc" }, null).auth).toBe("api_key");
    expect(antigravityState({ cli: "1.5.19", auth: "api_key" }, null).auth).toBe("api_key");
    expect(antigravityState({ cli: "1.5.19", auth: "none" }, null).auth).toBe("none");
  });

  it("takes a session's finding as the state and asks for a check at once", async () => {
    const home = scratch();
    let asked = 0;
    const a = adapter(home, { GEMINI_API_KEY: "k" }, () => asked++);
    expect((await a.detect({ force: true })).auth).toBe("api_key");
    a.noteStatus("not_logged_in");
    expect(asked).toBe(1);
    expect(await a.detect({ force: false })).toMatchObject({ installed: true, version: "1.5.19", auth: "none" });
    a.noteStatus("not_logged_in");
    expect(asked).toBe(1); // no change, no extra check
    a.noteStatus("opened");
    expect(asked).toBe(2);
    expect((await a.detect({ force: false })).auth).toBe("api_key");
  });

  it("is registered in the builtin registry", () => {
    const home = scratch();
    const r = RuntimeRegistry.builtin({ root: home, agyHome: home, agyCommand: AGY } as unknown as RuntimeDeps);
    expect(r.all().map((x) => x.id)).toEqual(["claude", "codex", "antigravity"]);
    expect(r.get("antigravity").watchPaths().length).toBeGreaterThan(0);
  });
});
