import { type Confine, confinedClaudeSpawn, unconfined } from "../confine.js";
import { openTools } from "../../agent/claude.js";
import { randomUUID } from "node:crypto";
import { query as sdkQuery, type HookCallbackMatcher, type HookEvent, type HookInput, type HookJSONOutput, type ModelInfo, type Options, type PermissionUpdate, type Query, type SDKMessage, type SDKUserMessage } from "@anthropic-ai/claude-agent-sdk";
import type { ClaudeSessionOptions, ContextDetail, ContextUsage } from "../../protocol.js";
import { AsyncQueue, deferred, withTimeout, type Deferred } from "../../util/async.js";
import { approvalId, msgUuid } from "../../util/ids.js";
import { newId } from "../../util/ids.js";
import { platformSdkServer, PLATFORM_PREFIX } from "../../toolhost/sdk-server.js";
import { decideTool } from "../policy.js";
import { ResumeFailed, type CompactResult, type Driver, type DriverContext, type EventFields, type ModeApplied, type ModeChange, type ModelOption, type OutgoingMessage, type StartResult } from "../types.js";
import { buildClaudeOptions } from "./options.js";
import type { MaterializedPlugin } from "../plugins.js";
import { describeTool, mapClaudeMessage } from "./mapper.js";
import { field, outputSnippet } from "../detail.js";
import { cancelledResult, toPermissionResult } from "./permissions.js";
import { ToolUseCorrelator } from "./correlate.js";
import { claudeContent } from "../images.js";
import { findTranscript, transcriptUserUuids } from "./transcript.js";
import { ASK_TOOL, askHookOutput, askUserArgs, planEvent, todosEvent } from "./special.js";
import { qualifySlash, sessionCommands } from "./commands.js";
import { contextDetailOf, contextUsageOf, type ContextReply } from "./context.js";
import { ClaudeSegments } from "./segments.js";

/** How long an AskUserQuestion may wait for the user (seconds; the hook's timeout). */
const ASK_TIMEOUT_S = 7 * 24 * 3600;

/** How long turn_ended waits for getContextUsage before it goes out without context. */
const USAGE_TIMEOUT_MS = 5000;
/** How long session.context_refresh waits for getContextUsage({detail:"full"}) (token-count calls). */
const FULL_USAGE_TIMEOUT_MS = 30_000;

/** The SDK's background task messages (SDK 0.3.325): each one is activity of the session. */
const TASK_SUBTYPES = new Set(["task_started", "task_updated", "task_progress", "task_notification", "background_tasks_changed"]);

export type QueryFn = (params: { prompt: AsyncIterable<SDKUserMessage>; options: Options }) => Query;

export interface ClaudeDriverDeps {
  root: string;
  claudeConfigDir: string;
  secretPaths: string[];
  queryFn?: QueryFn;
  /** The role's skills as a local plugin (written by the daemon before the driver starts). */
  skills?: { pluginDir: string; names: string[] } | null;
  /** The role's plugins, written by the daemon before the driver starts. */
  plugins?: MaterializedPlugin[];
  /** Wait this long after a result for folded-in messages before declaring the turn idle. */
  foldGraceMs?: number;
  /** Wraps the Claude Code process (session confinement); none = the SDK's own spawn. */
  confine?: Confine;
}

/**
 * One long-lived Claude employee session: a single Agent SDK query() with streaming input
 * (protocol.md §4). Messages are pushed into the prompt queue at any time; parking closes
 * the query and the next start() resumes it by SDK session id.
 */
export class ClaudeDriver implements Driver {
  private q: Query | null = null;
  private prompt: AsyncQueue<SDKUserMessage> | null = null;
  private closing = false;
  private turnId: string | undefined;
  /** The model of the turn's latest main-agent reply (reported with turn_ended). */
  private turnModel: string | undefined;
  private lastTools: string[] | null = null;
  /** Names of the session's own slash commands (skills, plugin commands), for qualifySlash. */
  private commandNames: string[] = [];
  private readonly waitingUuids = new Map<string, string>();
  private readonly uuidToMsg = new Map<string, string>();
  private readonly toolStarts = new Map<string, number>();
  private readonly correlator = new ToolUseCorrelator();
  private running = false;
  private idleTimer: NodeJS.Timeout | null = null;
  private sdkSessionId: string;
  private readonly claude: ClaudeSessionOptions;
  /** A session.compact in progress: done once the /compact turn's result arrives. */
  private compacting: { done: Deferred<CompactResult>; boundary: boolean } | null = null;
  /** Live background tasks of the CLI process (background_tasks_changed; per process, so reset on start/close). */
  private bgTasks = 0;
  private readonly segments = new ClaudeSegments();

