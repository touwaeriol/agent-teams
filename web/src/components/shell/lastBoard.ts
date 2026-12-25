// Each project's board as the user left it (the open thread and its tab, the panel closed or showing the library),
// kept per user and project in localStorage, so 返回 from a page of the project lands where they were instead of on
// the thread list. Opening a project from a list goes to its home page instead (entryOf). The router records it (makeRouter); sessions keep their page.
import { shallowReactive } from "vue";
import type { RouteLocationRaw, RouterHistory } from "vue-router";
import type { ProjectView, ThreadView } from "@/api/views";
import { homeOf, isSession } from "@/components/app/session/session";
import { detailViewOf } from "@/components/app/thread/detail";
import { overviewTabOf } from "@/lib/overviewTab";
import { readLocal, writeLocal } from "@/lib/persist";

const KEY = "board:v1:";
// /projects/:pid, its home page (/overview), /projects/:pid/threads/:no, /projects/:pid/threads/:no/:tab (settings, full… are not remembered).
const BOARD = /^\/projects\/([^/]+)(?:\/overview|\/threads\/(\d+)(?:\/([^/]+))?)?$/;
/** history.state flag of a navigation that restored a remembered board (boardLink). */
const RESTORED = "boardRestored";

/** The board address of a page (path + valid panel/sheet queries), with its project; null for any other page. */
export function boardAddress(path: string, query: Record<string, unknown> = {}): { pid: string; to: string } | null {
  const m = BOARD.exec(path);
  if (!m || m[1] === "new" || (m[3] !== undefined && !detailViewOf(m[3]))) return null;
  const params = new URLSearchParams();
  if (query.panel === "none" || query.panel === "library") params.set("panel", query.panel);
  const sheet = !m[2] ? overviewTabOf(query.sheet) : null;
  if (sheet) params.set("sheet", sheet);
  const qs = params.toString();
  return { pid: m[1], to: qs ? `${path}?${qs}` : path };
}

const keyOf = (user: string, pid: string) => `${KEY}${user}:${pid}`;
/** What this page recorded (reactive, so links follow); storage holds it across reloads. */
const memory = shallowReactive(new Map<string, string>());

/** Records the board the user is on (any other page is ignored). The plain thread list is the default: not stored. */
export function rememberBoard(user: string | null | undefined, path: string, query?: Record<string, unknown>): void {
  const b = user ? boardAddress(path, query) : null;
  if (!user || !b) return;
  const k = keyOf(user, b.pid);
  memory.set(k, b.to);
  writeLocal(k, b.to === `/projects/${b.pid}` ? null : b.to);
}

/** Where switching to the project or session at `home` (homeOf / projectHome) goes: its remembered board, else home. */
export function boardTarget(user: string | null | undefined, home: string): string {
  const m = /^\/projects\/([^/?]+)$/.exec(home);
  if (!user || !m) return home;
  const k = keyOf(user, m[1]);
  const saved = memory.get(k) ?? readLocal(k);
  return saved && boardAddress(...splitAddress(saved))?.pid === m[1] ? saved : home;
}

function splitAddress(to: string): [string, Record<string, string>] {
  const [path, q = ""] = to.split("?");
  return [path, Object.fromEntries(new URLSearchParams(q))];
}

/** A link to `to` marked as restoring a remembered board (see restoredEntry). */
export function restoreLink(to: string): RouteLocationRaw {
  const [path, query] = splitAddress(to);
  return { path, query, state: { [RESTORED]: true } };
}

/** The current history entry came from restoring a remembered board. */
export const restoredEntry = (history: RouterHistory) => history.state?.[RESTORED] === true;

/** The thread a restored address names is gone: deleted (not listed) or archived since. */
export const threadGone = (threads: Pick<ThreadView, "no" | "status">[], no: number | null) => no !== null && !threads.some((t) => t.no === no && t.status !== "archived");

/** The link to the project or session at `home`: its remembered board (marked as restored), else home. */
export function boardLink(user: string | null | undefined, home: string): RouteLocationRaw {
  const to = boardTarget(user, home);
  return to === home ? home : restoreLink(to);
}

/** Where opening a project from a list goes (sidebar, project cards, the phone's list, the project switcher): its home page;
 * a session opens its conversation. The remembered board is only for 返回 (boardLink). */
export const entryOf = (p: Pick<ProjectView, "id" | "kind">): string => (isSession(p) ? homeOf(p) : `/projects/${p.id}/overview`);
export const useBoardLink = () => entryOf;

/** Forgets what this page recorded (tests: a fresh page that only has localStorage). */
export const resetBoardMemory = () => memory.clear();
