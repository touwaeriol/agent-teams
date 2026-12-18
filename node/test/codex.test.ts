import { mkdirSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { Daemon } from "../src/daemon.js";
import { sessionRecord, startHarness, type Harness } from "./helpers/daemon.js";

let h: Harness | undefined;
let logFile = "";
afterEach(async () => {
  if (!h) return;
  const invalid = [...h!.console.invalid];
  await h.close();
  h = undefined;
  rmSync(logFile, { force: true });
  expect(invalid).toEqual([]);
});

const FAKE = join(import.meta.dirname, "helpers", "fake-codex.mjs");

function codexOpen(id: string, resume: Record<string, unknown> | null = null) {
  return {
    session_id: id, open_gen: 1, employee: { name: "dev-1", role: "dev", tier: "member", project_id: "p1", thread_no: 3 },
    runtime: "codex", cwd: `projects/p1/threads/3/${id}`, resume, claude: null,
    codex: { model: "gpt-5.5-codex", sandbox: "workspace-write", approval_policy: "on-request", developer_instructions: "be careful", config: { sandbox_workspace_write: { network_access: true } } },
    platform_tools: [{ name: "complete_task", description: "Finish", blocking: false, input_schema: { type: "object", required: ["task_id", "summary"], properties: { task_id: { type: "string" }, summary: { type: "string" } } } }],
    env: { LANG: "C.UTF-8" },
  };
}

async function startCodex() {
  logFile = join(process.env.TMPDIR ?? "/tmp", `fake-codex-${process.pid}-${Date.now()}.jsonl`);
  process.env.FAKE_CODEX_LOG = logFile;
  h = await startHarness({ codexCommand: [process.execPath, FAKE], passEnv: ["FAKE_CODEX_LOG"] });
  return () => readFileSync(logFile, "utf8").trim().split("\n").map((l) => JSON.parse(l) as { method: string; params: Record<string, any> });
}

describe("codex sessions over app-server", () => {
  it("adds the plugins' MCP servers to the thread config, pointing into the written plugin", async () => {
    const calls = await startCodex();
    const plugins = [{ name: "tinyplug", version: 4, files: [{ path: ".claude-plugin/plugin.json", content: '{"name":"tinyplug"}' }, { path: "s.mjs", content: "//" }],
      mcp_servers: { calc: { type: "stdio", command: "node", args: ["${CLAUDE_PLUGIN_ROOT}/s.mjs"] } } }];
    h!.console.command("session.open", { ...codexOpen("s_P1"), plugins });
    await h!.console.waitType("session.opened");
    const servers = calls().find((c) => c.method === "thread/start")!.params.config.mcp_servers;
    const dir = join(h!.opts.root, "agent-plugins", "p1", "3", "dev-1", "tinyplug@4");
    expect(servers.plugin_tinyplug_calc).toEqual({ command: "node", args: [join(dir, "s.mjs")] });
    expect(readFileSync(join(dir, "s.mjs"), "utf8")).toBe("//");
    expect(servers.platform.url).toMatch(/^http:/);
  });

  it("gives a thread with remote servers AT_SSH_CONFIG and the platform bin through shell_environment_policy.set", async () => {
    const calls = await startCodex();
    h!.console.command("session.open", { ...codexOpen("s_S1"), git_credentials: true, ssh_servers: [{ name: "prod" }] });
    await h!.console.waitType("session.opened");
    const p = calls().find((c) => c.method === "thread/start")!.params;
    const set = p.config.shell_environment_policy.set as Record<string, string>;
    if (!h!.console.ofType("hello")[0]!.body.ssh_client) return expect(set.AT_SSH_CONFIG).toBeUndefined();
    expect(set.AT_SSH_CONFIG).toMatch(/s_S1\/ssh_config$/);
    expect(set.PATH.split(":")[0]).toBe(join(h!.opts.platformDir, "bin"));
    expect(set.SSH_AUTH_SOCK).toBeUndefined();
    for (const v of Object.values(set)) expect(v).not.toMatch(/PRIVATE KEY|cert-v01|test-token/);
    expect(p.developerInstructions).toBe("be careful");
  });

  it("starts a thread with the loopback platform MCP config and runs a turn", async () => {
    const calls = await startCodex();
    h!.console.command("session.open", codexOpen("s_X1"));
    const opened = await h!.console.waitType("session.opened");
    expect(opened.body).toMatchObject({ codex_thread_id: "th_1", init: { tools: ["mcp__platform__complete_task"], mcp_servers: [{ name: "platform", status: "connected" }] } });
    const startParams = calls().find((c) => c.method === "thread/start")!.params;
    expect(startParams).toMatchObject({ model: "gpt-5.5-codex", sandbox: "workspace-write", approvalPolicy: "on-request", developerInstructions: "be careful" });
    expect(startParams.config.mcp_servers.platform).toMatchObject({ default_tools_approval_mode: "approve", tool_timeout_sec: 86400 });
    expect(startParams.config.mcp_servers.platform.url).toMatch(/^http:\/\/127\.0\.0\.1:\d+\/mcp\/s_X1\/[A-Za-z0-9_-]{43}$/);
    expect(startParams.config.sandbox_workspace_write).toEqual({ network_access: true });
    h!.console.command("session.release", { session_id: "s_X1", open_gen: 1 });
    h!.console.command("session.send", { session_id: "s_X1", msg_id: "m_c1", text: "hello codex" });
    const d = await h!.console.waitType("session.delivered", (b) => b.msg_id === "m_c1");
    expect(d.body.turn_id).toMatch(/^t_turn_/);
    const text = await h!.console.waitType("session.event", (b) => b.kind === "text" && b.final);
    expect(text.body.text).toBe("echo: hello codex");
    // the agentMessage streams as session.text_delta; its text event and the final text name the same segment
    const deltas = h!.console.ofType("session.text_delta").map((f) => f.body);
    expect(deltas.map((b) => [b.seq, b.text])).toEqual([[0, "echo: hel"], [1, "lo codex"]]); // one frame per agentMessage/delta
    const segment = `${d.body.turn_id}:0`;
    expect(deltas.every((b) => b.segment_id === segment)).toBe(true);
    const texts = h!.console.ofType("session.event").filter((f) => f.body.kind === "text").map((f) => [f.body.final, f.body.segment_id]);
    expect(texts).toEqual([[false, segment], [true, segment]]);
    expect(calls().find((c) => c.method === "turn/start")!.params.input[0].text).toBe("<!-- m_c1 -->\nhello codex");
    await h!.console.waitType("session.state", (b) => b.state === "active" && b.session_id === "s_X1");
  });

  it("leaves an empty model out of thread/start so Codex picks its own default, and reports that model", async () => {
    const calls = await startCodex();
    const open = codexOpen("s_XE");
    h!.console.command("session.open", { ...open, codex: { ...open.codex, model: "" } });
    const opened = await h!.console.waitType("session.opened");
    expect(opened.body.init.model).toBe("fake-codex-default");
    expect("model" in calls().find((c) => c.method === "thread/start")!.params).toBe(false);
    h!.console.command("session.release", { session_id: "s_XE", open_gen: 1 });
    h!.console.command("session.send", { session_id: "s_XE", msg_id: "m_e1", text: "hi" });
    expect((await h!.console.waitType("session.event", (b) => b.kind === "turn_ended")).body.model).toBe("fake-codex-default");
  });

  it("runs the next turn with the model set by session.set_mode and reports it", async () => {
    const calls = await startCodex();
    h!.console.command("session.open", codexOpen("s_XM"));
    await h!.console.waitType("session.opened");
    h!.console.command("session.release", { session_id: "s_XM", open_gen: 1 });
    h!.console.command("session.send", { session_id: "s_XM", msg_id: "m_x1", text: "one" });
    expect((await h!.console.waitType("session.event", (b) => b.kind === "turn_ended")).body.model).toBe("gpt-5.5-codex");
    h!.console.command("session.set_mode", { session_id: "s_XM", model: "gpt-mini-x" });
    h!.console.command("session.send", { session_id: "s_XM", msg_id: "m_x2", text: "two" });
    await h!.console.waitType("session.event", (b) => b.kind === "turn_ended" && b.model === "gpt-mini-x");
    const turns = calls().filter((c) => c.method === "turn/start");
    expect(turns.map((t) => t.params.model)).toEqual([undefined, "gpt-mini-x"]);
  });

  it("lists the models and runs the next turn with the mode and effort set by session.set_mode", async () => {
    const calls = await startCodex();
    const xc = codexOpen("s_XC");
    h!.console.command("session.open", { ...xc, codex: { ...xc.codex, config: { sandbox_workspace_write: { network_access: true, writable_roots: ["projects/p1/repos/o__r/.git"] } } } });
    const opened = await h!.console.waitType("session.opened");
    expect(opened.body.init.models).toEqual([{ id: "gpt-5.5-codex", name: "GPT-5.5 Codex", efforts: ["low", "medium", "high"], default_effort: "medium", default: true }]);
    h!.console.command("session.release", { session_id: "s_XC", open_gen: 1 });
    h!.console.command("session.set_mode", { session_id: "s_XC", permission_mode: "auto", effort: "high", request_id: "rc1" });
    expect((await h!.console.waitType("session.mode_set")).body).toMatchObject({ ok: true, permission_mode: "auto", effort: "high", applies: "next_turn" });
    h!.console.command("session.send", { session_id: "s_XC", msg_id: "m_xc1", text: "one" });
    await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    h!.console.command("session.set_mode", { session_id: "s_XC", permission_mode: "bypassPermissions", request_id: "rc2" });
    await h!.console.waitType("session.mode_set", (b) => b.request_id === "rc2");
    h!.console.command("session.send", { session_id: "s_XC", msg_id: "m_xc2", text: "two" });
    await h!.console.waitFor(() => h!.console.ofType("session.event").filter((e) => e.body.kind === "turn_ended").length >= 2, 5000, "second turn");
    const turns = calls().filter((c) => c.method === "turn/start").map((t) => t.params);
    expect(turns[0]).toMatchObject({ approvalPolicy: "on-request", approvalsReviewer: "auto_review", effort: "high", sandboxPolicy: { type: "workspaceWrite", networkAccess: true } });
    const roots = turns[0].sandboxPolicy.writableRoots as string[];
    expect(roots).toHaveLength(1);
    expect(roots[0]).toMatch(/^\/.*\/projects\/p1\/repos\/o__r\/\.git$/);
    expect(roots[0].includes("/threads/3/")).toBe(false);
    expect("sandbox" in turns[0]).toBe(false);
    expect(turns[1]).toMatchObject({ approvalPolicy: "never", approvalsReviewer: "user", effort: "high", sandboxPolicy: { type: "dangerFullAccess" } });
  });

  it("forwards command approvals and platform tool calls", async () => {
    await startCodex();
    h!.console.command("session.open", codexOpen("s_X2"));
    await h!.console.waitType("session.opened");
    h!.console.command("session.release", { session_id: "s_X2", open_gen: 1 });
    h!.console.command("session.send", { session_id: "s_X2", msg_id: "m_c2", text: "please approve" });
    const req = await h!.console.waitType("approval.request");
    expect(req.body).toMatchObject({ source: "codex_command", tool_name: "shell", input: { command: "rm -rf build" }, tool_use_id: "item_1" });
    expect(sessionRecord(h!, "s_X2").cut).toEqual({ tool: "shell", input_digest: "rm -rf build" });
    h!.console.command("approval.resolve", { approval_id: req.body.approval_id, decision: "allow_always", decided_by: "user:1" });
    expect((await h!.console.waitType("session.event", (b) => b.kind === "text" && b.final)).body.text).toBe("decision: acceptForSession");
    await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    h!.console.command("session.send", { session_id: "s_X2", msg_id: "m_c3", text: "use the tool" });
    const call = await h!.console.waitType("tool.call");
    expect(call.body).toMatchObject({ tool: "complete_task", args: { task_id: "t3", summary: "codex done" } });
    h!.console.command("tool.result", { session_id: "s_X2", call_id: call.body.call_id, ok: true, content: [{ type: "text", text: "recorded" }] });
    await h!.console.waitType("session.event", (b) => b.kind === "text" && b.final && b.text === "tool: recorded");
  });

  it("reports resume_failed when the thread cannot be resumed", async () => {
    await startCodex();
    h!.console.command("session.open", codexOpen("s_X3", { codex_thread_id: "th_missing" }));
    const opened = await h!.console.waitType("session.opened");
    expect(opened.body).toMatchObject({ resume_failed: true });
  });

  it("resumes a thread app-server does not know by its rollout path when the file is here (a moved session)", async () => {
    const calls = await startCodex();
    const dir = join(h!.opts.codexHome, "sessions", "2026", "11", "22");
    mkdirSync(dir, { recursive: true });
    writeFileSync(join(dir, "rollout-2026-11-22T10-00-00-th_missing.jsonl"), "{}\n");
    h!.console.command("session.open", codexOpen("s_X4", { codex_thread_id: "th_missing" }));
    const opened = await h!.console.waitType("session.opened");
    expect(opened.body).toMatchObject({ codex_thread_id: "th_missing" });
    expect(opened.body.resume_failed).toBeUndefined();
    const resumes = calls().filter((c) => c.method === "thread/resume");
    expect(resumes.map((c) => c.params.path ?? null)).toEqual([null, join(dir, "rollout-2026-11-22T10-00-00-th_missing.jsonl")]);
  });

  it("rotates the loopback URL on resume and rejects the old one", async () => {
    const calls = await startCodex();
    h!.console.command("session.open", codexOpen("s_X4", { codex_thread_id: "th_9" }));
    await h!.console.waitType("session.opened");
    const url = calls().find((c) => c.method === "thread/resume")!.params.config.mcp_servers.platform.url as string;
    expect((await fetch(url, { method: "POST", headers: { "content-type": "application/json", accept: "application/json, text/event-stream" }, body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/list" }) })).status).toBe(200);
    expect((await fetch(url.replace(/\/[^/]+$/, "/wrong"), { method: "POST" })).status).toBe(404);
    h!.console.command("session.close", { session_id: "s_X4", open_gen: 1 });
    await h!.console.waitType("session.closed");
    expect((await fetch(url, { method: "POST" })).status).toBe(404);
  });
});

describe("codex dedup after a daemon restart", () => {
  it("answers session.delivered without a new turn for a message already in the thread", async () => {
    const calls = await startCodex();
    h!.console.command("session.open", codexOpen("s_X5", { codex_thread_id: "th_5" }));
    await h!.console.waitType("session.opened");
    const rel = h!.console.command("session.release", { session_id: "s_X5", open_gen: 1 });
    await h!.console.waitFor((f) => f.type === "ack" && f.body.seq >= rel.seq!, 5000, "release ack");
    await h!.restart();
    await h!.console.waitFor(() => h!.console.ofType("sessions.report").length === 2, 10_000, "report after restart");
    h!.console.command("session.send", { session_id: "s_X5", msg_id: "m_seen", text: "old" });
    await h!.console.waitType("session.delivered", (b) => b.msg_id === "m_seen");
    expect(calls().filter((c) => c.method === "turn/start")).toEqual([]);
    h!.console.command("session.send", { session_id: "s_X5", msg_id: "m_new", text: "new" });
    await h!.console.waitType("session.event", (b) => b.kind === "text" && b.final && b.text === "echo: new");
  });

  it("steers priority=next into a busy turn (queuing later until turn/completed) and dedups steered messages after a crash", async () => {
    const calls = await startCodex();
    h!.console.command("session.open", codexOpen("s_XN"));
    await h!.console.waitType("session.opened");
    h!.console.command("session.release", { session_id: "s_XN", open_gen: 1 });
    h!.console.command("session.send", { session_id: "s_XN", msg_id: "m_t0", text: "use the tool", priority: "next" });
    const d0 = await h!.console.waitType("session.delivered", (b) => b.msg_id === "m_t0");
    const call = await h!.console.waitType("tool.call", (b) => b.session_id === "s_XN");

    // While the turn is busy on the tool call: priority=next steers at once; priority=later waits.
    h!.console.command("session.send", { session_id: "s_XN", msg_id: "m_next", text: "[Agent a3 · completed] summary", priority: "next", kind: "system" });
    h!.console.command("session.send", { session_id: "s_XN", msg_id: "m_later", text: "deferred note", priority: "later", kind: "system" });
    const dNext = await h!.console.waitType("session.delivered", (b) => b.msg_id === "m_next");
    const dLater = await h!.console.waitType("session.delivered", (b) => b.msg_id === "m_later");
    expect(dNext.body.turn_id).toBe(d0.body.turn_id);
    expect(dLater.body.turn_id).toBe(d0.body.turn_id);
    const steers = calls().filter((c) => c.method === "turn/steer");
    expect(steers).toHaveLength(1);
    expect(steers[0]!.params).toMatchObject({
      threadId: "th_1",
      clientUserMessageId: "m_next",
      input: [{ type: "text", text: "<!-- m_next -->\n[Agent a3 · completed] summary" }],
    });
    expect(calls().filter((c) => c.method === "turn/start")).toHaveLength(1);

    // Finish the turn normally: m_later now starts a second turn, and held/pushed is cleared afterwards.
    const snapshot = readFileSync(join(h!.opts.stateDir, "sessions", "s_XN.json"), "utf8");
    h!.console.command("tool.result", { session_id: "s_XN", call_id: call.body.call_id, ok: true, content: [{ type: "text", text: "ok" }] });
    await h!.console.waitFor(() => h!.console.ofType("session.event").filter((f) => f.body.session_id === "s_XN" && f.body.kind === "turn_ended").length === 2, 5000, "both turns ended");
    const starts = calls().filter((c) => c.method === "turn/start");
    expect(starts).toHaveLength(2);
    expect(starts[1]!.params.input[0].text).toBe("<!-- m_later -->\ndeferred note");

    // Simulate a daemon killed before the steered turn ended (snapshot still holds m_next in held):
    // thread/read already has <!-- m_next -->, so restarting must not re-send m_next.
    const countBefore = calls().filter((c) => c.method === "turn/start" || c.method === "turn/steer").length;
    await h!.daemon.stop();
    writeFileSync(join(h!.opts.stateDir, "sessions", "s_XN.json"), snapshot);
    const framesBefore = h!.console.frames.length;
    h!.daemon = new Daemon(h!.opts);
    await h!.daemon.start();
    await h!.console.waitFor((f) => f.type === "sessions.report" && h!.console.frames.indexOf(f) >= framesBefore, 10_000, "report after killed restart");
    await new Promise((r) => setTimeout(r, 300));
    expect(calls().filter((c) => c.method === "turn/start" || c.method === "turn/steer")).toHaveLength(countBefore);
  });
});

describe("codex error mapping", () => {
  it("reports 401s once as auth_failed and drops other transient retries", async () => {
    const { errorNotification } = await import("../src/sessions/codex/mapper.js");
    expect(errorNotification({ message: "Reconnecting... 2/5", codexErrorInfo: { responseStreamDisconnected: { httpStatusCode: 401 } }, additionalDetails: "401 Unauthorized" }, true)).toMatchObject({ kind: "error", code: "auth_failed" });
    expect(errorNotification({ message: "Reconnecting... 1/5", codexErrorInfo: { responseStreamDisconnected: { httpStatusCode: 502 } } }, true)).toBeNull();
    expect(errorNotification({ message: "limit", codexErrorInfo: "usageLimitExceeded" }, false)).toMatchObject({ kind: "rate_limited" });
    expect(errorNotification({ message: "boom", codexErrorInfo: "other" }, false)).toMatchObject({ kind: "error", code: "protocol" });
  });
});

describe("codex context management", () => {
  it("sets the auto-compact token limit, reports context use and compacts on session.compact", async () => {
    const calls = await startCodex();
    h!.console.command("session.open", { ...codexOpen("s_XC"), context: { compact_at_tokens: 480000 } });
    await h!.console.waitType("session.opened");
    expect(calls().find((c) => c.method === "thread/start")!.params.config.model_auto_compact_token_limit).toBe(480000);
    h!.console.command("session.release", { session_id: "s_XC", open_gen: 1 });
    h!.console.command("session.send", { session_id: "s_XC", msg_id: "m_c1", text: "hello", priority: "next", kind: "task", anchor: "[任务锚点 t5] 限流" });
    const ended = await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    expect(ended.body.context).toEqual({ used_tokens: 12000, max_tokens: 272000 });
    h!.console.command("session.compact", { session_id: "s_XC", open_gen: 1, compact_id: "cp_1", instructions: "ignored by codex" });
    const done = await h!.console.waitType("session.compacted");
    expect(done.body).toEqual({ session_id: "s_XC", open_gen: 1, compact_id: "cp_1", ok: true, context: { used_tokens: 3000, max_tokens: 272000 } });
    expect(calls().filter((c) => c.method === "thread/compact/start").map((c) => c.params)).toEqual([{ threadId: "th_1" }]);
    expect(calls().some((c) => c.method === "turn/steer")).toBe(false); // the console's compaction drops the anchor
  });

  it("passes the threshold on thread/resume too, and nothing without one", async () => {
    const calls = await startCodex();
    h!.console.command("session.open", { ...codexOpen("s_XR", { codex_thread_id: "th_9" }), context: { compact_at_tokens: 300000 } });
    await h!.console.waitType("session.opened");
    expect(calls().find((c) => c.method === "thread/resume")!.params.config.model_auto_compact_token_limit).toBe(300000);
    h!.console.command("session.open", codexOpen("s_XN"));
    await h!.console.waitType("session.opened", (b) => b.session_id === "s_XN");
    expect(calls().find((c) => c.method === "thread/start")!.params.config).not.toHaveProperty("model_auto_compact_token_limit");
  });

  it("steers the task anchor into the turn once after the runtime compacted by itself", async () => {
    const calls = await startCodex();
    h!.console.command("session.open", codexOpen("s_XA"));
    await h!.console.waitType("session.opened");
    h!.console.command("session.release", { session_id: "s_XA", open_gen: 1 });
    h!.console.command("session.send", { session_id: "s_XA", msg_id: "m_a1", text: "autocompact please", priority: "next", kind: "task", anchor: "[任务锚点 t7] 拆分模块" });
    await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    const steers = calls().filter((c) => c.method === "turn/steer");
    expect(steers).toHaveLength(1);
    expect(steers[0]!.params.input[0].text).toContain("[任务锚点 t7] 拆分模块");
    expect(h!.console.ofType("session.event").filter((f) => f.body.kind === "compacting").map((f) => f.body.on)).toEqual([true, false]);
  });

  it("drops the anchor when it cannot be steered into the turn (never a turn of its own)", async () => {
    const calls = await startCodex();
    h!.console.command("session.open", codexOpen("s_XS"));
    await h!.console.waitType("session.opened");
    h!.console.command("session.release", { session_id: "s_XS", open_gen: 1 });
    h!.console.command("session.send", { session_id: "s_XS", msg_id: "m_s1", text: "steerfail autocompact", priority: "next", kind: "task", anchor: "[任务锚点 t8] 迁移" });
    await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    await new Promise((r) => setTimeout(r, 200));
    expect(calls().filter((c) => c.method === "turn/steer")).toHaveLength(1);
    expect(calls().filter((c) => c.method === "turn/start")).toHaveLength(1);
  });

  it("does not end session.compact at the turn of a message that came in meanwhile", async () => {
    const calls = await startCodex();
    h!.console.command("session.open", codexOpen("s_XR"));
    await h!.console.waitType("session.opened");
    h!.console.command("session.release", { session_id: "s_XR", open_gen: 1 });
    h!.console.command("session.send", { session_id: "s_XR", msg_id: "m_r1", text: "hello", priority: "next", kind: "task" });
    await h!.console.waitType("session.event", (b) => b.kind === "turn_ended");
    h!.console.command("session.compact", { session_id: "s_XR", open_gen: 1, compact_id: "cp_r" });
    await h!.console.waitFor(() => calls().some((c) => c.method === "thread/compact/start"), 5000, "compact start");
    h!.console.command("session.send", { session_id: "s_XR", msg_id: "m_r2", text: "quick one", priority: "next", kind: "mail" });
    const done = await h!.console.waitType("session.compacted");
    expect(done.body).toMatchObject({ compact_id: "cp_r", ok: true, context: { used_tokens: 3000 } });
    expect(h!.console.ofType("session.event").filter((f) => f.body.kind === "turn_ended")).toHaveLength(3);
  });
});