  constructor(private readonly ctx: DriverContext, private readonly deps: ClaudeDriverDeps) {
    this.claude = ctx.spec.claude!;
    this.sdkSessionId = ctx.spec.resume?.sdk_session_id ?? randomUUID();
  }

  get busy(): boolean {
    return this.running;
  }

  get background(): number {
    return this.bgTasks;
  }

  async start(): Promise<StartResult> {
    const resume = findTranscript(this.deps.claudeConfigDir, this.sdkSessionId) !== null;
    if (!resume && this.ctx.spec.resume?.sdk_session_id && this.lastTools === null) throw new ResumeFailed(`transcript ${this.sdkSessionId} not found`);
    this.closing = false;
    this.bgTasks = 0;
    this.prompt = new AsyncQueue<SDKUserMessage>();
    this.q = (this.deps.queryFn ?? sdkQuery)({ prompt: this.prompt, options: this.options(resume) });
    void this.consume(this.q);
    return this.initialize(this.q, resume);
  }

  private options(resume: boolean): Options {
    const server = platformSdkServer(this.ctx.spec.platform_tools, (tool, args) =>
      this.ctx.sink.callTool(tool, args, this.correlator.take(tool, args)),
    );
    const stderr = (d: string) => this.ctx.log.debug({ stderr: d.slice(0, 2000) }, "claude stderr");
    const opts = buildClaudeOptions({
      claude: this.claude, root: this.deps.root, cwd: this.ctx.absCwd, env: this.ctx.env, sessionId: this.sdkSessionId, resume, server,
      canUseTool: (tool, input, opts) => this.canUseTool(tool, input, opts),
      hooks: this.hooks(), secretPaths: this.deps.secretPaths, skills: this.deps.skills ?? null, plugins: this.deps.plugins ?? [],
      context: this.ctx.spec.context, ...(this.ctx.systemExtra ? { systemExtra: this.ctx.systemExtra } : {}),
      ...(this.ctx.extraDirs ? { additionalDirectories: this.ctx.extraDirs } : {}),
      stderr,
    });
    opts.spawnClaudeCodeProcess = confinedClaudeSpawn(this.deps.confine ?? unconfined, stderr);
    return opts;
  }

  private async initialize(q: Query, resume: boolean): Promise<StartResult> {
    try {
      const init = await q.initializationResult();
      const mcp = await q.mcpServerStatus();
      const platform = mcp.find((s) => s.name === "platform");
      const tools = [...openTools(this.claude), ...(platform?.tools ?? []).map((t) => PLATFORM_PREFIX + t.name)];
      this.lastTools ??= tools;
      const commands = sessionCommands(init.commands);
      this.commandNames = commands.map((c) => c.name);
      const models = claudeModels(init.models ?? []);
      await this.preferAuto(q);
      return {
        sdk_session_id: this.sdkSessionId,
        init: {
          model: this.claude.model, tools, permission_mode: this.claude.permission_mode, ...(init.claude_code_version ? { claude_code_version: init.claude_code_version } : {}), mcp_servers: mcp.map((s) => ({ name: s.name, status: s.status })), commands,
          ...(this.claude.effort ? { effort: this.claude.effort } : {}), ...(models.length ? { models } : {}),
        },
      };
    } catch (err) {
      await this.close();
      if (resume) throw new ResumeFailed((err as Error).message);
      throw err;
    }
  }

  async push(msg: OutgoingMessage): Promise<{ turn_id?: string }> {
    if (!this.prompt) throw new Error("session is not running");
    const uuid = msgUuid(msg.msg_id);
    this.uuidToMsg.set(uuid, msg.msg_id);
    this.waitingUuids.set(uuid, msg.msg_id);
    this.setRunning(true);
    this.prompt.push({ type: "user", message: { role: "user", content: claudeContent(qualifySlash(msg.text, this.commandNames), msg.images) }, parent_tool_use_id: null, uuid: uuid as SDKUserMessage["uuid"], priority: msg.priority });
    return this.turnId ? { turn_id: this.turnId } : {};
  }

