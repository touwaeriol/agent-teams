// One Antigravity employee = one long-running `agy --input-format stream-json --output-format
// stream-json` child (agy's headless mode, docs: antigravity.google/docs/cli/headless; behaviour
// measured with agy 1.5.19, thread #64). Each user message is one {"event":"user"} line on stdin;
// stdout streams init / step_update / result events. The system prompt, the platform MCP server
// and the PreToolUse hook live in a per-session sidecar folder (sidecar.ts) given with --add-dir;
// the hook brings every tool call to this driver over the loopback tool host (permissions.ts).
// An interrupt is SIGINT (agy ends the turn and exits); the next message starts agy again with
// --conversation <id>, as does a model change.
import type { Confine } from "../confine.js";
import type { AntigravitySessionOptions, ApprovalResolve, SessionInit } from "../../protocol.js";
import type { LoopbackToolHost } from "../../toolhost/http-server.js";
import { approvalId, newId } from "../../util/ids.js";
import { textEvent } from "../claude/mapper.js";
import { imageData, type LoadedImage } from "../images.js";
import { NdjsonProcess, type NdjsonExit } from "../ndjson.js";
import { ResumeFailed, type CompactResult, type Driver, type DriverContext, type EventFields, type ModeApplied, type ModeChange, type ModelOption, type OutgoingMessage, type StartResult } from "../types.js";
import { addUsage, approvalInput, approvalToolName, deniedNotice, interrupted, isAuthError, parseAgyError, resultError, stepCall, toolEnded, toolStarted, turnEnded, type AgyResult, type AgyToolCall, type StepUpdate, type Usage } from "./mapper.js";
import { decidePermission, hookAnswer } from "./permissions.js";
import { removeSidecar, writeSidecar, type AgyMcpServer } from "./sidecar.js";
import { mkdirSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";

export interface AntigravityDriverDeps {
  /** Wraps the agy process (session confinement). */
  confine?: Confine;
  toolhost: LoopbackToolHost;
  /** The agy executable (and leading args), null when agy is not installed on this node. */
  command: () => string[] | null;
  /** agy's HOME: the sidecar folders live under it, and agy reads its MCP schema cache there. */
  home: string;
  /** The shell command agy runs as the PreToolUse hook, given the hook URL. */
  hookCommand: (url: string) => string;
  /** Plugin MCP servers (sessions/plugins.ts agyMcpServers). */
  pluginServers?: Record<string, AgyMcpServer>;
  /** Deny rules of agy's settings.json (repeated in --settings, which replaces the list). */
  baseDeny?: () => string[];
  /** agy's models (agy models), for session.opened. */
  models?: () => Promise<ModelOption[]>;
  /** How long a start waits for agy's init event; default 60 s. */
  setupTimeoutMs?: number;
  /**
   * What a session start learned about the node's agy (on-demand re-check, no timer): opened
   * (logged in), not_logged_in or not_installed. The adapter updates hello.runtimes.
   */
  onStatus?: (s: "opened" | "not_logged_in" | "not_installed") => void;
}

/** How long an error result waits for agy's AGY_ERROR stderr line (both are written together). */
const AGY_ERROR_WAIT_MS = 250;

export const AGY_NOT_INSTALLED = "Antigravity CLI (agy) is not installed on this node: install it with the official script (https://antigravity.google/cli/install.sh) and log in with `agy acp --login`";
export const AGY_NOT_LOGGED_IN = "agy is not logged in on this node: run `agy acp --login` as the node user";

const PDF = "application/pdf";
/** A retired agy that has not exited after this long is killed. */
const RETIRE_KILL_MS = 15_000;

type Pending = { approvalId: string; resolve: (v: unknown) => void };
type Tool = { startedAt: number; ended: boolean };
/** What a starting agy answered first: its init, or a result/exit before it (a failure). */
type Setup = { init: { conversation_id?: string } } | { failure: string };

export class AntigravityDriver implements Driver {
  private proc: NdjsonProcess | null = null;
  /** The agy start in progress: every caller waits for this one instead of starting another. */
  private starting: Promise<void> | null = null;
  /** agy's conversation id (sdk_session_id). */
  private conversationId: string | null;
  private turnId: string | null = null;
  private turnStartedAt: number | undefined;
  /** Assistant text since the last tool call (a "text" event when a tool starts or the turn ends). */
  private segment = "";
  private usage: Usage = {};
  private readonly queue: OutgoingMessage[] = [];
  private readonly tools = new Map<number, Tool>();
  private readonly pending = new Set<Pending>();
  /** A /compact in progress: its output is not shown. */
  private compactDone: ((r: CompactResult) => void) | null = null;
  /** The agy we asked to go away (interrupt, model change) and the turn it may still end; never a crash. */
  private retiring: { proc: NdjsonProcess; turnId: string | null } | null = null;
  /** Start agy again (the model changed) once the turn is over. */
  private restart = false;
  private closed = false;
  private model: string | undefined;
  private models: ModelOption[] = [];
  private approval: "ask" | "auto";
  private agyError: Record<string, unknown> | undefined;
  /** An error result waiting for its AGY_ERROR detail (stderr): ends the turn now. */
  private flushError: (() => void) | null = null;
  private readonly opts: AntigravitySessionOptions;
  private readonly sidecarDir: string;

  constructor(private readonly ctx: DriverContext, private readonly deps: AntigravityDriverDeps) {
    this.opts = ctx.spec.antigravity ?? { model: "", read_only: true, approval: "ask" };
    this.approval = this.opts.approval;
    this.conversationId = ctx.spec.resume?.sdk_session_id ?? null;
    this.model = this.opts.model || undefined;
    this.sidecarDir = join(deps.home, "sessions", ctx.spec.session_id.replace(/[^A-Za-z0-9_-]/g, "_"));
  }

  get busy(): boolean {
    return this.turnId !== null;
  }

  private get readOnly(): boolean {
    return this.opts.read_only || this.ctx.policy.readOnly;
  }

  private get platformNames(): string[] {
    return this.ctx.spec.platform_tools.map((t) => t.name);
  }

  private get compacting(): boolean {
    return this.compactDone !== null;
  }

  async start(): Promise<StartResult> {
    this.closed = false;
    await this.ensureProc();
    this.deps.onStatus?.("opened");
    this.models = (await this.deps.models?.().catch(() => [])) ?? [];
    return { sdk_session_id: this.conversationId, init: this.init() };
  }

  /** Where a message's images are copied for agy (inside the sidecar, an --add-dir folder; read-only sessions may read it). */
  private get imagesDir(): string {
    return join(this.sidecarDir, "images");
  }

  /**
   * session.send images are saved in the daemon's state folder, outside every folder agy may read: each is
   * copied into the sidecar and given to agy by that path (removed with the sidecar on close).
   */
  private stageImages(images: LoadedImage[] | undefined): LoadedImage[] | undefined {
    if (!images?.length) return images;
    mkdirSync(this.imagesDir, { recursive: true, mode: 0o700 });
    return images.map((i) => {
      const path = join(this.imagesDir, basename(i.path));
      writeFileSync(path, imageData(i), { mode: 0o600 });
      return { ...i, path };
    });
  }

  private async ensureProc(): Promise<void> {
    if (this.proc) return;
    this.starting ??= this.spawn().finally(() => (this.starting = null));
    await this.starting;
  }

  /**
   * Starts agy (resuming the conversation when there is one) and waits for its init. agy starts a
   * new conversation when it does not know the id (a warning on stderr): that is ResumeFailed.
   */
  private async spawn(): Promise<void> {
    const command = this.deps.command();
    if (!command) {
      this.deps.onStatus?.("not_installed");
      throw new Error(AGY_NOT_INSTALLED);
    }
    const proc = new NdjsonProcess({ command, args: this.args(), env: this.ctx.env, cwd: this.ctx.absCwd, log: this.ctx.log, name: "agy", ...(this.deps.confine ? { confine: this.deps.confine } : {}) });
    const setup = this.setup(proc);
    proc.on("message", (m) => this.onMessage(proc, m));
    proc.on("stderr", (line) => this.onStderr(line));
    proc.on("exit", (e) => this.onExit(proc, e));
    try {
      await proc.start();
    } catch (err) {
      throw new Error(`cannot start agy: ${(err as Error).message}`);
    }
    const r = await setup;
    if ("failure" in r) {
      proc.stop();
      if (isAuthError(r.failure)) {
        this.deps.onStatus?.("not_logged_in");
        this.ctx.sink.event({ kind: "error", code: "auth_failed", message: AGY_NOT_LOGGED_IN, fatal: false });
        throw new Error(AGY_NOT_LOGGED_IN);
      }
      throw new Error(`agy did not start: ${r.failure}`.slice(0, 500));
    }
    const id = r.init.conversation_id;
    if (this.conversationId && id !== this.conversationId) {
      proc.stop();
      throw new ResumeFailed(`agy no longer has conversation ${this.conversationId}`);
    }
    if (!id) {
      proc.stop();
      throw new Error("agy did not report a conversation id");
    }
    if (this.closed) {
      proc.stop();
      throw new Error("agy session closed");
    }
    this.conversationId = id;
    this.proc = proc;
  }

  /** agy's arguments: stream-json both ways, the sidecar and shared folders, session settings, model, conversation. */
  private args(): string[] {
    const url = this.deps.toolhost.rotate(this.ctx.spec.session_id, this.ctx.spec.platform_tools, (tool, args) => this.ctx.sink.callTool(tool, args));
    const hook = this.deps.toolhost.setHook(this.ctx.spec.session_id, (p, signal) => this.onHook(p, signal));
    const sidecar = writeSidecar({
      dir: this.sidecarDir, cwd: this.ctx.absCwd, systemPrompt: this.systemPrompt(), platformUrl: url, plugins: this.deps.pluginServers ?? {},
      hookCommand: this.deps.hookCommand(hook!), readOnly: this.readOnly, baseDeny: this.deps.baseDeny?.() ?? [], log: this.ctx.log,
    });
    return [
      "--input-format", "stream-json", "--output-format", "stream-json",
      "--add-dir", sidecar.dir, ...(this.ctx.extraDirs ?? []).flatMap((d) => ["--add-dir", d]),
      "--settings", sidecar.settings,
      ...(this.model ? ["--model", this.model] : []),
      ...(this.conversationId ? ["--conversation", this.conversationId] : []),
    ];
  }

  private systemPrompt(): string {
    return [this.opts.system_append, this.ctx.systemExtra].filter(Boolean).join("\n\n");
  }

  /** Resolves with agy's init, or with a failure when a result, an exit or the timeout comes first. */
  private setup(proc: NdjsonProcess): Promise<Setup> {
    return new Promise((resolve) => {
      const timer = setTimeout(() => done({ failure: "no init from agy in time" }), this.deps.setupTimeoutMs ?? 60_000);
      const onMessage = (m: Record<string, unknown>) => {
        if (m.event === "init") done({ init: { conversation_id: String(m.conversation_id ?? "") } });
        else if (m.event === "result") done({ failure: String((m.result as AgyResult | undefined)?.error ?? "agy ended before init") });
      };
      const onExit = (e: NdjsonExit) => done({ failure: e.stderr.at(-1) ?? `agy exited (${e.code ?? e.signal})` });
      const done = (r: Setup) => {
        clearTimeout(timer);
        proc.off("message", onMessage);
        proc.off("exit", onExit);
        resolve(r);
      };
      proc.on("message", onMessage);
      proc.on("exit", onExit);
    });
  }

  private init(): SessionInit {
    return {
      ...(this.model ? { model: this.model } : {}),
      tools: this.platformNames.map((t) => `mcp__platform__${t}`),
      permission_mode: `agy/${this.approval}${this.readOnly ? "/read_only" : ""}`,
      mcp_servers: [{ name: "platform", status: "connected" }],
      ...(this.models.length ? { models: this.models } : {}),
    };
  }

  // ---- turns ----

  async push(msg: OutgoingMessage): Promise<{ turn_id?: string }> {
    if (!this.conversationId || this.closed) throw new Error("agy session is not running");
    if (this.turnId) {
      // One prompt at a time: a message for a running turn waits for its end.
      if (msg.priority === "now") this.queue.unshift(msg);
      else this.queue.push(msg);
      return this.compacting ? {} : { turn_id: this.turnId };
    }
    return { turn_id: this.startTurn(msg, false) };
  }

  private startTurn(msg: OutgoingMessage, quiet: boolean): string {
    const turnId = newId("t_");
    this.turnId = turnId;
    this.turnStartedAt = Date.now();
    this.segment = "";
    this.usage = {};
    this.agyError = undefined;
    if (!quiet) {
      this.ctx.sink.turn(true);
      this.emit({ kind: "turn_started", trigger_msg_ids: [msg.msg_id], tools: this.platformNames.map((t) => `mcp__platform__${t}`) });
    }
    void this.send(turnId, msg);
    return turnId;
  }

  /**
   * Writes the prompt, starting agy again first when it is not running (after an interrupt or a model change).
   * Any failure, copying the images included, ends the turn as an error.
   */
  private async send(turnId: string, msg: OutgoingMessage): Promise<void> {
    try {
      await this.ensureProc();
      if (this.turnId !== turnId) return;
      this.proc!.write({ event: "user", message: { content: promptText(msg.text, this.stageImages(msg.images)) } });
    } catch (err) {
      if (this.turnId !== turnId) return;
      this.finishTurn({ status: "ERROR", error: (err as Error).message });
    }
  }

  private onMessage(proc: NdjsonProcess, m: Record<string, unknown>): void {
    if (this.closed || !this.turnId) return;
    const current = proc === this.proc || (proc === this.retiring?.proc && this.retiring.turnId === this.turnId);
    if (!current) return;
    if (m.event === "step_update") return this.onStep((m.step_update ?? {}) as StepUpdate);
    if (m.event === "result") return this.onResult((m.result ?? {}) as AgyResult);
  }

  /**
   * agy writes an error's AGY_ERROR line to stderr and its result to stdout: two pipes, either may come
   * first. An error result without the detail yet waits for it (the line, agy's exit, or AGY_ERROR_WAIT_MS).
   */
  private onResult(r: AgyResult): void {
    if (r.status === "SUCCESS" || interrupted(r) || this.agyError) return this.finishTurn(r);
    const turnId = this.turnId;
    const timer = setTimeout(() => this.flushError?.(), AGY_ERROR_WAIT_MS);
    this.flushError = () => {
      clearTimeout(timer);
      this.flushError = null;
      if (this.turnId === turnId) this.finishTurn(r);
    };
  }

  private onStep(s: StepUpdate): void {
    addUsage(this.usage, s.usage);
    if (this.compacting) return;
    if (s.step_type === "agent_response" && s.text_delta) {
      this.segment += s.text_delta;
      this.ctx.sink.delta(s.text_delta, this.turnId ?? undefined);
      return;
    }
    if (s.step_type === "tool" && typeof s.step_index === "number") this.onTool(s.step_index, s);
  }

  private onTool(index: number, s: StepUpdate): void {
    const id = `${this.conversationId}:${index}`;
    let tool = this.tools.get(index);
    if (!tool) {
      if (this.segment) this.emit(textEvent(this.segment, false));
      this.segment = "";
      tool = { startedAt: Date.now(), ended: false };
      this.tools.set(index, tool);
      this.emit(toolStarted(id, stepCall(s), this.platformNames));
    }
    if (s.state === "ACTIVE" || tool.ended) return;
    tool.ended = true;
    this.emit(toolEnded(id, s, tool.startedAt));
  }

  /** A result (or a failure standing for one) ends the turn: the text, a refusal notice, an error, turn_ended. */
  private finishTurn(r: AgyResult): void {
    if (this.compacting) return this.endCompact(r.status === "SUCCESS" ? { ok: true } : { ok: false, error: r.error ?? `compaction ended with ${r.status}` });
    const text = this.segment || (r.status === "SUCCESS" ? (r.response ?? "") : "");
    if (text) this.emit(textEvent(text, true));
    const denied = deniedNotice(r);
    if (denied) this.emit(denied);
    if (r.status !== "SUCCESS" && !interrupted(r)) this.emit(resultError(r.error ?? `agy ended the turn with ${r.status ?? "no status"}`, this.agyError));
    this.emit(turnEnded(r, this.usage, this.turnStartedAt));
    this.endTurn();
  }

  private endTurn(): void {
    this.turnId = null;
    this.segment = "";
    this.tools.clear();
    this.ctx.sink.turn(false);
    if (this.restart) this.retire("end");
    this.next();
  }

  private next(): void {
    const next = this.queue.shift();
    if (next) void this.push(next).catch((err: Error) => this.ctx.log.warn({ err: err.message }, "queued agy message failed"));
  }

  /**
   * Lets the running agy go (SIGINT: it ends the turn with result interrupted and exits; end: stdin
   * closed, it exits when idle); the next message starts agy again with --conversation.
   */
  private retire(how: "SIGINT" | "end"): void {
    this.restart = false;
    const proc = this.proc;
    if (!proc) return;
    this.proc = null;
    this.retiring = { proc, turnId: this.turnId };
    if (how === "SIGINT") proc.signal("SIGINT");
    else proc.endInput();
    setTimeout(() => proc.running && proc.signal("SIGKILL"), RETIRE_KILL_MS).unref();
  }

  async interrupt(): Promise<string[]> {
    if (this.turnId && !this.compacting) {
      this.cancelPending("interrupted");
      // agy still starting for this turn: nothing to stop, the turn just ends.
      if (this.proc) this.retire("SIGINT");
      else this.finishTurn({ status: "INTERRUPTED", finished_reason: "interrupted" });
    }
    return this.queue.map((m) => m.msg_id);
  }

  /**
   * set_mode: bypassPermissions → tool calls approved here, default → asked (from the next hook
   * call); a model change starts agy again with --model (after the running turn). agy has no
   * separate effort: it is part of the model id.
   */
  async setMode(change: ModeChange): Promise<ModeApplied> {
    const { mode, model } = change;
    if (mode === "bypassPermissions" && this.readOnly) throw new Error("a read-only session cannot skip permission prompts");
    if (model && model !== this.model) {
      this.model = model;
      this.opts.model = model;
      if (this.turnId) this.restart = true;
      else this.retire("end");
    }
    if (mode === "bypassPermissions") this.approval = "auto";
    if (mode === "default" || mode === "acceptEdits") this.approval = "ask";
    this.opts.approval = this.approval;
    return { permission_mode: this.approval === "auto" ? "bypassPermissions" : "default", ...(this.model ? { model: this.model } : {}), applies: "next_turn" };
  }

  /** session.compact: "/compact <instructions>" sent as a message (agy compacts into a checkpoint). */
  async compact(instructions: string): Promise<CompactResult> {
    if (!this.conversationId || this.closed) return { ok: false, error: "no agy session" };
    if (this.turnId) return { ok: false, error: "busy: a turn is running" };
    return new Promise<CompactResult>((resolve) => {
      this.compactDone = resolve;
      this.startTurn({ msg_id: newId("m_compact_"), text: `/compact${instructions ? ` ${instructions}` : ""}`, priority: "next" }, true);
    });
  }

  private endCompact(r: CompactResult): void {
    const done = this.compactDone;
    this.compactDone = null;
    this.turnId = null;
    this.segment = "";
    done?.(r);
    if (!this.closed) this.next();
  }

  async close(): Promise<void> {
    this.closed = true;
    if (this.compacting) this.endCompact({ ok: false, error: "session closed" });
    this.cancelPending("session_closed");
    const proc = this.proc;
    this.proc = null;
    proc?.stop();
    this.retiring?.proc.stop();
    this.retiring = null;
    this.deps.toolhost.remove(this.ctx.spec.session_id);
    removeSidecar(this.sidecarDir);
    if (this.turnId) this.ctx.sink.turn(false);
    this.turnId = null;
  }

  private onStderr(line: string): void {
    const e = parseAgyError(line);
    if (!e) return;
    this.agyError = e;
    this.flushError?.();
  }

  /**
   * agy went away. One we let go (interrupt, model change) ends its turn as cancelled if it is
   * still open; the next message starts agy again. Otherwise it is a crash the manager handles.
   */
  private onExit(proc: NdjsonProcess, e: NdjsonExit): void {
    if (this.closed) return;
    this.flushError?.(); // all of stderr has been read by now
    if (proc === this.retiring?.proc) {
      const { turnId } = this.retiring;
      this.retiring = null;
      if (turnId && this.turnId === turnId) this.finishTurn({ status: "INTERRUPTED", finished_reason: "interrupted" });
      return;
    }
    if (proc !== this.proc) return;
    this.proc = null;
    this.cancelPending("process_restarted");
    const reason = `agy exited (${e.code ?? e.signal})${e.stderr.length ? `: ${e.stderr.at(-1)}` : ""}`;
    if (this.compacting) this.endCompact({ ok: false, error: reason });
    this.turnId = null;
    this.ctx.sink.exited(new Error(reason));
  }

  // ---- the PreToolUse hook ----

  private async onHook(payload: Record<string, unknown>, signal: AbortSignal): Promise<unknown> {
    const tc = (payload.toolCall ?? {}) as { name?: unknown; args?: unknown; id?: unknown };
    const call: AgyToolCall = { name: String(tc.name ?? ""), args: tc.args && typeof tc.args === "object" && !Array.isArray(tc.args) ? (tc.args as Record<string, unknown>) : {} };
    const d = decidePermission({ policy: { ...this.ctx.policy, readOnly: this.readOnly }, approval: this.approval, cwd: this.ctx.absCwd, platformTools: this.platformNames, agyDirs: [join(this.deps.home, ".gemini", "antigravity-cli", "mcp"), this.imagesDir] }, call);
    if (d.action === "deny") this.ctx.log.info({ session: this.ctx.spec.session_id, tool: call.name, reason: d.reason }, "agy tool refused");
    if (d.action !== "ask") return hookAnswer(d);
    const allowed = await this.ask(call, typeof tc.id === "string" ? tc.id : newId("tc_"), signal);
    return hookAnswer(allowed ? { action: "approve" } : { action: "deny", reason: "the user did not allow it" });
  }

  private ask(call: AgyToolCall, toolUseId: string, signal: AbortSignal): Promise<boolean> {
    const id = approvalId(this.ctx.spec.session_id, toolUseId);
    return new Promise((resolve) => {
      const entry: Pending = { approvalId: id, resolve: (v) => resolve(v === true) };
      this.pending.add(entry);
      // agy gave up on the hook (its timeout, the turn interrupted): the card goes away.
      signal.addEventListener("abort", () => {
        if (this.pending.has(entry)) this.ctx.sink.cancelApproval(id, "interrupted");
        this.settle(entry, false);
      }, { once: true });
      const description = summary(call);
      this.ctx.sink.requestApproval({
        approval_id: id, source: "antigravity_permission", tool_name: approvalToolName(call, this.platformNames), input: approvalInput(call),
        // No "always allow": agy's HOME (and its permission grants) is shared by every session of the node.
        available: ["allow", "deny"],
        tool_use_id: toolUseId, ...(description ? { description } : {}),
      }).then(
        (res: ApprovalResolve) => this.settle(entry, res.decision !== "deny"),
        () => this.settle(entry, false),
      );
    });
  }

  private settle(entry: Pending, allowed: boolean): void {
    if (!this.pending.delete(entry)) return;
    entry.resolve(allowed);
  }

  /** Interrupt / close / exit: open approval cards are withdrawn and their tool calls refused. */
  private cancelPending(reason: "interrupted" | "session_closed" | "process_restarted"): void {
    for (const e of [...this.pending]) {
      this.ctx.sink.cancelApproval(e.approvalId, reason);
      this.settle(e, false);
    }
  }

  private emit(ev: EventFields): void {
    this.ctx.sink.event(this.turnId ? { turn_id: this.turnId, ...ev } : ev);
  }
}

function summary(call: AgyToolCall): string {
  const s = call.args.toolSummary ?? call.args.Description;
  return typeof s === "string" ? s.slice(0, 500) : "";
}

/**
 * The message as agy's stream input: text only (agy 1.5.19 refuses other blocks), so attached
 * images (legacy session.send images) are given by path; agy reads them with its file tools.
 */
export function promptText(text: string, images: LoadedImage[] | undefined): string {
  if (!images?.length) return text;
  const kind = (i: LoadedImage) => (i.media_type === PDF ? "PDF" : "图片");
  return `${text}\n\n[附件已保存在本机，请用文件工具读取：${images.map((i) => `${kind(i)} ${i.path}`).join("、")}]`;
}
