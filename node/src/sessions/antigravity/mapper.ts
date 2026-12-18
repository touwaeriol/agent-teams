// agy's ACP messages in platform terms: tool calls (names, categories, approval cards), turn ends,
// usage, model options, prompt content (protocol.md §4.8). The protocol itself is the ACP SDK's.
import { isAuthError } from "../../agy-sdk/index.js";
import { summarize } from "../../util/redact.js";
import type { ContextUsage, ModelOption } from "../../protocol.js";
import type { acp } from "./acp.js";
import { imageData, type LoadedImage } from "../images.js";
import type { EventFields } from "../types.js";
import { field, inputSnippet, outputSnippet, snippet, THINKING_MAX } from "../detail.js";

/** One agy tool call as known so far: its tool_call update merged with later updates or a permission request. */
export interface AgyToolCall {
  id: string;
  title?: string | null;
  /** agy's tool name (write_file, run_command, mcp_<server>_<tool>…). */
  name?: string | null;
  kind?: acp.ToolKind | null;
  rawInput?: unknown;
  locations?: acp.ToolCallLocation[] | null;
}

/** Merges what an update or a permission request says about a call into what was known. */
export function mergeCall(known: AgyToolCall | undefined, u: acp.ToolCallUpdate | acp.ToolCall): AgyToolCall {
  const set = <T>(v: T | null | undefined, old: T | null | undefined) => (v === undefined || v === null ? old : v);
  return {
    id: u.toolCallId,
    title: set(u.title, known?.title), name: set(u.name, known?.name), kind: set(u.kind, known?.kind),
    rawInput: u.rawInput !== undefined ? u.rawInput : known?.rawInput, locations: set(u.locations, known?.locations),
  };
}

/** The MCP server name of the platform tools. */
export const PLATFORM_SERVER = "platform";

const args = (call: AgyToolCall): Record<string, unknown> => (call.rawInput && typeof call.rawInput === "object" ? (call.rawInput as Record<string, unknown>) : {});

export function nameOf(call: AgyToolCall): string {
  return call.name || call.title || "tool";
}

/** The MCP server of a call named mcp_<server>_<tool> (agy's naming), among the session's servers; by agy's tool name only, never its free-text title. */
export function mcpServerOf(call: AgyToolCall, servers: readonly string[]): string | null {
  const name = call.name ?? "";
  const hits = servers.filter((s) => name.startsWith(`mcp_${s}_`));
  return hits.sort((a, b) => b.length - a.length)[0] ?? null;
}

/**
 * The call is a tool of a read-only MCP server: its server is the longest match among all the
 * session's servers first, so a tool of server a_b is never taken for one of server a.
 */
export function isReadOnlyMcpCall(call: AgyToolCall, servers: readonly string[], readOnly: readonly string[]): boolean {
  const server = mcpServerOf(call, [...new Set([...servers, ...readOnly])]);
  return server !== null && readOnly.includes(server);
}

/** The platform tool a call names (mcp_platform_<tool>, one of the session's tools); by agy's tool name only, never its free-text title. */
export function platformToolOf(call: AgyToolCall, names: readonly string[]): string | null {
  const prefix = `mcp_${PLATFORM_SERVER}_`;
  const name = call.name ?? "";
  const tool = name.startsWith(prefix) ? name.slice(prefix.length) : null;
  return tool !== null && names.includes(tool) ? tool : null;
}

/** The shell command of an execute call. */
export function commandOf(call: AgyToolCall): string | null {
  const a = args(call);
  const c = a.CommandLine ?? a.command;
  return typeof c === "string" ? c : null;
}

const PATH_KEYS = ["Path", "AbsolutePath", "TargetFile", "DirectoryPath", "SearchPath", "SearchDirectory", "file_path", "path"];

/** The file or directory a call touches: ACP's locations, else agy's own argument names. */
export function pathOf(call: AgyToolCall): string | null {
  const loc = call.locations?.find((l) => l.path)?.path;
  if (loc) return loc;
  const a = args(call);
  for (const k of PATH_KEYS) if (typeof a[k] === "string" && a[k]) return a[k] as string;
  return null;
}

/** A readable tool name: mcp__platform__<name> for platform tools, else agy's name. */
export function toolName(call: AgyToolCall, names: readonly string[]): string {
  const p = platformToolOf(call, names);
  return p ? `mcp__platform__${p}` : nameOf(call);
}

const CATEGORY: Partial<Record<acp.ToolKind, string>> = { read: "read", search: "read", edit: "edit", delete: "edit", move: "edit", execute: "shell", fetch: "web" };

