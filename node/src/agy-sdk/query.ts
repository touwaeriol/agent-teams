// query(): one agy conversation over `agy --input-format stream-json --output-format stream-json`
// (headless mode). One long-running agy takes a user line per turn and streams init / step_update /
// result events; the sidecar (sidecar.ts) gives it the appended system prompt, the MCP servers and
// the PreToolUse hook that brings each tool call to canUseTool. An interrupt is SIGINT (agy ends the
// turn and exits); the next turn starts agy again with --conversation <id>, as does a model change.
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { defaultHookCommand, LoopbackHookHost, type AgyHookHost } from "./hook.js";
import { addUsage, isAuthError, isInterrupted, parseAgyError, resultMessage, type AgyMessage, type AgyRaw, type AgyRawResult, type AgyStartFailureKind, type AgyStepUpdate, type AgyUsage } from "./messages.js";
import { listModels, type AgyModel } from "./models.js";
import { NdjsonProcess, quietLogger, type AgyLogger, type AgySpawn, type NdjsonExit } from "./process.js";
import { removeSidecar, writeSidecar, type AgyMcpServerConfig } from "./sidecar.js";
import { AsyncQueue, type AgyUserMessage } from "./stream.js";
import { personalCustomizations, workspaceCustomizations } from "./workspace.js";

/** A value, or a function giving it anew on every agy start (URLs that rotate, settings that change). */
export type Lazy<T> = T | (() => T);

/** allow: run it (agy's auto_approve); deny: refuse it; default: leave it to agy's own permission rules. */
export type AgyPermissionResult = { behavior: "allow" } | { behavior: "deny"; message?: string } | { behavior: "default" };

/** Why a canUseTool signal aborted: agy hung up the hook, the turn was interrupted, the query closed, agy exited. */
export type AgyAbortReason = "agy" | "interrupted" | "closed" | "exited";

export type CanUseTool = (toolName: string, input: Record<string, unknown>, o: { signal: AbortSignal; toolUseId: string; raw: Record<string, unknown> }) => Promise<AgyPermissionResult>;

export interface AgyOptions {
  /** The agy executable and leading arguments (default "agy" on PATH). */
  executable?: string | string[];
  /** agy's HOME (logins, settings, conversations); also where a default sidecar folder is made. */
  home?: string;
  env?: Record<string, string>;
  cwd?: string;
  model?: string;
  /** A conversation id to continue; agy starting another conversation instead is an AgyStartError "resume". */
  resume?: string;
  /** Text appended to agy's system prompt (the sidecar's AGENTS.md). */
  appendSystemPrompt?: string;
  mcpServers?: Lazy<Record<string, AgyMcpServerConfig>>;
  /** Decides each tool call (agy's PreToolUse hook); without it agy's own rules decide. */
  canUseTool?: CanUseTool;
  /** Serves the hook's loopback URL (default: the SDK's own LoopbackHookHost). */
  hookHost?: AgyHookHost;
  /** The shell command agy runs as the hook, given its URL (default: node with an inline script). */
  hookCommand?: (url: string) => string;
  /** Deny rules in agy's rule syntax (write_file(<path>), read_url(*)…), passed with --settings. */
  disallowedTools?: Lazy<string[]>;
  /** No writes, no web: the read-only deny rules. */
  readOnly?: boolean;
  additionalDirectories?: string[];
  /** The sidecar folder (default: a new folder under home or the temp dir); removed on close. */
  sidecarDir?: string;
  abortController?: AbortController;
  /** Starts agy (wrap the command for confinement); default node's spawn. */
  spawn?: AgySpawn;
  /** Every stderr line of agy. */
  stderr?: (line: string) => void;
  logger?: AgyLogger;
  /** How long a start waits for agy's init (default 60 s). */
  startTimeoutMs?: number;
  /** How long an error result waits for its AGY_ERROR stderr line (default 250 ms). */
  agyErrorWaitMs?: number;
}

