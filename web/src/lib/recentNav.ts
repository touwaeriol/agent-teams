// Per-user recent navigation kept in localStorage: when each project or session was last visited
// (up to 50, for sidebar ordering) and the most recently opened threads across projects (up to 20).
// Reactive in memory like lastBoard.ts; the router records visits in afterEach.
import { shallowReactive } from "vue";
import { readLocal, writeLocal } from "./persist";

const KEY = "recent:v1:";
export const MAX_VISITS = 50;
export const MAX_RECENT_THREADS = 20;

export interface RecentThread {
  pid: string;
  no: number;
  at: number;
}

export interface VisitTarget {
  id: string;
  thread: { pid: string; no: number } | null;
}

interface StoredRecent {
  visits?: [string, number][];
  threads?: RecentThread[];
}

interface RecentState {
  visits: ReadonlyMap<string, number>;
  threads: RecentThread[];
}

const EMPTY_MAP: ReadonlyMap<string, number> = new Map();
const EMPTY: RecentState = { visits: EMPTY_MAP, threads: [] };
const keyOf = (user: string) => `${KEY}${user}`;
const validId = (s: unknown): s is string => typeof s === "string" && s.length > 0 && s !== "new" && !s.includes("/");
const validAt = (n: unknown): n is number => typeof n === "number" && Number.isFinite(n) && n > 0;
const validNo = (n: unknown): n is number => typeof n === "number" && Number.isSafeInteger(n) && n > 0;

/** What this page loaded or recorded per user (reactive so sidebar groups and recents follow). */
const memory = shallowReactive(new Map<string, RecentState>());

/** Parses a route path into a project/session visit and optional thread; null for non-item pages. */
export function parseVisit(path: string): VisitTarget | null {
  const clean = path.split(/[?#]/, 1)[0];
  const m = /^\/(projects|sessions)\/([^/]+)(?:\/threads\/(\d+)(?:\/|$))?/.exec(clean);
  if (!m || !validId(m[2])) return null;
  if (m[1] === "sessions") return /^\/sessions\/[^/]+$/.test(clean) ? { id: m[2], thread: null } : null;
  const no = m[3] ? Number(m[3]) : 0;
  return { id: m[2], thread: validNo(no) ? { pid: m[2], no } : null };
}

function parseStored(raw: string | null): RecentState {
  if (!raw) return EMPTY;
  try {
    const v = JSON.parse(raw) as StoredRecent | null;
    if (!v || typeof v !== "object") return EMPTY;
    const seenVisits = new Set<string>();
    const visitPairs: [string, number][] = [];
    for (const pair of Array.isArray(v.visits) ? v.visits : []) {
      if (!Array.isArray(pair) || !validId(pair[0]) || !validAt(pair[1]) || seenVisits.has(pair[0])) continue;
      seenVisits.add(pair[0]);
      visitPairs.push([pair[0], pair[1]]);
    }
    visitPairs.sort((a, b) => b[1] - a[1]);

    const seenThreads = new Set<string>();
    const threads: RecentThread[] = [];
    for (const item of Array.isArray(v.threads) ? v.threads : []) {
      if (!item || typeof item !== "object" || !validId(item.pid) || !validNo(item.no) || !validAt(item.at)) continue;
      const tk = `${item.pid}:${item.no}`;
      if (seenThreads.has(tk)) continue;
      seenThreads.add(tk);
      threads.push({ pid: item.pid, no: item.no, at: item.at });
    }
    threads.sort((a, b) => b.at - a.at);

    return {
      visits: new Map(visitPairs.slice(0, MAX_VISITS)),
      threads: threads.slice(0, MAX_RECENT_THREADS),
    };
  } catch {
    return EMPTY;
  }
}

function stateOf(user: string | null | undefined): RecentState {
  if (!user) return EMPTY;
  const known = memory.get(user);
  if (known) return known;
  const loaded = parseStored(readLocal(keyOf(user)));
  memory.set(user, loaded);
  return loaded;
}

function saveState(user: string, next: RecentState): void {
  memory.set(user, next);
  const empty = next.visits.size === 0 && next.threads.length === 0;
  writeLocal(keyOf(user), empty ? null : JSON.stringify({ visits: [...next.visits], threads: next.threads } satisfies StoredRecent));
}

/** Records visiting a project subpage, session or thread (other paths are ignored). */
export function rememberVisit(user: string | null | undefined, path: string): void {
  const target = user ? parseVisit(path) : null;
  if (!user || !target) return;
  const prev = stateOf(user);
  const maxPrev = Math.max(0, ...prev.visits.values(), ...prev.threads.map((t) => t.at));
  const at = Math.max(Date.now(), maxPrev + 1);

  const visitEntries: [string, number][] = [[target.id, at]];
  for (const [id, ts] of prev.visits) {
    if (id !== target.id && visitEntries.length < MAX_VISITS) visitEntries.push([id, ts]);
  }
  const threads = target.thread
    ? [{ pid: target.thread.pid, no: target.thread.no, at }, ...prev.threads.filter((t) => !(t.pid === target.thread!.pid && t.no === target.thread!.no))].slice(0, MAX_RECENT_THREADS)
    : prev.threads;

  saveState(user, { visits: new Map(visitEntries), threads });
}

/** Project or session id → most recent visit timestamp for the user. */
export function visitedAt(user: string | null | undefined): ReadonlyMap<string, number> {
  return stateOf(user).visits;
}

/** Most recently visited threads across projects for the user, newest first (up to 20). */
export function recentThreads(user: string | null | undefined): RecentThread[] {
  return [...stateOf(user).threads];
}

/** Removes a deleted or archived thread from the user's recent threads list. */
export function forgetThread(user: string | null | undefined, pid: string, no: number): void {
  if (!user) return;
  const prev = stateOf(user);
  const threads = prev.threads.filter((t) => !(t.pid === pid && t.no === no));
  if (threads.length === prev.threads.length) return;
  saveState(user, { visits: prev.visits, threads });
}

/** Forgets in-memory state (tests: simulate a fresh page reload reading from localStorage). */
export const resetRecentMemory = () => memory.clear();
