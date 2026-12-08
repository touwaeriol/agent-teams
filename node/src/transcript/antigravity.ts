// Antigravity keeps no readable transcript: a fresh `agy acp` loads the conversation (session/load
// replays it as session/update notifications, no prompt is sent) and the replay becomes entries.
// A conversation whose driver still runs on this node is refused: two agy processes on one session could disturb it.
import { AgyAcp, acp, withTimeout, type AgyLaunch } from "../sessions/antigravity/acp.js";
import { mergeCall, nameOf, type AgyToolCall } from "../sessions/antigravity/mapper.js";
import type { Logger } from "../util/log.js";
import { asText, clipOutput, EntryLog, toolName, type TranscriptEntry } from "./entries.js";
import type { TranscriptReader } from "./reader.js";

/** How long session/load may take. */
export const AGY_LOAD_TIMEOUT_MS = 120_000;

export interface AgyReaderDeps {
  /** The agy command and env; null when agy is not installed. */
  launch(): AgyLaunch | null;
  /** The platform session still has a driver on this node. */
  running(sessionId: string): boolean;
  log: Logger;
  timeoutMs?: number;
}

export function agyReader(d: AgyReaderDeps): TranscriptReader {
  return async (b, absCwd) => {
    const id = b.resume.sdk_session_id;
    if (!id) throw new Error("no agy session id to transcribe");
    if (d.running(b.session_id)) throw new Error("the Antigravity session is still running on this node: close it first");
    const launch = d.launch();
    if (!launch) throw new Error("agy is not installed on this node");
    return agyEntries(await replay(id, absCwd, launch, d));
  };
}

async function replay(sessionId: string, cwd: string, l: AgyLaunch, d: AgyReaderDeps): Promise<acp.SessionUpdate[]> {
  const updates: acp.SessionUpdate[] = [];
  let gone: Error | null = null;
  const agy = await AgyAcp.connect({
    command: l.command, env: l.env, cwd, log: d.log, ...(l.confine ? { confine: l.confine } : {}),
    handlers: {
      update: (n) => { if (n.sessionId === sessionId) updates.push(n.update); },
      permission: async () => ({ outcome: { outcome: "cancelled" } }),
      exited: (err) => { gone = err; },
    },
  });
  try {
    await withTimeout(agy.agent.request(acp.methods.agent.session.load, { sessionId, cwd, mcpServers: [] }), d.timeoutMs ?? AGY_LOAD_TIMEOUT_MS, "no answer to session/load");
  } catch (err) {
    throw new Error(`agy could not load session ${sessionId}: ${(gone ?? (err as Error)).message}`);
  } finally {
    agy.close();
  }
  return updates;
}

/** The replayed updates as entries: chunks of one message join, a tool call and its updates are one entry. */
export function agyEntries(updates: acp.SessionUpdate[]): TranscriptEntry[] {
  const r = new Replay();
  for (const u of updates) r.apply(u);
  return r.log.entries;
}

const CHUNK_ROLES = { user_message_chunk: "user", agent_message_chunk: "assistant", agent_thought_chunk: "thinking" } as const;

class Replay {
  readonly log = new EntryLog();
  private readonly calls = new Map<string, AgyToolCall>();
  private message: unknown = undefined;
  private compaction: string | null = null;

  apply(u: acp.SessionUpdate): void {
    switch (u.sessionUpdate) {
      case "user_message_chunk":
      case "agent_message_chunk":
      case "agent_thought_chunk":
        return this.chunk(CHUNK_ROLES[u.sessionUpdate], u);
      case "tool_call":
      case "tool_call_update":
        return this.tool(u);
      case "compaction_update":
        return this.compacted(u.compactionId, u.summary ?? []);
      case "compaction_summary_chunk":
        return this.compacted(u.compactionId, [u.content]);
    }
  }

  /** Chunks of one message join; a new message id (when agy sends them) starts a new entry. */
  private chunk(role: "user" | "assistant" | "thinking", u: acp.ContentChunk): void {
    const id = u.messageId ?? undefined;
    const last = this.log.entries.at(-1);
    const text = blockText(u.content);
    if (last?.role === role && id === this.message) last.text = (last.text ?? "") + text;
    else this.log.add(role, text);
    this.message = id;
  }

  private tool(u: acp.ToolCall | acp.ToolCallUpdate): void {
    const call = mergeCall(this.calls.get(u.toolCallId), u);
    this.calls.set(u.toolCallId, call);
    const e = this.log.tool(u.toolCallId) ?? this.log.call(u.toolCallId, "", undefined);
    e.tool = toolName(nameOf(call));
    if (call.rawInput !== undefined) e.input = asText(call.rawInput);
    const out = outputOf(u);
    if (out) e.output = clipOutput(out);
    if (u.status === "failed") e.ok = false;
    else if (u.status === "completed") e.ok = true;
  }

  /** A compaction replaces the history before it with its summary (chunks of one compaction join). */
  private compacted(id: string, summary: acp.ContentBlock[]): void {
    const text = summary.map(blockText).join("");
    if (!text) return;
    if (id !== this.compaction) this.log.reset();
    this.compaction = id;
    this.log.append("compact", text);
  }
}

function outputOf(u: acp.ToolCall | acp.ToolCallUpdate): string {
  const parts = (u.content ?? []).map(contentText).filter(Boolean);
  return parts.length ? parts.join("\n") : asText(u.rawOutput);
}

function contentText(c: acp.ToolCallContent): string {
  switch (c.type) {
    case "content":
      return blockText(c.content);
    case "diff":
      return `--- ${c.path}\n${c.newText}`;
    case "terminal":
      return `[terminal ${c.terminalId}]`;
    default:
      return "";
  }
}

function blockText(b: acp.ContentBlock): string {
  switch (b.type) {
    case "text":
      return b.text;
    case "resource_link":
      return b.uri;
    case "resource":
      return "text" in b.resource ? b.resource.text : b.resource.uri;
    default:
      return `[${b.type}]`;
  }
}