/** The approval card's tool name (the console's own rules key on Claude's names: Bash, Edit…). */
export function approvalToolName(call: AgyToolCall, names: readonly string[]): string {
  const k = call.kind ?? "other";
  if (k === "execute") return "Bash";
  if (k === "edit" || k === "delete" || k === "move") return "Edit";
  if (k === "fetch") return "WebFetch";
  return toolName(call, names);
}

/** The approval card's input: the command or the file, else agy's arguments. */
export function approvalInput(call: AgyToolCall): Record<string, unknown> {
  const command = commandOf(call);
  if (command !== null) return { command };
  const path = pathOf(call);
  return path ? { ...args(call), file_path: path } : args(call);
}

/** The card's description: agy's own summary of the call, else its title. */
export function describeCall(call: AgyToolCall): string {
  const s = args(call).toolSummary ?? args(call).Description ?? call.title;
  return typeof s === "string" ? s.slice(0, 500) : "";
}

// ---- events ----

export function toolStarted(call: AgyToolCall, names: readonly string[]): EventFields {
  const platform = platformToolOf(call, names) !== null;
  const summary = commandOf(call) ?? pathOf(call) ?? call.title ?? "";
  return {
    kind: "tool_started", tool: toolName(call, names), category: platform ? "platform" : (CATEGORY[call.kind ?? "other"] ?? "other"), tool_use_id: call.id, summary: summarize(summary),
    ...field("input", inputSnippet(call.rawInput)),
  };
}

/** tool_ended with the update's output: its text content, else agy's raw output. */
export function toolEnded(id: string, ok: boolean, durationMs: number, u?: acp.ToolCallUpdate | acp.ToolCall): EventFields {
  const result = u?.content?.length ? u.content : u?.rawOutput;
  return { kind: "tool_ended", tool_use_id: id, ok, duration_ms: durationMs, ...field("output", outputSnippet(result)) };
}

/** The thought chunks gathered since the last switch, as a thinking event (none when empty). */
export function thinkingEvent(thought: string): EventFields | null {
  const text = snippet(thought, THINKING_MAX);
  return text ? { kind: "thinking", text } : null;
}

/** PromptResponse.usage (an unstable ACP field) in the names agy's turn usage had before. */
export function usageOf(u: acp.Usage | null | undefined): Record<string, number> {
  if (!u) return {};
  const pick: Array<[string, number | null | undefined]> = [
    ["input_tokens", u.inputTokens], ["output_tokens", u.outputTokens], ["thinking_tokens", u.thoughtTokens],
    ["cache_read_tokens", u.cachedReadTokens], ["cache_write_tokens", u.cachedWriteTokens], ["total_tokens", u.totalTokens],
  ];
  return Object.fromEntries(pick.filter(([, v]) => typeof v === "number")) as Record<string, number>;
}

const OPTIONAL_USAGE = ["thoughtTokens", "cachedReadTokens", "cachedWriteTokens"] as const;

/** The usage of two prompts of one turn (a refusal follow-up is a prompt of its own), summed. */
export function addUsage(a: acp.Usage | null | undefined, b: acp.Usage | null | undefined): acp.Usage | null {
  if (!a || !b) return a ?? b ?? null;
  const sum: acp.Usage = { inputTokens: a.inputTokens + b.inputTokens, outputTokens: a.outputTokens + b.outputTokens, totalTokens: a.totalTokens + b.totalTokens };
  for (const k of OPTIONAL_USAGE) if (typeof a[k] === "number" || typeof b[k] === "number") sum[k] = (a[k] ?? 0) + (b[k] ?? 0);
  return sum;
}

/** usage_update (tokens in the context, the window) as turn_ended's context. */
export function contextOf(u: Pick<acp.UsageUpdate, "used" | "size">): ContextUsage {
  return { used_tokens: Math.max(0, u.used), max_tokens: Math.max(0, u.size) };
}

export interface TurnEnd {
  /** null: the prompt request failed (error says why). */
  stopReason: acp.StopReason | null;
  usage?: acp.Usage | null;
  durationMs: number;
  context?: ContextUsage;
  model?: string;
}

/** turn_ended: success, cancelled (session/cancel) or an error (a failed request, refusal, limits). */
export function turnEnded(e: TurnEnd): EventFields {
  const subtype = e.stopReason === "end_turn" ? "success" : e.stopReason === "cancelled" ? "cancelled" : "error";
  return {
    kind: "turn_ended", result_subtype: subtype, is_error: subtype === "error", num_turns: 1, duration_ms: e.durationMs, usage: usageOf(e.usage),
    ...(e.model ? { model: e.model } : {}), ...(e.context ? { context: e.context } : {}),
  };
}

