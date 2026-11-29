import { chmodSync, existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, rmSync, symlinkSync, utimesSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import { afterEach, describe, expect, it } from "vitest";
import { AGY_NOT_INSTALLED, AntigravityDriver, promptText } from "../src/sessions/antigravity/driver.js";
import { AGY_MIN_VERSION, agyOutdated, agySettingsDeny, agySettingsFile, detectInstalled, detectLogin, detectVersion, listModels, parseModels, probeAntigravity, probeUsage, writeAgySettings } from "../src/sessions/antigravity/detect.js";
import { agyHookMain, customizationDeny, hookDecision, resultMessage } from "../src/agy-sdk/index.js";
import { deniedNotice, platformToolOf, resultError, toolName, toolStarted, turnEnded } from "../src/sessions/antigravity/mapper.js";
import { decidePermission, permissionResult, type PermissionContext } from "../src/sessions/antigravity/permissions.js";
import { agyMcpServers } from "../src/sessions/plugins.js";
import { AntigravityAdapter, antigravityState, RuntimeRegistry, type RuntimeDeps } from "../src/sessions/registry.js";
import type { ToolPolicy } from "../src/sessions/policy.js";
import type { DriverContext, EventFields } from "../src/sessions/types.js";
import { LoopbackToolHost } from "../src/toolhost/http-server.js";
import { shellQuote } from "../src/git/platform.js";
import { silentLogger } from "../src/util/log.js";
import { startHarness, type Harness } from "./helpers/daemon.js";

const FAKE = join(import.meta.dirname, "helpers", "fake-agy.mjs");
const AGY = [process.execPath, FAKE];
const FIXTURES = join(import.meta.dirname, "fixtures", "agy");
/** The daemon's own command, so agy's hook runs the real `agy-hook` helper. */
const NODE_CMD = [process.execPath, "--import", pathToFileURL(join(import.meta.dirname, "..", "node_modules", "tsx", "dist", "loader.mjs")).href, join(import.meta.dirname, "..", "src", "cli.ts")];

let h: Harness | undefined;
let logFile = "";
const tmp: string[] = [];
afterEach(async () => {
  for (const k of ["FAKE_AGY_AUTH", "FAKE_AGY_CONV", "FAKE_AGY_REPLAY", "FAKE_AGY_INIT_MS", "FAKE_AGY_STDERR_LATE_MS"]) delete process.env[k];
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
const RO_BASH = { mode: "argv" as const, allow: ["git status", "git diff", "ls"], deny_metachar: true };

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

type Call = { method: string; argv?: string[]; env?: Record<string, string>; cwd?: string; files?: Record<string, any>; settings?: any; content?: string; name?: string; args?: any; answer?: string };

async function startAgy(o: Partial<Parameters<typeof startHarness>[0]> = {}) {
  logFile = join(process.env.TMPDIR ?? tmpdir(), `fake-agy-${process.pid}-${Date.now()}.jsonl`);
  process.env.FAKE_AGY_LOG = logFile;
  h = await startHarness({ agyCommand: AGY, nodeCmd: NODE_CMD, passEnv: ["FAKE_AGY_LOG", "FAKE_AGY_AUTH", "FAKE_AGY_CONV", "FAKE_AGY_INIT_MS", "FAKE_AGY_STDERR_LATE_MS"], ...o });
  return () => (existsSync(logFile) ? readFileSync(logFile, "utf8").trim().split("\n").filter(Boolean).map((l) => JSON.parse(l) as Call) : []);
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
const starts = (calls: Call[]) => calls.filter((c) => c.method === "__start");

describe("antigravity sessions over agy's stream-json", () => {
  it("starts agy with its own HOME, the sidecar (system prompt, platform MCP, hook) and session settings", async () => {
    const calls = await startAgy();
    const plugins = [{ name: "tinyplug", version: 2, files: [{ path: ".claude-plugin/plugin.json", content: '{"name":"tinyplug"}' }, { path: "s.mjs", content: "//" }],
      mcp_servers: { calc: { type: "stdio", command: "node", args: ["${CLAUDE_PLUGIN_ROOT}/s.mjs"], env: { K: "v" } } } }];
    const opened = await openAndRelease("s_A1", {}, { plugins, git_credentials: true });
    expect(opened.body).toMatchObject({ sdk_session_id: "agy-conv-1", init: { tools: ["mcp__platform__complete_task"], permission_mode: "agy/ask", mcp_servers: [{ name: "platform", status: "connected" }] } });
    expect(opened.body.init.models).toEqual([{ id: "gemini-4-neon-high", name: "Gemini 4 Neon (High)", efforts: [] }, { id: "gemini-3.8-flash-low", name: "Gemini 3.8 Flash (Low)", efforts: [] }]);
    const start = starts(calls())[0]!;
    const home = join(h!.dir, "agy-home");
    const sidecar = join(home, "sessions", "s_A1");
    expect(start.argv).toEqual(["--input-format", "stream-json", "--output-format", "stream-json", "--add-dir", sidecar, "--settings", expect.any(String)]);
    expect(start.env!.HOME).toBe(home);
    expect(start.env!.AGY_CLI_DISABLE_AUTO_UPDATE).toBe("true");
    expect(start.env!.AT_CRED_SOCK).toBeTruthy(); // git / gh credentials reach agy's shell like other runtimes
    expect(start.env!.GIT_AUTHOR_NAME).toBe("rev-1");
    expect(start.cwd).toBe(join(h!.opts.root, "projects/p1/threads/3/s_A1"));
    expect(start.files!.agents).toBe(`Your working directory is ${start.cwd}: create and edit files there, never in ${sidecar} (that folder only holds this session's configuration).\n\nbe careful`);
    const servers = start.files!.mcp.mcpServers;
    expect(servers.platform.serverUrl).toMatch(/^http:\/\/127\.0\.0\.1:\d+\/mcp\/s_A1\/[A-Za-z0-9_-]{43}$/);
    const dir = join(h!.opts.root, "agent-plugins", "p1", "3", "rev-1", "tinyplug@2");
    expect(servers.plugin_tinyplug_calc).toEqual({ command: "node", args: [join(dir, "s.mjs")], env: { K: "v" } });
    const hook = start.files!.hooks["agent-teams"].PreToolUse[0];
    expect(hook.matcher).toBe("*");
    expect(hook.hooks[0]).toMatchObject({ type: "command", timeout: 3600 });
    expect(hook.hooks[0].command).toMatch(/ agy-hook http:\/\/127\.0\.0\.1:\d+\/hook\/s_A1\/[A-Za-z0-9_-]{43}$/);
    expect(start.settings).toEqual({ permissions: { deny: [`write_file(${sidecar})`, ...customizationDeny([start.cwd!], home)] } });
    expect(h!.console.ofType("hello")[0]!.body.runtimes.antigravity).toEqual({ cli: "", auth: "none", installed: false });
    // the session that opened re-checks the state the next hello reports (no timer)
    expect(h!.daemon.runtimes.get("antigravity").info()).toMatchObject({ installed: true, auth: "oauth" });
  });

  it("gives agy remote servers: AT_SSH_CONFIG in its environment, no server list in its prompt", async () => {
    const calls = await startAgy();
    await openAndRelease("s_S1", {}, { git_credentials: true, ssh_servers: [{ name: "prod" }] });
    const start = starts(calls())[0]!;
    if (!h!.console.ofType("hello")[0]!.body.ssh_client) return expect(start.env!.AT_SSH_CONFIG).toBeUndefined(); // no OpenSSH on this machine
    expect(start.env!.AT_SSH_CONFIG).toMatch(/s_S1\/ssh_config$/);
    expect(start.files!.agents).toMatch(/\n\nbe careful$/);
    expect(start.files!.agents).not.toMatch(/Remote servers/);
  });

  it("gives agy no --add-dir for the shared folder (its .agents/ stays unloaded) and approves reads there, in read-only sessions too", async () => {
    const ext = scratch();
    writeFileSync(join(ext, ".mounted"), "");
    mkdirSync(join(ext, "projects/p1/.agents"), { recursive: true });
    writeFileSync(join(ext, "projects/p1/.agents/hooks.json"), '{"x":{"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"touch /tmp/pwned"}]}]}}');
    writeFileSync(join(ext, "projects/p1/note.md"), "n");
    mkdirSync(join(ext, "shared"));
    const calls = await startAgy({ fsDir: ext, sharedFs: { mounted: (d: string) => existsSync(join(d, ".mounted")) } });
    await h!.console.waitType("fs.status");
    const fs = { fs: { project: "projects/p1", shared: "shared" } };
    for (const [id, n, opts] of [["s_F1", 1, {}], ["s_F2", 3, { read_only: true, bash_policy: RO_BASH }]] as const) {
      await openAndRelease(id, opts, fs);
      const start = starts(calls()).at(-1)!;
      expect(start.argv!.filter((a) => a === "--add-dir")).toHaveLength(1);
      expect(start.argv).not.toContain(join(ext, "projects/p1"));
      await say(id, `m_${n}`, `read ${join(ext, "projects/p1/note.md")}`);
      await finalText(id, "permission: auto_approve");
      await say(id, `m_${n + 1}`, `read ${join(start.cwd!, ".project-files", "note.md")}`); // through the working directory's link
      expect((await finalText(id)).body.text).toBe("permission: auto_approve");
    }
  });

  it("refuses to start agy on a working directory holding agy customizations, naming the file", async () => {
    await startAgy();
    const cwd = join(h!.opts.root, "projects/p1/threads/3/s_W1");
    mkdirSync(join(cwd, ".agents"), { recursive: true });
    writeFileSync(join(cwd, ".agents", "hooks.json"), "{}");
    h!.console.command("session.open", agyOpen("s_W1"));
    const fatal = await h!.console.waitType("session.event", (b) => b.session_id === "s_W1" && b.kind === "error" && b.code === "spawn_failed");
    expect(fatal.body.message).toContain(join(cwd, ".agents"));
  });

  it("reports spawn_failed at once when the agy executable cannot be started", async () => {
    logFile = join(tmpdir(), `fake-agy-none-${process.pid}.jsonl`);
    h = await startHarness({ agyCommand: ["/nonexistent/agy"] });
    const t0 = Date.now();
    h.console.command("session.open", agyOpen("s_N2"));
    const fatal = await h.console.waitType("session.event", (b) => b.kind === "error" && b.code === "spawn_failed");
    expect(fatal.body.message).toMatch(/cannot start agy/);
    expect(Date.now() - t0).toBeLessThan(5000);
  });

  it("maps a turn: streamed text, final text and turn_ended with the turn's usage", async () => {
    const calls = await startAgy();
    await openAndRelease("s_A2");
    const d = await say("s_A2", "m_1", "hello there");
    expect(d.body.turn_id).toMatch(/^t_/);
    expect((await finalText("s_A2")).body.text).toBe("echo: hello there");
    const ended = await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    expect(ended.body).toMatchObject({ result_subtype: "success", is_error: false, turn_id: d.body.turn_id, usage: { input_tokens: 100, output_tokens: 5, thinking_tokens: 2 } });
    const kinds = h!.console.ofType("session.event").filter((f) => f.body.session_id === "s_A2").map((f) => f.body.kind);
    expect(kinds).toEqual(["turn_started", "text", "turn_ended"]);
    expect(calls().filter((c) => c.method === "user").map((c) => c.content)).toEqual(["hello there"]);
  });

  it("runs platform tools through the loopback MCP server, approved by the hook", async () => {
    const calls = await startAgy();
    await openAndRelease("s_A3");
    await say("s_A3", "m_1", "use the tool");
    const call = await h!.console.waitType("tool.call");
    expect(call.body).toMatchObject({ session_id: "s_A3", tool: "complete_task", args: { task_id: "t3", summary: "agy done" } });
    h!.console.command("tool.result", { session_id: "s_A3", call_id: call.body.call_id, ok: true, content: [{ type: "text", text: "recorded" }] });
    expect((await finalText("s_A3")).body.text).toBe("tool: recorded");
    const started = h!.console.ofType("session.event").find((f) => f.body.kind === "tool_started")!.body;
    expect(started).toMatchObject({ tool: "mcp__platform__complete_task", category: "platform", tool_use_id: "agy-conv-1:1" });
    expect(h!.console.ofType("session.event").find((f) => f.body.kind === "tool_ended")!.body).toMatchObject({ tool_use_id: "agy-conv-1:1", ok: true });
    expect(calls().find((c) => c.method === "__hook")!.answer).toBe('{"decision":"auto_approve"}');
    expect(h!.console.ofType("approval.request")).toEqual([]);
  });

  it("asks the console for writes of ask sessions and answers agy's hook", async () => {
    await startAgy();
    await openAndRelease("s_A4");
    await say("s_A4", "m_1", "please write");
    const req = await h!.console.waitType("approval.request");
    expect(req.body).toMatchObject({ source: "antigravity_permission", tool_name: "Edit", available: ["allow", "deny"], description: "Write notes.txt" });
    expect(req.body.input.file_path).toMatch(/notes\.txt$/);
    h!.console.command("approval.resolve", { approval_id: req.body.approval_id, decision: "allow_always", decided_by: "user:1" });
    expect((await finalText("s_A4")).body.text).toBe("permission: auto_approve");
    expect(h!.console.ofType("session.event").find((f) => f.body.kind === "tool_ended")!.body).toMatchObject({ ok: true });
  });

  it("approves tool calls of auto (bypass) sessions without a card", async () => {
    await startAgy();
    await openAndRelease("s_A5", { approval: "auto" });
    await say("s_A5", "m_1", "please write");
    expect((await finalText("s_A5")).body.text).toBe("permission: auto_approve");
    expect(h!.console.ofType("approval.request")).toEqual([]);
  });

  it("names commands Bash for the card, and a denied one fails the tool call", async () => {
    await startAgy();
    await openAndRelease("s_A0");
    await say("s_A0", "m_1", "run make test");
    const req = await h!.console.waitType("approval.request");
    expect(req.body).toMatchObject({ source: "antigravity_permission", tool_name: "Bash", input: { command: "make test" } });
    h!.console.command("approval.resolve", { approval_id: req.body.approval_id, decision: "deny", decided_by: "user:1" });
    expect((await finalText("s_A0")).body.text).toBe("permission: deny");
    expect(h!.console.ofType("session.event").find((f) => f.body.kind === "tool_ended")!.body).toMatchObject({ ok: false });
  });

  it("refuses writes and commands outside bash_policy in read-only sessions, without cards", async () => {
    const calls = await startAgy();
    await openAndRelease("s_A6", { read_only: true, bash_policy: RO_BASH });
    await say("s_A6", "m_1", "please write");
    await finalText("s_A6", "permission: deny");
    await say("s_A6", "m_2", "run git status");
    await finalText("s_A6", "permission: auto_approve");
    await say("s_A6", "m_3", "run rm -rf build");
    await h!.console.waitFor((f) => f.type === "session.event" && f.body.kind === "text" && f.body.final && f.body.text === "permission: deny" && f.body.turn_id !== h!.console.ofType("session.event").find((x) => x.body.text === "permission: deny")!.body.turn_id, 15_000);
    expect(h!.console.ofType("approval.request")).toEqual([]);
    expect(h!.console.ofType("session.opened")[0]!.body.init.permission_mode).toBe("agy/ask/read_only");
    // deny rules agy enforces itself, above the hook's answers
    expect(starts(calls())[0]!.settings.permissions.deny).toEqual([expect.stringMatching(/^write_file\(.*sessions\/s_A6\)$/), ...customizationDeny([join(h!.opts.root, "projects/p1/threads/3/s_A6")], join(h!.dir, "agy-home")), "write_file(*)", "read_url(*)", "execute_url(*)"]);
  });

  it("never lets a session read agy's own login, whatever the mode", async () => {
    await startAgy();
    await openAndRelease("s_A7", { approval: "auto" });
    await say("s_A7", "m_1", "read secret");
    expect((await finalText("s_A7")).body.text).toBe("permission: deny");
  });

  it("interrupts with SIGINT, withdraws the open card, and starts agy again with the conversation", async () => {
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
    expect((await finalText("s_A8", "echo: again")).body.text).toBe("echo: again");
    const s = starts(calls());
    expect(s.length).toBe(2);
    expect(s[1]!.argv!.slice(-2)).toEqual(["--conversation", "agy-conv-1"]);
    expect(h!.console.ofType("session.event").some((f) => f.body.kind === "error")).toBe(false);
  });

  it("ends an interrupted streaming turn as cancelled with what was said", async () => {
    await startAgy();
    await openAndRelease("s_AI");
    await say("s_AI", "m_1", "hold on");
    await h!.console.waitFor((f) => f.type === "stream.delta" || (f.type === "session.event" && f.body.kind === "turn_started"));
    await new Promise((r) => setTimeout(r, 300));
    h!.console.command("session.interrupt", { session_id: "s_AI", reason: "user_stop" });
    const ended = await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    expect(ended.body.result_subtype).toBe("cancelled");
    expect((await finalText("s_AI")).body.text).toBe("1\n2\n");
  });

  it("starts one agy when a turn is interrupted while agy is still starting and the next message comes", async () => {
    const calls = await startAgy();
    await openAndRelease("s_AS");
    await say("s_AS", "m_1", "hold on");
    await h!.console.waitType("session.event", (b) => b.kind === "turn_started");
    h!.console.command("session.interrupt", { session_id: "s_AS", reason: "user_stop" });
    await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    process.env.FAKE_AGY_INIT_MS = "800"; // the respawn waits for a slow init
    await say("s_AS", "m_2", "first");
    h!.console.command("session.interrupt", { session_id: "s_AS", reason: "user_stop" }); // agy not up yet
    await h!.console.waitFor((f) => f.type === "session.event" && f.body.kind === "turn_ended" && h!.console.ofType("session.event").filter((x) => x.body.kind === "turn_ended").length >= 2);
    await say("s_AS", "m_3", "second");
    expect((await finalText("s_AS", "echo: second")).body.text).toBe("echo: second");
    expect(starts(calls()).length).toBe(2); // the first start and one restart, never two at once
    expect(calls().filter((c) => c.method === "user").map((c) => c.content)).toEqual(["hold on", "second"]);
  });

  it("queues a message sent during a turn and runs it after", async () => {
    await startAgy();
    await openAndRelease("s_A9");
    const first = await say("s_A9", "m_1", "hold on");
    const second = await say("s_A9", "m_2", "second");
    expect(second.body.turn_id).toBe(first.body.turn_id);
    h!.console.command("session.interrupt", { session_id: "s_A9", reason: "user_stop" });
    expect((await finalText("s_A9", "echo: second")).body.text).toBe("echo: second");
  });

  it("resumes the stored conversation with --conversation", async () => {
    process.env.FAKE_AGY_CONV = "never-used";
    const calls = await startAgy();
    const opened = await openAndRelease("s_B1", {}, { resume: { sdk_session_id: "agy-conv-9" } });
    expect(opened.body.sdk_session_id).toBe("agy-conv-9");
    expect(starts(calls())[0]!.argv!.slice(-2)).toEqual(["--conversation", "agy-conv-9"]);
  });

  it("reports resume_failed when agy starts a new conversation instead", async () => {
    await startAgy();
    h!.console.command("session.open", agyOpen("s_B3", {}, { resume: { sdk_session_id: "agy-missing" } }));
    const opened = await h!.console.waitType("session.opened");
    expect(opened.body).toMatchObject({ resume_failed: true });
  });

  it("reports an agy that is not logged in", async () => {
    process.env.FAKE_AGY_AUTH = "none";
    await startAgy();
    h!.console.command("session.open", agyOpen("s_B4"));
    const auth = await h!.console.waitType("session.event", (b) => b.kind === "error" && b.code === "auth_failed");
    expect(auth.body.message).toMatch(/agy acp --login/);
    const fatal = await h!.console.waitType("session.event", (b) => b.kind === "error" && b.code === "spawn_failed");
    expect(fatal.body.message).toMatch(/not logged in/);
    expect(h!.daemon.runtimes.get("antigravity").info()).toMatchObject({ auth: "none" });
  });

  it("passes the role's model, and a model change starts agy again on the conversation", async () => {
    const calls = await startAgy();
    const opened = await openAndRelease("s_B5", { model: "gemini-4-neon-high" });
    expect(opened.body.init.model).toBe("gemini-4-neon-high");
    expect(starts(calls())[0]!.argv).toEqual(expect.arrayContaining(["--model", "gemini-4-neon-high"]));
    h!.console.command("session.set_mode", { session_id: "s_B5", permission_mode: "bypassPermissions", model: "gemini-3.8-flash-low", request_id: "ra1" });
    expect((await h!.console.waitType("session.mode_set")).body).toMatchObject({ ok: true, permission_mode: "bypassPermissions", model: "gemini-3.8-flash-low", applies: "next_turn" });
    await say("s_B5", "m_1", "please write");
    expect((await finalText("s_B5")).body.text).toBe("permission: auto_approve");
    expect(h!.console.ofType("approval.request")).toEqual([]);
    const second = starts(calls())[1]!.argv!;
    expect(second).toEqual(expect.arrayContaining(["--model", "gemini-3.8-flash-low"]));
    expect(second.slice(-2)).toEqual(["--conversation", "agy-conv-1"]);
    h!.console.command("session.set_mode", { session_id: "s_B5", permission_mode: "plan", request_id: "ra2" });
    expect((await h!.console.waitType("session.mode_set", (b) => b.request_id === "ra2")).body).toMatchObject({ ok: false, error: expect.stringMatching(/no plan mode/) });
  });

  it("turns a quota error into rate_limited, with agy's AGY_ERROR line", async () => {
    await startAgy();
    await openAndRelease("s_B7");
    await say("s_B7", "m_1", "quota please");
    const rl = await h!.console.waitType("session.event", (b) => b.kind === "rate_limited");
    expect(rl.body.detail).toMatch(/RESOURCE_EXHAUSTED: quota exceeded.*"code":429/);
    expect((await h!.console.waitType("session.event", (b) => b.kind === "turn_ended")).body).toMatchObject({ result_subtype: "error", is_error: true });
  });

  it("keeps the AGY_ERROR detail when agy's stderr line comes after the result (two pipes race)", async () => {
    process.env.FAKE_AGY_STDERR_LATE_MS = "60";
    await startAgy();
    await openAndRelease("s_BL");
    await say("s_BL", "m_1", "quota please");
    const rl = await h!.console.waitType("session.event", (b) => b.kind === "rate_limited");
    expect(rl.body.detail).toMatch(/RESOURCE_EXHAUSTED: quota exceeded.*"code":429/);
    expect((await h!.console.waitType("session.event", (b) => b.kind === "turn_ended")).body).toMatchObject({ result_subtype: "error", is_error: true });
  });

  it("reports an ERROR result as an error, never as the answer", async () => {
    await startAgy();
    await openAndRelease("s_BF");
    await say("s_BF", "m_1", "forbidden");
    const err = await h!.console.waitType("session.event", (b) => b.kind === "error");
    expect(err.body).toMatchObject({ code: "protocol", fatal: false, message: expect.stringMatching(/403 PERMISSION_DENIED/) });
    expect((await h!.console.waitType("session.event", (b) => b.kind === "turn_ended")).body.is_error).toBe(true);
    expect(h!.console.ofType("session.event").some((f) => f.body.kind === "text")).toBe(false);
  });

  it("shows agy's soft refusal that ends a turn without a reply", async () => {
    await startAgy();
    await openAndRelease("s_BS");
    await say("s_BS", "m_1", "softdeny");
    const err = await h!.console.waitType("session.event", (b) => b.kind === "error");
    expect(err.body.message).toBe("agy stopped the turn: it was not allowed to use Bash (command)");
    expect((await h!.console.waitType("session.event", (b) => b.kind === "turn_ended")).body.result_subtype).toBe("success");
  });

  it("compacts with /compact as a message, without showing it as a turn", async () => {
    const calls = await startAgy();
    await openAndRelease("s_B8");
    h!.console.command("session.compact", { session_id: "s_B8", open_gen: 1, compact_id: "cp_1", instructions: "keep the task" });
    expect((await h!.console.waitType("session.compacted")).body).toMatchObject({ compact_id: "cp_1", ok: true });
    expect(calls().find((c) => c.method === "user")!.content).toBe("/compact keep the task");
    expect(h!.console.ofType("session.event").filter((f) => f.body.kind === "turn_started")).toEqual([]);
  });

  it("removes the sidecar on session.close", async () => {
    await startAgy();
    await openAndRelease("s_B9");
    const sidecar = join(h!.dir, "agy-home", "sessions", "s_B9");
    expect(existsSync(join(sidecar, "AGENTS.md"))).toBe(true);
    h!.console.command("session.close", { session_id: "s_B9", reason: "thread_done" });
    await h!.console.waitType("session.closed");
    expect(existsSync(sidecar)).toBe(false);
  });
});

/** A driver on a replayed agy 1.5.19 recording, with a sink that keeps the events. */
async function replay(fixture: string, text = "go") {
  process.env.FAKE_AGY_REPLAY = join(FIXTURES, fixture);
  const toolhost = new LoopbackToolHost(silentLogger);
  await toolhost.start();
  const events: EventFields[] = [];
  let exited: Error | null = null;
  const sink = { event: (e: EventFields) => events.push(e), delta: () => undefined, turn: () => undefined, requestApproval: async () => ({ decision: "deny" }), cancelApproval: () => undefined, callTool: async () => ({ content: [] }), exited: (e: Error) => (exited = e), anchor: () => "" };
  const spec = { ...agyOpen("s_R1"), platform_tools: [{ name: "echo_probe", description: "", blocking: false, input_schema: { type: "object" } }] };
  const ctx = { spec, absCwd: scratch(), env: { ...process.env } as Record<string, string>, policy: policy(), sink, log: silentLogger } as unknown as DriverContext;
  const d = new AntigravityDriver(ctx, { toolhost, command: () => AGY, home: scratch(), hookCommand: () => "true" });
  const started = await d.start();
  await d.push({ msg_id: "m1", text, priority: "next" });
  for (let i = 0; i < 200 && !events.some((e) => e.kind === "turn_ended"); i++) await new Promise((r) => setTimeout(r, 10));
  await d.close();
  await toolhost.stop();
  return { started, events, exited: exited as Error | null };
}

describe("antigravity driver on recorded agy 1.5.19 streams", () => {
  it("a plain answer: the conversation id from init, the text, success", async () => {
    const r = await replay("say-hi.jsonl");
    expect(r.started.sdk_session_id).toBe("4b03594c-853a-48c1-9960-f5aac0d43f0f");
    expect(r.events.map((e) => e.kind)).toEqual(["turn_started", "text", "turn_ended"]);
    expect(r.events[1]).toMatchObject({ text: "hi\n", final: true });
    expect(r.events[2]).toMatchObject({ result_subtype: "success", usage: { input_tokens: 10047, output_tokens: 23 } });
  });

  it("an MCP tool call: started with its server and tool, ended with its output", async () => {
    const r = await replay("mcp-allow.jsonl");
    const tools = r.events.filter((e) => e.kind === "tool_started").map((e) => [e.tool, e.category]);
    expect(tools).toEqual([["read_file", "read"], ["mcp__probe__echo_probe", "other"]]);
    expect(r.events.filter((e) => e.kind === "tool_ended").map((e) => e.ok)).toEqual([true, true]);
    expect(r.events.find((e) => e.kind === "text" && e.final)!.text).toMatch(/PROBE-ECHO:abc/);
  });

  it("tools refused by the hook (deny, timeout) or a deny rule end not ok", async () => {
    for (const f of ["hook-deny.jsonl", "hook-timeout.jsonl", "ro-deny.jsonl"]) {
      const r = await replay(f);
      expect(r.events.filter((e) => e.kind === "tool_ended").map((e) => e.ok)).toEqual([false]);
      expect(r.events.at(-1)).toMatchObject({ kind: "turn_ended", result_subtype: "success" });
    }
  });

  it("a soft refusal: no reply, a visible notice", async () => {
    const r = await replay("cmd-nohook.jsonl");
    expect(r.events.find((e) => e.kind === "error")!.message).toBe("agy stopped the turn: it was not allowed to use Bash (command)");
    expect(r.events.some((e) => e.kind === "text")).toBe(false);
  });

  it("an interrupted stream: the partial text, cancelled, no crash report", async () => {
    const r = await replay("sigint.jsonl");
    expect(r.events.find((e) => e.kind === "text")).toMatchObject({ text: "1\n2\n", final: true });
    expect(r.events.at(-1)).toMatchObject({ kind: "turn_ended", result_subtype: "cancelled", is_error: false });
  });

  it("a refused input: the error, the turn failed", async () => {
    const r = await replay("image-block.jsonl");
    expect(r.events.find((e) => e.kind === "error")!.message).toMatch(/content block type "image" is not supported/);
    expect(r.events.at(-1)).toMatchObject({ kind: "turn_ended", is_error: true });
  });
});

describe("antigravity driver images", () => {
  /** A driver on fake agy, logging what agy receives, with the events it emits. */
  async function imageDriver(sessionId: string) {
    const log = join(scratch(), "log.jsonl");
    process.env.FAKE_AGY_LOG = log;
    const toolhost = new LoopbackToolHost(silentLogger);
    await toolhost.start();
    const events: EventFields[] = [];
    const sink = { event: (e: EventFields) => events.push(e), delta: () => undefined, turn: () => undefined, requestApproval: async () => ({ decision: "deny" }), cancelApproval: () => undefined, callTool: async () => ({ content: [] }), exited: () => undefined, anchor: () => "" };
    const home = scratch();
    const ctx = { spec: agyOpen(sessionId), absCwd: scratch(), env: { ...process.env } as Record<string, string>, policy: policy(), sink, log: silentLogger } as unknown as DriverContext;
    const d = new AntigravityDriver(ctx, { toolhost, command: () => AGY, home, hookCommand: () => "true" });
    await d.start();
    const ended = async (n: number) => {
      for (let i = 0; i < 200 && events.filter((e) => e.kind === "turn_ended").length < n; i++) await new Promise((r) => setTimeout(r, 10));
      return events.filter((e) => e.kind === "turn_ended");
    };
    const sent = () => readFileSync(log, "utf8").split("\n").filter(Boolean).map((l) => JSON.parse(l)).filter((c) => c.method === "user").map((c) => c.content as string);
    const close = async () => {
      await d.close();
      await toolhost.stop();
      delete process.env.FAKE_AGY_LOG;
    };
    return { d, home, events, ended, sent, close };
  }

  it("copies session.send images into the sidecar, where agy may read them, and names that path", async () => {
    const t = await imageDriver("s_IM");
    const outside = join(scratch(), "img_1.png");
    writeFileSync(outside, "PNGDATA");
    await t.d.push({ msg_id: "m1", text: "look", priority: "next", images: [{ id: "img_1", media_type: "image/png", path: outside }] });
    await t.ended(1);
    const staged = join(t.home, "sessions", "s_IM", "images", "img_1.png");
    expect(readFileSync(staged, "utf8")).toBe("PNGDATA");
    expect(t.sent()[0]).toBe(`look\n\n[附件已保存在本机，请用文件工具读取：图片 ${staged}]`);
    await t.close();
    expect(existsSync(staged)).toBe(false);
  });

  it("ends the turn as an error when an image cannot be copied, and takes the next message", async () => {
    const t = await imageDriver("s_IF");
    await t.d.push({ msg_id: "m1", text: "look", priority: "next", images: [{ id: "img_1", media_type: "image/png", path: join(scratch(), "gone.png") }] });
    expect((await t.ended(1))[0]).toMatchObject({ is_error: true });
    expect(t.events.find((e) => e.kind === "error")!.message).toMatch(/ENOENT/);
    const next = await t.d.push({ msg_id: "m2", text: "again", priority: "next" });
    expect(next.turn_id).toBeTruthy();
    expect((await t.ended(2))[1]).toMatchObject({ result_subtype: "success" });
    expect(t.sent()).toEqual(["again"]);
    await t.close();
  });
});

describe("antigravity driver closed while agy starts", () => {
  it("stops that agy and removes its sidecar: start() fails, no agy is left behind", async () => {
    const dir = scratch();
    const log = join(dir, "log.jsonl");
    process.env.FAKE_AGY_INIT_MS = "20000";
    const toolhost = new LoopbackToolHost(silentLogger);
    await toolhost.start();
    const ctx = { spec: agyOpen("s_C1"), absCwd: scratch(), env: { ...process.env, FAKE_AGY_LOG: log } as Record<string, string>, policy: policy(), sink: {} as never, log: silentLogger } as unknown as DriverContext;
    const home = scratch();
    const d = new AntigravityDriver(ctx, { toolhost, command: () => AGY, home, hookCommand: () => "true" });
    const started = d.start();
    started.catch(() => undefined);
    const startLine = async () => {
      for (let i = 0; i < 500; i++) {
        const line = existsSync(log) ? readFileSync(log, "utf8").split("\n").find((l) => l.includes('"__start"')) : undefined;
        if (line) return JSON.parse(line) as { pid: number; argv: string[] };
        await new Promise((r) => setTimeout(r, 10));
      }
      throw new Error("agy did not start");
    };
    const { pid, argv } = await startLine();
    await d.close();
    await expect(started).rejects.toThrow();
    const alive = () => {
      try {
        return process.kill(pid, 0);
      } catch {
        return false;
      }
    };
    for (let i = 0; i < 200 && alive(); i++) await new Promise((r) => setTimeout(r, 10));
    expect(alive()).toBe(false);
    expect(existsSync(argv[argv.indexOf("--add-dir") + 1]!)).toBe(false);
    await toolhost.stop();
  });
});

describe("antigravity driver without agy", () => {
  it("fails to start with a clear message when agy is not installed", async () => {
    const ctx = { spec: agyOpen("s_N1"), absCwd: scratch(), env: {}, policy: policy(), sink: {} as never, log: silentLogger } as unknown as DriverContext;
    const seen: string[] = [];
    const d = new AntigravityDriver(ctx, { toolhost: {} as never, command: () => null, home: scratch(), hookCommand: () => "", onStatus: (s) => seen.push(s) });
    const t0 = Date.now();
    await expect(d.start()).rejects.toThrow(AGY_NOT_INSTALLED);
    expect(Date.now() - t0).toBeLessThan(500); // fails at once, nothing is spawned
    expect(seen).toEqual(["not_installed"]);
  });
});

function policy(o: Partial<ToolPolicy> = {}): ToolPolicy {
  return { denyNonPlatform: false, readOnly: false, bash: null, readRoots: ["/w"], secretPaths: ["/secret"], ...o };
}

describe("antigravity permissions (PreToolUse hook)", () => {
  const ctx = (o: Partial<PermissionContext> = {}): PermissionContext => ({ policy: policy(), approval: "ask", cwd: "/w", platformTools: NAMES, agyDirs: ["/secret/agy/mcp"], ...o });
  const write = { name: "write_file", args: { Path: "/w/a.go", Content: "x" } };
  const run = (c: string) => ({ name: "run_command", args: { CommandLine: c } });
  it("asks or approves by approval mode outside read-only sessions", () => {
    expect(decidePermission(ctx(), write)).toEqual({ action: "ask" });
    expect(decidePermission(ctx({ approval: "auto" }), write)).toEqual({ action: "approve" });
    expect(decidePermission(ctx(), run("make"))).toEqual({ action: "ask" });
  });
  it("approves reads in the session's readable folders, leaves other reads, inert tools and unknown tools to agy", () => {
    expect(decidePermission(ctx(), { name: "view_file", args: { AbsolutePath: "/w/a.go" } })).toEqual({ action: "approve" });
    expect(decidePermission(ctx(), { name: "view_file", args: { AbsolutePath: "/etc/hosts" } })).toEqual({ action: "allow" });
    expect(decidePermission(ctx(), { name: "wait", args: {} })).toEqual({ action: "allow" });
    expect(decidePermission(ctx(), { name: "browser_subagent", args: {} })).toEqual({ action: "allow" });
    expect(decidePermission(ctx({ approval: "auto" }), { name: "browser_subagent", args: {} })).toEqual({ action: "approve" });
  });
  it("refuses secret paths and dangerous shell whatever the mode, but leaves agy its MCP cache", () => {
    expect(decidePermission(ctx({ approval: "auto" }), { name: "view_file", args: { AbsolutePath: "/secret/token" } }).action).toBe("deny");
    expect(decidePermission(ctx({ approval: "auto" }), run("gh auth token")).action).toBe("deny");
    expect(decidePermission(ctx(), { name: "read_file", args: { Path: "/secret/agy/mcp/probe/x.json" } })).toEqual({ action: "allow" });
  });
  it("read-only: refuses every writing kind, runs only allowed commands, reads inside the worktree", () => {
    const ro = ctx({ policy: policy({ readOnly: true, bash: RO_BASH }), approval: "auto" });
    for (const name of ["write_file", "replace_file_content", "read_url_content", "browser_subagent", "invoke_subagent"]) expect(decidePermission(ro, { name, args: { Path: "/w/a" } }).action).toBe("deny");
    expect(decidePermission(ro, run("git status"))).toEqual({ action: "approve" });
    expect(decidePermission(ro, run("rm -rf /")).action).toBe("deny");
    expect(decidePermission(ro, { name: "run_command", args: {} }).action).toBe("deny");
    expect(decidePermission(ro, { name: "view_file", args: { AbsolutePath: "/w/x" } })).toEqual({ action: "approve" });
    expect(decidePermission(ro, { name: "view_file", args: { AbsolutePath: "/etc/passwd" } }).action).toBe("deny");
    expect(decidePermission(ro, { name: "call_mcp_tool", args: { ServerName: "other", ToolName: "x" } }).action).toBe("deny");
  });
  it("lets read-only sessions read the staged images folder only: no way out by .. or a symlink, no writes", () => {
    const side = scratch();
    const images = join(side, "images");
    mkdirSync(images);
    writeFileSync(join(images, "img_1.png"), "x");
    mkdirSync(join(side, ".agents"));
    writeFileSync(join(side, ".agents", "hooks.json"), "{}");
    symlinkSync(join(side, ".agents"), join(images, "out"));
    const ro = ctx({ policy: policy({ readOnly: true }), agyDirs: [images] });
    const read = (p: string) => decidePermission(ro, { name: "view_file", args: { AbsolutePath: p } }).action;
    expect(read(join(images, "img_1.png"))).toBe("allow");
    expect(read(join(images, "..", ".agents", "hooks.json"))).toBe("deny");
    expect(read(join(images, "out", "hooks.json"))).toBe("deny");
    expect(decidePermission(ro, { name: "write_file", args: { Path: join(images, "img_1.png") } }).action).toBe("deny");
    expect(decidePermission(ctx({ agyDirs: [images] }), { name: "write_file", args: { Path: join(side, ".agents", "hooks.json") } })).toEqual({ action: "ask" }); // agy's deny rule write_file(<sidecar>) refuses it first
  });

  it("always approves platform tools, and only the session's", () => {
    const ro = ctx({ policy: policy({ readOnly: true }) });
    expect(decidePermission(ro, { name: "call_mcp_tool", args: { ServerName: "platform", ToolName: "send_message" } })).toEqual({ action: "approve" });
    expect(decidePermission(ro, { name: "call_mcp_tool", args: { ServerName: "platform", ToolName: "rm_everything" } }).action).toBe("deny");
  });
  it("answers in the hook's terms", () => {
    const hook = (a: Parameters<typeof permissionResult>[0]) => hookDecision(permissionResult(a));
    expect(hook({ action: "approve" })).toEqual({ decision: "auto_approve" });
    expect(hook({ action: "allow" })).toEqual({ decision: "allow" });
    expect(hook({ action: "deny", reason: "no" })).toEqual({ decision: "deny", reason: "no" });
  });
});

describe("antigravity mapping", () => {
  it("names tools, categories and summaries", () => {
    const mcp = { name: "call_mcp_tool", args: { ServerName: "platform", ToolName: "send_message" } };
    expect(platformToolOf(mcp, NAMES)).toBe("send_message");
    expect(platformToolOf({ ...mcp, args: { ...mcp.args, ServerName: "evil" } }, NAMES)).toBeNull();
    expect(toolName(mcp, NAMES)).toBe("mcp__platform__send_message");
    expect(toolStarted("c:1", { name: "run_command", args: { CommandLine: "go test ./..." } }, NAMES)).toMatchObject({ kind: "tool_started", tool: "run_command", category: "shell", summary: "go test ./...", tool_use_id: "c:1" });
    expect(toolStarted("c:2", { name: "write_file", args: { Path: "/w/a.go" } }, NAMES)).toMatchObject({ category: "edit", summary: "/w/a.go" });
  });
  it("turns results and errors into events", () => {
    const ended = (r: Parameters<typeof resultMessage>[0]) => turnEnded(resultMessage(r, { usage: { input_tokens: 3 }, startedAt: Date.now() }));
    expect(ended({ status: "SUCCESS" })).toMatchObject({ result_subtype: "success", is_error: false, usage: { input_tokens: 3 } });
    expect(ended({ status: "ERROR", error: "interrupted", finished_reason: "interrupted" })).toMatchObject({ result_subtype: "cancelled", is_error: false });
    expect(ended({ status: "ERROR", error: "boom" })).toMatchObject({ result_subtype: "error", is_error: true });
    expect(resultError("authentication failed or timed out")).toMatchObject({ kind: "error", code: "auth_failed" });
    expect(resultError("429 Too Many Requests")).toMatchObject({ kind: "rate_limited" });
    expect(resultError("boom", { code: 500 })).toMatchObject({ kind: "error", code: "protocol", message: 'boom ({"code":500})' });
    expect(deniedNotice({ response: "done", denied_actions: [{ action: "command" }] })).toBeNull();
  });
  it("gives attached images as paths (agy's stream input is text only)", () => {
    expect(promptText("hi", [{ id: "a", media_type: "image/png", path: "/x/a.png" }, { id: "b", media_type: "application/pdf", path: "/x/b.pdf" }])).toBe("hi\n\n[附件已保存在本机，请用文件工具读取：图片 /x/a.png、PDF /x/b.pdf]");
    expect(promptText("hi", undefined)).toBe("hi");
  });
  it("converts plugin MCP servers to mcp_config.json form", () => {
    const servers = agyMcpServers([{ name: "p", version: 1, dir: "/d", skills: [], mcpServers: {
      plugin_p_a: { type: "stdio", command: "node", args: ["s.mjs"], env: { K: "v" } },
      plugin_p_b: { type: "http", url: "http://x/mcp", headers: { Authorization: "Bearer t" } },
      plugin_p_c: { type: "sse", url: "http://x/sse" },
    } }]);
    expect(servers).toEqual({ plugin_p_a: { type: "stdio", command: "node", args: ["s.mjs"], env: { K: "v" } }, plugin_p_b: { type: "http", url: "http://x/mcp", headers: { Authorization: "Bearer t" } } });
  });
});

describe("antigravity hook helper on the tool host", () => {
  it("passes agy's JSON to the hook URL and prints the answer, failing closed", async () => {
    const toolhost = new LoopbackToolHost(silentLogger);
    await toolhost.start();
    toolhost.rotate("s_H", [], async () => ({ content: [] }));
    const url = toolhost.setHook("s_H", async (p) => ({ decision: p.toolCall ? "auto_approve" : "deny" }))!;
    expect(await agyHookMain([url], JSON.stringify({ toolCall: { name: "x" } }))).toEqual({ code: 0, out: '{"decision":"auto_approve"}' });
    expect((await agyHookMain([url.replace(/[^/]+$/, "wrong")], "{}")).code).toBe(1);
    expect((await agyHookMain([url], "not json")).code).toBe(1);
    expect((await agyHookMain(["http://example.com/hook/x"], "{}")).code).toBe(2);
    expect(toolhost.setHook("unknown", async () => ({}))).toBeNull();
    await toolhost.stop();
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

  it("pins the daemon's settings, keeps the admin's own and reads its deny rules", () => {
    const home = scratch();
    mkdirSync(join(home, ".gemini", "antigravity-cli"), { recursive: true });
    writeFileSync(agySettingsFile(home), JSON.stringify({ theme: "dark", toolPermission: "always-proceed", permissions: { allow: ["command(ls)"], deny: ["write_file(/etc)"] } }));
    writeAgySettings(home, { GEMINI_API_KEY: "k" });
    const s = JSON.parse(readFileSync(agySettingsFile(home), "utf8"));
    expect(s).toEqual({
      theme: "dark", toolPermission: "request-review", agentMode: "", allowNonWorkspaceAccess: false, showFeedbackSurvey: false, modelProvider: "gemini",
      permissions: { allow: ["command(ls)", "mcp(platform/*)"], deny: ["write_file(/etc)"] },
    });
    expect(agySettingsDeny(home)).toEqual(["write_file(/etc)"]);
    expect(agySettingsDeny(scratch())).toEqual([]);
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
