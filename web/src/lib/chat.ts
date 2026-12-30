// Turns a message list into what the chat column draws: user bubbles, speaker articles (with
// the threads they opened as chips), system events (one line each, runs of GROUP_MIN or more
// folded into a group) and the remaining system lines.
import type { MessageView } from "@/api/views";
import { serverText } from "@/i18n";
import { type ChatPage, eventOf, eventShown, pageShows } from "./events";

export type ChatBlock =
  | { kind: "user"; message: MessageView }
  | { kind: "card"; message: MessageView }
  | { kind: "speaker"; message: MessageView; opens: number[] }
  | { kind: "event"; message: MessageView }
  /** A run of system events; `message` is the first (the group's time and key). */
  | { kind: "events"; message: MessageView; messages: MessageView[] }
  | { kind: "line"; message: MessageView };

function opensOf(m: MessageView): number[] {
  return m.meta?.opens_thread ? [m.meta.opens_thread] : [];
}

/** Message kinds drawn as cards in the chat (tool calls the user should see; the rest stay hidden). */
export const CARD_KINDS = new Set(["todos", "plan", "artifact", "resumed", "model_switched", "image", "relay", "browser"]);

export function isCard(m: Pick<MessageView, "kind">): boolean {
  return CARD_KINDS.has(m.kind);
}

/** This many system events in a row (nothing else between them) fold into one group line. */
export const GROUP_MIN = 3;

/**
 * One pass over the messages. System messages that only announce an opened thread attach to the
 * speaker message before them; consecutive events collect into a run that becomes a group once it
 * is GROUP_MIN long, single event lines otherwise.
 */
export function chatBlocks(messages: MessageView[]): ChatBlock[] {
  const blocks: ChatBlock[] = [];
  let run: MessageView[] = [];
  const flush = () => {
    if (run.length >= GROUP_MIN) blocks.push({ kind: "events", message: run[0], messages: run });
    else for (const m of run) blocks.push({ kind: "event", message: m });
    run = [];
  };
  for (const m of messages) {
    if (eventOf(m)) {
      run.push(m);
      continue;
    }
    flush();
    const last = blocks[blocks.length - 1];
    if (m.role === "system" && m.meta?.opens_thread && last?.kind === "speaker") {
      last.opens.push(m.meta.opens_thread);
      continue;
    }
    if (isCard(m)) blocks.push({ kind: "card", message: m });
    else if (m.role === "user") blocks.push({ kind: "user", message: m });
    else if (m.role === "system" || m.role === "error") blocks.push({ kind: "line", message: m });
    else blocks.push({ kind: "speaker", message: m, opens: opensOf(m) });
  }
  flush();
  return blocks;
}

/** The project chat shows every message except the events on a card there already ([Answer to qN]). */
export const coordinatorShows = (m: MessageView): boolean => eventShown(m, "coordinator");

/**
 * What a thread's (or a session's) chat shows: the user and the lead talking, errors, the chat
 * cards, the lines about wake-ups agents set and the events of that page; task briefs and other
 * platform notes stay out.
 */
export function threadTalk(m: MessageView, page: ChatPage = "thread"): boolean {
  const ev = eventOf(m);
  if (ev) return pageShows(ev, page);
  return m.role === "user" || m.role === "leader" || m.role === "error" || isCard(m) || Boolean(m.meta?.schedule_note);
}

/** A lead reply up to this long that answers a platform check is a mere acknowledgement. */
export const TRIVIAL_REPLY = 200;

/** A platform → lead check (the stalled-thread note after a node daemon restart). */
export function platformCheck(m: Pick<MessageView, "meta">): boolean {
  return eventOf(m)?.type === "check" && Boolean(m.meta?.stalled);
}

/** The lead's final report: the platform's copy of finish(summary) (role leader, kind chat). */
export function finalReport(m: Pick<MessageView, "meta">): boolean {
  return Boolean(m.meta?.final_report);
}

/** Something that came in for the lead to act on: the user's words, or an event other than a check (a wake-up, a schedule). */
const inbound = (m: MessageView): boolean => m.role === "user" || (m.kind === "event" && !platformCheck(m));

/**
 * The thread chat: threadTalk, minus the lead's short direct reply to a platform check or to its
 * own final report (its first message after it, with nothing inbound in between). The checks talk
 * to the lead, not to you, and the report already said it all; a substantial reply (a report, a
 * summary) stays, and so does a reply to a wake-up that came after the check.
 */
export function threadChat(messages: MessageView[], page: ChatPage = "thread"): MessageView[] {
  const out: MessageView[] = [];
  let afterCheck = false;
  for (const m of messages) {
    if (platformCheck(m)) afterCheck = true;
    else if (inbound(m)) afterCheck = false;
    else if (finalReport(m)) afterCheck = true;
    else if (m.role === "leader" && afterCheck) {
      afterCheck = false;
      if (m.kind === "chat" && m.content.trim().length <= TRIVIAL_REPLY) continue;
    }
    if (threadTalk(m, page)) out.push(m);
  }
  return out;
}

/** A session's chat: threadChat with the session's events. */
export const sessionChat = (messages: MessageView[]): MessageView[] => threadChat(messages, "session");

export type ChatItem<N = unknown> = { kind: "block"; block: ChatBlock } | { kind: "insert"; key: string; node: N };

/** Blocks and inserts in time order; an insert goes before the first message newer than it, ties stay after the message. */
export function interleave<N>(blocks: ChatBlock[], inserts: { key: string; at: string; node: N }[]): ChatItem<N>[] {
  const rest = inserts.slice().sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
  const out: ChatItem<N>[] = [];
  let i = 0;
  for (const b of blocks) {
    const t = Date.parse(b.message.created_at);
    while (i < rest.length && Date.parse(rest[i].at) < t) {
      out.push({ kind: "insert", key: rest[i].key, node: rest[i].node });
      i += 1;
    }
    out.push({ kind: "block", block: b });
  }
  for (; i < rest.length; i += 1) out.push({ kind: "insert", key: rest[i].key, node: rest[i].node });
  return out;
}

/** What a message says in the page language: a platform line's meta.text, else its content. */
export function messageText(m: Pick<MessageView, "content" | "meta">): string {
  return m.meta?.text ? serverText(m.meta.text, m.content) : m.content;
}