  /**
   * session.compact: a "/compact <instructions>" user message (SDK 0.3.325: status compacting →
   * compact_boundary(manual) → result). Done at that result; ok only when a boundary came.
   */
  async compact(instructions: string): Promise<CompactResult> {
    if (!this.prompt) return { ok: false, error: "session is not running" };
    this.compacting = { done: deferred<CompactResult>(), boundary: false };
    this.setRunning(true);
    this.prompt.push({ type: "user", message: { role: "user", content: `/compact ${instructions}`.trim() }, parent_tool_use_id: null });
    return this.compacting.done.promise;
  }

  async interrupt(): Promise<string[]> {
    if (!this.q) return [];
    const receipt = await this.q.interrupt();
    return (receipt?.still_queued ?? []).map((u) => this.uuidToMsg.get(u)).filter((x): x is string => Boolean(x));
  }

  /**
   * A session opened for auto (prefer_auto, or auto kept from an earlier set_mode) runs in default
   * until here: the SDK refuses auto for a model without supportsAutoMode ("auto mode unavailable
   * for this model", SDK 0.3.325), and then the session stays in default.
   */
  private async preferAuto(q: Query): Promise<void> {
    const want = this.claude.permission_mode === "auto" || (this.claude.prefer_auto === true && this.claude.permission_mode === "default");
    if (!want) return;
    try {
      await q.setPermissionMode("auto");
      this.claude.permission_mode = "auto";
    } catch (err) {
      this.claude.permission_mode = "default";
      this.ctx.log.info({ err: (err as Error).message, model: this.claude.model }, "auto mode unavailable: the session runs in default");
    }
  }

  /** set_mode, in force at once: setPermissionMode, setModel, applyFlagSettings({effortLevel}). */
  async setMode(change: ModeChange): Promise<ModeApplied> {
    if (!this.q) throw new Error("session is not running");
    const { mode, model, effort } = change;
    if (mode === "bypassPermissions" && !this.claude.allow_dangerously_skip_permissions) throw new Error("bypassPermissions requires a session opened with allow_dangerously_skip_permissions");
    if (mode) {
      await this.q.setPermissionMode(mode as Parameters<Query["setPermissionMode"]>[0]);
      this.claude.permission_mode = mode as ClaudeSessionOptions["permission_mode"];
      this.claude.prefer_auto = false;
    }
    if (model) {
      await this.q.setModel(model);
      this.claude.model = model;
      if (change.dropEffort) delete this.claude.effort; // the new model has no such level: its default
    }
    if (effort) {
      await this.q.applyFlagSettings({ effortLevel: effort as "low" });
      this.claude.effort = effort;
    }
    return { permission_mode: this.claude.permission_mode, model: this.claude.model, ...(this.claude.effort ? { effort: this.claude.effort } : {}), applies: "now" };
  }

  async close(): Promise<void> {
    this.closing = true;
    this.prompt?.end();
    this.q?.close();
    this.q = null;
    this.prompt = null;
    this.compacting?.done.resolve({ ok: false, error: "session closed" });
    this.compacting = null;
    this.bgTasks = 0;
    this.setRunning(false);
  }

  async deliveredMsgIds(msgIds: string[]): Promise<Set<string>> {
    const path = findTranscript(this.deps.claudeConfigDir, this.sdkSessionId);
    if (!path) return new Set();
    const uuids = transcriptUserUuids(path);
    return new Set(msgIds.filter((id) => uuids.has(msgUuid(id))));
  }

  private async consume(q: Query): Promise<void> {
    try {
      for await (const msg of q) await this.onMessage(msg);
      if (!this.closing && this.q === q) this.ctx.sink.exited(new Error("claude process ended"));
    } catch (err) {
      if (!this.closing && this.q === q) this.ctx.sink.exited(err as Error);
    }
  }

