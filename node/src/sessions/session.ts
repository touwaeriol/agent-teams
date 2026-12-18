import type { ApprovalCancel, ContextDetail, RunEntry, SessionInit, SessionOpen, SessionSend, SessionState } from "../protocol.js";
import { summarize } from "../util/redact.js";
import type { ApprovalBroker } from "../approvals.js";
import type { ToolBroker } from "../toolhost/broker.js";
import type { ApprovalAsk, Driver, EventFields, IntendedExit, SessionSink } from "./types.js";
import { MAX_FRAME } from "../link/client.js";
import { newestWithin, RunEntries, slimEvent } from "./entries.js";

export type State = SessionState["state"];
export type Cut = NonNullable<SessionState["cut"]>;
export type SendFn = (type: string, body: object) => void;

/** A session.entries snapshot stays this far under the frame limit (envelope and JSON escaping of the frame). */
const SNAPSHOT_MAX = MAX_FRAME - 64 * 1024;

/** A leading "cd <dir> &&" of a shell command: it would fill the digest with the path. */
const CD_PREFIX = /^\s*cd\s+(?:"[^"]*"|'[^']*'|\S+)\s*&&\s*/;

/**
 * A tool call as session.state cut names it: the tool and a redacted one-line digest of its input
 * (~200 chars), without a leading "cd <dir> &&" and with the session's cwd written relative.
 */
export function cutOf(tool: string, input: unknown, cwd = ""): Cut {
  const text = typeof input === "string" ? input.replace(CD_PREFIX, "") : JSON.stringify(withoutCd(input) ?? {});
  return { tool, input_digest: summarize(cwd ? text.replaceAll(`${cwd}/`, "").replaceAll(cwd, ".") : text) };
}

function withoutCd(input: unknown): unknown {
  const command = (input as { command?: unknown } | null)?.command;
  return typeof command === "string" ? { ...(input as object), command: command.replace(CD_PREFIX, "") } : input;
}

export interface SessionRecord {
  session_id: string;
  open_gen: number;
  kind: SessionOpen["runtime"];
  state: State;
  released: boolean;
  sdk_session_id: string | null;
  codex_thread_id: string | null;
  spec: SessionOpen;
  /** The task anchor of the last session.send that carried one. */
  anchor?: string;
  /** compact_ids of session.compact still running (answered ok=false after a daemon restart). */
  compacting?: string[];
  /** Claude: PDF base64 handed to this SDK conversation as document blocks (attachments.ts DIRECT_LIMITS). */
  pdf_budget?: { sdk_session_id: string; used: number };
  /** Opened while the node was held for maintenance: not started yet (manager.defer), with the messages held for it. */
  deferred?: { held: SessionSend[] };
  /**
   * Messages held for a released session (a maintenance hold, manager.deliver), delivered after the
   * restart; first the ones pushed into a running turn and not yet consumed (Session.pushed).
   */
  held?: SessionSend[];
  /** The last tool call of a turn that was running and whose cut was not reported yet (a SIGKILL'd daemon reports it on load). */
  cut?: Cut;
}

export interface SessionHost {
  send: SendFn;
  approvals: ApprovalBroker;
  tools: ToolBroker;
  onTurn(s: Session, running: boolean): void;
  onExit(s: Session, err: Error, intended?: IntendedExit): void;
  /** The console takes session.context (welcome.features has context_detail). */
  contextDetailOn?(): boolean;
  /** The runtime compacted the conversation (auto or session.compact). */
  onCompacted?(s: Session): void;
  /** Writes the session record (the cut of a running turn survives a killed daemon). */
  persist?(s: Session): void;
  /** The console takes session.entries (welcome.features has run_entries): session.event goes out slim. */
  runEntriesOn?(): boolean;
  /** The console takes session.text_delta (welcome.features has text_delta). */
  textDeltaOn?(): boolean;
}

