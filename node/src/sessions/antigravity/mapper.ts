// agy's native tool calls and stream-json output → platform session events (protocol.md §4.8).
// Event shapes as recorded from agy 1.5.19 (.project-files/antigravity-native-cli samples):
// step_update {step_index, state ACTIVE|DONE|ERROR, step_type user_input|agent_response|tool|
// checkpoint|system_message, text_delta?, tool_name?, tool_info {name, parameters, output?, error?},
// usage?}; result {status, response, error?, finished_reason?, denied_actions?, usage (cumulative)}.
import { summarize } from "../../util/redact.js";
import type { EventFields } from "../types.js";

/** One agy tool call: the hook's toolCall {name, args} or a stream tool_info {name, parameters}. */
export interface AgyToolCall {
  name: string;
  args: Record<string, unknown>;
}

/** What a tool does, for permissions and the event's category. */
export type ToolKind = "read" | "edit" | "execute" | "fetch" | "mcp" | "inert" | "other";

/** agy 1.5.19's tools by kind (init.tools); unknown names are "other". */
const KINDS: Record<string, ToolKind> = {
  view_file: "read", read_file: "read", list_dir: "read", find_by_name: "read", grep_search: "read", read_resource: "read", list_resources: "read",
  write_file: "edit", write_to_file: "edit", replace_file_content: "edit", multi_replace_file_content: "edit", sed_file: "edit", notebook_edit: "edit",
  run_command: "execute", send_command_input: "execute", notebook_execution: "execute",
  read_url_content: "fetch", search_web: "fetch",
  call_mcp_tool: "mcp",
  // No effect outside the conversation.
  wait: "inert", wait_5_seconds: "inert", finish: "inert", command_status: "inert", list_permissions: "inert", ask_question: "inert",
};

export function kindOf(name: string): ToolKind {
  return KINDS[name] ?? "other";
}

/** The Claude tool the policy checks (sessions/policy.ts) stand in for, by kind. */
const POLICY_TOOL: Partial<Record<ToolKind, string>> = { read: "Read", edit: "Edit", execute: "Bash", fetch: "WebFetch" };
/** Search tools are checked as Grep (their root must not hold secrets). */
const SEARCH = new Set(["grep_search", "find_by_name", "list_dir"]);

export function policyTool(call: AgyToolCall): string {
  if (SEARCH.has(call.name)) return "Grep";
  return POLICY_TOOL[kindOf(call.name)] ?? `agy_${call.name}`;
}

const CATEGORY: Record<ToolKind, string> = { read: "read", edit: "edit", execute: "shell", fetch: "web", mcp: "other", inert: "other", other: "other" };

/** The shell command of an execute call. */
export function commandOf(call: AgyToolCall): string | null {
  const c = call.args.CommandLine ?? call.args.command;
  return typeof c === "string" ? c : null;
}

const PATH_KEYS = ["Path", "AbsolutePath", "TargetFile", "DirectoryPath", "SearchPath", "SearchDirectory", "file_path", "path"];

/** The file or directory a file tool touches. */
export function pathOf(call: AgyToolCall): string | null {
  for (const k of PATH_KEYS) if (typeof call.args[k] === "string" && call.args[k]) return call.args[k] as string;
  return null;
}

/** The platform tool a call names: call_mcp_tool on the "platform" server, with one of the session's tool names. */
export function platformToolOf(call: AgyToolCall, names: readonly string[]): string | null {
  if (call.name !== "call_mcp_tool" || call.args.ServerName !== PLATFORM_SERVER) return null;
  const tool = call.args.ToolName;
  return typeof tool === "string" && names.includes(tool) ? tool : null;
}

/** The MCP server name of the platform tools in the sidecar's mcp_config.json. */
export const PLATFORM_SERVER = "platform";

/** A readable tool name: mcp__platform__<name> / mcp__<server>__<tool>, else agy's name. */
export function toolName(call: AgyToolCall, names: readonly string[]): string {
  const p = platformToolOf(call, names);
  if (p) return `mcp__platform__${p}`;
  if (call.name === "call_mcp_tool" && typeof call.args.ServerName === "string") return `mcp__${call.args.ServerName}__${String(call.args.ToolName ?? "")}`;
  return call.name;
}

/** The approval card's tool name (the console's own rules key on Claude's names: Bash, Edit…). */
export function approvalToolName(call: AgyToolCall, names: readonly string[]): string {
  const kind = kindOf(call.name);
  if (kind === "execute") return "Bash";
  if (kind === "edit") return "Edit";
  if (kind === "fetch") return "WebFetch";
  return toolName(call, names);
}

