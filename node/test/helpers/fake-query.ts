import { appendFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { Client } from "@modelcontextprotocol/sdk/client/index.js";
import { InMemoryTransport } from "@modelcontextprotocol/sdk/inMemory.js";
import type { Options, Query, SDKMessage, SDKUserMessage } from "@anthropic-ai/claude-agent-sdk";

export interface FakeQueryLog {
  options: Options[];
  prompts: string[];
  closed: number;
  interrupts: number;
  modes: string[];
  models?: string[];
  /** applyFlagSettings calls. */
  flags?: Array<Record<string, unknown>>;
  /** What canUseTool answered for Bash ("run …"). */
  permissions?: unknown[];
  /** What PreCompact / SessionStart hooks returned (compaction tests). */
  hooks?: Array<{ event: string; output: unknown }>;
  /** getContextUsage calls by detail (context breakdown tests). */
  contextReads?: string[];
  /** Raw user messages consumed from the streaming prompt queue, with priority and uuid. */
  userMessages?: Array<{ text: string; priority?: SDKUserMessage["priority"]; uuid?: string }>;
}

/**
 * Stand-in for the Agent SDK query(): replies "echo: <text>"; "/compact <instructions>" and
 * "autocompact" compact like SDK 0.3.325 does (hooks, compact_boundary, context shrinks); "use <tool> <json>" calls a
 * platform tool through the real in-process MCP server; "run <command>" asks canUseTool for
 * Bash (after running the PreToolUse hooks) and reports the decision; "bg <ms>" starts a background
 * shell (plus an ambient watcher and a background subagent that talks after the result) and, like
 * Claude Code 2.1.325, opens a turn by itself when the shell ends <ms> later.
 */
export function fakeQueryFactory(log: FakeQueryLog) {
  return (params: { prompt: AsyncIterable<SDKUserMessage>; options: Options }): Query => {
    log.options.push(params.options);
    return new FakeQuery(params.prompt, params.options, log) as unknown as Query;
  };
}

/** initialize's models, shaped like SDK 0.3.325's (an alias row, a default row, a model without auto). */
export const FAKE_MODELS = [
  { value: "default", resolvedModel: "claude-opus-5-5", displayName: "Default (recommended)", description: "Opus 5.5", supportedEffortLevels: ["low", "medium", "high", "xhigh", "max"], supportsAutoMode: true },
  { value: "opus", resolvedModel: "claude-opus-5-5", displayName: "Opus 5.5", description: "For complex work", supportedEffortLevels: ["low", "medium", "high", "xhigh", "max"], supportsAutoMode: true },
  { value: "claude-haiku-x", resolvedModel: "claude-haiku-x", displayName: "Haiku X", description: "", supportedEffortLevels: ["low", "medium", "high"], supportsAutoMode: true },
  { value: "claude-haiku-4-5-20251001", resolvedModel: "claude-haiku-4-5-20251001", displayName: "Haiku 4.5", description: "" },
];

class FakeQuery {
  private out: SDKMessage[] = [];
  private wake: (() => void) | null = null;
  private done = false;
  private client: Client | null = null;
  private readonly sid: string;

  constructor(private readonly prompt: AsyncIterable<SDKUserMessage>, private readonly options: Options, private readonly log: FakeQueryLog) {
    this.sid = options.resume ?? options.sessionId ?? "sid";
    void this.loop();
  }

  async initializationResult() {
    return {
      claude_code_version: "2.1.325-fake", account: {}, agents: [], models: FAKE_MODELS,
      commands: [{ name: "design", description: "Claude Design access", argumentHint: "", builtin: true }, { name: "agent-teams-skills:design", description: "Make HTML prototypes", argumentHint: "" }],
    };
  }

  async mcpServerStatus() {
    const tools = await (await this.mcp()).listTools();
    return [{ name: "platform", status: "connected", tools: tools.tools.map((t) => ({ name: t.name })) }];
  }

  async interrupt() {
    this.log.interrupts++;
    return { still_queued: [] };
  }

  async setPermissionMode(m: string) {
    // Like SDK 0.3.325: auto only for a model with supportsAutoMode.
    const model = this.model ?? this.options.model;
    if (m === "auto" && !FAKE_MODELS.some((x) => (x.value === model || x.resolvedModel === model) && x.supportsAutoMode)) throw new Error("Cannot set permission mode to auto: auto mode unavailable for this model");
    this.log.modes.push(m);
  }

  async applyFlagSettings(s: Record<string, unknown>) {
    (this.log.flags ??= []).push(s);
  }

  private model: string | undefined;
  /** Context use: grows 1000 tokens per prompt, a compaction brings it back to 500. */
  private tokens = 5000;

  async getContextUsage(opts?: { detail?: "summary" | "full" }) {
    (this.log.contextReads ??= []).push(opts?.detail ?? "summary");
    const max = Number(this.options.env?.CLAUDE_CODE_AUTO_COMPACT_WINDOW ?? 200000);
    const full = opts?.detail === "full" ? 100 : 0; // full counts a little differently, like the real CLI
    const messages = Math.max(0, this.tokens - 3000);
    return {
      totalTokens: this.tokens, maxTokens: max, rawMaxTokens: max, percentage: Math.round((this.tokens / max) * 100), gridRows: [],
      model: "claude-fake", isAutoCompactEnabled: true, autoCompactThreshold: max - 33000,
      categories: [
        { id: "system_prompt", name: "System prompt", tokens: 1000, color: "promptBorder", kind: "used" },
        { id: "mcp_tools", name: "MCP tools", tokens: 2000 + full, color: "inactive", kind: "used" },
        { id: "messages", name: "Messages", tokens: messages, color: "purple", kind: "used" },
        { id: "autocompact_buffer", name: "Autocompact buffer", tokens: 33000, color: "inactive", kind: "buffer" },
        { id: "free_space", name: "Free space", tokens: max - this.tokens - 33000, color: "promptBorder", kind: "free" },
        { id: "mcp_tools_deferred", name: "MCP tools (deferred)", tokens: 500, color: "inactive", isDeferred: true, kind: "deferred" },
      ],
      mcpTools: [
        { name: "mcp__platform__complete_task", serverName: "platform", tokens: 1200 + full, isLoaded: true },
        { name: "mcp__platform__set_status", serverName: "platform", tokens: 800, isLoaded: true },
        { name: "mcp__github__search_code", serverName: "github", tokens: 500, isLoaded: false },
      ],
      mcpInstructions: [{ serverName: "platform", tokens: 300 }],
      memoryFiles: [{ path: "/w/CLAUDE.md", type: "Project", tokens: 400 }],
      agents: [], skills: { totalSkills: 1, includedSkills: 1, tokens: 90, skillFrontmatter: [{ name: "design", source: "plugin", tokens: 90 }] },
      apiUsage: null,
    };
  }

  async setModel(m?: string) {
    (this.log.models ??= []).push(m ?? "");
    this.model = m;
  }

  close() {
    this.log.closed++;
    this.done = true;
    this.wake?.();
  }

  private crashed = false;

  async *[Symbol.asyncIterator](): AsyncGenerator<SDKMessage> {
    while (!this.done || this.out.length) {
      if (this.crashed) throw new Error("claude process exited with code 1");
      const m = this.out.shift();
      if (m) yield m;
      else await new Promise<void>((r) => (this.wake = r));
    }
  }

  private push(m: Record<string, unknown>): void {
    this.out.push(m as unknown as SDKMessage);
    this.wake?.();
  }

  private async mcp(): Promise<Client> {
    if (this.client) return this.client;
    const server = (this.options.mcpServers!.platform as unknown as { instance: { connect(t: unknown): Promise<void> } }).instance;
    const [a, b] = InMemoryTransport.createLinkedPair();
    await server.connect(a);
    this.client = new Client({ name: "fake", version: "1" });
    await this.client.connect(b);
    return this.client;
  }

  private async loop(): Promise<void> {
    for await (const msg of this.prompt) {
      if (this.done) return;
      const text = promptText(msg.message.content);
      this.log.prompts.push(text);
      (this.log.userMessages ??= []).push({ text, ...(msg.priority ? { priority: msg.priority } : {}), ...(msg.uuid ? { uuid: msg.uuid } : {}) });
      if (text === "crash" || text === "/compact crash") {
        this.crashed = true;
        this.wake?.();
        return;
      }
      this.transcript({ type: "user", uuid: msg.uuid, message: { role: "user", content: text } });
      this.tokens += 1000;
      this.push({ type: "system", subtype: "init", tools: [...(this.options.tools as string[]), "mcp__platform__complete_task"], session_id: this.sid });
      if (text.startsWith("/compact")) {
        await this.compaction("manual", text.slice("/compact".length).trim() || null);
        this.push({ type: "result", subtype: "success", result: "", is_error: false, num_turns: 0, duration_ms: 5, total_cost_usd: 0, usage: {}, session_id: this.sid });
        continue;
      }
      if (text === "autocompact") await this.compaction("auto", null);
      const bg = /^bg (\d+)$/.exec(text);
      if (bg) {
        this.background(Number(bg[1]), msg.uuid);
        continue;
      }
      const reply = await this.respond(text);
      this.stream(reply);
      this.push({ type: "assistant", message: { model: this.model ?? this.options.model, content: [{ type: "text", text: reply }] }, parent_tool_use_id: null, user_message_uuids: [msg.uuid], session_id: this.sid });
      this.push({ type: "result", subtype: "success", result: reply, is_error: false, num_turns: 1, duration_ms: 5, total_cost_usd: 0, usage: {}, session_id: this.sid });
    }
  }

  /** includePartialMessages: the reply's stream events, in two deltas. */
  private stream(reply: string): void {
    if (!this.options.includePartialMessages) return;
    const half = Math.ceil(reply.length / 2);
    const ev = (event: object) => this.push({ type: "stream_event", event, parent_tool_use_id: null, session_id: this.sid });
    ev({ type: "message_start", message: {} });
    ev({ type: "content_block_start", index: 0, content_block: { type: "text", text: "" } });
    for (const text of [reply.slice(0, half), reply.slice(half)]) ev({ type: "content_block_delta", index: 0, delta: { type: "text_delta", text } });
    ev({ type: "content_block_stop", index: 0 });
  }

  /** The message sequence of a background task (bg-exp-bash.log / bg-exp-agent.log, thread 155). */
  private background(ms: number, uuid: string | undefined): void {
    const watcher = { task_id: "w1", task_type: "monitor", description: "watch", ambient: true };
    const shell = { task_id: "b1", task_type: "local_bash", description: "sleep; echo done" };
    this.push({ type: "system", subtype: "background_tasks_changed", tasks: [watcher, shell], session_id: this.sid });
    this.push({ type: "system", subtype: "task_started", task_id: "b1", description: shell.description, task_type: "local_bash", is_backgrounded: true, session_id: this.sid });
    this.push({ type: "assistant", message: { model: this.options.model, content: [{ type: "text", text: "WAITING" }] }, parent_tool_use_id: null, user_message_uuids: [uuid], session_id: this.sid });
    this.push({ type: "result", subtype: "success", result: "WAITING", is_error: false, num_turns: 1, duration_ms: 5, total_cost_usd: 0, usage: {}, session_id: this.sid });
    this.push({ type: "assistant", message: { model: this.options.model, content: [{ type: "text", text: "subagent chatter" }] }, parent_tool_use_id: "toolu_agent", session_id: this.sid });
    setTimeout(() => {
      if (this.done) return;
      this.push({ type: "system", subtype: "task_updated", task_id: "b1", patch: { status: "completed" }, session_id: this.sid });
      this.push({ type: "system", subtype: "task_notification", task_id: "b1", status: "completed", output_file: "/tmp/b1.output", summary: "done", session_id: this.sid });
      this.push({ type: "system", subtype: "background_tasks_changed", tasks: [watcher], session_id: this.sid });
      this.push({ type: "system", subtype: "init", tools: [...(this.options.tools as string[]), "mcp__platform__complete_task"], session_id: this.sid });
      this.push({ type: "assistant", message: { model: this.options.model, content: [{ type: "text", text: "GOT done" }] }, parent_tool_use_id: null, session_id: this.sid });
      this.push({ type: "result", subtype: "success", result: "GOT done", is_error: false, num_turns: 1, duration_ms: 5, total_cost_usd: 0, usage: {}, session_id: this.sid });
    }, ms);
  }

  /** PreCompact hooks, status compacting, compact_boundary, SessionStart(compact) hooks. */
  private async compaction(trigger: "manual" | "auto", instructions: string | null): Promise<void> {
    await this.runHooks("PreCompact", { trigger, custom_instructions: instructions });
    this.push({ type: "system", subtype: "status", status: "compacting", session_id: this.sid });
    const pre = this.tokens;
    this.tokens = 500;
    this.push({ type: "system", subtype: "compact_boundary", compact_metadata: { trigger, pre_tokens: pre, post_tokens: this.tokens }, session_id: this.sid });
    await this.runHooks("SessionStart", { source: "compact" });
  }

  private async runHooks(event: "PreCompact" | "SessionStart", fields: Record<string, unknown>): Promise<void> {
    for (const m of this.options.hooks?.[event] ?? []) {
      for (const h of m.hooks) {
        const output = await h({ hook_event_name: event, ...fields, session_id: this.sid, transcript_path: "", cwd: this.options.cwd! } as never, undefined, { signal: new AbortController().signal });
        (this.log.hooks ??= []).push({ event, output });
      }
    }
  }

  private transcript(rec: Record<string, unknown>): void {
    const dir = this.options.env?.CLAUDE_CONFIG_DIR;
    if (!dir) return;
    mkdirSync(join(dir, "projects", "fake"), { recursive: true });
    appendFileSync(join(dir, "projects", "fake", `${this.sid}.jsonl`), JSON.stringify(rec) + "\n");
  }

  private async respond(text: string): Promise<string> {
    const use = /^use (\w+) (.*)$/s.exec(text);
    if (use) return this.useTool(use[1]!, JSON.parse(use[2]!));
    const run = /^run (.*)$/s.exec(text);
    if (run) return this.runBash(run[1]!);
    const builtin = /^builtin (\w+) (.*)$/s.exec(text);
    if (builtin) return this.builtin(builtin[1]!, JSON.parse(builtin[2]!));
    return `echo: ${text}`;
  }

  private async useTool(tool: string, args: Record<string, unknown>): Promise<string> {
    const denied = await this.preToolUse(`mcp__platform__${tool}`, args, `toolu_${tool}`);
    if (denied) return `denied: ${denied}`;
    const res = await (await this.mcp()).callTool({ name: tool, arguments: args });
    const content = res.content as Array<{ text: string }>;
    return `tool ${res.isError ? "error" : "ok"}: ${content.map((c) => c.text).join("")}`;
  }

  private async runBash(command: string): Promise<string> {
    const id = `toolu_${Math.random().toString(36).slice(2)}`;
    const denied = await this.preToolUse("Bash", { command }, id);
    if (denied) return `denied by hook: ${denied}`;
    const ctrl = new AbortController();
    const r = await this.options.canUseTool!("Bash", { command }, { signal: ctrl.signal, toolUseID: id, suggestions: [{ type: "addRules", rules: [{ toolName: "Bash", ruleContent: command }], behavior: "allow", destination: "localSettings" }], requestId: "r1" } as never);
    (this.log.permissions ??= []).push(r);
    const res = r as { behavior: string; updatedPermissions?: unknown[]; message?: string };
    return res.behavior === "allow" ? `allowed ${JSON.stringify(res.updatedPermissions ?? [])}` : `refused: ${res.message}`;
  }

  /** A built-in tool (AskUserQuestion, TodoWrite, ExitPlanMode): PreToolUse hooks (by matcher), then PostToolUse. */
  private async builtin(tool: string, input: Record<string, unknown>): Promise<string> {
    const id = `toolu_${tool}_${Math.random().toString(36).slice(2, 8)}`;
    let effective = input;
    for (const m of this.options.hooks?.PreToolUse ?? []) {
      if (m.matcher && m.matcher !== tool) continue;
      for (const h of m.hooks) {
        const out = (await h({ hook_event_name: "PreToolUse", tool_name: tool, tool_input: input, tool_use_id: id, session_id: this.sid, transcript_path: "", cwd: this.options.cwd! } as never, id, { signal: new AbortController().signal })) as { hookSpecificOutput?: { permissionDecision?: string; permissionDecisionReason?: string; updatedInput?: Record<string, unknown> } };
        if (out.hookSpecificOutput?.permissionDecision === "deny") return `denied: ${out.hookSpecificOutput.permissionDecisionReason}`;
        if (out.hookSpecificOutput?.updatedInput) effective = out.hookSpecificOutput.updatedInput;
      }
    }
    const response = tool === "ExitPlanMode" ? { plan: null, filePath: String(input.planFile ?? "") } : {};
    for (const m of this.options.hooks?.PostToolUse ?? []) {
      for (const h of m.hooks) await h({ hook_event_name: "PostToolUse", tool_name: tool, tool_input: input, tool_response: response, tool_use_id: id, session_id: this.sid, transcript_path: "", cwd: this.options.cwd! } as never, id, { signal: new AbortController().signal });
    }
    return `${tool} ran with ${JSON.stringify(effective.answers ?? effective)}`;
  }

  private async preToolUse(tool: string, input: Record<string, unknown>, id: string): Promise<string | null> {
    for (const m of this.options.hooks?.PreToolUse ?? []) {
      for (const h of m.hooks) {
        const out = (await h({ hook_event_name: "PreToolUse", tool_name: tool, tool_input: input, tool_use_id: id, session_id: this.sid, transcript_path: "", cwd: this.options.cwd! } as never, id, { signal: new AbortController().signal })) as { hookSpecificOutput?: { permissionDecision?: string; permissionDecisionReason?: string } };
        if (out.hookSpecificOutput?.permissionDecision === "deny") return out.hookSpecificOutput.permissionDecisionReason ?? "deny";
      }
    }
    return null;
  }
}

/** The prompt as text; image and document blocks become "[image <type> <bytes>B]" / "[document …]". */
function promptText(content: unknown): string {
  if (typeof content === "string") return content;
  return (content as Array<{ type: string; text?: string; source?: { media_type: string; data: string } }>)
    .map((b) => (b.type === "image" || b.type === "document" ? `[${b.type} ${b.source!.media_type} ${Buffer.from(b.source!.data, "base64").length}B]` : b.text ?? ""))
    .join(" ");
}