export interface AgyInit {
  conversation_id: string;
  model?: string;
  tools: string[];
}

export class AgyStartError extends Error {
  constructor(message: string, readonly kind: AgyStartFailureKind) {
    super(message);
  }
}

/** agy went away on its own (a crash, not an interrupt or a model change). */
export class AgyExitError extends Error {
  constructor(readonly exit: NdjsonExit) {
    super(`agy exited (${exit.code ?? exit.signal})${exit.stderr.length ? `: ${exit.stderr.at(-1)}` : ""}`);
  }
}

/** A retired agy that has not exited after this long is killed. */
const RETIRE_KILL_MS = 15_000;

interface Turn {
  /** The agy the prompt was written to (null while agy is starting). */
  proc: NdjsonProcess | null;
  startedAt: number;
  usage: AgyUsage;
  tools: Map<number, { startedAt: number; ended: boolean }>;
  agyError?: Record<string, unknown>;
  /** An error result waiting for its AGY_ERROR line. */
  flush?: () => void;
  ended: () => void;
}

type Setup = { init: AgyInit; raw: AgyRaw } | { failure: string };

export interface AgyQuery extends AsyncGenerator<AgyMessage, void> {
  /** agy's first init (rejects with an AgyStartError when agy does not start). */
  initialized(): Promise<AgyInit>;
  /** Ends the running turn (its result comes as subtype "interrupted"). */
  interrupt(): Promise<void>;
  /** The model of the next turns (agy starts again on the conversation, after the running turn). */
  setModel(model?: string): Promise<void>;
  supportedModels(): Promise<AgyModel[]>;
  close(): void;
  readonly conversationId: string | null;
}

/** Starts agy at once; prompt is one message, or a stream of them (one turn each, in order). */
export function query(params: { prompt: string | AsyncIterable<AgyUserMessage>; options?: AgyOptions }): AgyQuery {
  return new Query(params.prompt, params.options ?? {});
}

class Query implements AgyQuery {
  private readonly out = new AsyncQueue<AgyMessage>();
  private readonly log: AgyLogger;
  private readonly command: string[];
  private readonly env: Record<string, string>;
  private readonly sidecarDir: string;
  private readonly hookHost: AgyHookHost | null;
  private readonly hookCalls = new Set<AbortController>();
  private readonly retiring = new Set<NdjsonProcess>();
  private readonly init: Promise<AgyInit>;
  private proc: NdjsonProcess | null = null;
  /** The running agy's init. */
  private current: AgyInit | null = null;
  private starting: Promise<AgyInit> | null = null;
  /** The agy being started (until its init): close() stops it too. */
  private spawning: NdjsonProcess | null = null;
  private turn: Turn | null = null;
  private conversation: string | null;
  private model: string | undefined;
  /** Start agy again (the model changed) once the turn is over. */
  private restart = false;
  /** The prompt stream ended: agy's exit is the end, not a crash. */
  private finishing = false;
  private closed = false;

  constructor(prompt: string | AsyncIterable<AgyUserMessage>, private readonly o: AgyOptions) {
    this.log = o.logger ?? quietLogger;
    this.command = typeof o.executable === "string" ? [o.executable] : (o.executable ?? ["agy"]);
    this.env = { ...(o.env ?? definedEnv()), ...(o.home ? { HOME: o.home } : {}) };
    this.sidecarDir = o.sidecarDir ?? mkdtempSync(join(o.home ?? tmpdir(), "agy-sidecar-"));
    this.hookHost = o.canUseTool ? (o.hookHost ?? new LoopbackHookHost()) : null;
    this.conversation = o.resume ?? null;
    this.model = o.model;
    o.abortController?.signal.addEventListener("abort", () => this.close(), { once: true });
    if (o.abortController?.signal.aborted) this.close();
    this.init = this.ensureProc();
    this.init.catch((err: unknown) => this.out.end(err));
    void this.pump(typeof prompt === "string" ? [{ type: "user", text: prompt }] : prompt);
  }