/** A failed prompt → error / rate_limited. */
export function resultError(message: string): EventFields {
  const text = summarize(message, 500);
  if (isAuthError(message)) return { kind: "error", code: "auth_failed", message: text, fatal: false };
  if (/quota|rate.?limit|resource.?exhausted|\b429\b|too many requests/i.test(message)) return { kind: "rate_limited", detail: text };
  return { kind: "error", code: "protocol", message: text, fatal: false };
}

const AGY_ERROR_TEXT = /^\s*⚠\s*(agent executor error|[\s\S]*\b(403|429|quota|RESOURCE_EXHAUSTED|Terms of Service)\b)/i;

/**
 * agy 1.5.20 reports a failed generation (403, quota, safety filter…) as text ("⚠ agent executor
 * error: …") and ends the turn with end_turn and no output tokens (measured, #168): that text, else null.
 */
export function agyErrorText(r: acp.PromptResponse, segment: string): string | null {
  return r.stopReason === "end_turn" && r.usage?.outputTokens === 0 && AGY_ERROR_TEXT.test(segment) ? segment.trim() : null;
}

/**
 * The session's agy worker is gone while agy itself runs (--process-per-session, measured #168): the
 * prompt fails with -32603 "…process serving this session exited unexpectedly", later ones with Session not found.
 */
export function sessionGone(code: number | undefined, message: string): boolean {
  if (code === -32603) return /process serving this session exited unexpectedly/i.test(message);
  return (code === -32602 || code === -32002) && /session not found/i.test(message);
}

/** The error a turn ends on when agy stopped answering (its process or the session's worker went away). */
export function unresponsive(why: string): EventFields {
  return { kind: "error", code: "protocol", message: summarize(`Antigravity 无响应：${why}`, 500), fatal: false };
}

/** Why a turn stopped other than end_turn / cancelled, as an error message. */
export function stopError(stopReason: acp.StopReason): string | null {
  return stopReason === "end_turn" || stopReason === "cancelled" ? null : `agy stopped the turn: ${stopReason}`;
}

/** A tool call refused in a turn, and why. */
export interface Refusal {
  tool: string;
  reason: string;
}

/** The follow-up prompt after agy ended its turn on a refusal (it never sees the reason otherwise). */
export function refusedPrompt(denied: readonly Refusal[]): string {
  const what = denied.map((d) => `${d.tool}：${d.reason.replace(/[.。]\s*$/, "")}`).join("；");
  return `（平台）刚才的工具调用被拒绝：${what}。这条路不通，换别的办法继续原来的工作；不要重复同样的命令。`;
}

/**
 * agy ends the whole turn at once, without a word, when a permission is refused: the refusal is
 * shown instead of an empty reply once the follow-ups (refusedPrompt) ran out.
 */
export function deniedNotice(denied: readonly string[]): EventFields | null {
  if (!denied.length) return null;
  return { kind: "error", code: "protocol", message: `agy stopped the turn: it was not allowed to use ${[...new Set(denied)].join(", ")}`.slice(0, 500), fatal: false };
}

// ---- models ----

type SelectOption = { value: string; name: string; description?: string | null };

function selectValues(o: acp.SessionConfigOption | undefined): SelectOption[] {
  if (!o || o.type !== "select") return [];
  return (o.options as Array<SelectOption | { options: SelectOption[] }>).flatMap((x) => ("options" in x ? x.options : [x]));
}

/** The session's config option of a category (model, thought_level), by category or id. */
export function configOption(opts: readonly acp.SessionConfigOption[] | null | undefined, category: string): acp.SessionConfigOption | undefined {
  return opts?.find((o) => o.category === category) ?? opts?.find((o) => o.id === category);
}

/** session/new's model option as session.opened models; its thought levels are every model's efforts. */
export function modelOptions(opts: readonly acp.SessionConfigOption[] | null | undefined): ModelOption[] {
  const levels = configOption(opts, "thought_level");
  const efforts = selectValues(levels).map((v) => v.value);
  const effort = levels?.type === "select" ? levels.currentValue : undefined;
  return selectValues(configOption(opts, "model")).slice(0, 100).map((v) => ({
    id: v.value.slice(0, 200), name: v.name.slice(0, 200), ...(v.description ? { description: v.description.slice(0, 500) } : {}),
    efforts, ...(effort ? { default_effort: effort } : {}),
  }));
}

