// The user turns of a conversation (GET /api/conversations/{cid}/turns): kept current from the
// message events, laid out on the navigation rail, filtered in the outline. Pure functions only;
// the composables are api/queries.ts useUserTurns and lib/jump.ts useJumpToMessage.
import type { MessageView, QuestionView, TurnView } from "@/api/views";
import { chatQuestions } from "./ask";

/** Same cut as the server's (core.TurnPreviewRunes). */
export const TURN_PREVIEW = 120;

/** Index of the last item that passes (-1: none). */
function lastIndex<T>(list: T[], ok: (x: T) => boolean): number {
  for (let i = list.length - 1; i >= 0; i -= 1) if (ok(list[i])) return i;
  return -1;
}

const cut = (s: string, n: number) => {
  const chars = [...s];
  return chars.length > n ? chars.slice(0, n).join("") : s;
};

/** The first non-empty line of a reply without its Markdown lead, as the server computes reply_preview. */
export function firstLine(s: string, n = TURN_PREVIEW): string {
  for (const raw of s.split("\n")) {
    const line = raw
      .trim()
      .replace(/^[#> ]+/, "")
      .replace(/^[-*+] /, "")
      .trim();
    if (line) return cut(line, n);
  }
  return "";
}

/** A user message as a turn. */
export function turnOf(m: MessageView): TurnView {
  return {
    id: Number(m.id),
    created_at: m.created_at,
    preview: cut(m.content, TURN_PREVIEW),
    attachments: m.meta?.attachments?.length ?? 0,
    interrupt: m.kind === "interrupt",
    reply_preview: "",
  };
}

/**
 * The turn list after a message event: a user message is a new turn; the leader's first reply
 * after a turn fills that turn's reply_preview. Returns the same list when nothing changes.
 */
export function withMessage(list: TurnView[] | undefined, m: MessageView): TurnView[] | undefined {
  if (!list) return list;
  const id = Number(m.id);
  if (m.role === "user") {
    if (list.some((t) => t.id === id)) return list;
    return [...list, turnOf(m)].sort((a, b) => a.id - b.id);
  }
  if (m.role !== "leader") return list;
  const i = lastIndex(list, (t) => t.id < id);
  if (i < 0 || list[i].reply_preview) return list;
  const reply = firstLine(m.content);
  if (!reply) return list;
  const next = list.slice();
  next[i] = { ...list[i], reply_preview: reply };
  return next;
}

/** Index of the last turn sent at or before `at` (-1: before the first turn). */
export function turnAt(turns: TurnView[], at: string): number {
  const t = Date.parse(at);
  return lastIndex(turns, (x) => Date.parse(x.created_at) <= t);
}

/**
 * Turn ids with a card still waiting on the user, each card on the turn it was asked after.
 * Only cards drawn in the chat count (a credential confirm sits above the message box).
 */
export function pendingTurns(turns: TurnView[], questions: QuestionView[] | undefined): Set<number> {
  const out = new Set<number>();
  for (const q of chatQuestions(questions)) {
    if (q.status !== "open") continue;
    const i = turnAt(turns, q.created_at);
    if (i >= 0) out.add(turns[i].id);
  }
  return out;
}

/** A tick of the rail: turns from..to (indexes, inclusive) at y px from the top. */
export interface RailTick {
  y: number;
  from: number;
  to: number;
}

/** Closest two ticks may sit before neighbouring turns merge into one tick. */
export const RAIL_MIN_GAP = 7;
/** Widest gap between two ticks. */
export const RAIL_MAX_GAP = 16;

/**
 * Lays n turns out on a rail `height` px tall: evenly by turn (not by time, so loading older
 * messages does not move the ticks), at most RAIL_MAX_GAP apart; below RAIL_MIN_GAP neighbouring
 * turns merge into one tick.
 */
export function railTicks(n: number, height: number): RailTick[] {
  if (n <= 0 || height <= 0) return [];
  if (n * RAIL_MIN_GAP <= height) {
    const gap = Math.min(RAIL_MAX_GAP, height / n);
    return Array.from({ length: n }, (_, i) => ({ y: i * gap, from: i, to: i }));
  }
  const k = Math.max(1, Math.floor(height / RAIL_MIN_GAP));
  return Array.from({ length: k }, (_, b) => ({
    y: b * (height / k),
    from: Math.floor((b * n) / k),
    to: Math.floor(((b + 1) * n) / k) - 1,
  }));
}

export type OutlineFilter = "all" | "pending" | "attach";

export interface OutlineQuery {
  text: string;
  filter: OutlineFilter;
  /** Search (and show) the replies' first lines too. */
  replies: boolean;
  pending: Set<number>;
}

/** The turns the outline lists, with their number (1-based). */
export function outlineRows(turns: TurnView[], q: OutlineQuery): { turn: TurnView; no: number }[] {
  const text = q.text.trim().toLowerCase();
  return turns
    .map((turn, i) => ({ turn, no: i + 1 }))
    .filter(({ turn }) => {
      if (q.filter === "attach" && !turn.attachments) return false;
      if (q.filter === "pending" && !q.pending.has(turn.id)) return false;
      return !text || `${turn.preview} ${q.replies ? turn.reply_preview : ""}`.toLowerCase().includes(text);
    });
}

/** Splits s around the first match of the query, for <mark>. */
export function highlight(s: string, query: string): { text: string; hit: boolean }[] {
  const q = query.trim();
  const i = q ? s.toLowerCase().indexOf(q.toLowerCase()) : -1;
  if (i < 0) return [{ text: s, hit: false }];
  return [
    { text: s.slice(0, i), hit: false },
    { text: s.slice(i, i + q.length), hit: true },
    { text: s.slice(i + q.length), hit: false },
  ].filter((p) => p.text);
}

/** MM/DD HH:mm in local time. */
export function turnTime(at: string): string {
  const d = new Date(at);
  const p = (n: number) => String(n).padStart(2, "0");
  return `${p(d.getMonth() + 1)}/${p(d.getDate())} ${p(d.getHours())}:${p(d.getMinutes())}`;
}
