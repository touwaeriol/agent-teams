// Claude Code transcript (<config>/projects/<cwd as a dir name>/<id>.jsonl) → entries, from the last compaction on.
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { findTranscript } from "../sessions/claude/transcript.js";
import { claudeProjectDirName } from "../move/transcripts.js";
import { asText, EntryLog, parseLine, type Json, type TranscriptEntry } from "./entries.js";
import type { TranscriptReader } from "./reader.js";

export function claudeReader(configDir: string): TranscriptReader {
  return async (b, absCwd) => {
    const id = b.resume.sdk_session_id;
    if (!id || !/^[A-Za-z0-9-]{1,100}$/.test(id)) throw new Error("no sdk_session_id to transcribe");
    const here = join(configDir, "projects", claudeProjectDirName(absCwd), `${id}.jsonl`);
    const file = existsSync(here) ? here : findTranscript(configDir, id);
    if (!file) throw new Error(`transcript ${id} not found on this node`);
    return claudeEntries(readFileSync(file, "utf8"));
  };
}

export function claudeEntries(jsonl: string): TranscriptEntry[] {
  const log = new EntryLog();
  for (const line of jsonl.split("\n")) {
    const rec = parseLine(line);
    if (rec) claudeLine(rec, log);
  }
  return log.entries;
}

function claudeLine(rec: Json, log: EntryLog): void {
  if (rec.type === "system" && rec.subtype === "compact_boundary") return log.reset();
  if (rec.type !== "user" && rec.type !== "assistant") return;
  const content = (rec.message as Json | undefined)?.content;
  if (rec.isCompactSummary === true) return log.add("compact", blocksText(content), rec.timestamp);
  if (rec.isSidechain === true || rec.isMeta === true || isLocalCommand(rec.type, content)) return;
  if (typeof content === "string") return log.add(rec.type, content, rec.timestamp);
  if (!Array.isArray(content)) return;
  for (const block of content as Json[]) claudeBlock(block, rec.type, log, rec.timestamp);
}

/** A CLI-local slash command (the platform's /model on a live switch) or its output, recorded as a user line. */
const LOCAL_COMMAND = /^\s*<(command-name|local-command-stdout|local-command-stderr)>/;

function isLocalCommand(type: unknown, content: unknown): boolean {
  return type === "user" && LOCAL_COMMAND.test(blocksText(content));
}

function claudeBlock(block: Json, who: "user" | "assistant", log: EntryLog, at: unknown): void {
  switch (block.type) {
    case "text":
      return log.add(who, asText(block.text), at);
    case "thinking": // redacted_thinking and signatures are dropped
      return log.add("thinking", asText(block.thinking), at);
    case "tool_use":
      return void log.call(String(block.id), block.name, block.input ?? {}, at);
    case "tool_result":
      return log.result(String(block.tool_use_id), blocksText(block.content), block.is_error !== true);
  }
}

/** A string, or the text blocks of a content array (images as a marker). */
function blocksText(content: unknown): string {
  if (!Array.isArray(content)) return asText(content);
  return (content as Json[]).map((c) => (c.type === "text" ? asText(c.text) : c.type === "image" ? "[image]" : "")).filter(Boolean).join("\n");
}