/** One logical session: protocol state, event numbering and the SessionSink for its driver. */
export class Session implements SessionSink {
  state: State = "closed";
  released = false;
  held: SessionSend[] = [];
  /**
   * Messages pushed into a running turn that the turn may not have consumed yet (a cut or killed turn
   * drops them): back into held when the session parks or the daemon restarts, cleared when the turn ends.
   */
  pushed: SessionSend[] = [];
  /** Opened while the node drained: the runtime starts (and session.opened goes out) when the drain ends or after the restart. */
  deferred = false;
  /** The console watches live output: stream.delta and session.entries go out. */
  watching = false;
  /** A subagent run's conversation (session.open run), null for other sessions. */
  entries: RunEntries | null;
  running = false;
  /** Holds one of the node's max_active_sessions process slots. */
  slot = false;
  lastActivity = Date.now();
  crashes = 0;
  init: SessionInit | null = null;
  driver: Driver | null = null;
  /** The runtime start in progress (manager.run), shared by everyone who needs the runtime meanwhile. */
  starting: Promise<void> | null = null;
  absCwd = "";
  /**
   * Set for sessions loaded from disk: sends check the transcript for duplicates until one is not
   * there (deliveries run in order, so the messages after it never reached the runtime either).
   */
  checkTranscript = false;
  /** The current task anchor (session.send anchor), re-injected after the runtime compacts. */
  taskAnchor = "";
  /** Messages delivered so far (a session.compact waiting for idle gives up when one arrives). */
  sends = 0;
  /** Deliveries past the drain check and not yet handed to the runtime (downloads, waiting for a slot): a drain waits for them. */
  delivering = 0;
  /** session.compact runs in progress (compact_id). */
  readonly compacts = new Set<string>();
  /** Tail of this session's deliveries (manager.send_ runs them in order). */
  deliveries: Promise<void> = Promise.resolve();
  /** Aborts the attachment downloads of messages being delivered (session.close). */
  readonly downloads = new AbortController();
  /** Claude: PDF base64 already given to the SDK conversation sdk_session_id (persisted). */
  pdfBudget: { sdk_session_id: string; used: number } | null = null;
  /** The last tool call of the running turn (cleared when the turn ends). */
  cut: Cut | null = null;
  private lastEventNo = 0;
  /** background_tasks as last sent in session.state. */
  private sentBackground = 0;
  /** session.text_delta frames sent per segment of the running turn (the next frame's seq). */
  private readonly deltaSeqs = new Map<string, number>();

  constructor(public spec: SessionOpen, private readonly host: SessionHost) {
    this.entries = spec.run ? new RunEntries() : null;
  }

  /** A reopen (new open_gen) of this session goes on with the old object's watch and conversation. */
  continueFrom(old: Session): void {
    this.watching = old.watching;
    if (this.entries && old.entries) this.entries = old.entries;
  }

  get id(): string {
    return this.spec.session_id;
  }

  get gen(): number {
    return this.spec.open_gen;
  }

  /** Background tasks of the runtime still running (closing the process would kill them). */
  get background(): number {
    return this.driver?.background ?? 0;
  }

  /**
   * Parkable: running, between turns and without background tasks. A process still starting is never
   * idle (parking it kills the init).
   */
  get idle(): boolean {
    return this.state !== "starting" && !this.driver?.busy && !this.background && this.host.approvals.pendingFor(this.id).length === 0 && this.host.tools.pendingFor(this.id).length === 0;
  }

  /** session.state; it goes out again in the same state when the background task count changed (absent = 0). */
  setState(state: State, detail?: string, cut?: Cut | null): void {
    const background = this.background;
    if (this.state === state && !detail && background === this.sentBackground) return;
    this.state = state;
    this.sentBackground = background;
    this.host.send("session.state", { session_id: this.id, open_gen: this.gen, state, ...(detail ? { detail } : {}), ...(cut ? { cut } : {}), ...(background ? { background_tasks: background } : {}) });
  }

  /** Leaves the running turn's state: state goes out with the turn's last tool call when the turn was running (cut off). */
  leaveTurn(state: State, detail?: string): void {
    const cut = this.state === "turn_running" ? this.cut : null;
    this.cut = null;
    this.setState(state, detail, cut);
  }

  cancelPending(approvalReason: ApprovalCancel["reason"], toolReason: "interrupted" | "session_closed" | "process_restarted"): void {
    this.host.approvals.cancelSession(this.id, approvalReason);
    this.host.tools.cancelSession(this.id, toolReason);
  }

