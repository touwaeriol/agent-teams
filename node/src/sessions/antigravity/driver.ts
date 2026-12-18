// One Antigravity employee = one `agy acp` session over the official ACP SDK (acp.ts). This driver
// holds the platform side: session turns and their events, the platform MCP tools on the loopback
// tool host, permissions (decidePermission, approval cards), read-only sessions (by ACP tool kind),
// models (session config options), attached images (prompt content), /compact.
import type { AntigravitySessionOptions, ApprovalCancel, ContextUsage, SessionInit } from "../../protocol.js";
import type { LoopbackToolHost } from "../../toolhost/http-server.js";
import { approvalId, newId } from "../../util/ids.js";
import { textEvent } from "../claude/mapper.js";
import type { Confine } from "../confine.js";
import type { AgyMcpServers } from "../plugins.js";
import { ResumeFailed, type CompactResult, type Driver, type DriverContext, type EventFields, type ModeApplied, type ModeChange, type ModelOption, type OutgoingMessage, type StartResult } from "../types.js";
import { acp, AgyAcp, AUTH_REQUIRED, errorCode, withTimeout } from "./acp.js";
import { addUsage, agyErrorText, approvalInput, approvalToolName, configChanges, contextOf, currentValue, deniedNotice, describeCall, mergeCall, modelOptions, nameOf, oversizedPrompt, PLATFORM_SERVER, promptBlocks, refusedPrompt, resultError, sessionGone, stopError, thinkingEvent, toolEnded, toolName, toolStarted, turnEnded, unresponsive, type AgyToolCall, type Refusal } from "./mapper.js";
import { decidePermission, permissionOutcome } from "./permissions.js";
import { isAuthError } from "../../agy-sdk/index.js";
import { ATTACH_DIR } from "../attachments.js";
import { SegmentIds } from "../textStream.js";
import { mkdirSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";

export interface AntigravityDriverDeps {
  /** Wraps the agy process (session confinement). */
  confine?: Confine;
  toolhost: LoopbackToolHost;
  /** The agy executable (and leading args), null when agy is not installed on this node. */
  command: () => string[] | null;
  /** agy's HOME (its MCP schema cache lives there). */
  home: string;
  /** Plugin and standalone MCP servers (sessions/plugins.ts agyMcpServers). */
  mcp?: AgyMcpServers;
  /** agy's models (`agy models`), when session/new gives no model option. */
  models?: () => Promise<ModelOption[]>;
  /** How long a start waits for agy's initialize; default 60 s. */
  setupTimeoutMs?: number;
  /** What a session start learned about the node's agy (no timer): the adapter updates hello.runtimes. */
  onStatus?: (s: "opened" | "not_logged_in" | "not_installed") => void;
}

export const AGY_NOT_INSTALLED = "Antigravity CLI (agy) is not installed on this node: install it with the official script (https://antigravity.google/cli/install.sh) and log in with `agy acp --login`";
export const AGY_NOT_LOGGED_IN = "agy is not logged in on this node: run `agy acp --login` as the node user";

/** How many times one turn tells agy about a refusal and lets it go on. */
export const MAX_REFUSAL_FOLLOW_UPS = 3;
/** An ACP session id that can name a directory (agy's brain/<session id>). */
const SAFE_ID = /^[\w-]+$/;

/** Why a pending permission request was given up. */
type AbortReason = "agy" | "interrupted" | "closed" | "exited";
/** How a withdrawn approval card is reported, by why the permission request was given up. */
const CANCEL_REASON: Record<AbortReason, ApprovalCancel["reason"]> = { agy: "interrupted", interrupted: "interrupted", closed: "session_closed", exited: "process_restarted" };
/** How long agy has to end a cancelled turn before the stop goes further (session/close, then its process). */
export const STOP_GRACE_MS = 10_000;
/** How long a stop waits for agy's answer to session/close before stopping the process. */
const CLOSE_WAIT_MS = 5_000;
/** Order of the messages waiting for the turn's end (later ones, and any a steer could not take): now → next → later, FIFO within each. */
const PRIORITY_RANK: Record<OutgoingMessage["priority"], number> = { now: 0, next: 1, later: 2 };

interface Turn {
  id: string;
  /** Assistant text since the last tool call (a "text" event when a tool starts or the turn ends). */
  segment: string;
  /** The segment_id of segment (its text_delta frames and its text event, the final one too). */
  segmentId: string;
  /** Thought chunks since the last switch (a "thinking" event when text or a tool follows, or the turn ends). */
  thought: string;
  startedAt: number;
  /** Tools refused since the last prompt (agy then ends the turn without a word). */
  denied: Refusal[];
  /** Follow-up prompts sent after refusals. */
  followUps: number;
  /** The usage of the prompts before the follow-ups, added to the last one's at turn_ended. */
  usage?: acp.Usage | null;
  /** session/prompt requests of the turn not answered yet: a steer is one more, the turn ends with the last answer. */
  prompts: number;
  /** Why the earlier prompts of a steered turn ended. */
  stop?: acp.StopReason;
  /** The last prompt sent joined a running one (agy 1.5.20 never ends such a prompt after a refused tool: refuseSteered). */
  steered?: boolean;
  /** The platform interrupted it: a refusal is not followed up, a message waits for its end. */
  interrupted?: boolean;
  /** Ends a stop agy did not answer (STOP_GRACE_MS after the cancel). */
  grace?: NodeJS.Timeout;
  /** The stop went past session/cancel: agy's answers no longer count, the driver ends the turn. */
  escalated?: boolean;
  /** A /compact: its output is not shown, its end settles compact(). */
  compact?: (r: CompactResult) => void;
}

interface CallState {
  call: AgyToolCall;
  startedAt: number;
  started: boolean;
  ended: boolean;
}

export class AntigravityDriver implements Driver {
  private agy: AgyAcp | null = null;
  private sessionId: string | null;
  private turn: Turn | null = null;
  private readonly queue: OutgoingMessage[] = [];
  private readonly calls = new Map<string, CallState>();
  private readonly segments = new SegmentIds();
  /** Permission requests waiting for a card. */
  private readonly pending = new Set<AbortController>();
  private starting: AbortController | null = null;
  private closed = false;
  /** agy is being stopped to be started again (lose): messages wait for the restart. */
  private losing = false;
  private config: acp.SessionConfigOption[] = [];
  private context: ContextUsage | undefined;
  private model: string | undefined;
  private effort: string | undefined;
  private models: ModelOption[] = [];
  private approval: "ask" | "auto";
  private readonly opts: AntigravitySessionOptions;

  constructor(private readonly ctx: DriverContext, private readonly deps: AntigravityDriverDeps) {
    this.opts = ctx.spec.antigravity ?? { model: "", read_only: true, approval: "ask" };
    this.approval = this.opts.approval;
    this.sessionId = ctx.spec.resume?.sdk_session_id ?? null;
    this.model = this.opts.model || undefined;
    this.effort = this.opts.effort || undefined;
  }

  get busy(): boolean {
    return this.turn !== null || this.losing;
  }

  private get readOnly(): boolean {
    return this.opts.read_only || this.ctx.policy.readOnly;
  }

  private get platformNames(): string[] {
    return this.ctx.spec.platform_tools.map((t) => t.name);
  }

  // ---- start ----

  async start(): Promise<StartResult> {
    this.closed = false;
    this.losing = false;
    const command = this.deps.command();
    if (!command) {
      this.deps.onStatus?.("not_installed");
      throw new Error(AGY_NOT_INSTALLED);
    }
    const starting = (this.starting = new AbortController());
    const agy = await AgyAcp.connect({
      command, env: this.ctx.env, cwd: this.ctx.absCwd, log: this.ctx.log, signal: starting.signal,
      ...(this.deps.confine ? { confine: this.deps.confine } : {}), ...(this.deps.setupTimeoutMs ? { timeoutMs: this.deps.setupTimeoutMs } : {}),
      handlers: { update: (n) => this.onUpdate(n), permission: (r, s) => this.onPermission(r, s), exited: (err) => this.onExit(agy, err) },
    });
    this.agy = agy;
    try {
      await this.openSession(agy);
    } catch (err) {
      void agy.close();
      if (this.agy === agy) this.agy = null;
      throw this.startError(err as Error);
    } finally {
      this.starting = null;
    }
    // The role's model never stops a session: values agy does not offer are skipped, a failed set is logged (agy keeps its default).
    await this.applyModel().catch((err: Error) => this.ctx.log.warn({ session: this.ctx.spec.session_id, err: err.message }, "agy model not set"));
    this.deps.onStatus?.("opened");
    this.models = modelOptions(this.config);
    if (!this.models.length) this.models = (await this.deps.models?.().catch(() => [])) ?? [];
    return { sdk_session_id: this.sessionId, init: this.init() };
  }

  /**
   * session/new, or for a stored session session/resume (no history replay), then session/load
   * (replays it: no turn runs, so the replayed updates are dropped); neither → ResumeFailed (the
   * platform starts a new session with a handover summary). Session ids of the stream-json driver go the same way.
   */
  private async openSession(agy: AgyAcp): Promise<void> {
    const { methods } = acp;
    const base: acp.NewSessionRequest = { cwd: this.ctx.absCwd, mcpServers: this.mcpServers(), ...(this.ctx.extraDirs?.length ? { additionalDirectories: this.ctx.extraDirs } : {}), ...this.systemPrompt() };
    if (!this.sessionId) {
      // session/new is where agy answers auth_required (-32000) for a missing login; elsewhere -32000 is any server error.
      const r = await agy.agent.request(methods.agent.session.new, base).catch((err: unknown) => {
        throw errorCode(err) === AUTH_REQUIRED ? new NotLoggedIn((err as Error).message) : err;
      });
      [this.sessionId, this.config] = [r.sessionId, r.configOptions ?? []];
      return;
    }
    const sessionId = this.sessionId;
    const params: acp.ResumeSessionRequest = { sessionId, ...base };
    const r = await agy.agent.request(methods.agent.session.resume, params).catch((err: unknown) => this.load(agy, { sessionId, ...base }, err));
    this.config = r.configOptions ?? [];
  }

  /** session/load after a failed session/resume; ResumeFailed when it fails too (a missing login stays what it is). */
  private load(agy: AgyAcp, params: acp.LoadSessionRequest, resumeErr: unknown): Promise<acp.LoadSessionResponse> {
    if (isLoginError(resumeErr)) throw resumeErr;
    this.ctx.log.info({ session: this.ctx.spec.session_id, err: (resumeErr as Error).message }, "agy session/resume failed, trying session/load");
    return agy.agent.request(acp.methods.agent.session.load, params).catch((err: unknown) => {
      throw isLoginError(err) ? err : new ResumeFailed(`agy could not resume session ${params.sessionId}: ${(err as Error).message}`);
    });
  }

  /** The platform tools (a new loopback URL on every start; the previous one stops working) and the plugin / standalone servers. */
  private mcpServers(): acp.McpServer[] {
    const { spec } = this.ctx;
    const url = this.deps.toolhost.rotate(spec.session_id, spec.platform_tools, (tool, args) => this.ctx.sink.callTool(tool, args));
    return [{ type: "http", name: PLATFORM_SERVER, url, headers: [] }, ...(this.deps.mcp?.servers ?? [])];
  }

  /**
   * The appended system prompt: agy's own _meta.antigravity.systemPrompt.append (it ignores ACP's
   * systemPrompt field; measured with 1.5.20). Sent on resume and load too: whether agy then
   * replaces or adds to the stored one is not established (#96 §9.2 #4). Sent whole: 1.5.20 delivered
   * 400 KB intact (#133), the old AGENTS.md rule file's 24,000-byte cut does not apply.
   */
  private systemPrompt(): { _meta?: Record<string, unknown> } {
    const text = [this.opts.system_append, this.ctx.systemExtra].filter(Boolean).join("\n\n");
    return text ? { _meta: { antigravity: { systemPrompt: { append: text } } } } : {};
  }

  /** A start failure in platform terms: a missing login is reported. */
  private startError(err: Error): Error {
    if (err instanceof ResumeFailed || !isLoginError(err)) return err;
    this.noteLoggedOut();
    return new Error(AGY_NOT_LOGGED_IN);
  }

  private noteLoggedOut(): void {
    this.deps.onStatus?.("not_logged_in");
    this.ctx.sink.event({ kind: "error", code: "auth_failed", message: AGY_NOT_LOGGED_IN, fatal: false });
  }

  /** What the session runs as agy reports it: an `agy models` id ("gemini-4-carbon-high") is ACP model + thought level, so both. */
  private init(): SessionInit {
    const model = currentValue(this.config, "model") ?? this.model;
    const effort = currentValue(this.config, "thought_level");
    return {
      ...(model ? { model } : {}),
      ...(effort ? { effort } : {}),
      tools: this.platformNames.map((t) => `mcp__platform__${t}`),
      permission_mode: `agy/${this.approval}${this.readOnly ? "/read_only" : ""}`,
      mcp_servers: [{ name: "platform", status: "connected" }],
      ...(this.models.length ? { models: this.models } : {}),
    };
  }

  // ---- models ----

  /**
   * The role's model and thought level as session config options (in the session, no restart).
   * Values agy does not offer are skipped with a warning and returned.
   */
  private async applyModel(): Promise<string[]> {
    const { set, skipped } = configChanges(this.model, this.effort, this.config);
    if (skipped.length) this.ctx.log.warn({ session: this.ctx.spec.session_id, skipped, offered: modelOptions(this.config).map((m) => m.id) }, "agy does not offer these config values: left at agy's default");
    for (const c of set) await this.setConfig(c.configId, c.value);
    return skipped;
  }

  private async setConfig(configId: string, value: string): Promise<void> {
    if (!this.agy || !this.sessionId) return;
    const r = await this.agy.agent.request(acp.methods.agent.session.setConfigOption, { sessionId: this.sessionId, configId, value });
    this.config = r.configOptions;
  }

  // ---- turns ----

  /**
   * A message for a running turn steers it (agy's own: a session/prompt while a turn runs joins that
   * turn, as Claude's priority input and Codex's turn/steer); a later one, or one for a compaction, an
   * interrupted turn or an agy being restarted, waits for the turn's end.
   */
  async push(msg: OutgoingMessage): Promise<{ turn_id?: string }> {
    if (!this.agy || this.closed) throw new Error("agy session is not running");
    const turn = this.turn;
    if (turn && !turn.compact && !turn.interrupted && !this.losing && msg.priority !== "later") {
      this.send(turn, msg, true);
      return { turn_id: turn.id };
    }
    if (turn || this.losing) {
      this.enqueue(msg);
      return !turn || turn.compact ? {} : { turn_id: turn.id };
    }
    return { turn_id: this.startTurn(msg) };
  }

  private enqueue(msg: OutgoingMessage): void {
    const at = this.queue.findIndex((m) => PRIORITY_RANK[m.priority] > PRIORITY_RANK[msg.priority]);
    if (at < 0) this.queue.push(msg);
    else this.queue.splice(at, 0, msg);
  }

  private startTurn(msg: OutgoingMessage, compact?: (r: CompactResult) => void): string {
    const turn: Turn = { id: newId("t_"), segment: "", segmentId: "", thought: "", startedAt: Date.now(), denied: [], followUps: 0, prompts: 0, ...(compact ? { compact } : {}) };
    this.turn = turn;
    this.segments.begin(turn.id);
    this.calls.clear();
    if (!compact) {
      this.ctx.sink.turn(true);
      this.emit({ kind: "turn_started", trigger_msg_ids: [msg.msg_id], tools: this.platformNames.map((t) => `mcp__platform__${t}`) });
    }
    this.send(turn, msg);
    return turn.id;
  }

  /** One session/prompt of the turn (steer: into it while it runs; when that fails the message waits for the turn's end). */
  private send(turn: Turn, msg: OutgoingMessage, steer = false): void {
    const { agy, sessionId } = this;
    if (this.turn !== turn || !agy || !sessionId) return;
    turn.prompts++;
    turn.steered = steer;
    // A failure building the prompt (reading an image) fails the request: the turn ends as an error.
    Promise.resolve().then(() => agy.agent.request(acp.methods.agent.session.prompt, { sessionId, prompt: this.prompt(msg) })).then(
      (r) => this.answered(turn, agy, r),
      (err: unknown) => this.answered(turn, agy, null, err, steer ? msg : undefined),
    );
  }

  /** The message as prompt content; one too long for agy's single-prompt limit is saved whole to a file the prompt names. */
  private prompt(msg: OutgoingMessage): acp.ContentBlock[] {
    const dir = this.brainDirs()[0] ?? join(this.ctx.absCwd, ATTACH_DIR);
    const path = join(dir, `message-${msg.msg_id.replace(/[^\w-]/g, "_")}.md`);
    const text = oversizedPrompt(msg.text, path);
    if (text === null) return promptBlocks(msg.text, msg.images);
    mkdirSync(dir, { recursive: true });
    writeFileSync(path, msg.text);
    this.ctx.log.info({ session: this.ctx.spec.session_id, bytes: Buffer.byteLength(msg.text), path }, "agy prompt above the single-prompt limit: saved to a file");
    return promptBlocks(text, msg.images);
  }

  /**
   * A prompt's answer. agy going away (its output ended, the session's worker died) is a crash; a
   * steer agy refused waits for the turn's end; the turn ends with the last prompt's answer.
   */
  private answered(turn: Turn, agy: AgyAcp, r: acp.PromptResponse | null, err?: unknown, steered?: OutgoingMessage): void {
    if (this.turn !== turn || this.closed || turn.escalated) return;
    const message = String((err as Error | undefined)?.message ?? err);
    if (!r && agy.disconnected) return this.lose(agy);
    if (!r && sessionGone(errorCode(err), message)) return this.lose(agy, `会话进程意外退出（${message}）`);
    turn.prompts--;
    if (steered) {
      this.ctx.log.info({ session: this.ctx.spec.session_id, err: message }, "agy did not take a steer: it waits for the turn's end");
      this.enqueue(steered);
    } else if (r && turn.prompts > 0) {
      // An earlier prompt of a steered turn: agy ends it at once (end_turn, no usage), the last one ends the turn.
      turn.usage = addUsage(turn.usage, r.usage);
      turn.stop = r.stopReason;
    } else if (turn.prompts > 0) this.ctx.log.warn({ session: this.ctx.spec.session_id, err: message }, "agy prompt of a steered turn failed");
    if (turn.prompts > 0) return;
    const last = r ?? (steered && turn.stop ? { stopReason: turn.stop } : null);
    if (last) return this.finishTurn(turn, last);
    this.finishTurn(turn, null, isLoginError(err) ? AGY_NOT_LOGGED_IN : message, isLoginError(err));
  }

  private onUpdate(n: acp.SessionNotification): void {
    if (this.closed || n.sessionId !== this.sessionId) return;
    const u = n.update;
    if (u.sessionUpdate === "usage_update") this.context = contextOf(u);
    if (u.sessionUpdate === "config_option_update") this.config = u.configOptions;
    const turn = this.turn;
    if (!turn || turn.compact) return;
    if (u.sessionUpdate === "agent_thought_chunk" && u.content.type === "text") turn.thought += u.content.text;
    if (u.sessionUpdate === "agent_message_chunk" && u.content.type === "text" && u.content.text) {
      this.flushThought(turn);
      if (!turn.segment) turn.segmentId = this.segments.next();
      turn.segment += u.content.text;
      this.ctx.sink.delta(u.content.text, turn.id, turn.segmentId);
    }
    if (u.sessionUpdate === "tool_call" || u.sessionUpdate === "tool_call_update") this.onToolUpdate(turn, u);
  }

  private onToolUpdate(turn: Turn, u: acp.ToolCall | acp.ToolCallUpdate): void {
    const s = this.remember(u);
    if (!s.started) {
      s.started = true;
      this.flushThought(turn);
      this.flushText(turn);
      this.emit(toolStarted(s.call, this.platformNames));
      this.ctx.sink.toolUsed?.(toolName(s.call, this.platformNames), approvalInput(s.call));
    }
    if (!s.ended && (u.status === "completed" || u.status === "failed")) {
      s.ended = true;
      this.emit(toolEnded(s.call.id, u.status === "completed", Date.now() - s.startedAt, u));
    }
  }

  private remember(u: acp.ToolCall | acp.ToolCallUpdate): CallState {
    const s = this.calls.get(u.toolCallId) ?? { call: { id: u.toolCallId }, startedAt: Date.now(), started: false, ended: false };
    s.call = mergeCall(s.call, u);
    this.calls.set(u.toolCallId, s);
    return s;
  }

  private flushThought(turn: Turn): void {
    const ev = thinkingEvent(turn.thought);
    turn.thought = "";
    if (ev) this.emit(ev);
  }

  private flushText(turn: Turn): void {
    if (turn.segment) this.emit(textEvent(turn.segment, false, turn.segmentId));
    turn.segment = "";
  }

  /** The prompt's answer (or its failure) ends the turn: the text, a refusal notice, an error, turn_ended. */
  private finishTurn(turn: Turn, r: acp.PromptResponse | null, error?: string, loggedOut = false): void {
    // No context in the result: agy's usage_update after /compact still counts the old context (measured with 1.5.20; the next turn shows the smaller one).
    if (turn.compact) return this.endCompact(r?.stopReason === "end_turn" ? { ok: true } : { ok: false, error: error ?? `compaction ended with ${r?.stopReason}` });
    if (this.followUpRefusal(turn, r)) return;
    this.endTurn(turn, r, error, loggedOut);
    this.next();
    if (!this.turn) this.ctx.sink.turn(false);
  }

  /** A turn's last events: the text (agy's error text as an error instead), a refusal notice, an error, turn_ended. */
  private endTurn(turn: Turn, r: acp.PromptResponse | null, error?: string, loggedOut = false): void {
    clearTimeout(turn.grace);
    this.flushThought(turn);
    const failed = r ? agyErrorText(r, turn.segment) : null;
    if (turn.segment && !failed) this.emit(textEvent(turn.segment, true, turn.segmentId));
    const denied = turn.segment ? null : deniedNotice(turn.denied.map((d) => d.tool));
    if (denied) this.emit(denied);
    const why = failed ?? error ?? (r && stopError(r.stopReason));
    if (loggedOut) this.noteLoggedOut();
    else if (why) this.emit(resultError(why));
    const model = currentValue(this.config, "model") ?? this.model;
    this.emit(turnEnded({ stopReason: failed ? null : (r?.stopReason ?? null), usage: addUsage(turn.usage, r?.usage), durationMs: Date.now() - turn.startedAt, ...(this.context ? { context: this.context } : {}), ...(model ? { model } : {}) }));
    this.turn = null;
  }

  /**
   * agy ends (or cancels) its turn on a refused tool without telling the model why: the reason goes
   * back as a prompt in the same turn, at most MAX_REFUSAL_FOLLOW_UPS times, never after an interrupt.
   */
  private followUpRefusal(turn: Turn, r: acp.PromptResponse | null): boolean {
    const stop = r?.stopReason;
    if (!turn.denied.length || turn.interrupted || turn.followUps >= MAX_REFUSAL_FOLLOW_UPS || (stop !== "end_turn" && stop !== "cancelled")) return false;
    turn.followUps++;
    turn.usage = addUsage(turn.usage, r!.usage);
    this.flushThought(turn);
    this.flushText(turn);
    const text = refusedPrompt(turn.denied);
    turn.denied = [];
    this.send(turn, { msg_id: newId("m_refused_"), text, priority: "now" });
    return true;
  }

  private next(): void {
    const next = this.queue.shift();
    if (next) void this.push(next).catch((err: Error) => this.ctx.log.warn({ err: err.message }, "queued agy message failed"));
  }

  /**
   * session/cancel: agy ends the prompt with stopReason cancelled and keeps running. A second stop of
   * the turn, or no end STOP_GRACE_MS after the first (a timer this stop starts, no watchdog), stops it for good (escalate).
   */
  async interrupt(): Promise<string[]> {
    const turn = this.turn;
    if (turn && !turn.compact && this.agy && this.sessionId) {
      if (turn.interrupted) void this.escalate(turn);
      else {
        turn.interrupted = true;
        this.abortPending("interrupted");
        turn.grace = setTimeout(() => void this.escalate(turn), STOP_GRACE_MS);
        turn.grace.unref();
        await this.agy.agent.notify(acp.methods.agent.session.cancel, { sessionId: this.sessionId }).catch(() => undefined);
      }
    }
    return this.queue.map((m) => m.msg_id);
  }

  /**
   * agy did not end a cancelled turn: session/close (agy 1.5.20 stops the session's worker at once and
   * keeps the conversation; the prompt then fails with -32603, measured #168: answers no longer count),
   * the turn ends here as cancelled and agy is started again at once (an intended exit: the manager
   * restarts it without counting a crash or waiting, session/resume).
   */
  private async escalate(turn: Turn): Promise<void> {
    const { agy, sessionId } = this;
    if (this.turn !== turn || turn.escalated || !agy || !sessionId) return;
    turn.escalated = true;
    clearTimeout(turn.grace);
    this.ctx.log.warn({ session: this.ctx.spec.session_id }, "agy did not end a cancelled turn: closing its session and process");
    await withTimeout(agy.agent.request(acp.methods.agent.session.close, { sessionId }), CLOSE_WAIT_MS, "agy did not answer session/close").catch(() => undefined);
    if (this.turn !== turn || this.agy !== agy) return;
    this.endTurn(turn, { stopReason: "cancelled" });
    this.lose(agy, undefined, true);
  }

  /**
   * set_mode: bypassPermissions → permission requests allowed here, default → asked (from the next
   * request); a model or thought level change is a session config option (no restart).
   */
  async setMode(change: ModeChange): Promise<ModeApplied> {
    const { mode, model } = change;
    const effort = change.dropEffort ? null : change.effort;
    if (change.dropEffort) this.effort = this.opts.effort = undefined;
    if ((model && model !== this.model) || (effort && effort !== this.effort)) await this.changeModel(model || undefined, effort || undefined);
    if (mode === "bypassPermissions") this.approval = "auto";
    if (mode === "default" || mode === "acceptEdits") this.approval = "ask";
    this.opts.approval = this.approval;
    const current = currentValue(this.config, "model") ?? this.model;
    const level = currentValue(this.config, "thought_level");
    return { permission_mode: this.approval === "auto" ? "bypassPermissions" : "default", ...(current ? { model: current } : {}), ...(level ? { effort: level } : {}), applies: this.turn ? "next_turn" : "now" };
  }

  /** A set_mode model / thought level change; on failure the previous values are kept (a later start must not reuse a bad one) and it throws. */
  private async changeModel(model: string | undefined, effort: string | undefined): Promise<void> {
    const before = { model: this.model, effort: this.effort };
    if (model) this.model = this.opts.model = model;
    if (effort) this.effort = this.opts.effort = effort;
    if (!this.agy || !this.sessionId) return; // set at the next start
    const failure = await this.applyModel().then((skipped) => (skipped.length ? `agy does not offer ${skipped.join(", ")}` : null), (err: Error) => err.message);
    if (!failure) return;
    [this.model, this.effort] = [before.model, before.effort];
    this.opts.model = before.model ?? "";
    this.opts.effort = before.effort ?? null;
    throw new Error(failure);
  }

  /** session.compact: "/compact <instructions>" sent as a prompt (agy's compact command). */
  async compact(instructions: string): Promise<CompactResult> {
    if (!this.agy || this.closed) return { ok: false, error: "no agy session" };
    if (this.turn) return { ok: false, error: "busy: a turn is running" };
    return new Promise<CompactResult>((resolve) => {
      this.startTurn({ msg_id: newId("m_compact_"), text: `/compact${instructions ? ` ${instructions}` : ""}`, priority: "next" }, resolve);
    });
  }

  private endCompact(r: CompactResult): void {
    const done = this.turn?.compact;
    this.turn = null;
    done?.(r);
    if (!this.closed) this.next();
  }

  async close(): Promise<void> {
    this.closed = true;
    this.starting?.abort();
    this.abortPending("closed");
    if (this.turn?.compact) this.endCompact({ ok: false, error: "session closed" });
    const agy = this.agy;
    this.agy = null;
    void agy?.close();
    this.deps.toolhost.remove(this.ctx.spec.session_id);
    clearTimeout(this.turn?.grace);
    if (this.turn) this.ctx.sink.turn(false);
    this.turn = null;
  }

  /**
   * None can be told: agy keeps no client message id (session/prompt takes none, ACP's
   * idempotencyKey is an unadvertised draft, session/load replays only its own ids and the text),
   * and a marker in the text would sit in the model's context. A re-run send may arrive twice;
   * better than lost.
   */
  async deliveredMsgIds(): Promise<Set<string>> {
    return new Set();
  }

  /**
   * agy can no longer serve the session (its output ended, the session's worker died, a stop it did
   * not answer): its process is stopped and, once gone, handed to the manager as a crash (why: the error a running turn ends on).
   */
  private lose(agy: AgyAcp, why?: string, intended = false): void {
    this.losing = true;
    void agy.close().then((err) => this.onExit(agy, err, why, intended));
  }

  /**
   * agy went away: a running turn ends on an error (no turn_ended, no sink.turn(false): it would reset
   * the crash count and drop the pushed messages), the manager restarts it, session/resume, and sends
   * the pushed messages again. intended (escalate): the turn already ended here, only the messages
   * still waiting in the queue go round again.
   */
  private onExit(agy: AgyAcp, err: Error, why = `进程退出（${err.message}）`, intended = false): void {
    if (this.agy !== agy || this.closed) return;
    this.agy = null;
    this.losing = false;
    this.abortPending("exited");
    clearTimeout(this.turn?.grace);
    if (this.turn?.compact) this.endCompact({ ok: false, error: err.message });
    else if (this.turn) this.emit(unresponsive(why));
    this.turn = null;
    this.ctx.sink.exited(err, intended ? { waiting: this.queue.map((m) => m.msg_id) } : undefined);
  }

  // ---- permissions (session/request_permission) ----

  private async onPermission(req: acp.RequestPermissionRequest, signal: AbortSignal): Promise<acp.RequestPermissionResponse> {
    const call = this.remember(req.toolCall).call;
    const d = decidePermission({
      policy: { ...this.ctx.policy, allowedPaths: this.brainDirs() }, approval: this.approval, readOnly: this.readOnly, cwd: this.ctx.absCwd, platformTools: this.platformNames,
      servers: [PLATFORM_SERVER, ...(this.deps.mcp?.servers ?? []).map((m) => m.name)], readOnlyServers: this.deps.mcp?.readOnly ?? [], agyDirs: [join(this.deps.home, ".gemini", "antigravity-cli", "mcp")],
    }, call);
    if (d.note) this.ctx.log.info({ session: this.ctx.spec.session_id, tool: nameOf(call) }, d.note);
    if (d.action === "deny") this.ctx.log.info({ session: this.ctx.spec.session_id, tool: nameOf(call), reason: d.reason }, "agy tool refused");
    const allowed = d.action === "ask" ? await this.ask(call, signal) : d.action === "allow";
    const turn = this.turn;
    if (allowed === false && turn) {
      turn.denied.push({ tool: nameOf(call), reason: d.action === "deny" ? d.reason : "the user did not allow it" });
      if (turn.steered) setImmediate(() => this.refuseSteered(turn));
    }
    return permissionOutcome(req.options, allowed);
  }

  /**
   * agy 1.5.20 answers a prompt that steered a running one never after refusing one of its tools
   * (without a steer it ends the turn at once; measured #168: still open minutes later). session/cancel,
   * sent after the refusal, ends it as cancelled within seconds; the refusal follow-up then goes on.
   */
  private refuseSteered(turn: Turn): void {
    if (this.turn !== turn || turn.interrupted || turn.escalated || !this.agy || !this.sessionId) return;
    this.ctx.log.info({ session: this.ctx.spec.session_id }, "agy refused a tool of a steered prompt: session/cancel ends the prompt");
    void this.agy.agent.notify(acp.methods.agent.session.cancel, { sessionId: this.sessionId }).catch(() => undefined);
  }

  /**
   * agy keeps the session's long outputs, plans and scratch files in brain/<ACP session id>: the
   * session's own, not a node secret like the rest of .gemini. The ACP session id is agy's cascade id
   * and the brain directory's name (checked in production, #129: sdk_session_id = cascade_id = brain/<id>).
   */
  private brainDirs(): string[] {
    return this.sessionId && SAFE_ID.test(this.sessionId) ? [resolve(this.deps.home, ".gemini", "antigravity-cli", "brain", this.sessionId)] : [];
  }

  /** An approval card: true / false as answered, null when withdrawn (agy gave up the request, interrupt, close, exit). */
  private ask(call: AgyToolCall, signal: AbortSignal): Promise<boolean | null> {
    const id = approvalId(this.ctx.spec.session_id, call.id);
    const ac = new AbortController();
    this.pending.add(ac);
    // agy gave up the request, or its connection ended (agy is exiting: its close event may come later).
    const agy = this.agy;
    const fromAgy = () => ac.abort((agy?.disconnected ? "exited" : "agy") satisfies AbortReason);
    signal.addEventListener("abort", fromAgy, { once: true });
    return new Promise<boolean | null>((resolve) => {
      const settle = (v: boolean | null) => {
        if (!this.pending.delete(ac)) return;
        signal.removeEventListener("abort", fromAgy);
        resolve(v);
      };
      ac.signal.addEventListener("abort", () => {
        if (this.pending.has(ac)) this.ctx.sink.cancelApproval(id, CANCEL_REASON[ac.signal.reason as AbortReason] ?? "interrupted");
        settle(null);
      }, { once: true });
      if (signal.aborted) return fromAgy();
      const description = describeCall(call);
      this.ctx.sink.requestApproval({
        approval_id: id, source: "antigravity_permission", tool_name: approvalToolName(call, this.platformNames), input: approvalInput(call),
        // No "always allow": agy offers allow_once / reject_once only.
        available: ["allow", "deny"],
        tool_use_id: call.id, ...(description ? { description } : {}),
      }).then((res) => settle(res.decision !== "deny"), () => settle(false));
    });
  }

  private abortPending(reason: AbortReason): void {
    for (const ac of [...this.pending]) ac.abort(reason);
  }

  private emit(ev: EventFields): void {
    this.ctx.sink.event(this.turn ? { turn_id: this.turn.id, ...ev } : ev);
  }
}

/** session/new answered auth_required (-32000). */
class NotLoggedIn extends Error {}

/** agy's "not logged in": session/new's auth_required, else (resume, load, prompt) only agy's wording. */
function isLoginError(err: unknown): boolean {
  return err instanceof NotLoggedIn || isAuthError(String((err as Error | null)?.message ?? ""));
}
