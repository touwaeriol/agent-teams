// The project event stream as the source of truth for the cache (#75 F2).
//
// A project's stream "covers" the cache from a moment on (`since`): every event after it was
// written into the cache. A query fetched from the server after that moment is kept up to date by
// the stream, so mounting a page over it needs no refetch (liveStaleTime). Coverage survives a
// reconnect that resumes from the last event id (the server replays what was missed, or sends
// reset); a reset or a reconnect without an id starts it again.
//
// Fetch times are recorded here, apart from dataUpdatedAt: setQueryData (an event's patch) moves
// dataUpdatedAt to now, which would make a stale copy look fresh. And an event that arrives while
// its query is fetching would be lost (no data to patch yet) or overwritten by the older snapshot:
// liveWrite replays it on top of the fetched data.
import type { Query, QueryClient, QueryKey } from "@tanstack/vue-query";

/** Any cached query (staleTime functions get the query of their own data type). */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export type AnyQuery = Query<any, any, any, any>;

/** The default staleTime (bootstrap.ts): what a query not covered by a stream gets. */
export const DEFAULT_STALE_MS = 5_000;
/** A covered query is still refetched this long after its last fetch, in case an event was lost. */
export const LIVE_MAX_MS = 5 * 60_000;

interface Stream {
  /** Every event after this time is in the cache (0: not covered). */
  since: number;
  /** Components holding the stream open. */
  open: number;
  /** Where to resume from. */
  cursor: string | null;
}

interface Fetch {
  pid: string;
  at: number;
}

const streams = new Map<string, Stream>();
const fetched = new WeakMap<AnyQuery, Fetch>();
const started = new WeakMap<AnyQuery, number>();
const replays = new WeakMap<AnyQuery, ((old: unknown) => unknown)[]>();
const restored = new WeakSet<AnyQuery>();

function stream(pid: string): Stream {
  let s = streams.get(pid);
  if (!s) streams.set(pid, (s = { since: 0, open: 0, cursor: null }));
  return s;
}

/** The last event id seen on the project's stream (null: none yet). */
export const streamCursor = (pid: string): string | null => streams.get(pid)?.cursor ?? null;

export function noteCursor(pid: string, id: string): void {
  if (id) stream(pid).cursor = id;
}

/** A component holds the project's stream open; returns the release (of that hold's stream, even after resetStreams). */
export function holdStream(pid: string): () => void {
  const s = stream(pid);
  s.open++;
  return () => void s.open--;
}

/**
 * The stream connected. Resumed from an id, the coverage goes on; otherwise it starts now.
 * Returns true when coverage was lost (a fresh start after an earlier one): the cache missed events.
 */
export function streamOpened(pid: string, resumed: boolean, now = Date.now()): boolean {
  const s = stream(pid);
  if (resumed && s.since) return false;
  const lost = s.since > 0;
  s.since = now;
  return lost;
}

/** The stream said reset (the replay window was not enough): coverage starts again now. */
export function streamReset(pid: string, now = Date.now()): void {
  stream(pid).since = now;
}

/** The query's data came from disk (persistCache.ts): stale whatever its times say, until fetched. */
export function markRestored(q: AnyQuery): void {
  restored.add(q);
}

/** Restored from disk and not fetched since (its data may be missing what happened meanwhile). */
export const isRestored = (q: AnyQuery | undefined): boolean => !!q && restored.has(q);

/** When the query was last fetched from the server (undefined: never, or only written by events). */
export const fetchedAt = (q: AnyQuery): number | undefined => fetched.get(q)?.at;

/**
 * staleTime for queries the project stream maintains: fresh while the stream is held open, its
 * coverage began before the last fetch and that fetch is under LIVE_MAX_MS old; the default otherwise.
 */
export function liveStaleTime(q: AnyQuery, now = Date.now()): number {
  const f = fetched.get(q);
  const s = f && streams.get(f.pid);
  const until = f ? f.at + LIVE_MAX_MS : 0;
  if (restored.has(q)) return 0;
  if (!f || !s?.open || !s.since || f.at < s.since || now >= until) return DEFAULT_STALE_MS;
  return until - q.state.dataUpdatedAt;
}

