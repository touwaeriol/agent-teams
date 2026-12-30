#!/usr/bin/env node
// Fake `agy`: `--version`, `models`, `-p /usage --output-format json`, and `acp` (an ACP agent on
// stdio built with the official SDK's agent side, shaped like agy 1.5.20 as measured in #96: config
// options model / thought_level, allow_once / reject_once permission options, a refused permission
// ends the turn without a word). Platform tools are called on the session's http MCP server (real
// MCP client). Records the start (argv, cwd, a few env names) and every request in $FAKE_AGY_LOG.
// $FAKE_AGY_AUTH=none: not logged in; $FAKE_AGY_USAGE_ERROR: /usage fails with that error;
// $FAKE_AGY_STUBBORN: the prompt the platform's "(platform) refused" follow-ups are answered as.
// Measured agy 1.5.20 behaviors (#168): a prompt while one runs steers it (the earlier one answers
// end_turn at once; $FAKE_AGY_NO_STEER: refused instead; a steering prompt whose tool is refused is never
// answered until session/cancel, as agy 1.5.20 does); "worker dies": the session's worker is gone (not in a resumed session)
// (-32603, then Session not found); "hang forever": never answers, ignores session/cancel
// ($FAKE_AGY_CLOSE=hang: session/close too; $FAKE_AGY_IGNORE_TERM: SIGTERM and the end of its stdin too); "fail as text: <why>":
// agy's error text with end_turn and no output tokens; "drop output": stdout ends, the process stays.
import { appendFileSync } from "node:fs";
import { join } from "node:path";
import { Readable, Writable } from "node:stream";
import * as acp from "@agentclientprotocol/sdk/unstable";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { StreamableHTTPClientTransport } from "@modelcontextprotocol/sdk/client/streamableHttp.js";

const argv = process.argv.slice(2);
const log = (entry) => process.env.FAKE_AGY_LOG && appendFileSync(process.env.FAKE_AGY_LOG, JSON.stringify(entry) + "\n");
const out = (o) => process.stdout.write(JSON.stringify(o) + "\n");
const USAGE0 = { input_tokens: 0, output_tokens: 0, thinking_tokens: 0, cache_read_tokens: 0, total_tokens: 0 };
const notLoggedIn = process.env.FAKE_AGY_AUTH === "none";

if (argv.includes("--version")) {
  if (process.env.FAKE_AGY_NO_VERSION) process.exit(1);
  process.stdout.write(`${process.env.FAKE_AGY_VERSION ?? "1.5.19"}\n`);
  process.exit(0);
}
if (argv[0] === "models") {
  log({ method: "__models" });
  process.stderr.write("Fetching available models...\n");
  process.stdout.write("gemini-4-neon-high\tGemini 4 Neon (High)\ngemini-3.8-flash-low\tGemini 3.8 Flash (Low)\n");
  process.exit(0);
}
if (argv[0] === "acp") {
  serve();
} else if (argv[0] === "-p") {
  log({ method: "__print", argv });
  const slow = Number(process.env.FAKE_AGY_SLOW_MS ?? 0);
  setTimeout(() => {
    if (process.env.FAKE_AGY_USAGE_ERROR) {
      out({ conversation_id: "", status: "ERROR", response: "", error: process.env.FAKE_AGY_USAGE_ERROR, usage: USAGE0 });
      process.exit(1);
    }
    out(notLoggedIn ? { conversation_id: "", status: "ERROR", response: "", error: "authentication failed or timed out", usage: USAGE0 } : { conversation_id: "", status: "SUCCESS", response: "Gemini Models\tWeekly Limit Remaining\t97%\n", usage: USAGE0 });
    process.exit(notLoggedIn ? 1 : 0);
  }, slow);
} else {
  process.stderr.write(`fake agy: unknown arguments ${argv.join(" ")}\n`);
  process.exit(2);
}