  record(): SessionRecord {
    return {
      session_id: this.id, open_gen: this.gen, kind: this.spec.runtime, state: this.state, released: this.released,
      sdk_session_id: this.spec.resume?.sdk_session_id ?? null, codex_thread_id: this.spec.resume?.codex_thread_id ?? null, spec: this.spec,
      ...(this.taskAnchor ? { anchor: this.taskAnchor } : {}),
      ...(this.compacts.size ? { compacting: [...this.compacts] } : {}),
      ...(this.pdfBudget ? { pdf_budget: this.pdfBudget } : {}),
      ...(this.deferred ? { deferred: { held: this.held } } : this.held.length || this.pushed.length ? { held: [...this.pushed, ...this.held] } : {}),
      ...(this.cut ? { cut: this.cut } : {}),
    };
  }

  // SessionSink

  event(fields: EventFields): void {
    this.lastActivity = Date.now();
    this.lastEventNo = Math.max(this.lastEventNo + 1, Date.now() * 1000);
    this.entry(this.entries?.event(fields, this.spec.employee.name));
    const body = this.host.runEntriesOn?.() ? slimEvent(fields) : fields;
    this.host.send("session.event", { session_id: this.id, open_gen: this.gen, event_no: this.lastEventNo, at: new Date().toISOString(), ...body });
  }

  /** A message handed to the runtime goes into the conversation. */
  said(msg: SessionSend): void {
    this.entry(this.entries?.message(msg));
  }

  /** session.watch: turning on sends the whole conversation first (the newest entries that fit one frame). */
  watch(on: boolean): void {
    this.watching = on;
    if (on && this.entries) this.sendEntries(true, newestWithin(this.entries.all(), SNAPSHOT_MAX));
  }

  private entry(e: RunEntry | null | undefined): void {
    if (e && this.watching) this.sendEntries(false, [e]);
  }

  /** Unreliable, like stream.delta: lost frames are made up by the next watch's snapshot. */
  private sendEntries(snapshot: boolean, entries: RunEntry[]): void {
    this.host.send("session.entries", { session_id: this.id, open_gen: this.gen, snapshot, entries });
  }

  /** session.text_delta is for the conversations people read live: a subagent run's goes to session.entries. */
  delta(text: string, turnId?: string, segmentId?: string): void {
    if (!text) return;
    if (this.watching) this.host.send("stream.delta", { session_id: this.id, ...(turnId ? { turn_id: turnId } : {}), text });
    if (segmentId && !this.spec.run && this.host.textDeltaOn?.()) this.textDelta(segmentId, text);
  }

  /** Each delta of the runtime goes out at once as one frame. */
  private textDelta(segment_id: string, text: string): void {
    const seq = this.deltaSeqs.get(segment_id) ?? 0;
    this.deltaSeqs.set(segment_id, seq + 1);
    this.host.send("session.text_delta", { session_id: this.id, segment_id, seq, text, at: new Date().toISOString() });
  }

  turn(running: boolean): void {
    if (!running) this.deltaSeqs.clear();
    this.running = running;
    this.lastActivity = Date.now();
    if (!running && this.cut && this.driver) this.forgetCut();
    this.host.onTurn(this, running);
  }

  tasks(): void {
    this.lastActivity = Date.now();
    this.setState(this.state);
  }

  toolUsed(tool: string, input: unknown): void {
    this.cut = cutOf(tool, input, this.absCwd);
    this.host.persist?.(this);
  }

  private forgetCut(): void {
    this.cut = null;
    this.host.persist?.(this);
  }

  requestApproval(ask: ApprovalAsk) {
    this.lastActivity = Date.now();
    this.event({ kind: "notification", message: `Waiting for approval: ${ask.tool_name}`, notification_type: "approval_wait" });
    return this.host.approvals.request({ ...ask, session_id: this.id, open_gen: this.gen });
  }

  cancelApproval(approvalId: string, reason: ApprovalCancel["reason"]): void {
    this.host.approvals.cancel(approvalId, reason);
  }

  callTool(tool: string, args: Record<string, unknown>, toolUseId?: string) {
    this.lastActivity = Date.now();
    return this.host.tools.call({ sessionId: this.id, openGen: this.gen, tool, args, cwd: this.absCwd, ...(toolUseId ? { toolUseId } : {}) });
  }

  exited(err: Error, intended?: IntendedExit): void {
    this.host.onExit(this, err, intended);
  }

  anchor(): string {
    return this.taskAnchor;
  }

  compacted(): void {
    this.host.onCompacted?.(this);
  }

  context(detail: ContextDetail): void {
    if (!this.host.contextDetailOn?.()) return;
    this.host.send("session.context", { session_id: this.id, open_gen: this.gen, reason: "turn", context: detail });
  }
}