/** setQueryData that also lands when the query is being fetched: it is applied again on the result. */
export function liveWrite<T>(qc: QueryClient, key: QueryKey, update: (old: T | undefined) => T | undefined): void {
  const q = qc.getQueryCache().find({ queryKey: key, exact: true });
  if (q?.state.fetchStatus === "fetching") replays.set(q, [...(replays.get(q) ?? []), update as (old: unknown) => unknown]);
  qc.setQueryData<T>(key, update);
}

/** The project of a thread or conversation id: from its cached full view, a cached thread list, a thread looked up by number or a coordinator. */
function projectOfThread(qc: QueryClient, id: unknown): string | undefined {
  const own = qc.getQueryData<{ project_id?: string }>(["t", id]);
  if (own?.project_id) return own.project_id;
  for (const q of qc.getQueryCache().findAll({ queryKey: ["p"] })) {
    const [, pid, kind] = q.queryKey;
    // thread-no holds the thread's id (useThreadByNo).
    const data = q.state.data as { id?: string }[] | { conversation_id?: string } | string | undefined;
    if (kind === "threads" && Array.isArray(data) && data.some((t) => t.id === id)) return String(pid);
    if (kind === "thread-no" && data === id) return String(pid);
    if (kind === "coordinator" && typeof data === "object" && !Array.isArray(data) && data?.conversation_id === id) return String(pid);
  }
  return undefined;
}

/** The project a cached query belongs to: in its key, or found through the cached threads and coordinators. */
function ownerOf(qc: QueryClient, key: QueryKey): string | undefined {
  const [scope, id] = key;
  if (scope === "p") return String(id);
  if (scope !== "t" && scope !== "c") return undefined;
  return projectOfThread(qc, id);
}

/**
 * Kept up to date by the stream (staleTime liveStaleTime), fetched before the stream began covering the cache, and still
 * on screen: it may miss what happened in between.
 */
function behind(q: AnyQuery, f = fetched.get(q)): boolean {
  const s = f && streams.get(f.pid);
  return !!f && !!s?.open && s.since > f.at && q.observers.some((o) => o.options.staleTime === liveStaleTime);
}

/** Quietly refetches q (its data stays shown); the new fetch starts after the coverage began, so the stream covers it. */
const refetch = (qc: QueryClient, q: AnyQuery) => void qc.refetchQueries({ queryKey: q.queryKey, exact: true }, { cancelRefetch: false });

/**
 * The project's stream opened for the first time. The first screen's queries were fetched before it (their snapshots
 * may miss events up to the subscription): each is refetched once quietly, and is covered from then on. Moving
 * `since` back instead would leave those events out for good.
 */
export function catchUp(qc: QueryClient, pid: string): void {
  for (const q of qc.getQueryCache().getAll()) if (fetched.get(q)?.pid === pid && behind(q)) refetch(qc, q);
}

/**
 * Records when each query was fetched (the start of the fetch: events after it may be missing from
 * the snapshot, and liveWrite replays those) and replays the writes made during a fetch.
 * Loading older pages of an infinite query is not a refetch. Returns the unsubscribe.
 */
export function trackFetches(qc: QueryClient, now = () => Date.now()): () => void {
  return qc.getQueryCache().subscribe((e) => {
    if (e.type !== "updated") return;
    const { query: q, action } = e;
    if (action.type === "fetch") {
      if (!(action.meta as { fetchMore?: unknown } | undefined)?.fetchMore) started.set(q, now());
      return;
    }
    if (action.type === "error") return void (started.delete(q), replays.delete(q));
    if (action.type !== "success" || action.manual) return;
    const at = started.get(q);
    // The owner may be gone from the cache by now (a deleted thread): the fetch still counts for the one recorded before,
    // so the fetch time always moves on and behind() cannot refetch it again and again.
    const pid = ownerOf(qc, q.queryKey) ?? fetched.get(q)?.pid;
    started.delete(q);
    if (at !== undefined) restored.delete(q);
    if (at !== undefined && pid) fetched.set(q, { pid, at });
    const pending = replays.get(q);
    replays.delete(q);
    pending?.forEach((update) => qc.setQueryData(q.queryKey, update));
    // Started before the stream opened and answered after it (catchUp missed it): once more.
    if (at !== undefined && behind(q)) refetch(qc, q);
  });
}

/** Forgets every stream (another user, tests). */
export function resetStreams(): void {
  streams.clear();
}