  private async onMessage(msg: SDKMessage): Promise<void> {
    if (msg.type === "stream_event") return this.onStream(msg);
    if (msg.type === "system" && msg.subtype === "init") return this.onInit(msg.tools);
    if (msg.type === "system" && TASK_SUBTYPES.has(msg.subtype)) return this.onTask(msg);
    if (msg.type === "assistant" && msg.parent_tool_use_id !== null) return; // a subagent's reply (a background one comes after the turn's result): not the turn's text
    if (msg.type === "system" && msg.subtype === "commands_changed") this.commandNames = sessionCommands(msg.commands).map((c) => c.name);
    if (msg.type === "system" && msg.subtype === "compact_boundary" && msg.compact_metadata.trigger === "manual" && this.compacting) this.compacting.boundary = true;
    if (msg.type === "system" && msg.subtype === "compact_boundary") this.ctx.sink.compacted?.();
    if (msg.type === "assistant") this.onAssistant(msg.user_message_uuids);
    if (msg.type === "assistant" && msg.parent_tool_use_id === null && msg.message.model) this.turnModel = msg.message.model;
    const reply = msg.type === "result" ? await this.readContext("summary") : undefined;
    const context = reply ? contextUsageOf(reply) : undefined;
    for (const ev of mapClaudeMessage(msg)) this.emit(this.segments.name(this.turnEnded(ev, context)));
    if (reply) this.ctx.sink.context?.(contextDetailOf(reply, "summary", reply.sampledAt));
    if (msg.type === "result") this.onResult(context);
  }

  /** turn_ended carries the turn's model and the context use after it. */
  private turnEnded(ev: EventFields, context: ContextUsage | undefined): EventFields {
    if (ev.kind !== "turn_ended") return ev;
    return { ...ev, ...(this.turnModel ? { model: this.turnModel } : {}), ...(context ? { context } : {}) };
  }

  /**
   * getContextUsage now; undefined when it cannot tell (no live query, error, timeout). summary
   * estimates from the last turn's usage (no API call); full counts every category with
   * token-count calls (session.context_refresh).
   */
  private async readContext(detail: ContextDetail["detail"]): Promise<(ContextReply & { sampledAt: Date }) | undefined> {
    const q = this.q;
    if (!q) return undefined;
    try {
      const ms = detail === "full" ? FULL_USAGE_TIMEOUT_MS : USAGE_TIMEOUT_MS;
      const sampledAt = new Date();
      return { ...(await withTimeout(q.getContextUsage({ detail }), ms, () => new Error("getContextUsage timed out"))), sampledAt };
    } catch (err) {
      this.ctx.log.debug({ err: (err as Error).message, detail }, "context usage unavailable");
      return undefined;
    }
  }

  async contextDetail(detail: ContextDetail["detail"]): Promise<ContextDetail | undefined> {
    const reply = await this.readContext(detail);
    return reply ? contextDetailOf(reply, detail, reply.sampledAt) : undefined;
  }

  private onInit(tools: string[]): void {
    this.turnId = newId("t_");
    this.segments.begin(this.turnId);
    this.turnModel = undefined;
    const triggers = [...this.waitingUuids.values()];
    this.waitingUuids.clear();
    this.setRunning(true);
    this.emit({ kind: "turn_started", trigger_msg_ids: triggers, tools });
  }

  /**
   * background_tasks_changed is the full set of live tasks (REPLACE); ambient ones (watchers) are not
   * activity. A running background task keeps the session from parking: the CLI opens a turn itself
   * when it ends.
   */
  private onTask(msg: SDKMessage): void {
    if (msg.type === "system" && msg.subtype === "background_tasks_changed") this.bgTasks = msg.tasks.filter((t) => !t.ambient).length;
    this.ctx.sink.tasks?.();
  }

  private onAssistant(uuids: string[] | undefined): void {
    for (const u of uuids ?? []) this.waitingUuids.delete(u);
  }

  /** includePartialMessages: the main agent's text as it streams (a subagent's is not the turn's text). */
  private onStream(msg: Extract<SDKMessage, { type: "stream_event" }>): void {
    if (msg.parent_tool_use_id !== null) return;
    const d = this.segments.delta(msg.event);
    if (d) this.ctx.sink.delta(d.text, this.turnId, d.segmentId);
  }

  private onResult(context: ContextUsage | undefined): void {
    this.finishCompact(context);
    if (this.waitingUuids.size === 0) return this.setRunning(false);
    if (this.idleTimer) clearTimeout(this.idleTimer);
    this.idleTimer = setTimeout(() => {
      this.waitingUuids.clear();
      this.setRunning(false);
    }, this.deps.foldGraceMs ?? 3000);
  }

