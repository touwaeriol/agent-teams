// Conversation entries of a subagent run session (protocol.md §4.13): a ring buffer of RunEntry built
// from the session's events (every runtime's) and the messages handed to it, for session.entries
// (live, while watched) and session.archive. Kept in memory only, gone with the session.
import type { RunEntry, SessionOpen, SessionSend, TranscriptEntry } from "../protocol.js";
import { toolName } from "../transcript/entries.js";
import { redact, summarize, truncate } from "../util/redact.js";
import type { EventFields } from "./types.js";

export const ENTRIES_MAX = 500;
/** RunEntry text fields and their schema limits. */
const LIMITS = { content: 8192, summary: 1000, input: 4096, output: 4096 } as const;
type TextField = keyof typeof LIMITS;

export type EntryDraft = Omit<RunEntry, "seq" | "at"> & { at?: string | undefined };

/** What session.archive reads of a session: its buffer and its spec (where the runtime transcript is). */
export interface ArchiveSource {
  entries: RunEntry[];
  /** The buffer misses the start (the daemon restarted meanwhile) or there is none. */
  partial: boolean;
  spec: SessionOpen;
}

/** A text field as RunEntry holds it: secret-free and within its schema limit (bytes ≤ characters). */
function clip(text: string, field: TextField): string {
  return truncate(redact(text), LIMITS[field]).text;
}

/** The draft with every text field clipped; empty ones and undefined values are left out. */
function clipped(d: EntryDraft): EntryDraft {
  const out = Object.fromEntries(Object.entries(d).filter(([, v]) => v !== undefined)) as EntryDraft;
  for (const f of Object.keys(LIMITS) as TextField[]) {
    const v = out[f];
    if (v === undefined) continue;
    const c = clip(v, f);
    if (c) out[f] = c;
    else delete out[f];
  }
  return out;
}

const said = (kind: "message" | "thinking", text: string | undefined, author: string): EntryDraft | null =>
  text?.trim() ? { kind, role: "assistant", author, content: text } : null;

const notice = (role: string, text: string | undefined): EntryDraft | null =>
  text?.trim() ? { kind: "system", role, author: "platform", content: text } : null;

/** The entry each kind of session event adds (absent kinds add none; tool_ended updates its call). */
const FROM_EVENT: Partial<Record<EventFields["kind"], (ev: EventFields, author: string) => EntryDraft | null>> = {
  text: (ev, author) => said("message", ev.text, author),
  thinking: (ev, author) => said("thinking", ev.text, author),
  tool_started: (ev, author) => {
    const tool = toolName(ev.tool);
    return { kind: "tool", role: "assistant", author, tool, category: ev.category, subcategory: ev.subcategory, tool_use_id: ev.tool_use_id, summary: ev.summary || tool, input: ev.input };
  },
  notification: (ev) => notice("system", ev.message),
  error: (ev) => notice("error", ev.message),
  rate_limited: (ev) => notice("error", `限速中：${ev.detail ?? ""}`),
};

/** Who a message handed to the run is from, by session.send kind: the user, the lead (its brief and
 * messages) or the platform (notes). */
const SENDER: Record<NonNullable<SessionSend["kind"]>, Pick<EntryDraft, "kind" | "role" | "author">> = {
  user: { kind: "message", role: "user" },
  task: { kind: "message", role: "lead", author: "lead" },
  mail: { kind: "message", role: "lead", author: "lead" },
  answer: { kind: "message", role: "lead", author: "lead" },
  system: { kind: "system", role: "system", author: "platform" },
};

/** The entry a runtime transcript line becomes (session.archive without a buffer). */
const FROM_TRANSCRIPT: Record<TranscriptEntry["role"], (t: TranscriptEntry, author: string) => EntryDraft> = {
  user: (t) => ({ kind: "message", role: "user", content: t.text }),
  assistant: (t, author) => ({ kind: "message", role: "assistant", author, content: t.text }),
  thinking: (t, author) => ({ kind: "thinking", role: "assistant", author, content: t.text }),
  tool: (t, author) => ({ kind: "tool", role: "assistant", author, tool: t.tool, summary: summarize(t.input || t.tool || "tool"), input: t.input, output: t.output, ok: t.ok }),
  compact: (t) => ({ kind: "system", role: "system", author: "platform", content: t.text }),
};

/** The last ENTRIES_MAX entries of a session; a tool entry is updated in place when its call ends. */
export class RunEntries {
  private list: RunEntry[] = [];
  private readonly tools = new Map<string, RunEntry>();
  private seq = 0;
  /** Started after a daemon restart: the conversation before it is missing. */
  partial = false;

  /** The entry a session event added or updated; null when it shows nothing. */
  event(ev: EventFields, author: string): RunEntry | null {
    if (ev.kind === "tool_ended") return this.ended(ev);
    const d = FROM_EVENT[ev.kind]?.(ev, author);
    if (!d) return null;
    // Claude and Codex send a turn's last text again as the final one.
    const last = this.list.at(-1);
    if (ev.kind === "text" && ev.final && last?.kind === "message" && last.role === "assistant" && last.content === clip(d.content ?? "", "content")) return null;
    return this.add(d);
  }

  /** A message handed to the runtime (session.send, first_message), shown as its sender's. */
  message(m: Pick<SessionSend, "text" | "kind">): RunEntry | null {
    return m.text.trim() ? this.add({ ...SENDER[m.kind ?? "system"], content: m.text }) : null;
  }

  add(d: EntryDraft): RunEntry {
    const e = { seq: ++this.seq, ...clipped(d), at: d.at ?? new Date().toISOString() } as RunEntry;
    this.list.push(e);
    if (e.tool_use_id) this.tools.set(e.tool_use_id, e);
    if (this.list.length > ENTRIES_MAX) this.forget(this.list.shift()!);
    return e;
  }

  /** Copies of the entries, oldest first. */
  all(): RunEntry[] {
    return this.list.map((e) => ({ ...e }));
  }

  private ended(ev: EventFields): RunEntry | null {
    const e = ev.tool_use_id ? this.tools.get(ev.tool_use_id) : undefined;
    if (!e) return null;
    if (ev.ok !== undefined) e.ok = ev.ok;
    if (ev.duration_ms !== undefined) e.duration_ms = ev.duration_ms;
    for (const f of ["output", "summary"] as const) if (ev[f]) e[f] = clip(ev[f], f);
    return e;
  }

  private forget(e: RunEntry): void {
    if (e.tool_use_id && this.tools.get(e.tool_use_id) === e) this.tools.delete(e.tool_use_id);
  }
}

/** A runtime transcript as run entries (the last ENTRIES_MAX), author = the run's handle. */
export function transcriptEntries(lines: TranscriptEntry[], author: string): RunEntry[] {
  const log = new RunEntries();
  for (const t of lines) log.add({ ...FROM_TRANSCRIPT[t.role](t, author), at: t.at });
  return log.all();
}

/** The newest entries whose JSON fits in maxBytes: the oldest are dropped first. */
export function newestWithin(entries: RunEntry[], maxBytes: number): RunEntry[] {
  let used = 0;
  let from = entries.length;
  while (from > 0) {
    used += Buffer.byteLength(JSON.stringify(entries[from - 1])) + 1;
    if (used > maxBytes) break;
    from--;
  }
  return entries.slice(from);
}

/**
 * session.event for a console that takes session.entries (welcome.features run_entries): without
 * tool input, output and thinking text, which only the entries carry.
 */
export function slimEvent(ev: EventFields): EventFields {
  const { input: _input, output: _output, ...rest } = ev;
  if (ev.kind === "thinking") delete rest.text;
  return rest;
}
