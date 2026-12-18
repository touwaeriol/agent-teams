import type { ApprovalCancel, ApprovalRequest, ApprovalResolve, ContextDetail, ContextUsage, ModelOption, SessionEvent, SessionInit, SessionOpen } from "../protocol.js";
import type { McpToolResult } from "../toolhost/broker.js";
import type { Logger } from "../util/log.js";
import type { LoadedImage } from "./images.js";
import type { ToolPolicy } from "./policy.js";

export type EventFields = Omit<SessionEvent, "session_id" | "event_no" | "at" | "open_gen">;
export type ApprovalAsk = Omit<ApprovalRequest, "session_id" | "open_gen">;

/** A runtime stop the driver chose after ending its turn: the pushed messages it had not sent yet. */
export interface IntendedExit {
  waiting: string[];
}

/** What a driver reports back to the session manager. */
export interface SessionSink {
  event(fields: EventFields): void;
  /** Live text: stream.delta while watched; with segmentId also session.text_delta (the segment's text event carries the same id). */
  delta(text: string, turnId?: string, segmentId?: string): void;
  turn(running: boolean): void;
  requestApproval(ask: ApprovalAsk): Promise<ApprovalResolve>;
  cancelApproval(approvalId: string, reason: ApprovalCancel["reason"]): void;
  callTool(tool: string, args: Record<string, unknown>, toolUseId?: string): Promise<McpToolResult>;
  /**
   * The runtime process went away without close(); intended: the driver ended its turn and stopped
   * the runtime to start it again (not a crash, no turn cut off), waiting: the pushed messages it had not sent yet.
   */
  exited(err: Error, intended?: IntendedExit): void;
  /** The current task anchor (session.send anchor; "" = none), re-injected after the runtime compacts. */
  anchor(): string;
  /** The context breakdown after a turn (session.context reason turn; Claude only). */
  context?(detail: ContextDetail): void;
  /** The runtime compacted the conversation (Claude compact_boundary, auto or manual). */
  compacted?(): void;
  /** A tool call started: the last one of a running turn is named when the turn is cut off (session.state cut). */
  toolUsed?(tool: string, input: unknown): void;
  /** A background task message (task_* / background_tasks_changed): activity; Driver.background may have changed. */
  tasks?(): void;
}

export interface DriverContext {
  spec: SessionOpen;
  absCwd: string;
  env: Record<string, string>;
  policy: ToolPolicy;
  sink: SessionSink;
  log: Logger;
  /** Platform text appended to the system prompt / developer instructions (e.g. remote servers). */
  systemExtra?: string;
  /** Absolute directories outside the worktree the session may also edit (shared folder). */
  extraDirs?: string[];
}

export interface StartResult {
  sdk_session_id?: string | null;
  codex_thread_id?: string | null;
  init: SessionInit;
}

export interface OutgoingMessage {
  msg_id: string;
  text: string;
  priority: "now" | "next" | "later";
  /** Images the user attached, already downloaded. */
  images?: LoadedImage[];
}

/** A runtime (Claude Agent SDK query, Codex thread or Antigravity ACP session) behind one logical session. */
export interface Driver {
  start(): Promise<StartResult>;
  /**
   * Hands a message to the session. When idle, starts a new turn regardless of priority.
   * When busy (a turn is running), each driver honors `msg.priority` by its runtime's capabilities:
   * - `"next"`: folded into the running turn where supported (Claude: streaming input `priority: "next"`,
   *   absorbed at the next tool-result boundary as a `queued_command` attachment; Codex: `turn/steer`
   *   into the active turn with the `<!-- msg_id -->` marker), or queued ahead of `"later"` to run
   *   after the turn ends when the runtime has no mid-turn injection (Antigravity / ACP v1) or the
   *   turn has no insertion point left.
   * - `"later"`: queued until the running turn finishes, then starts a new turn.
   * - `"now"`: immediate / highest priority (`turn/steer` on Codex; ends the current turn after any
   *   in-flight tool on Claude; queued ahead of `"next"` and `"later"` on Antigravity).
   */
  push(msg: OutgoingMessage): Promise<{ turn_id?: string }>;
  interrupt(): Promise<string[]>;
  /** session.set_mode: what the session runs in afterwards and when that applies; throws when nothing of it applies. */
  setMode(change: ModeChange): Promise<ModeApplied>;
  close(): Promise<void>;
  readonly busy: boolean;
  /** Background tasks still running between turns (Claude); the session does not park while any runs. */
  readonly background?: number;
  /** msg_ids already present in the runtime's transcript (dedup after a daemon restart). */
  deliveredMsgIds?(msgIds: string[]): Promise<Set<string>>;
  /** Compacts the context now (session.compact); called between turns. */
  compact?(instructions: string): Promise<CompactResult>;
  /** The context breakdown now (session.context_refresh: full); undefined when it cannot be read. Claude only. */
  contextDetail?(detail: ContextDetail["detail"]): Promise<ContextDetail | undefined>;
}

/** The outcome of session.compact. */
export interface CompactResult {
  ok: boolean;
  context?: ContextUsage;
  error?: string;
}

/** A session.set_mode change (absent / null fields stay). */
export interface ModeChange {
  mode?: string;
  model?: string | null;
  effort?: string | null;
  /** The new model has no level for the effort in force: back to its default (set by the manager). */
  dropEffort?: boolean;
  /** With dropEffort: the new model's default level, when its options name one (Codex). */
  defaultEffort?: string;
}

/** What the session runs in after a set_mode (session.mode_set). */
export interface ModeApplied {
  permission_mode?: string;
  model?: string;
  effort?: string;
  applies: "now" | "next_turn";
}

export type { ModelOption };

export class ResumeFailed extends Error {}
