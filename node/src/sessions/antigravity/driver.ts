// One Antigravity employee = one agy SDK query (agy-sdk/: agy's process, stream-json protocol,
// sidecar folder, PreToolUse hook, interrupts and restarts). This driver holds the platform side:
// session turns and their events, the platform MCP tools on the loopback tool host, permissions
// (decidePermission, approval cards), read-only sessions, attached images, /compact.
import { spawn } from "node:child_process";
import { mkdirSync, writeFileSync } from "node:fs";
import { basename, join } from "node:path";
import { AgyPromptStream, AgyStartError, query, resultMessage, type AgyAbortReason, type AgyMcpServerConfig, type AgyMessage, type AgyOptions, type AgyPermissionResult, type AgyQuery, type AgyResultMessage, type AgySpawn } from "../../agy-sdk/index.js";
import type { AntigravitySessionOptions, ApprovalCancel, SessionInit } from "../../protocol.js";
import type { LoopbackToolHost } from "../../toolhost/http-server.js";
import { approvalId, newId } from "../../util/ids.js";
import { textEvent } from "../claude/mapper.js";
import type { Confine } from "../confine.js";
import { imageData, type LoadedImage } from "../images.js";
import { ResumeFailed, type CompactResult, type Driver, type DriverContext, type EventFields, type ModeApplied, type ModeChange, type ModelOption, type OutgoingMessage, type StartResult } from "../types.js";
import { approvalInput, approvalToolName, deniedNotice, PLATFORM_SERVER, resultError, toolEnded, toolStarted, turnEnded, type AgyToolCall } from "./mapper.js";
import { decidePermission, permissionResult } from "./permissions.js";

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
  pluginServers?: Record<string, AgyMcpServerConfig>;
  /** Deny rules of agy's settings.json (repeated in --settings, which replaces the list). */
  baseDeny?: () => string[];
  /** agy's models (agy models), for session.opened. */
  models?: () => Promise<ModelOption[]>;
  /** How long a start waits for agy's init event; default 60 s. */
  setupTimeoutMs?: number;
  /** What a session start learned about the node's agy (no timer): the adapter updates hello.runtimes. */
  onStatus?: (s: "opened" | "not_logged_in" | "not_installed") => void;
}

export const AGY_NOT_INSTALLED = "Antigravity CLI (agy) is not installed on this node: install it with the official script (https://antigravity.google/cli/install.sh) and log in with `agy acp --login`";
export const AGY_NOT_LOGGED_IN = "agy is not logged in on this node: run `agy acp --login` as the node user";

const PDF = "application/pdf";
/** How a withdrawn approval card is reported, by why the SDK aborted the tool call. */
const CANCEL_REASON: Record<AgyAbortReason, ApprovalCancel["reason"]> = { agy: "interrupted", interrupted: "interrupted", closed: "session_closed", exited: "process_restarted" };

interface Turn {
  id: string;
  /** Assistant text since the last tool call (a "text" event when a tool starts or the turn ends). */
  segment: string;
  /** A /compact: its output is not shown, its end settles compact(). */
  compact?: (r: CompactResult) => void;
}

