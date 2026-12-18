// Streamed drafts (#169): the coordinator's and leads' words as they are written, from the
// project stream's message_delta frames (not stored, no event id). A chat draws each paragraph
// (segment) as a reply at its end until the stored message with that meta.segment_id arrives, or
// the employee's turn ends. Frames go in seq order; a lost or late frame leaves a gap rather than
// scrambled text, and a page opened mid-paragraph starts from the next frame.
import { reactive } from "vue";
import type { MessageView } from "@/api/views";

/** Project event message_delta (api.md §1.1). */
export interface MessageDelta {
  project_id: string;
  /** The thread's conversation; null for the coordinator's. */
  thread_id: string | null;
  thread_no: number | null;
  employee_id: string;
  author: string;
  segment_id: string;
  seq: number;
  text: string;
  at: string;
}

export interface LiveDraft {
  segment: string;
  employee: string;
  author: string;
  at: string;
  /** Frames received, by seq. */
  frames: { seq: number; text: string }[];
}

/** Message ids of drafts drawn in a chat start with this. */
export const DRAFT_PREFIX = "live-";

/** The drafts after a frame: added to its segment in seq order (a seq already there is kept), or a new draft. */
export function addFrame(drafts: LiveDraft[], d: MessageDelta): LiveDraft[] {
  const i = drafts.findIndex((x) => x.segment === d.segment_id);
  const frame = { seq: d.seq, text: d.text };
  if (i < 0) return [...drafts, { segment: d.segment_id, employee: d.employee_id, author: d.author, at: d.at, frames: [frame] }];
  const old = drafts[i];
  if (old.frames.some((f) => f.seq === d.seq)) return drafts;
  const frames = [...old.frames, frame].sort((a, b) => a.seq - b.seq);
  return drafts.map((x, k) => (k === i ? { ...old, frames } : x));
}

export const draftText = (d: LiveDraft): string => d.frames.map((f) => f.text).join("");

/** The drafts whose paragraph is not among the messages yet (by meta.segment_id). */
export function unsettled(drafts: LiveDraft[], messages: Pick<MessageView, "meta">[]): LiveDraft[] {
  if (drafts.length === 0) return drafts;
  const stored = new Set(messages.map((m) => m.meta?.segment_id).filter(Boolean));
  return drafts.filter((d) => !stored.has(d.segment));
}

/** A draft as a reply message, drawn like the stored one. */
export function draftMessage(d: LiveDraft): MessageView {
  return { id: DRAFT_PREFIX + d.segment, role: "leader", author: d.author, kind: "chat", content: draftText(d), created_at: d.at, meta: { segment_id: d.segment } };
}

/** The chat's messages followed by its drafts not stored yet. */
export function withDrafts(messages: MessageView[], drafts: LiveDraft[]): MessageView[] {
  const live = unsettled(drafts, messages);
  return live.length === 0 ? messages : [...messages, ...live.map(draftMessage)];
}

const store = reactive(new Map<string, LiveDraft[]>());

/** The drafts streaming in a conversation. */
export const draftsOf = (cid: string | undefined): LiveDraft[] => (cid ? (store.get(cid) ?? []) : []);

/** Whether a draft not stored yet streams in the conversation (the chat's progress line gives way to it). */
export const isStreaming = (cid: string | undefined, messages: Pick<MessageView, "meta">[]): boolean => unsettled(draftsOf(cid), messages).length > 0;

/** Takes a message_delta frame for conversation cid. */
export function takeDelta(cid: string, d: MessageDelta): void {
  store.set(cid, addFrame(draftsOf(cid), d));
}

function keep(cid: string, pred: (d: LiveDraft) => boolean): void {
  const drafts = store.get(cid);
  if (!drafts) return;
  const next = drafts.filter(pred);
  if (next.length === 0) store.delete(cid);
  else if (next.length !== drafts.length) store.set(cid, next);
}

/** The paragraph's message arrived: its draft goes. */
export function settleDraft(cid: string, segment: string | undefined): void {
  if (segment) keep(cid, (d) => d.segment !== segment);
}

/** The employee's turn ended: whatever it was still streaming goes (the messages hold what it said). */
export function dropDraftsOf(employeeId: string): void {
  for (const cid of [...store.keys()]) keep(cid, (d) => d.employee !== employeeId);
}