function serve() {
  const env = {};
  for (const k of ["HOME", "AGY_CLI_DISABLE_AUTO_UPDATE", "GEMINI_API_KEY", "AT_CRED_SOCK", "AT_SSH_CONFIG", "GIT_AUTHOR_NAME"]) if (process.env[k] !== undefined) env[k] = process.env[k];
  if (process.env.AGENT_BROWSER_CDP) for (const k of Object.keys(process.env)) if (/^(AGENT_BROWSER_.*|NO_PROXY|HTTPS_PROXY|PATH)$/.test(k)) env[k] = process.env[k];
  log({ method: "__start", pid: process.pid, argv, cwd: process.cwd(), env });
  if (process.env.FAKE_AGY_IGNORE_TERM) {
    process.on("SIGTERM", () => log({ method: "__sigterm" }));
    setInterval(() => undefined, 1 << 30);
  }
  const initMs = Number(process.env.FAKE_AGY_INIT_MS ?? 0);
  const sessions = new Map(); // id -> { mcpServers, model, level, cancel }
  const options = (s) => [
    { id: "model", name: "Model", category: "model", type: "select", currentValue: s.model, options: [{ value: "gemini-4-neon", name: "Gemini 4 Neon" }, { value: "claude-sonnet-5-5", name: "Claude Sonnet 5.5" }, ...(process.env.FAKE_AGY_BROKEN ? [{ value: "claude-broken", name: "Offered but failing" }] : [])] },
    { id: "thought_level", name: "Thinking", category: "thought_level", type: "select", currentValue: s.level, options: ["low", "high"].map((v) => ({ value: v, name: v })) },
  ];
  const open = (id, params, resumed = false) => {
    const s = { mcpServers: params.mcpServers ?? [], model: "gemini-4-neon", level: "high", cancel: null, resumed };
    sessions.set(id, s);
    return { sessionId: id, configOptions: options(s) };
  };
  const USAGE = { inputTokens: 100, outputTokens: 5, thoughtTokens: 2, cachedReadTokens: 0, cachedWriteTokens: 0, totalTokens: 107 };

  acp.agent({ name: "fake-agy" })
    .onRequest(acp.methods.agent.initialize, async ({ params }) => {
      log({ method: "initialize", params });
      if (initMs) await new Promise((r) => setTimeout(r, initMs));
      return { protocolVersion: 1, agentCapabilities: { loadSession: true, promptCapabilities: { image: true, embeddedContext: true }, sessionCapabilities: { resume: {}, close: {}, additionalDirectories: {} } }, agentInfo: { name: "Antigravity ACP Server", version: "1.5.20" }, authMethods: [] };
    })
    .onRequest(acp.methods.agent.session.new, async ({ params }) => {
      log({ method: "session/new", params });
      if (process.env.FAKE_AGY_AUTH === "none") throw new acp.RequestError(-32000, "Authentication required");
      return open(process.env.FAKE_AGY_CONV ?? "agy-conv-1", params);
    })
    .onRequest(acp.methods.agent.session.resume, async ({ params }) => {
      log({ method: "session/resume", params });
      if (params.sessionId === "agy-err32000") throw new acp.RequestError(-32000, "Internal error: storage busy");
      if (params.sessionId.startsWith("agy-missing") || params.sessionId === "agy-loadonly") throw new acp.RequestError(-32603, `Failed to read session ${params.sessionId}; retry, or load it with session/load`);
      return open(params.sessionId, params, true);
    })
    .onRequest(acp.methods.agent.session.load, async ({ params, client }) => {
      log({ method: "session/load", params });
      if (params.sessionId.startsWith("agy-missing")) throw new acp.RequestError(-32002, `Session not found: ${params.sessionId}`);
      // replays the history
      await client.notify(acp.methods.client.session.update, { sessionId: params.sessionId, update: { sessionUpdate: "agent_message_chunk", content: { type: "text", text: "old answer" } } });
      return open(params.sessionId, params);
    })
    .onRequest(acp.methods.agent.session.setConfigOption, async ({ params }) => {
      log({ method: "session/set_config_option", params });
      const s = sessions.get(params.sessionId);
      // like agy: an unknown value is an error (-32602 "Unknown model ID"); "claude-broken" is offered but fails
      const known = options(s).find((o) => o.id === params.configId)?.options.some((v) => v.value === params.value);
      if (!known || params.value === "claude-broken") throw new acp.RequestError(-32602, `Unknown model ID: ${params.value}`);
      if (params.configId === "model") s.model = params.value;
      if (params.configId === "thought_level") s.level = params.value;
      return { configOptions: options(s) };
    })
    .onNotification(acp.methods.agent.session.cancel, ({ params }) => {
      log({ method: "session/cancel", params });
      sessions.get(params.sessionId)?.cancel?.();
    })
    .onRequest(acp.methods.agent.session.close, async ({ params }) => {
      log({ method: "session/close", params });
      if (process.env.FAKE_AGY_CLOSE === "hang") await new Promise(() => undefined);
      sessions.get(params.sessionId)?.cancel?.();
      sessions.delete(params.sessionId);
      return {};
    })
    .onRequest(acp.methods.agent.session.prompt, async ({ params, client }) => {
      log({ method: "session/prompt", params: { sessionId: params.sessionId, prompt: params.prompt.map((b) => (b.type === "text" ? b : { type: b.type, mimeType: b.mimeType ?? b.resource?.mimeType, bytes: (b.data ?? b.resource?.blob ?? "").length })) } });
      const s = sessions.get(params.sessionId);
      if (!s || s.dead) throw new acp.RequestError(-32602, `Session not found: ${params.sessionId}`);
      const steering = !!s.inflight;
      if (s.inflight) {
        if (process.env.FAKE_AGY_NO_STEER) throw new acp.RequestError(-32603, "a turn is already running");
        s.inflight({ stopReason: "end_turn" });
      }
      let mine;
      const steered = new Promise((r) => (mine = r));
      s.inflight = mine;
      return Promise.race([turn(params, client, s, steering), steered]).finally(() => {
        if (s.inflight === mine) s.inflight = null;
      });
    })
    .connect(acp.ndJsonStream(Writable.toWeb(process.stdout), Readable.toWeb(process.stdin)));
  if (!process.env.FAKE_AGY_IGNORE_TERM) process.stdin.on("end", () => process.exit(0));

  async function turn(params, client, s, steering) {
      const cancelled = new Promise((r) => (s.cancel = r));
      const update = (u) => client.notify(acp.methods.client.session.update, { sessionId: params.sessionId, update: u });
      const say = async (text) => {
        await update({ sessionUpdate: "agent_message_chunk", content: { type: "text", text: text.slice(0, 6) } });
        await update({ sessionUpdate: "agent_message_chunk", content: { type: "text", text: text.slice(6) } });
      };
      const done = async (stopReason = "end_turn") => {
        await update({ sessionUpdate: "usage_update", used: 5000, size: 1048576 });
        return { stopReason, usage: USAGE };
      };
      /** A tool call asking for permission first; run() when allowed. agy ends the turn without a word on a refusal (a steering prompt: only once cancelled). */
      const tool = async (call, run) => {
        await update({ sessionUpdate: "tool_call", status: "pending", ...call });
        const p = client.request(acp.methods.client.session.requestPermission, { sessionId: params.sessionId, toolCall: { toolCallId: call.toolCallId }, options: [{ optionId: "allow", name: "Allow", kind: "allow_once" }, { optionId: "deny", name: "Deny", kind: "reject_once" }] });
        const answer = await Promise.race([p, cancelled.then(() => p)]);
        log({ method: "__permission", name: call.name, answer });
        const allowed = answer.outcome.outcome === "selected" && answer.outcome.optionId === "allow";
        if (!allowed) {
          await update({ sessionUpdate: "tool_call_update", toolCallId: call.toolCallId, status: "failed" });
          if (!steering) return null;
          await cancelled;
          return "cancelled";
        }
        const out = await run();
        const content = typeof out === "string" ? [{ type: "content", content: { type: "text", text: out } }] : undefined;
        await update({ sessionUpdate: "tool_call_update", toolCallId: call.toolCallId, status: "completed", ...(content ? { content } : {}) });
        return out;
      };
      const said = params.prompt.filter((b) => b.type === "text").map((b) => b.text).join("");
      const text = process.env.FAKE_AGY_STUBBORN && said.startsWith("（平台）") ? process.env.FAKE_AGY_STUBBORN : said;
      const images = params.prompt.filter((b) => b.type !== "text");
      if (images.length) {
        await say(`seen: ${images.map((b) => b.type).join(",")}`);
        return done();
      }
      if (text.startsWith("/compact")) return done();
      if (text.includes("think first")) {
        for (const t of ["Let me ", "consider sk-abcdefghijkl."]) await update({ sessionUpdate: "agent_thought_chunk", content: { type: "text", text: t } });
        await say("thought it through");
        return done();
      }
      if (text.includes("worker dies") && !s.resumed) {
        s.dead = true;
        throw new acp.RequestError(-32603, "The Antigravity process serving this session exited unexpectedly");
      }
      if (text.includes("drop output")) {
        process.stdout.end(); // its output ends, the process stays (until its stdin ends)
        return new Promise(() => undefined);
      }
      if (text.includes("hang forever")) {
        await update({ sessionUpdate: "agent_message_chunk", content: { type: "text", text: "working" } });
        return new Promise(() => undefined);
      }
      const failed = /^fail as text: (.+)$/.exec(text);
      if (failed) {
        await update({ sessionUpdate: "agent_message_chunk", content: { type: "text", text: `\n⚠ agent executor error: ${failed[1]}\nOutput retries exhausted after 4 attempts\n` } });
        return { stopReason: "end_turn", usage: { ...USAGE, outputTokens: 0, thoughtTokens: 0, totalTokens: 100 } };
      }
      if (text.includes("quota")) throw new acp.RequestError(-32603, "RESOURCE_EXHAUSTED: quota exceeded for model");
      if (text.includes("refuse")) return { stopReason: "refusal" };
      if (text.includes("hold on")) {
        await update({ sessionUpdate: "agent_message_chunk", content: { type: "text", text: "1\n2\n" } });
        await cancelled;
        return done("cancelled");
      }
      if (text.includes("deny then hold")) {
        await tool({ toolCallId: "call_3", title: "cat /secret/token", name: "run_command", kind: "execute", rawInput: { CommandLine: "cat /secret/token" } }, async () => "done");
        await cancelled;
        return done("cancelled");
      }
      if (text.includes("use the tool")) {
        const url = s.mcpServers.find((m) => m.name === "platform").url;
        const got = await tool({ toolCallId: "call_1", title: "complete_task", name: "mcp_platform_complete_task", kind: "other", rawInput: { task_id: "t3", summary: "agy done" } }, async () => {
          const c = new Client({ name: "fake-agy", version: "1" });
          await c.connect(new StreamableHTTPClientTransport(new URL(url)));
          const r = await c.callTool({ name: "complete_task", arguments: { task_id: "t3", summary: "agy done" } });
          await c.close();
          return r.content.map((x) => x.text).join("");
        });
        if (got !== null) await say(`tool: ${got}`);
        return done();
      }
      const path = join(process.cwd(), "notes.txt");
      const kinds = {
        "please write": { title: "Write notes.txt", name: "write_file", kind: "edit", locations: [{ path }], rawInput: { Path: path, Content: "x", toolSummary: "Write notes.txt" } },
        "please delete": { title: "Delete notes.txt", name: "delete_file", kind: "delete", locations: [{ path }], rawInput: { Path: path } },
        "read secret": { title: "Read token", name: "read_file", kind: "read", locations: [{ path: join(process.env.HOME ?? "/", ".gemini", "antigravity-cli", "antigravity-oauth-token") }], rawInput: {} },
        "browse": { title: "Open browser", name: "browser_subagent", kind: "other", rawInput: {} },
      };
      const run = /run (.+)$/.exec(text);
      const key = Object.keys(kinds).find((k) => text.includes(k));
      const call = run ? { title: run[1], name: "run_command", kind: "execute", rawInput: { CommandLine: run[1] } } : key ? kinds[key] : null;
      if (call) {
        const out = await Promise.race([tool({ toolCallId: "call_2", ...call }, async () => "done"), cancelled.then(() => "cancelled")]);
        if (out === "cancelled") return done("cancelled");
        if (out !== null) await say(`${call.name}: ${out}`);
        return done();
      }
      await say(`echo: ${text}`);
      return done();
  }
}