export class AntigravityDriver implements Driver {
  private q: AgyQuery | null = null;
  private prompt: AgyPromptStream | null = null;
  private turn: Turn | null = null;
  private readonly queue: OutgoingMessage[] = [];
  private conversationId: string | null;
  private closed = false;
  private model: string | undefined;
  private models: ModelOption[] = [];
  private approval: "ask" | "auto";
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
    return this.turn !== null;
  }

  private get readOnly(): boolean {
    return this.opts.read_only || this.ctx.policy.readOnly;
  }

  private get platformNames(): string[] {
    return this.ctx.spec.platform_tools.map((t) => t.name);
  }

  /** Where a message's images are copied for agy (inside the sidecar, an --add-dir folder; read-only sessions may read it). */
  private get imagesDir(): string {
    return join(this.sidecarDir, "images");
  }

  async start(): Promise<StartResult> {
    this.closed = false;
    const command = this.deps.command();
    if (!command) {
      this.deps.onStatus?.("not_installed");
      throw new Error(AGY_NOT_INSTALLED);
    }
    const prompt = new AgyPromptStream();
    const q = query({ prompt, options: this.options(command) });
    [this.q, this.prompt] = [q, prompt]; // before agy's init: a close() meanwhile stops this agy
    try {
      await q.initialized();
    } catch (err) {
      q.close();
      if (this.q === q) this.q = this.prompt = null;
      throw this.startError(err as Error);
    }
    this.conversationId = q.conversationId;
    void this.consume(q);
    this.deps.onStatus?.("opened");
    this.models = (await this.deps.models?.().catch(() => [])) ?? [];
    return { sdk_session_id: this.conversationId, init: this.init() };
  }

  private options(command: string[]): AgyOptions {
    const { spec } = this.ctx;
    return {
      executable: command, env: this.ctx.env, cwd: this.ctx.absCwd, sidecarDir: this.sidecarDir, logger: this.ctx.log,
      ...(this.model ? { model: this.model } : {}), ...(this.conversationId ? { resume: this.conversationId } : {}),
      appendSystemPrompt: [this.opts.system_append, this.ctx.systemExtra].filter(Boolean).join("\n\n"),
      // Every agy start rotates the platform URL (the previous one stops working), then takes the hook URL of that route.
      mcpServers: () => ({ ...this.deps.pluginServers, [PLATFORM_SERVER]: { type: "http", url: this.deps.toolhost.rotate(spec.session_id, spec.platform_tools, (tool, args) => this.ctx.sink.callTool(tool, args)) } }),
      hookHost: { url: (handler) => this.deps.toolhost.setHook(spec.session_id, handler)! },
      hookCommand: this.deps.hookCommand,
      canUseTool: (name, input, o) => this.canUseTool({ name, args: input }, o.toolUseId, o.signal),
      // No --add-dir for ctx.extraDirs (the shared folder): agy would run the hooks and MCP servers anyone
      // writing there puts in .agents/. decidePermission approves reads there instead.
      disallowedTools: () => this.deps.baseDeny?.() ?? [], readOnly: this.readOnly,
      ...(this.deps.confine ? { spawn: confined(this.deps.confine) } : {}),
      ...(this.deps.setupTimeoutMs ? { startTimeoutMs: this.deps.setupTimeoutMs } : {}),
    };
  }

  /** An SDK start failure in platform terms: a lost conversation is ResumeFailed, a missing login is reported. */
  private startError(err: Error): Error {
    if (!(err instanceof AgyStartError)) return err;
    if (err.kind === "resume") return new ResumeFailed(err.message);
    if (err.kind !== "auth") return err;
    this.noteLoggedOut();
    return new Error(AGY_NOT_LOGGED_IN);
  }

  private noteLoggedOut(): void {
    this.deps.onStatus?.("not_logged_in");
    this.ctx.sink.event({ kind: "error", code: "auth_failed", message: AGY_NOT_LOGGED_IN, fatal: false });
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
    if (!this.q || this.closed) throw new Error("agy session is not running");
    if (this.turn) {
      // One prompt at a time: a message for a running turn waits for its end.
      if (msg.priority === "now") this.queue.unshift(msg);
      else this.queue.push(msg);
      return this.turn.compact ? {} : { turn_id: this.turn.id };
    }
    return { turn_id: this.startTurn(msg) };
  }

  private startTurn(msg: OutgoingMessage, compact?: (r: CompactResult) => void): string {
    const turn: Turn = { id: newId("t_"), segment: "", ...(compact ? { compact } : {}) };
    this.turn = turn;
    if (!compact) {
      this.ctx.sink.turn(true);
      this.emit({ kind: "turn_started", trigger_msg_ids: [msg.msg_id], tools: this.platformNames.map((t) => `mcp__platform__${t}`) });
    }
    // After push() has returned the turn id: a failure (copying the images) ends the turn as an error.
    queueMicrotask(() => this.send(turn, msg));
    return turn.id;
  }

  private send(turn: Turn, msg: OutgoingMessage): void {
    if (this.turn !== turn) return;
    try {
      this.prompt!.send(promptText(msg.text, this.stageImages(msg.images)));
    } catch (err) {
      this.finishTurn(resultMessage({ status: "ERROR", error: (err as Error).message }, { usage: {}, startedAt: Date.now() }));
    }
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

  private async consume(q: AgyQuery): Promise<void> {
    try {
      for await (const m of q) this.onMessage(m);
    } catch (err) {
      if (q === this.q && !this.closed) this.onExit(err as Error);
    }
  }

  private onMessage(m: AgyMessage): void {
    const turn = this.turn;
    if (!turn || this.closed) return;
    if (m.type === "result") return this.finishTurn(m);
    if (turn.compact) return;
    if (m.type === "assistant") {
      turn.segment += m.text_delta;
      return this.ctx.sink.delta(m.text_delta, turn.id);
    }
    if (m.type === "tool_use") {
      this.flushText(turn);
      return this.emit(toolStarted(m.id, { name: m.name, args: m.input }, this.platformNames));
    }
    if (m.type === "tool_result") this.emit(toolEnded(m.id, m.ok, m.duration_ms));
  }

  private flushText(turn: Turn): void {
    if (turn.segment) this.emit(textEvent(turn.segment, false));
    turn.segment = "";
  }

  /** A result ends the turn: the text, a refusal notice, an error, turn_ended. */
  private finishTurn(r: AgyResultMessage): void {
    const turn = this.turn!;
    if (turn.compact) return this.endCompact(r.subtype === "success" ? { ok: true } : { ok: false, error: r.error ?? `compaction ended with ${r.status}` });
    const text = turn.segment || (r.subtype === "success" ? r.response : "");
    if (text) this.emit(textEvent(text, true));
    const denied = deniedNotice(r);
    if (denied) this.emit(denied);
    if (r.start_failure === "auth") this.noteLoggedOut();
    const error = r.start_failure === "auth" ? AGY_NOT_LOGGED_IN : r.error;
    if (r.is_error) this.emit(resultError(error ?? `agy ended the turn with ${r.status || "no status"}`, r.agy_error));
    this.emit(turnEnded(r));
    this.turn = null;
    this.ctx.sink.turn(false);
    this.next();
  }

  private next(): void {
    const next = this.queue.shift();
    if (next) void this.push(next).catch((err: Error) => this.ctx.log.warn({ err: err.message }, "queued agy message failed"));
  }

  async interrupt(): Promise<string[]> {
    if (this.turn && !this.turn.compact) await this.q?.interrupt();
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
      this.model = this.opts.model = model;
      await this.q?.setModel(model);
    }
    if (mode === "bypassPermissions") this.approval = "auto";
    if (mode === "default" || mode === "acceptEdits") this.approval = "ask";
    this.opts.approval = this.approval;
    return { permission_mode: this.approval === "auto" ? "bypassPermissions" : "default", ...(this.model ? { model: this.model } : {}), applies: "next_turn" };
  }

  /** session.compact: "/compact <instructions>" sent as a message (agy compacts into a checkpoint). */
  async compact(instructions: string): Promise<CompactResult> {
    if (!this.q || this.closed) return { ok: false, error: "no agy session" };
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
    if (this.turn?.compact) this.endCompact({ ok: false, error: "session closed" });
    const q = this.q;
    this.q = this.prompt = null;
    q?.close();
    this.deps.toolhost.remove(this.ctx.spec.session_id);
    if (this.turn) this.ctx.sink.turn(false);
    this.turn = null;
  }

  /** agy went away on its own: the manager handles the crash. */
  private onExit(err: Error): void {
    this.q = this.prompt = null;
    if (this.turn?.compact) this.endCompact({ ok: false, error: err.message });
    this.turn = null;
    this.ctx.sink.exited(err);
  }

  // ---- permissions (the SDK's canUseTool) ----

  private async canUseTool(call: AgyToolCall, toolUseId: string, signal: AbortSignal): Promise<AgyPermissionResult> {
    const d = decidePermission({ policy: { ...this.ctx.policy, readOnly: this.readOnly }, approval: this.approval, cwd: this.ctx.absCwd, platformTools: this.platformNames, agyDirs: [join(this.deps.home, ".gemini", "antigravity-cli", "mcp"), this.imagesDir] }, call);
    if (d.action === "deny") this.ctx.log.info({ session: this.ctx.spec.session_id, tool: call.name, reason: d.reason }, "agy tool refused");
    if (d.action !== "ask") return permissionResult(d);
    return (await this.ask(call, toolUseId, signal)) ? { behavior: "allow" } : { behavior: "deny", message: "the user did not allow it" };
  }

  /** An approval card; withdrawn when the SDK gives up on the call (agy's hook timeout, interrupt, close, exit). */
  private ask(call: AgyToolCall, toolUseId: string, signal: AbortSignal): Promise<boolean> {
    const id = approvalId(this.ctx.spec.session_id, toolUseId);
    return new Promise((resolve) => {
      let open = true;
      const settle = (allowed: boolean) => {
        if (!open) return;
        open = false;
        signal.removeEventListener("abort", onAbort);
        resolve(allowed);
      };
      const onAbort = () => {
        if (open) this.ctx.sink.cancelApproval(id, CANCEL_REASON[signal.reason as AgyAbortReason] ?? "interrupted");
        settle(false);
      };
      if (signal.aborted) return onAbort();
      signal.addEventListener("abort", onAbort, { once: true });
      const description = summary(call);
      this.ctx.sink.requestApproval({
        approval_id: id, source: "antigravity_permission", tool_name: approvalToolName(call, this.platformNames), input: approvalInput(call),
        // No "always allow": agy's HOME (and its permission grants) is shared by every session of the node.
        available: ["allow", "deny"],
        tool_use_id: toolUseId, ...(description ? { description } : {}),
      }).then((res) => settle(res.decision !== "deny"), () => settle(false));
    });
  }

  private emit(ev: EventFields): void {
    this.ctx.sink.event(this.turn ? { turn_id: this.turn.id, ...ev } : ev);
  }
}

/** The SDK's spawn with the node's confinement around the command. */
function confined(confine: Confine): AgySpawn {
  return (command, args, options) => {
    const c = confine(command, args);
    return spawn(c.cmd, c.args, options);
  };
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