  private finishCompact(context: ContextUsage | undefined): void {
    const c = this.compacting;
    if (!c) return;
    this.compacting = null;
    c.done.resolve(c.boundary ? { ok: true, ...(context ? { context } : {}) } : { ok: false, error: "the runtime did not compact", ...(context ? { context } : {}) });
  }

  private setRunning(on: boolean): void {
    if (this.idleTimer && on) clearTimeout(this.idleTimer);
    if (this.running === on) return;
    this.running = on;
    this.ctx.sink.turn(on);
  }

  private emit(ev: EventFields): void {
    this.ctx.sink.event(this.turnId ? { turn_id: this.turnId, ...ev } : ev);
  }

  /**
   * The SDK's permission callback. bypassPermissions sessions never raise an approval card:
   * whatever still reaches here (the CLI's own safety checks, e.g. writes under .git or
   * .claude) is allowed in place. The fixed deny list already ran in the PreToolUse hook.
   */
  private async canUseTool(tool: string, input: Record<string, unknown>, opts: { signal: AbortSignal; suggestions?: PermissionUpdate[]; toolUseID: string; title?: string; description?: string; decisionReason?: string; blockedPath?: string }) {
    if (this.claude.permission_mode === "bypassPermissions") return { behavior: "allow" as const, updatedInput: input };
    const id = approvalId(this.ctx.spec.session_id, opts.toolUseID);
    const onAbort = () => this.ctx.sink.cancelApproval(id, "interrupted");
    opts.signal.addEventListener("abort", onAbort, { once: true });
    try {
      const res = await this.ctx.sink.requestApproval({
        approval_id: id, source: "claude_can_use_tool", tool_name: tool, tool_use_id: opts.toolUseID, input,
        ...(opts.title ? { title: opts.title } : {}), ...(opts.description ? { description: opts.description } : {}),
        ...(opts.decisionReason ? { decision_reason: opts.decisionReason } : {}), blocked_path: opts.blockedPath ?? null,
        suggestions: (opts.suggestions ?? []) as unknown as Record<string, unknown>[], available: ["allow", "allow_always", "deny"],
      });
      return toPermissionResult(res, input, opts.suggestions);
    } catch (err) {
      return cancelledResult(err);
    } finally {
      opts.signal.removeEventListener("abort", onAbort);
    }
  }

  private hooks(): Partial<Record<HookEvent, HookCallbackMatcher[]>> {
    const on = (fn: (input: HookInput) => HookJSONOutput | void) => [{ hooks: [async (input: HookInput) => fn(input) ?? {}] }];
    return {
      PreToolUse: [...on((i) => this.preToolUse(i)), { matcher: ASK_TOOL, timeout: ASK_TIMEOUT_S, hooks: [async (i: HookInput) => this.askUser(i)] }],
      PostToolUse: on((i) => this.postToolUse(i)),
      PostToolUseFailure: on((i) => this.toolEnded(i, false)),
      Notification: on((i) => this.notification(i)),
      SubagentStart: on((i) => this.subagent(i, true)),
      SubagentStop: on((i) => this.subagent(i, false)),
      PreCompact: on((i) => this.preCompact(i)),
      SessionStart: on((i) => this.sessionStart(i)),
    };
  }

  /**
   * The runtime compacts by itself: the role's focus and the task anchor join the compaction's
   * instructions (a callback hook's systemMessage does, SDK 0.3.325). A session.compact already
   * carries its instructions in /compact.
   */
  private preCompact(i: HookInput): HookJSONOutput | void {
    if (i.hook_event_name !== "PreCompact" || i.trigger !== "auto") return;
    const text = [this.ctx.spec.context?.focus ?? "", this.ctx.sink.anchor()].filter(Boolean).join("\n\n");
    return text ? { systemMessage: text } : undefined;
  }

  /** After a compaction the task anchor goes back into the context (shared-members.md §5.2). */
  private sessionStart(i: HookInput): HookJSONOutput | void {
    const anchor = this.ctx.sink.anchor();
    if (i.hook_event_name !== "SessionStart" || i.source !== "compact" || !anchor) return;
    return { hookSpecificOutput: { hookEventName: "SessionStart", additionalContext: anchor } };
  }

