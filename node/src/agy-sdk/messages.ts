// agy's stream-json events (headless mode, shapes recorded from agy 1.5.19) and the typed messages
// the SDK makes of them. Raw events: init {conversation_id, init {cwd, tools, model?}}; step_update
// {step_index, state ACTIVE|DONE|ERROR, step_type user_input|agent_response|tool|checkpoint|
// system_message, text_delta?, tool_name?, tool_info {name, parameters, output?, error?}, usage?};
// result {status, response, error?, finished_reason?, denied_actions?, usage (cumulative)}.

export interface AgyUsage {
  input_tokens?: number;
  output_tokens?: number;
  thinking_tokens?: number;
  cache_read_tokens?: number;
  total_tokens?: number;
}

export interface AgyStepUpdate {
  step_index?: number;
  state?: string;
  step_type?: string;
  text_delta?: string;
  tool_name?: string;
  tool_info?: { name?: string; parameters?: Record<string, unknown>; output?: string; error?: { type?: string; message?: string } };
  usage?: AgyUsage;
  [k: string]: unknown;
}

export interface AgyRawResult {
  status?: string;
  response?: string;
  error?: string;
  finished_reason?: string;
  denied_actions?: Array<{ action?: string; display_name?: string }>;
  usage?: AgyUsage;
  [k: string]: unknown;
}

export type AgyRaw = Record<string, unknown>;

/** Why agy could not start (or start again for a turn). */
/** workspace: a workspace folder holds customizations agy would load besides the sidecar (workspace.ts). */
export type AgyStartFailureKind = "auth" | "resume" | "start" | "workspace";

export type AgyMessage =
  /** agy (re)started: once per process. */
  | { type: "system"; subtype: "init"; conversation_id: string; model?: string; tools: string[]; raw: AgyRaw }
  /** A checkpoint step (agy compacted the conversation). */
  | { type: "system"; subtype: "checkpoint"; step_index?: number; raw: AgyRaw }
  /** Streamed reply text. */
  | { type: "assistant"; text_delta: string; step_index?: number; raw: AgyRaw }
  /** A tool call agy started; id is "<conversation_id>:<step_index>". */
  | { type: "tool_use"; id: string; name: string; input: Record<string, unknown>; raw: AgyRaw }
  /** The tool call ended (ok false: denied or failed). */
  | { type: "tool_result"; id: string; name: string; input: Record<string, unknown>; ok: boolean; output?: string; error?: string; duration_ms: number; raw: AgyRaw }
  /** One step's token usage. */
  | { type: "usage"; usage: AgyUsage; step_index?: number; raw: AgyRaw }
  /** Any other step (user_input, system_message…), for extensions. */
  | { type: "step"; step: AgyStepUpdate; raw: AgyRaw }
  | AgyResultMessage;

/** The end of one turn: agy's result, or one the SDK stands in with (interrupt, failed start). */
export interface AgyResultMessage {
  type: "result";
  subtype: "success" | "interrupted" | "error";
  is_error: boolean;
  status: string;
  /** agy's whole reply of the turn (result.response). */
  response: string;
  error?: string;
  /** The parsed `AGY_ERROR: {...}` stderr line that came with an error. */
  agy_error?: Record<string, unknown>;
  /** Set when agy could not be started for this turn. */
  start_failure?: AgyStartFailureKind;
  finished_reason?: string;
  denied_actions: Array<{ action?: string; display_name?: string }>;
  /** This turn's usage (the steps' sum; agy's result.usage is the conversation's). */
  usage: AgyUsage;
  duration_ms: number;
  raw: AgyRaw;
}

const USAGE_KEYS = ["input_tokens", "output_tokens", "thinking_tokens", "cache_read_tokens", "total_tokens"] as const;

/** Adds one step's usage to a sum. */
export function addUsage(sum: AgyUsage, u: AgyUsage | undefined): void {
  for (const k of USAGE_KEYS) if (typeof u?.[k] === "number") sum[k] = (sum[k] ?? 0) + u[k];
}

export function isInterrupted(r: AgyRawResult): boolean {
  return r.finished_reason === "interrupted" || r.error === "interrupted" || r.status === "INTERRUPTED" || r.status === "CANCELED";
}

/** agy's wording for a missing or failed login ("authentication failed or timed out", "authentication required"). */
export function isAuthError(text: string): boolean {
  return /auth(entication)? (required|failed)|not logged in|unauthenticated/i.test(text);
}

/** The JSON of an `AGY_ERROR: {...}` stderr line, if it is one. */
export function parseAgyError(line: string): Record<string, unknown> | null {
  const m = /^AGY_ERROR:\s*(\{.*\})\s*$/.exec(line);
  if (!m) return null;
  try {
    const v = JSON.parse(m[1]!) as unknown;
    return v && typeof v === "object" ? (v as Record<string, unknown>) : null;
  } catch {
    return null;
  }
}

/** A result message for agy's raw result (or one standing in for it). */
export function resultMessage(r: AgyRawResult, x: { usage: AgyUsage; startedAt: number; agyError?: Record<string, unknown>; startFailure?: AgyStartFailureKind }): AgyResultMessage {
  const status = r.status ?? "";
  const subtype = status === "SUCCESS" ? "success" : isInterrupted(r) ? "interrupted" : "error";
  return {
    type: "result", subtype, is_error: subtype === "error", status, response: r.response ?? "",
    ...(r.error !== undefined ? { error: r.error } : {}),
    ...(x.agyError ? { agy_error: x.agyError } : {}),
    ...(x.startFailure ? { start_failure: x.startFailure } : {}),
    ...(r.finished_reason ? { finished_reason: r.finished_reason } : {}),
    denied_actions: r.denied_actions ?? [], usage: { ...x.usage }, duration_ms: Date.now() - x.startedAt, raw: r,
  };
}
