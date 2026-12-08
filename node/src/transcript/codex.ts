// Codex rollout ($CODEX_HOME/{sessions,archived_sessions}/…/rollout-…-<thread>.jsonl) → entries.
// Only readable reasoning summaries are kept (encrypted content is dropped); a compacted line replaces the history.
import { readFileSync } from "node:fs";
import { CODEX_CONTEXT } from "../move/digest.js";
import { findRollout } from "../move/transcripts.js";
import { asText, EntryLog, parseLine, type Json, type TranscriptEntry } from "./entries.js";
import type { TranscriptReader } from "./reader.js";

export function codexReader(codexHome: string): TranscriptReader {
  return async (b) => {
    const id = b.resume.codex_thread_id;
    if (!id) throw new Error("no codex_thread_id to transcribe");
    const file = findRollout(codexHome, id);
    if (!file) throw new Error(`rollout of thread ${id} not found on this node`);
    return codexEntries(readFileSync(file, "utf8"));
  };
}

export function codexEntries(jsonl: string): TranscriptEntry[] {
  const log = new EntryLog();
  for (const line of jsonl.split("\n")) {
    const rec = parseLine(line);
    if (!rec) continue;
    const p = (rec.payload ?? {}) as Json;
    if (rec.type === "compacted") compacted(p, log, rec.timestamp);
    else if (rec.type === "response_item") item(p, log, rec.timestamp);
  }
  return log.entries;
}

function compacted(p: Json, log: EntryLog, at: unknown): void {
  log.reset();
  log.add("compact", asText(p.message), at);
  for (const it of Array.isArray(p.replacement_history) ? (p.replacement_history as Json[]) : []) item(it, log, at);
}

type ItemHandler = (p: Json, log: EntryLog, at: unknown) => void;

const ITEMS: Partial<Record<string, ItemHandler>> = {
  message: (p, log, at) => {
    if (p.role !== "user" && p.role !== "assistant") return;
    const text = parts(p.content).replace(/^<!-- m_[^>]*-->\s*/, ""); // the daemon's msg_id marker
    if (p.role === "assistant" || !CODEX_CONTEXT.test(text)) log.add(p.role, text, at);
  },
  reasoning: (p, log, at) => log.add("thinking", parts(p.summary), at),
  function_call: (p, log, at) => void log.call(String(p.call_id), p.name, p.arguments, at),
  custom_tool_call: (p, log, at) => void log.call(String(p.call_id), p.name, p.input, at),
  local_shell_call: (p, log, at) => void log.call(String(p.call_id ?? p.id), "shell", p.action, at),
  web_search_call: (p, log, at) => void log.call(String(p.id), "web_search", p.action, at),
  function_call_output: (p, log) => output(p, log),
  custom_tool_call_output: (p, log) => output(p, log),
};

function item(p: Json, log: EntryLog, at: unknown): void {
  ITEMS[String(p.type)]?.(p, log, at);
}

function output(p: Json, log: EntryLog): void {
  const { text, ok } = outputOf(p.output);
  log.result(String(p.call_id), text, ok);
}

/**
 * A call output as Codex records it: a string (shell: JSON {output, metadata.exit_code}; exec_command:
 * text with "Process exited with code N"), or {content, success}.
 */
function outputOf(raw: unknown): { text: string; ok: boolean } {
  if (raw && typeof raw === "object" && !Array.isArray(raw)) {
    const o = raw as Json;
    return { text: parts(o.content), ok: o.success !== false };
  }
  if (typeof raw !== "string") return { text: parts(raw), ok: true };
  const j = parseLine(raw);
  if (j && "output" in j) {
    const exit = (j.metadata as Json | undefined)?.exit_code;
    return { text: asText(j.output), ok: exit === undefined || exit === 0 };
  }
  const code = /Process exited with code (\d+)/.exec(raw)?.[1];
  return { text: raw, ok: code === undefined || code === "0" };
}

/** Text parts ({text} items) of a content / summary array, or a string. */
function parts(v: unknown): string {
  if (!Array.isArray(v)) return asText(v);
  return (v as Json[]).map((c) => (typeof c.text === "string" ? c.text : "")).filter(Boolean).join("\n");
}