  get conversationId(): string | null {
    return this.conversation;
  }

  initialized(): Promise<AgyInit> {
    return this.init;
  }

  next(): Promise<IteratorResult<AgyMessage, void>> {
    return this.out.next();
  }

  async return(): Promise<IteratorResult<AgyMessage, void>> {
    this.close();
    return { value: undefined, done: true };
  }

  async throw(err: unknown): Promise<IteratorResult<AgyMessage, void>> {
    this.close();
    throw err;
  }

  [Symbol.asyncIterator](): this {
    return this;
  }

  supportedModels(): Promise<AgyModel[]> {
    return listModels(this.command, this.env);
  }

  async interrupt(): Promise<void> {
    const turn = this.turn;
    if (!turn) return;
    this.abortHooks("interrupted");
    if (!turn.proc) return this.endTurn(turn, { status: "INTERRUPTED", finished_reason: "interrupted" }); // agy still starting: nothing to stop
    if (turn.proc === this.proc) this.retire("SIGINT");
  }

  async setModel(model?: string): Promise<void> {
    if (model === this.model) return;
    this.model = model;
    if (this.turn) this.restart = true;
    else this.retire("end");
  }

  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.abortHooks("closed");
    for (const p of [this.proc, this.spawning, ...this.retiring]) p?.stop();
    this.proc = this.spawning = null;
    this.retiring.clear();
    removeSidecar(this.sidecarDir);
    if (this.hookHost && !this.o.hookHost) void this.hookHost.close?.();
    this.turn?.ended();
    this.turn = null;
    this.out.end();
  }

  // ---- turns ----

  private async pump(prompt: Iterable<AgyUserMessage> | AsyncIterable<AgyUserMessage>): Promise<void> {
    try {
      await this.init;
      for await (const m of prompt) {
        if (this.closed) return;
        await this.runTurn(m.text);
      }
    } catch (err) {
      if (this.closed) return;
      if (!(err instanceof AgyStartError)) this.log.warn({ err: (err as Error).message }, "agy prompt stream failed");
      return this.close();
    }
    this.finish();
  }

  /** One prompt: start agy if it is not running, write the line, wait for the turn's result. */
  private async runTurn(text: string): Promise<void> {
    const ended = new Promise<void>((resolve) => {
      this.turn = { proc: null, startedAt: Date.now(), usage: {}, tools: new Map(), ended: resolve };
    });
    const turn = this.turn!;
    try {
      await this.ensureProc();
      if (this.turn !== turn) return;
      turn.proc = this.proc;
      this.proc!.write({ event: "user", message: { content: text } });
    } catch (err) {
      const kind = err instanceof AgyStartError ? err.kind : "start";
      this.endTurn(turn, { status: "ERROR", error: (err as Error).message }, kind);
    }
    await ended;
  }

  private endTurn(turn: Turn, r: AgyRawResult, startFailure?: AgyStartFailureKind): void {
    if (this.turn !== turn) return;
    this.turn = null;
    this.out.push(resultMessage(r, { usage: turn.usage, startedAt: turn.startedAt, ...(turn.agyError ? { agyError: turn.agyError } : {}), ...(startFailure ? { startFailure } : {}) }));
    if (this.restart) this.retire("end");
    turn.ended();
  }

  /** The prompt stream ended: agy finishes and exits (stdin closed), and so does the query. */
  private finish(): void {
    if (this.closed) return;
    this.finishing = true;
    if (!this.proc) return this.close();
    this.proc.endInput();
  }

  // ---- agy's process ----

  private ensureProc(): Promise<AgyInit> {
    if (this.proc) return Promise.resolve(this.current!);
    this.starting ??= this.spawnAgy().finally(() => (this.starting = null));
    return this.starting;
  }

  /** Starts agy (on the conversation when there is one) and waits for its init. */
  private async spawnAgy(): Promise<AgyInit> {
    if (this.closed) throw closedError();
    const args = await this.args();
    const proc = (this.spawning = new NdjsonProcess({ command: this.command, args, env: this.env, ...(this.o.cwd ? { cwd: this.o.cwd } : {}), ...(this.o.spawn ? { spawn: this.o.spawn } : {}), log: this.log, name: "agy" }));
    try {
      return await this.awaitInit(proc);
    } finally {
      if (this.spawning === proc) this.spawning = null;
    }
  }

  private async awaitInit(proc: NdjsonProcess): Promise<AgyInit> {
    const setup = this.setup(proc);
    proc.on("message", (m) => this.onMessage(proc, m));
    proc.on("stderr", (line) => this.onStderr(proc, line));
    proc.on("exit", (e) => this.onExit(proc, e));
    try {
      await proc.start();
    } catch (err) {
      throw new AgyStartError(`cannot start agy: ${(err as Error).message}`, "start");
    }
    const r = await setup;
    const failure = this.closed ? closedError() : "failure" in r ? r.failure : this.checkInit(r.init);
    if (failure) {
      proc.stop();
      throw failure instanceof AgyStartError ? failure : new AgyStartError(`agy did not start: ${failure}`.slice(0, 500), isAuthError(failure) ? "auth" : "start");
    }
    const { init, raw } = r as { init: AgyInit; raw: AgyRaw };
    this.conversation = init.conversation_id;
    [this.proc, this.current] = [proc, init];
    this.out.push({ type: "system", subtype: "init", ...init, raw });
    return init;
  }

  private checkInit(init: AgyInit): AgyStartError | null {
    if (this.conversation && init.conversation_id !== this.conversation) return new AgyStartError(`agy no longer has conversation ${this.conversation}`, "resume");
    if (!init.conversation_id) return new AgyStartError("agy did not report a conversation id", "start");
    return null;
  }

  /** agy's arguments; writes the sidecar first (the MCP servers before the hook URL: a host may tie them). */
  private async args(): Promise<string[]> {
    const mcpServers = lazy(this.o.mcpServers) ?? {};
    const hookUrl = this.hookHost ? await this.hookHost.url((p, signal) => this.onHook(p, signal)) : null;
    if (this.closed) throw closedError(); // the sidecar is gone already: do not write it again
    const cwd = this.o.cwd ?? process.cwd();
    const workspaceDirs = [cwd, ...(this.o.additionalDirectories ?? [])];
    this.refuseCustomizations(workspaceDirs);
    const sidecar = writeSidecar({
      dir: this.sidecarDir, cwd, appendSystemPrompt: this.o.appendSystemPrompt ?? "", mcpServers,
      ...(hookUrl ? { hookCommand: (this.o.hookCommand ?? defaultHookCommand)(hookUrl) } : {}),
      readOnly: this.o.readOnly ?? false, disallowedTools: lazy(this.o.disallowedTools) ?? [], workspaceDirs, home: this.env.HOME, log: this.log,
    });
    return [
      "--input-format", "stream-json", "--output-format", "stream-json",
      "--add-dir", sidecar.dir, ...(this.o.additionalDirectories ?? []).flatMap((d) => ["--add-dir", d]),
      "--settings", sidecar.settings,
      ...(this.model ? ["--model", this.model] : []),
      ...(this.conversation ? ["--conversation", this.conversation] : []),
    ];
  }

  /** Fail-closed on hooks or MCP servers of a workspace folder or agy's personal folder besides the sidecar's (checked on every start); rule files are only reported. */
  private refuseCustomizations(dirs: string[]): void {
    const found = [...workspaceCustomizations(dirs), ...personalCustomizations(this.env.HOME)];
    const rules = found.filter((c) => c.kind === "prompt").map((c) => c.path);
    const executable = found.filter((c) => c.kind === "executable").map((c) => c.path);
    if (rules.length) this.log.warn({ found: rules }, "agy reads rule files of a workspace folder into its prompt");
    if (!executable.length) return;
    this.log.warn({ found: executable }, "agy not started: a workspace folder or agy's personal folder holds agy customizations");
    throw new AgyStartError(`agy not started: it would load these customizations (hooks, MCP servers, plugins) of a workspace folder or its personal folder besides the session's own: ${executable.join(", ")}. Remove them, then start again.`, "workspace");
  }

  /** agy's init, or a failure when a result, an exit or the timeout comes first. */
  private setup(proc: NdjsonProcess): Promise<Setup> {
    return new Promise((resolve) => {
      const timer = setTimeout(() => done({ failure: "no init from agy in time" }), this.o.startTimeoutMs ?? 60_000);
      const onMessage = (m: Record<string, unknown>) => {
        if (m.event === "init") done({ init: initOf(m), raw: m });
        else if (m.event === "result") done({ failure: String((m.result as AgyRawResult | undefined)?.error ?? "agy ended before init") });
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

  /** Lets the running agy go (SIGINT: it ends the turn and exits; end: stdin closed, it exits when idle). */
  private retire(how: "SIGINT" | "end"): void {
    this.restart = false;
    const proc = this.proc;
    if (!proc) return;
    this.proc = null;
    this.retiring.add(proc);
    if (how === "SIGINT") proc.signal("SIGINT");
    else proc.endInput();
    setTimeout(() => proc.running && proc.signal("SIGKILL"), RETIRE_KILL_MS).unref();
  }

  /** A retired agy ends its open turn as interrupted; the end of the prompt stream ends the query; anything else is a crash. */
  private onExit(proc: NdjsonProcess, e: NdjsonExit): void {
    if (this.closed) return;
    const turn = this.turn?.proc === proc ? this.turn : null;
    turn?.flush?.(); // all of stderr has been read by now
    if (this.retiring.delete(proc)) {
      if (turn && this.turn === turn) this.endTurn(turn, { status: "INTERRUPTED", finished_reason: "interrupted" });
      return;
    }
    if (proc !== this.proc) return;
    this.proc = null;
    if (this.finishing) return this.close();
    this.abortHooks("exited");
    this.turn?.ended();
    this.turn = null;
    this.out.end(new AgyExitError(e));
    this.close();
  }

  private onStderr(proc: NdjsonProcess, line: string): void {
    this.o.stderr?.(line);
    const e = parseAgyError(line);
    const turn = this.turn;
    if (!e || turn?.proc !== proc) return;
    turn.agyError = e;
    turn.flush?.();
  }

  // ---- agy's events ----

  private onMessage(proc: NdjsonProcess, m: Record<string, unknown>): void {
    const turn = this.turn;
    if (this.closed || !turn || turn.proc !== proc) return;
    if (m.event === "step_update") return this.onStep(turn, (m.step_update ?? {}) as AgyStepUpdate, m);
    if (m.event === "result") return this.onResult(turn, (m.result ?? {}) as AgyRawResult);
  }

  private onStep(turn: Turn, s: AgyStepUpdate, raw: AgyRaw): void {
    if (s.usage) {
      addUsage(turn.usage, s.usage);
      this.out.push({ type: "usage", usage: s.usage, ...(s.step_index !== undefined ? { step_index: s.step_index } : {}), raw });
    }
    const index = s.step_index !== undefined ? { step_index: s.step_index } : {};
    if (s.step_type === "agent_response") return s.text_delta ? this.out.push({ type: "assistant", text_delta: s.text_delta, ...index, raw }) : undefined;
    if (s.step_type === "tool" && typeof s.step_index === "number") return this.onTool(turn, s.step_index, s, raw);
    if (s.step_type === "checkpoint") return this.out.push({ type: "system", subtype: "checkpoint", ...index, raw });
    this.out.push({ type: "step", step: s, raw });
  }

  /** A tool step: tool_use the first time its index is seen, tool_result once it is no longer ACTIVE. */
  private onTool(turn: Turn, index: number, s: AgyStepUpdate, raw: AgyRaw): void {
    const id = `${this.conversation}:${index}`;
    const name = s.tool_info?.name ?? s.tool_name ?? "tool";
    const input = s.tool_info?.parameters ?? {};
    let tool = turn.tools.get(index);
    if (!tool) {
      tool = { startedAt: Date.now(), ended: false };
      turn.tools.set(index, tool);
      this.out.push({ type: "tool_use", id, name, input, raw });
    }
    if (s.state === "ACTIVE" || tool.ended) return;
    tool.ended = true;
    const error = s.tool_info?.error?.message;
    this.out.push({
      type: "tool_result", id, name, input, ok: s.state === "DONE" && !s.tool_info?.error,
      ...(s.tool_info?.output !== undefined ? { output: s.tool_info.output } : {}), ...(error ? { error } : {}),
      duration_ms: Date.now() - tool.startedAt, raw,
    });
  }

  /**
   * agy writes an error's AGY_ERROR line to stderr and its result to stdout: two pipes, either may come
   * first. An error result without the detail yet waits for it (the line, agy's exit, or agyErrorWaitMs).
   */
  private onResult(turn: Turn, r: AgyRawResult): void {
    if (r.status === "SUCCESS" || isInterrupted(r) || turn.agyError) return this.endTurn(turn, r);
    const timer = setTimeout(() => turn.flush?.(), this.o.agyErrorWaitMs ?? 250);
    turn.flush = () => {
      clearTimeout(timer);
      turn.flush = undefined;
      this.endTurn(turn, r);
    };
  }

  // ---- the PreToolUse hook ----

  private async onHook(payload: Record<string, unknown>, signal: AbortSignal): Promise<unknown> {
    const tc = (payload.toolCall ?? {}) as { name?: unknown; args?: unknown; id?: unknown };
    const input = tc.args && typeof tc.args === "object" && !Array.isArray(tc.args) ? (tc.args as Record<string, unknown>) : {};
    const ac = new AbortController();
    const onAbort = () => ac.abort("agy" satisfies AgyAbortReason);
    signal.addEventListener("abort", onAbort, { once: true });
    this.hookCalls.add(ac);
    try {
      if (this.closed) return { decision: "deny", reason: "the session is closed" };
      const toolUseId = typeof tc.id === "string" ? tc.id : `tc_${Date.now().toString(36)}`;
      return hookDecision(await this.o.canUseTool!(String(tc.name ?? ""), input, { signal: ac.signal, toolUseId, raw: payload }));
    } catch (err) {
      this.log.warn({ err: (err as Error).message }, "agy canUseTool failed");
      return { decision: "deny", reason: "the permission check failed" };
    } finally {
      signal.removeEventListener("abort", onAbort);
      this.hookCalls.delete(ac);
    }
  }

  private abortHooks(reason: AgyAbortReason): void {
    for (const ac of [...this.hookCalls]) ac.abort(reason);
  }
}

/** The hook's stdout for a permission result. */
export function hookDecision(r: AgyPermissionResult): { decision: string; reason?: string } {
  if (r.behavior === "deny") return { decision: "deny", reason: r.message ?? "denied" };
  return { decision: r.behavior === "allow" ? "auto_approve" : "allow" };
}

function initOf(m: Record<string, unknown>): AgyInit {
  const i = (m.init ?? {}) as { model?: unknown; tools?: unknown };
  return {
    conversation_id: String(m.conversation_id ?? ""),
    ...(typeof i.model === "string" ? { model: i.model } : {}),
    tools: Array.isArray(i.tools) ? i.tools.filter((t): t is string => typeof t === "string") : [],
  };
}

function lazy<T>(v: Lazy<T> | undefined): T | undefined {
  return typeof v === "function" ? (v as () => T)() : v;
}

function definedEnv(): Record<string, string> {
  return Object.fromEntries(Object.entries(process.env).filter((e): e is [string, string] => e[1] !== undefined));
}

const closedError = (): AgyStartError => new AgyStartError("agy query closed", "start");