/** The value a select option has now. */
export function currentValue(opts: readonly acp.SessionConfigOption[] | null | undefined, category: string): string | undefined {
  const o = configOption(opts, category);
  return o?.type === "select" ? o.currentValue : undefined;
}

/**
 * A model id as the session's options name it: ids from `agy models` carry the thought level
 * ("gemini-4-neon-high"), ACP's model option does not (model "gemini-4-neon" + thought_level "high").
 */
export function splitModel(id: string, opts: readonly acp.SessionConfigOption[] | null | undefined): { model: string; effort?: string } {
  const models = selectValues(configOption(opts, "model")).map((v) => v.value);
  if (!models.length || models.includes(id)) return { model: id };
  for (const level of selectValues(configOption(opts, "thought_level")).map((v) => v.value)) {
    const base = id.endsWith(`-${level}`) ? id.slice(0, -level.length - 1) : null;
    if (base && models.includes(base)) return { model: base, effort: level };
  }
  return { model: id };
}

/** One session config option to set. */
export interface ConfigChange {
  configId: string;
  value: string;
}

/**
 * What to set for a model (and thought level): only values agy offers in the session's config
 * options; the others are skipped (agy keeps its default) and named, so a stale role model never
 * stops a session. A thought level agy does not offer (a project's "max" for Claude) falls back to
 * the one in the model id ("gemini-4-neon-high").
 */
export function configChanges(model: string | undefined, effort: string | undefined, opts: readonly acp.SessionConfigOption[] | null | undefined): { set: ConfigChange[]; skipped: string[] } {
  const split = model ? splitModel(model, opts) : { model: undefined, effort: undefined };
  const out: { set: ConfigChange[]; skipped: string[] } = { set: [], skipped: [] };
  const wanted: Array<[string, Array<string | undefined>]> = [["model", [split.model]], ["thought_level", [effort, split.effort]]];
  for (const [category, candidates] of wanted) {
    const o = configOption(opts, category);
    const offered = (v: string) => !!o && selectValues(o).some((x) => x.value === v);
    for (const value of candidates) {
      if (!value) continue;
      if (!offered(value)) {
        out.skipped.push(`${category} ${value}`);
        continue;
      }
      if (o!.type === "select" && o!.currentValue !== value) out.set.push({ configId: o!.id, value });
      break;
    }
  }
  return out;
}

// ---- prompt ----

/** agy keeps the first ~192 KB of one prompt and drops the rest (measured with 1.5.20, #168): above this the text goes to a file. */
export const AGY_PROMPT_BYTES = 180_000;
/** How much of an oversized message's end (the newest part) the prompt keeps. */
export const AGY_PROMPT_TAIL_BYTES = 150_000;

/**
 * A message above AGY_PROMPT_BYTES as the prompt that stands for it: where its whole text was saved
 * (path) and its last AGY_PROMPT_TAIL_BYTES from a line start; null when it fits.
 */
export function oversizedPrompt(text: string, path: string): string | null {
  const buf = Buffer.from(text);
  if (buf.length <= AGY_PROMPT_BYTES) return null;
  const tail = buf.subarray(buf.length - AGY_PROMPT_TAIL_BYTES);
  const line = tail.indexOf(10);
  const kept = (line >= 0 && line < 4096 ? tail.subarray(line + 1) : tail).toString("utf8").replace(/^\uFFFD+/, "");
  return `（平台）这条消息有 ${buf.length} 字节，超过 Antigravity 单条输入的上限。完整内容已保存在 ${path}，需要前面的部分时用 read_file 分段读。下面是消息的最后 ${Buffer.byteLength(kept)} 字节（最新的部分）：\n\n${kept}`;
}

const PDF = "application/pdf";

/**
 * A message as ACP prompt content: the text, then each image as an image block. A PDF is named by
 * its path for agy's file tools: an embedded PDF resource is ignored by agy 1.5.20 (measured, #96).
 */
export function promptBlocks(text: string, images: LoadedImage[] | undefined): acp.ContentBlock[] {
  const pdfs = (images ?? []).filter((i) => i.media_type === PDF);
  const note = pdfs.length ? `\n\n[附件已保存在本机，请用文件工具读取：${pdfs.map((i) => `PDF ${i.path}`).join("、")}]` : "";
  const blocks: acp.ContentBlock[] = [{ type: "text", text: text + note }];
  for (const i of images ?? []) if (i.media_type !== PDF) blocks.push({ type: "image", mimeType: i.media_type, data: imageData(i).toString("base64") });
  return blocks;
}
