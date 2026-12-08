// Runtime-neutral transcript entries (protocol.md §4.12): what every reader builds, in order.
import type { TranscriptEntry } from "../protocol.js";

export type { TranscriptEntry };

/** A tool output longer than this keeps its first TOOL_OUTPUT_HEAD and last TOOL_OUTPUT_TAIL characters. */
export const TOOL_OUTPUT_MAX = 16 * 1024;
export const TOOL_OUTPUT_HEAD = 8 * 1024;
export const TOOL_OUTPUT_TAIL = 4 * 1024;

export type Json = Record<string, unknown>;

export function clipOutput(s: string): string {
  if (s.length <= TOOL_OUTPUT_MAX) return s;
  const cut = s.length - TOOL_OUTPUT_HEAD - TOOL_OUTPUT_TAIL;
  return `${s.slice(0, TOOL_OUTPUT_HEAD)}\n…省略 ${cut} 字…\n${s.slice(-TOOL_OUTPUT_TAIL)}`;
}

/** Platform tools without the runtime's MCP prefix (Claude / Codex mcp__platform__, agy mcp_platform_). */
export function toolName(name: unknown): string {
  return (typeof name === "string" ? name.replace(/^mcp__?platform__?/, "") : "") || "tool";
}

/** A tool input or output as text: strings as they are, anything else as JSON. */
export function asText(v: unknown): string {
  if (v === undefined || v === null) return "";
  return typeof v === "string" ? v : JSON.stringify(v);
}

/** One JSONL line as an object; null for blank or broken lines. */
export function parseLine(line: string): Json | null {
  if (!line.trim()) return null;
  try {
    const v = JSON.parse(line) as unknown;
    return v && typeof v === "object" && !Array.isArray(v) ? (v as Json) : null;
  } catch {
    return null;
  }
}

/** Entries in order; a tool result lands on the entry of its call (by call id). */
export class EntryLog {
  entries: TranscriptEntry[] = [];
  private calls = new Map<string, TranscriptEntry>();

  /** A message, thinking or compact entry; empty text is skipped. */
  add(role: Exclude<TranscriptEntry["role"], "tool">, text: string, at?: unknown): void {
    if (text.trim()) this.entries.push({ role, text, ...stamp(at) });
  }

  /** Appends to the last entry when it has the same role (streamed chunks), else adds one. */
  append(role: Exclude<TranscriptEntry["role"], "tool">, text: string): void {
    const last = this.entries.at(-1);
    if (last?.role === role) last.text = (last.text ?? "") + text;
    else this.add(role, text);
  }

  call(id: string, tool: unknown, input: unknown, at?: unknown): TranscriptEntry {
    const e: TranscriptEntry = { role: "tool", tool: toolName(tool), ...(input !== undefined ? { input: asText(input) } : {}), ...stamp(at) };
    this.entries.push(e);
    this.calls.set(id, e);
    return e;
  }

  tool(id: string): TranscriptEntry | undefined {
    return this.calls.get(id);
  }

  result(id: string, output: string, ok: boolean): void {
    const e = this.calls.get(id);
    if (!e) return;
    e.output = clipOutput(output);
    e.ok = ok;
  }

  /** Drops everything so far: a compaction replaced the history. */
  reset(): void {
    this.entries = [];
    this.calls = new Map();
  }
}

function stamp(at: unknown): { at?: string } {
  return typeof at === "string" && at ? { at } : {};
}

export function toJsonl(entries: TranscriptEntry[]): string {
  return entries.map((e) => `${JSON.stringify(e)}\n`).join("");
}
