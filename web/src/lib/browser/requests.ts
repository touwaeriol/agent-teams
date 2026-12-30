// When the picture shows itself: only when an employee asks for the user's help, one request at a time, and never again for
// one the user put away. Otherwise it is there because the user opened it.
//   wide windows  a small window over the app comes up at the request's tab and goes once it is done
//   narrower      a card; the picture takes the screen when it is tapped
import type { WaitingItem } from "@/api/views";

/** Where a picture belongs: the conversation and its project. */
export interface Place {
  cid: string;
  pid: string;
}
export interface HelpRequest extends Place {
  /** The question's. */
  id: string;
  browser: string;
  tab: string;
  what: string;
  asker: string;
  reason: string;
  /** The task it is in (null: the project's coordinator). */
  threadNo: number | null;
  title: string;
}

/** The requests among what waits for the user, oldest first. */
export function helpRequests(items: readonly WaitingItem[] | null | undefined): HelpRequest[] {
  return (items ?? [])
    .flatMap((i): (HelpRequest & { at: string })[] =>
      i.browser && i.question_id
        ? [{ id: i.question_id, cid: i.conversation_id, pid: i.project_id, browser: i.browser.browser_id, tab: i.browser.target_id, what: i.browser.what, asker: i.asker ?? "", reason: i.title, threadNo: i.thread_no, title: i.thread_title, at: i.at }]
        : [],
    )
    .sort((a, b) => a.at.localeCompare(b.at))
    .map(({ at: _at, ...r }) => r);
}

export type Shape = "small" | "large" | "icon";
/** What is looked at: `key` is a tab's id or a browser's ("" = the one where something happens). */
export interface Shown extends Place {
  key: string;
}
export interface Viewer extends Shown {
  on: boolean;
  shape: Shape;
  /** The request that brought it up by itself; null when the user opened it. */
  ask: { id: string; tab: string } | null;
  /** The icon a request replaced: it comes back afterwards. */
  before: Shown | null;
  /** Counts the times a request brought it up: each comes in with its own movement. */
  turn: number;
}
export const CLOSED: Viewer = { on: false, cid: "", pid: "", key: "", shape: "small", ask: null, before: null, turn: 0 };

const shownOf = ({ cid, pid, key }: Shown): Shown => ({ cid, pid, key });

/** The user opens it; one a request brought up for that tab stays that request's. */
export function opened(v: Viewer, at: Shown, shape: Shape = "small"): Viewer {
  const same = v.on && v.ask?.tab === at.key;
  return { ...v, ...shownOf(at), on: true, shape, ask: same ? v.ask : null, before: same ? v.before : null };
}

/** A request brings it up, unless it is open already: that one then only mentions the request. */
export function raised(v: Viewer, r: HelpRequest | undefined): Viewer {
  if (!r || (v.on && v.shape !== "icon")) return v;
  return { on: true, cid: r.cid, pid: r.pid, key: r.tab, shape: "small", ask: { id: r.id, tab: r.tab }, before: v.on ? shownOf(v) : null, turn: v.turn + 1 };
}

/** The request it came up for is done: it goes, or is the icon it was. */
export const settled = (v: Viewer): Viewer => (v.before ? { ...v, ...v.before, shape: "icon", ask: null, before: null } : closed(v));
export const closed = (v: Viewer): Viewer => ({ ...v, on: false, ask: null, before: null });
export const putAway = (v: Viewer): Viewer => ({ ...v, shape: "icon", ask: null, before: null });

/** The address of a picture that takes the screen (?browser=): the conversation and the key. */
export const addressOf = (at: Pick<Shown, "cid" | "key">): string => `${at.cid}~${at.key}`;
export function readAddress(q: unknown): Pick<Shown, "cid" | "key"> | null {
  const at = typeof q === "string" ? q.indexOf("~") : -1;
  return at > 0 ? { cid: (q as string).slice(0, at), key: (q as string).slice(at + 1) } : null;
}

/** How the user left it, to come back to after a reload; what a request brought up does not count. */
export function leftOpen(v: Viewer): { pid: string; open: Pick<Viewer, "cid" | "key" | "shape"> } | null {
  const at = v.ask ? v.before && { ...v.before, shape: "icon" as const } : v.on ? v : null;
  return at && { pid: at.pid, open: { cid: at.cid, key: at.key, shape: at.shape } };
}