/** The approval card's input: the command or the file, else agy's arguments. */
export function approvalInput(call: AgyToolCall): Record<string, unknown> {
  const command = commandOf(call);
  if (command !== null) return { command };
  const path = pathOf(call);
  return path ? { ...call.args, file_path: path } : call.args;
}

// ---- stream-json events ----

export interface StepUpdate {
  step_index?: number;
  state?: string;
  step_type?: string;
  text_delta?: string;
  tool_name?: string;
  tool_info?: { name?: string; parameters?: Record<string, unknown>; output?: string; error?: { type?: string; message?: string } };
  usage?: Usage;
}

export interface Usage {
  input_tokens?: number;
  output_tokens?: number;
  thinking_tokens?: number;
  cache_read_tokens?: number;
  total_tokens?: number;
}

export interface AgyResult {
  status?: string;
  response?: string;
  error?: string;
  finished_reason?: string;
  denied_actions?: Array<{ action?: string; display_name?: string }>;
}

export function stepCall(s: StepUpdate): AgyToolCall {
  return { name: s.tool_info?.name ?? s.tool_name ?? "tool", args: s.tool_info?.parameters ?? {} };
}

export function toolStarted(id: string, call: AgyToolCall, names: readonly string[]): EventFields {
  const platform = platformToolOf(call, names) !== null;
  const summary = commandOf(call) ?? pathOf(call) ?? (call.name === "call_mcp_tool" ? String(call.args.ToolName ?? "") : "");
  return { kind: "tool_started", tool: toolName(call, names), category: platform ? "platform" : CATEGORY[kindOf(call.name)], tool_use_id: id, summary: summarize(summary) };
}

export function toolEnded(id: string, s: StepUpdate, startedAt: number | undefined): EventFields {
  return { kind: "tool_ended", tool_use_id: id, ok: s.state === "DONE" && !s.tool_info?.error, duration_ms: startedAt ? Date.now() - startedAt : 0 };
}

/** Adds one step's usage to a turn's (result.usage is the whole conversation's). */
export function addUsage(sum: Usage, u: Usage | undefined): void {
  for (const k of ["input_tokens", "output_tokens", "thinking_tokens", "cache_read_tokens", "total_tokens"] as const) {
    if (typeof u?.[k] === "number") sum[k] = (sum[k] ?? 0) + u[k];
  }
}

export function interrupted(r: AgyResult): boolean {
  return r.finished_reason === "interrupted" || r.error === "interrupted" || r.status === "INTERRUPTED" || r.status === "CANCELED";
}

/** turn_ended for a result: success, cancelled (interrupted) or an error. */
export function turnEnded(r: AgyResult, usage: Usage, startedAt: number | undefined): EventFields {
  const ok = r.status === "SUCCESS";
  const subtype = ok ? "success" : interrupted(r) ? "cancelled" : "error";
  return { kind: "turn_ended", result_subtype: subtype, is_error: subtype === "error", num_turns: 1, duration_ms: startedAt ? Date.now() - startedAt : 0, usage: { ...usage } };
}

/** A failed result (or exit) → error / rate_limited; agyError is a parsed `AGY_ERROR: {...}` stderr line. */
/** agy's wording for a missing or failed login ("authentication failed or timed out", "authentication required"). */
export function isAuthError(text: string): boolean {
  return /auth(entication)? (required|failed)|not logged in|unauthenticated/i.test(text);
}

export function resultError(message: string, agyError?: Record<string, unknown>): EventFields {
  const detail = agyError ? `${message} (${JSON.stringify(agyError)})` : message;
  const text = summarize(detail, 500);
  if (isAuthError(detail)) return { kind: "error", code: "auth_failed", message: text, fatal: false };
  if (/quota|rate.?limit|resource.?exhausted|\b429\b|too many requests/i.test(detail)) return { kind: "rate_limited", detail: text };
  return { kind: "error", code: "protocol", message: text, fatal: false };
}

/**
 * agy ends a turn at once when it refuses a tool it would have to ask for (headless soft denial):
 * the reply is empty, so the refusal is shown.
 */
export function deniedNotice(r: AgyResult): EventFields | null {
  if (!r.denied_actions?.length || r.response) return null;
  const what = r.denied_actions.map((d) => `${d.display_name ?? d.action ?? "?"} (${d.action ?? "?"})`).join(", ");
  return { kind: "error", code: "protocol", message: `agy stopped the turn: it was not allowed to use ${what}`.slice(0, 500), fatal: false };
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
