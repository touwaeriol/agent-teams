import { summarize } from "../../util/redact.js";
import { textEvent } from "../claude/mapper.js";
import type { EventFields } from "../types.js";
import { field, outputSnippet, snippet, THINKING_MAX } from "../detail.js";

type Item = { type: string; id: string; [k: string]: unknown };

type ToolItem = { tool: (i: Item) => string; category: string; summary: (i: Item) => string; input?: (i: Item) => unknown; output?: (i: Item) => unknown };

const TOOL_ITEMS: Record<string, ToolItem> = {
  commandExecution: { tool: () => "shell", category: "shell", summary: (i) => String(i.command ?? ""), output: (i) => i.aggregatedOutput },
  fileChange: {
    tool: () => "apply_patch", category: "edit", summary: (i) => changes(i).map((c) => c.path).join(", "),
    input: (i) => changes(i).map((c) => c.diff || c.path).join("\n"),
  },
  mcpToolCall: { tool: (i) => `mcp__${i.server}__${i.tool}`, category: "platform", summary: (i) => String(i.tool ?? ""), input: (i) => i.arguments, output: (i) => (i.error as { message?: string } | null)?.message ?? i.result },
  dynamicToolCall: { tool: (i) => String(i.tool ?? "tool"), category: "other", summary: (i) => String(i.tool ?? ""), input: (i) => i.arguments, output: (i) => i.contentItems },
  webSearch: { tool: () => "web_search", category: "web", summary: (i) => String(i.query ?? "") },
};

const changes = (i: Item) => (i.changes ?? []) as Array<{ path?: string; diff?: string }>;

/** The reasoning item's summary (else its raw content) as thinking text. */
function reasoningText(item: Item): string | undefined {
  const parts = [item.summary, item.content].map((p) => (Array.isArray(p) ? p.join("\n") : typeof p === "string" ? p : ""));
  return snippet(parts.find((p) => p.trim()), THINKING_MAX);
}

/** item/started → event fields. */
export function itemStarted(item: Item): EventFields[] {
  if (item.type === "reasoning") return [{ kind: "thinking" }];
  if (item.type === "contextCompaction") return [{ kind: "compacting", on: true }];
  const t = TOOL_ITEMS[item.type];
  if (!t) return [];
  const category = item.type === "mcpToolCall" && item.server !== "platform" ? "other" : t.category;
  const summary = t.summary(item);
  return [{ kind: "tool_started", tool: t.tool(item), category, tool_use_id: item.id, summary: summarize(summary), ...field("input", snippet(t.input ? t.input(item) : summary)) }];
}

/** The tool call an item/started begins (tool name and input), null for other items. */
export function itemTool(item: Item): { tool: string; input: unknown } | null {
  const t = TOOL_ITEMS[item.type];
  return t ? { tool: t.tool(item), input: item.arguments ?? t.summary(item) } : null;
}

/** item/completed → event fields; an agentMessage's text names its segment. */
export function itemCompleted(item: Item, startedAt: number | undefined, segmentId?: string): EventFields[] {
  if (item.type === "agentMessage") return typeof item.text === "string" && item.text ? [textEvent(item.text, false, segmentId)] : [];
  if (item.type === "contextCompaction") return [{ kind: "compacting", on: false }];
  if (item.type === "reasoning") {
    const text = reasoningText(item);
    return text ? [{ kind: "thinking", text }] : [];
  }
  const t = TOOL_ITEMS[item.type];
  if (!t) return [];
  const status = String(item.status ?? "completed");
  const output = t.output ? outputSnippet(t.output(item)) : undefined;
  return [{ kind: "tool_ended", tool_use_id: item.id, ok: status === "completed", duration_ms: startedAt ? Date.now() - startedAt : 0, ...field("output", output) }];
}

/** turn/completed → turn_ended. */
export function turnCompleted(turn: { status: string; error?: { message?: string } | null; durationMs?: number | null }, startedAt: number | undefined, last: { text: string; segmentId: string } | undefined): EventFields[] {
  const final = last?.text ? [textEvent(last.text, true, last.segmentId)] : [];
  return [...final, {
    kind: "turn_ended",
    result_subtype: turn.status === "completed" ? "success" : turn.status,
    is_error: turn.status === "failed",
    num_turns: 1,
    duration_ms: turn.durationMs ?? (startedAt ? Date.now() - startedAt : 0),
    usage: {},
  }];
}

/** error notification → rate_limited / error; transient retries (willRetry) other than auth are dropped. */
export function errorNotification(error: { message?: string; codexErrorInfo?: unknown; additionalDetails?: string | null }, willRetry: boolean): EventFields | null {
  const info = typeof error.codexErrorInfo === "string" ? error.codexErrorInfo : JSON.stringify(error.codexErrorInfo ?? "");
  const message = summarize(error.additionalDetails ?? error.message ?? info, 500);
  if (/usageLimitExceeded|rateLimitExceeded|serverOverloaded/.test(info)) return { kind: "rate_limited", detail: message };
  if (/unauthorized|"httpStatusCode":40[13]/.test(info)) return { kind: "error", code: "auth_failed", message, fatal: false };
  if (willRetry) return null;
  return { kind: "error", code: "protocol", message, fatal: false };
}
