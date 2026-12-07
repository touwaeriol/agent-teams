// Secret-free detail text for session.event (thinking text, tool input / output; protocol.md §4.8).
import { redact, truncate } from "../util/redact.js";

export const THINKING_MAX = 8 * 1024;
export const DETAIL_MAX = 4 * 1024;

/** Redacted, byte-truncated text of a value (strings as they are, the rest as JSON); undefined when empty. */
export function snippet(value: unknown, max = DETAIL_MAX): string | undefined {
  const raw = typeof value === "string" ? value : value === undefined || value === null ? "" : (JSON.stringify(value, null, 2) ?? "");
  const text = redact(raw).trim();
  return text && text !== "{}" && text !== "[]" ? truncate(text, max).text : undefined;
}

/** A tool's input: its shell command when it has one, else its arguments. */
export function inputSnippet(input: unknown): string | undefined {
  const o = input && typeof input === "object" ? (input as Record<string, unknown>) : null;
  const command = o?.command ?? o?.CommandLine;
  return snippet(typeof command === "string" ? command : input);
}

/** A tool's result: text blocks (MCP / ACP / Codex content), stdout + stderr, else the value itself. */
export function outputSnippet(result: unknown): string | undefined {
  return snippet(resultText(result));
}

function resultText(v: unknown): unknown {
  if (Array.isArray(v)) {
    const texts = v.map(blockText).filter((t): t is string => Boolean(t));
    return texts.length ? texts.join("\n") : v;
  }
  if (!v || typeof v !== "object") return v;
  const o = v as Record<string, unknown>;
  if (Array.isArray(o.content)) return resultText(o.content);
  const streams = [o.stdout, o.stderr].filter((s): s is string => typeof s === "string" && s !== "");
  return streams.length ? streams.join("\n") : v;
}

function blockText(b: unknown): string | undefined {
  if (!b || typeof b !== "object") return undefined;
  const o = b as Record<string, unknown>;
  if (o.type === "content") return blockText(o.content);
  return (o.type === "text" || o.type === "inputText") && typeof o.text === "string" ? o.text : undefined;
}

/** { [key]: text } when there is text, else nothing: optional event fields stay absent. */
export function field<K extends string>(key: K, text: string | undefined): Partial<Record<K, string>> {
  return text ? ({ [key]: text } as Record<K, string>) : {};
}