  private preToolUse(i: HookInput): HookJSONOutput | void {
    if (i.hook_event_name !== "PreToolUse") return;
    const input = (i.tool_input ?? {}) as Record<string, unknown>;
    const verdict = decideTool(this.ctx.policy, i.tool_name, input, this.ctx.absCwd);
    if (verdict) return { hookSpecificOutput: { hookEventName: "PreToolUse", permissionDecision: "deny", permissionDecisionReason: verdict.deny } };
    if (i.tool_name.startsWith(PLATFORM_PREFIX)) this.correlator.remember(i.tool_name.slice(PLATFORM_PREFIX.length), input, i.tool_use_id);
    this.toolStarts.set(i.tool_use_id, Date.now());
    this.emit({ kind: "tool_started", tool: i.tool_name, tool_use_id: i.tool_use_id, ...describeTool(i.tool_name, input) });
    this.ctx.sink.toolUsed?.(i.tool_name, input);
    if (i.tool_name === "TodoWrite") this.emitIf(todosEvent(input));
  }

  /** Claude's AskUserQuestion goes to the platform's question card; the answers come back as the tool's input. */
  private async askUser(i: HookInput): Promise<HookJSONOutput> {
    if (i.hook_event_name !== "PreToolUse" || i.tool_name !== ASK_TOOL) return {};
    const input = (i.tool_input ?? {}) as Record<string, unknown>;
    try {
      const res = await this.ctx.sink.callTool("ask_user", askUserArgs(input), i.tool_use_id);
      return askHookOutput(input, res);
    } catch (err) {
      return askHookOutput(input, { content: [{ type: "text", text: (err as Error).message }], isError: true });
    }
  }

  private postToolUse(i: HookInput): void {
    if (i.hook_event_name === "PostToolUse" && i.tool_name === "ExitPlanMode") {
      this.emitIf(planEvent((i.tool_input ?? {}) as Record<string, unknown>, i.tool_response, this.deps.claudeConfigDir));
    }
    this.toolEnded(i, true);
  }

  private emitIf(ev: EventFields | null): void {
    if (ev) this.emit(ev);
  }

  private toolEnded(i: HookInput, ok: boolean): void {
    if (i.hook_event_name !== "PostToolUse" && i.hook_event_name !== "PostToolUseFailure") return;
    const started = this.toolStarts.get(i.tool_use_id);
    this.toolStarts.delete(i.tool_use_id);
    const duration = i.duration_ms ?? (started ? Date.now() - started : 0);
    const result = i.hook_event_name === "PostToolUse" ? i.tool_response : i.error;
    this.emit({ kind: "tool_ended", tool_use_id: i.tool_use_id, ok, duration_ms: duration, ...field("output", outputSnippet(result)) });
  }

  private notification(i: HookInput): void {
    if (i.hook_event_name !== "Notification") return;
    this.emit({ kind: "notification", message: i.message, notification_type: i.notification_type });
  }

  private subagent(i: HookInput, on: boolean): void {
    if (i.hook_event_name !== "SubagentStart" && i.hook_event_name !== "SubagentStop") return;
    this.emit({ kind: "subagent", on, agent_type: i.agent_type });
  }
}

/**
 * initialize's models as session.opened options: aliases (opus, sonnet…) under the wire id they
 * resolve to, each id once; the "default" row only marks its model as the default.
 */
export function claudeModels(list: ModelInfo[]): ModelOption[] {
  const out: ModelOption[] = [];
  const byId = new Map<string, ModelOption>();
  let def: string | undefined;
  for (const m of list) {
    const id = (m.resolvedModel || m.value || "").slice(0, 200);
    if (!id) continue;
    if (m.value === "default") {
      def = id;
      if (byId.has(id) || list.some((x) => x !== m && (x.resolvedModel || x.value) === id)) continue;
    }
    if (byId.has(id)) continue;
    const o: ModelOption = {
      id, ...(m.displayName && m.value !== "default" ? { name: m.displayName.slice(0, 200) } : {}),
      ...(m.description ? { description: m.description.slice(0, 1000) } : {}), efforts: [...(m.supportedEffortLevels ?? [])].slice(0, 32), supports_auto: m.supportsAutoMode === true,
    };
    byId.set(id, o);
    out.push(o);
  }
  if (def && byId.has(def)) byId.get(def)!.default = true;
  return out.slice(0, 100);
}
