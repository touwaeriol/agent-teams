#!/usr/bin/env node
// Fake `agy` (1.5.19's headless mode as recorded in .project-files/antigravity-native-cli/samples):
// `--version`, `models`, `-p /usage --output-format json`, and `--input-format stream-json
// --output-format stream-json` reading {"event":"user"} lines and writing init / step_update /
// result events. Tool calls go through the PreToolUse hook of the sidecar's .agents/hooks.json
// (run with /bin/sh like agy does) and platform tools through its .agents/mcp_config.json (real MCP
// client). Records the start (argv, cwd, a few env names, the sidecar files) and every message in
// $FAKE_AGY_LOG. $FAKE_AGY_AUTH=none: not logged in; $FAKE_AGY_USAGE_ERROR: /usage fails with that error.
import { spawn } from "node:child_process";
import { appendFileSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { createInterface } from "node:readline";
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
if (process.env.FAKE_AGY_REPLAY && argv.includes("--input-format")) {
  // A recorded agy 1.5.19 stream (test/fixtures/agy): its init at once, the rest after the first user line, exit 1 when it ends with an interrupted result.
  const lines = readFileSync(process.env.FAKE_AGY_REPLAY, "utf8").split("\n").filter(Boolean);
  const [init, ...rest] = lines;
  process.stdout.write(init + "\n");
  createInterface({ input: process.stdin }).once("line", () => {
    for (const l of rest) process.stdout.write(l + "\n");
    if (/"finished_reason":"interrupted"/.test(rest.at(-1) ?? "")) process.exit(1);
  }).on("close", () => process.exit(0));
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
  stream();
}

function flag(name) {
  const i = argv.indexOf(name);
  return i >= 0 ? argv[i + 1] : undefined;
}

function stream() {
  const addDirs = argv.flatMap((a, i) => (a === "--add-dir" ? [argv[i + 1]] : []));
  const sidecar = addDirs[0];
  const read = (p) => { try { return readFileSync(join(sidecar, p), "utf8"); } catch { return null; } };
  const env = {};
  for (const k of ["HOME", "AGY_CLI_DISABLE_AUTO_UPDATE", "GEMINI_API_KEY", "AT_CRED_SOCK", "AT_SSH_CONFIG", "GIT_AUTHOR_NAME"]) if (process.env[k] !== undefined) env[k] = process.env[k];
  const files = { agents: read("AGENTS.md"), mcp: JSON.parse(read(".agents/mcp_config.json") ?? "null"), hooks: JSON.parse(read(".agents/hooks.json") ?? "null") };
  log({ method: "__start", pid: process.pid, argv, cwd: process.cwd(), env, files, settings: flag("--settings") ? JSON.parse(flag("--settings")) : null });
  if (notLoggedIn) {
    process.stderr.write("Error: authentication required. Run 'agy' to log in, then retry.\n");
    out({ event: "result", result: { conversation_id: "", status: "ERROR", response: "", error: "authentication failed or timed out", usage: USAGE0, finished_reason: "error" } });
    process.exit(1);
  }
  let id = flag("--conversation");
  if (id === "agy-missing") {
    process.stderr.write(`warning: conversation "${id}" not found\n`);
    id = undefined;
  }
  id ??= process.env.FAKE_AGY_CONV ?? "agy-conv-1";
  const model = flag("--model");
  // $FAKE_AGY_INIT_MS: a slow start (init comes later), before stdin is read.
  const initMs = Number(process.env.FAKE_AGY_INIT_MS ?? 0);
  if (initMs) Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, initMs);
  out({ event: "init", conversation_id: id, init: { cwd: process.cwd(), tools: ["run_command", "write_file", "call_mcp_tool"], permission_mode: "request-review", ...(model ? { model } : {}) } });

  let step = 0;
  let turns = 0;
  let current = null; // { response }
  // One step_index per step: its ACTIVE and DONE / ERROR updates share it (as agy does).
  const su = (o, index = step++) => out({ event: "step_update", step_update: { conversation_id: id, step_index: index, ...o } });
  const result = (o) => out({ event: "result", result: { conversation_id: id, num_turns: ++turns, duration_seconds: 1, usage: USAGE0, ...o } });
  process.on("SIGINT", () => {
    result({ status: "ERROR", response: current?.response ?? "", error: "interrupted", finished_reason: "interrupted" });
    process.stderr.write("error: interrupted\n");
    process.exit(1);
  });

  async function hook(name, args) {
    const command = files.hooks?.["agent-teams"]?.PreToolUse?.[0]?.hooks?.[0]?.command;
    if (!command) return "allow";
    const payload = { hookEventName: "PreToolUse", toolCall: { name, args, id: `call_${step}` }, conversationId: id, cwd: sidecar, workspacePaths: addDirs.concat(process.cwd()) };
    const r = await new Promise((resolve) => {
      const child = spawn("/bin/sh", ["-c", command], { stdio: ["pipe", "pipe", "inherit"] });
      let o = "";
      child.stdout.on("data", (d) => (o += d));
      child.on("close", (code) => resolve(code === 0 ? o : null));
      child.stdin.end(JSON.stringify(payload));
    });
    log({ method: "__hook", name, args, answer: r });
    return r ? JSON.parse(r).decision : "failed";
  }

  async function tool(name, args, run) {
    const i = step++;
    su({ state: "ACTIVE", step_type: "tool", tool_name: name, tool_info: { name, parameters: args } }, i);
    const decision = await hook(name, args);
    if (decision !== "auto_approve" && decision !== "allow") {
      su({ state: "ERROR", step_type: "tool", tool_name: name, tool_info: { name, parameters: args, error: { type: "TOOL_ERROR", message: `tool call denied by pre-tool hook: ${decision}` } } }, i);
      return `permission: ${decision}`;
    }
    const output = await run();
    su({ state: "DONE", step_type: "tool", tool_name: name, tool_info: { name, parameters: args, output } }, i);
    return `permission: ${decision}`;
  }

  async function platform(toolName, args) {
    const url = files.mcp.mcpServers.platform.serverUrl;
    const client = new Client({ name: "fake-agy", version: "1" });
    await client.connect(new StreamableHTTPClientTransport(new URL(url)));
    const r = await client.callTool({ name: toolName, arguments: args });
    await client.close();
    return r.content.map((c) => c.text).join("");
  }

  const reply = (text) => {
    const i = step++;
    su({ state: "ACTIVE", step_type: "agent_response", text_delta: text.slice(0, 6) }, i);
    su({ state: "DONE", step_type: "agent_response", text_delta: text.slice(6), usage: { input_tokens: 100, output_tokens: 5, thinking_tokens: 2, cache_read_tokens: 0, total_tokens: 105 } }, i);
    result({ status: "SUCCESS", response: text });
  };

  async function turn(text) {
    su({ state: "DONE", step_type: "user_input" });
    current = { response: "" };
    if (text.startsWith("/compact")) {
      su({ state: "DONE", step_type: "system_message" });
      su({ state: "DONE", step_type: "checkpoint", usage: { input_tokens: 50, output_tokens: 10, thinking_tokens: 0, cache_read_tokens: 0, total_tokens: 60 } });
      return result({ status: "SUCCESS", response: "" });
    }
    if (text.includes("quota")) {
      // stderr and stdout are two pipes: $FAKE_AGY_STDERR_LATE_MS writes the AGY_ERROR line after the result.
      const line = 'AGY_ERROR: {"status":"RESOURCE_EXHAUSTED","code":429,"retryable":true}\n';
      const late = Number(process.env.FAKE_AGY_STDERR_LATE_MS ?? 0);
      if (!late) process.stderr.write(line);
      result({ status: "ERROR", response: "", error: "RESOURCE_EXHAUSTED: quota exceeded for model", finished_reason: "error" });
      if (late) setTimeout(() => process.stderr.write(line), late);
      return;
    }
    if (text.includes("forbidden")) return result({ status: "ERROR", response: "", error: "403 PERMISSION_DENIED: the service has been disabled in this account", finished_reason: "error" });
    if (text.includes("softdeny")) {
      const i = step++;
      su({ state: "ACTIVE", step_type: "tool", tool_name: "run_command", tool_info: { name: "run_command", parameters: { CommandLine: "make" } } }, i);
      su({ state: "DONE", step_type: "tool", tool_name: "run_command", tool_info: { name: "run_command", parameters: { CommandLine: "make" } } }, i);
      process.stderr.write('jetski: no output produced — a tool required the "command" permission that headless mode cannot prompt for, so it was auto-denied.\n');
      return result({ status: "SUCCESS", response: "", denied_actions: [{ action: "command", display_name: "Bash" }] });
    }
    if (text.includes("hold")) {
      current.response = "1\n2\n";
      su({ state: "ACTIVE", step_type: "agent_response", text_delta: current.response });
      return new Promise(() => undefined); // until SIGINT
    }
    if (text.includes("use the tool")) {
      let got = "";
      await tool("call_mcp_tool", { ServerName: "platform", ToolName: "complete_task", Arguments: { task_id: "t3", summary: "agy done" } }, async () => (got = await platform("complete_task", { task_id: "t3", summary: "agy done" })));
      return reply(`tool: ${got}`);
    }
    if (text.includes("please write")) return reply(await tool("write_file", { Path: join(process.cwd(), "notes.txt"), Content: "x", Overwrite: true, toolSummary: "Write notes.txt" }, async () => "Created file"));
    if (text.includes("read secret")) return reply(await tool("view_file", { AbsolutePath: join(process.env.HOME ?? "/", ".gemini", "antigravity-cli", "antigravity-oauth-token") }, async () => "token"));
    const read = /^read (\/\S+)$/.exec(text);
    if (read) return reply(await tool("view_file", { AbsolutePath: read[1] }, async () => "content"));
    const run = /run (.+)$/.exec(text);
    if (run) return reply(await tool("run_command", { CommandLine: run[1] }, async () => "ran"));
    return reply(`echo: ${text}`);
  }

  let chain = Promise.resolve();
  createInterface({ input: process.stdin }).on("line", (line) => {
    const msg = JSON.parse(line);
    log({ method: msg.event, content: msg.message?.content });
    if (msg.event !== "user") return out({ event: "result", result: { conversation_id: id, status: "ERROR", response: "", error: `stream input message event "${msg.event}" is not supported yet`, usage: USAGE0 } });
    chain = chain.then(() => turn(String(msg.message.content)));
  }).on("close", () => chain.then(() => process.exit(0)));
}
