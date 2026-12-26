// The query cache on disk (#75 F3): after a reload, or reopening the desktop app, the projects,
// thread lists, threads and latest messages show from IndexedDB at once while they refetch.
//
// - Only the keys in PERSISTED are written (and of messages only the newest page), in one record
//   of the database at-query-cache, at most MAX_BYTES, at most every SAVE_MS (and when the page
//   is hidden). Drafts and panel state stay in localStorage (lib/persist.ts), untouched.
// - The record carries the build and the user (the buster): another build drops it; a user other
//   than the one /api/me answers wipes it, and so do logging out and a 401 (me becomes null); the
//   app's other tabs are told to drop theirs too (lib/crossTab.ts), so none writes it back.
// - A record that cannot be restored is deleted and the app starts without it.
// - The user (me) is stored too so the router lets the page show before /api/me answers.
// - Everything restored is stale: invalidated, and marked for liveStaleTime and pending.ts until
//   the server answered it again (lib/liveCache.ts).
import { dehydrate, hydrate, type DehydratedState, type QueryClient, type QueryKey } from "@tanstack/vue-query";
import { crossTab } from "@/lib/crossTab";
import { idbStore, type KeyValueStore } from "@/lib/idbStore";
import { markRestored, resetStreams } from "@/lib/liveCache";
import { resetPrefetch } from "./prefetch";

export const DB_NAME = "at-query-cache";
const RECORD = "cache";
/** The record's size limit (JSON characters): the newest queries are kept, the rest left out. */
export const MAX_BYTES = 2_000_000;
export const SAVE_MS = 1000;
/** Startup does not wait longer than this for the disk. */
export const RESTORE_WAIT_MS = 400;

type Query = DehydratedState["queries"][number];

interface CacheRecord {
  build: string;
  user: string;
  savedAt: number;
  state: DehydratedState;
}

const p3 = new Set(["threads", "coordinator", "waiting", "home", "milestones", "observer"]);
const t3 = new Set(["tasks", "members"]);

const c3 = new Set(["messages", "questions"]);

/** The board's deliverable strip: every kind, no search, no lone images (keys.deliverables(pid, "", "", true)). */
const mainDeliverables = (key: QueryKey) => key.length === 6 && key[2] === "deliverables" && key[3] === "" && key[4] === "" && key[5] === true;

/**
 * Keys written to disk: the user, projects, a project's home / milestones / observer / thread list / coordinator / waiting / deliverable strip, threads
 * with their tasks and members, messages and questions (a cold start lays the chat out at once, without a jump).
 */
export function persisted(key: QueryKey): boolean {
  const [scope, , kind] = key;
  if (scope === "me" || scope === "projects") return key.length === 1;
  if (scope === "project") return key.length === 2;
  if (scope === "p") return (key.length === 3 && p3.has(String(kind))) || mainDeliverables(key);
  if (scope === "t") return key.length === 2 || (key.length === 3 && t3.has(String(kind)));
  if (scope === "c") return key.length === 3 && c3.has(String(kind));
  return false;
}

type Pages = { pages: unknown[]; pageParams: unknown[] };

/** A query as written: messages keep their newest page only (it comes first). */
function trimmed(q: Query): Query {
  if (q.queryKey[0] !== "c") return q;
  const data = q.state.data as Pages | undefined;
  if (!data?.pages) return q;
  return { ...q, state: { ...q.state, data: { pages: data.pages.slice(0, 1), pageParams: data.pageParams.slice(0, 1) } } };
}

/** The queries to write, the user and then the newest first, leaving out what does not fit in max characters. */
export function snapshot(qc: QueryClient, max = MAX_BYTES): DehydratedState {
  const all = dehydrate(qc, { shouldDehydrateQuery: (q) => q.state.status === "success" && persisted(q.queryKey) }).queries.map(trimmed);
  const order = all.sort((a, b) => Number(b.queryKey[0] === "me") - Number(a.queryKey[0] === "me") || b.state.dataUpdatedAt - a.state.dataUpdatedAt);
  const queries: Query[] = [];
  let size = 0;
  for (const q of order) {
    const n = JSON.stringify(q).length;
    if (size + n > max) continue;
    size += n;
    queries.push(q);
  }
  return { mutations: [], queries };
}

/**
 * Puts the stored cache of this build into qc, every query stale. Returns the user it belongs to
 * (undefined: nothing restored). Waits at most RESTORE_WAIT_MS for the disk. Never fails: a record
 * that does not restore is deleted (with whatever of it got in).
 */
export async function restoreCache(qc: QueryClient, store: KeyValueStore | null, build: string, wait = RESTORE_WAIT_MS): Promise<string | undefined> {
  if (!store) return undefined;
  try {
    return await restore(qc, store, build, wait);
  } catch {
    void store.del(RECORD);
    qc.removeQueries({ predicate: (q) => persisted(q.queryKey) });
    return undefined;
  }
}

async function restore(qc: QueryClient, store: KeyValueStore, build: string, wait: number): Promise<string | undefined> {
  let late!: () => void;
  const timeout = new Promise<undefined>((r) => (late = () => r(undefined)));
  const timer = setTimeout(late, wait);
  const rec = await Promise.race([store.get<CacheRecord>(RECORD), timeout]).finally(() => clearTimeout(timer));
  if (!rec?.state || rec.build !== build) return undefined;
  hydrate(qc, rec.state);
  for (const q of rec.state.queries) {
    const query = qc.getQueryCache().find({ queryKey: q.queryKey, exact: true });
    if (!query) continue;
    query.setState({ isInvalidated: true });
    markRestored(query);
  }
  return rec.user;
}

/**
 * Drops the stored cache and, in memory, every query but me with the streams' resume cursors and what
 * was prefetched: none of the previous user's data outlives logging out, a 401 or another user.
 */
function forget(qc: QueryClient, store: KeyValueStore) {
  void store.del(RECORD);
  qc.removeQueries({ predicate: (q) => !isMe(q.queryKey) });
  resetStreams();
  resetPrefetch();
}

const isMe = (key: QueryKey) => key[0] === "me" && key.length === 1;

/**
 * Writes qc to the store (throttled, and at once when the page is hidden) while a user is signed in;
 * wipes it when me becomes null or turns out to be another user than `restoredUser`, and tells the
 * other tabs, which drop their cache and user (then ask /api/me again) and stop writing. Returns the stop.
 */
export function persistCache(qc: QueryClient, store: KeyValueStore | null, build: string, restoredUser?: string, wait = SAVE_MS): () => void {
  if (!store) return () => {};
  let timer: ReturnType<typeof setTimeout> | undefined;
  let owner: string | null | undefined = restoredUser;
  const save = () => {
    clearTimeout(timer);
    timer = undefined;
    const user = qc.getQueryData<{ id?: string } | null>(["me"])?.id;
    if (user) void store.set(RECORD, { build, user, savedAt: Date.now(), state: snapshot(qc) } satisfies CacheRecord);
  };
  const onMe = () => {
    const me = qc.getQueryData<{ id?: string } | null>(["me"]);
    const id = me === undefined ? owner : (me?.id ?? null);
    if (id === owner) return;
    const ended = id === null || Boolean(owner);
    owner = id;
    if (!ended) return;
    forget(qc, store);
    tabs.post();
  };
  // Another tab logged out, got a 401 or saw another user: same here (owner first, so no echo).
  const tabs = crossTab(DB_NAME, () => {
    owner = null;
    clearTimeout(timer);
    timer = undefined;
    forget(qc, store);
    qc.setQueryData(["me"], null);
    void qc.refetchQueries({ queryKey: ["me"], exact: true, type: "active" });
  });
  const stop = qc.getQueryCache().subscribe((e) => {
    if (isMe(e.query.queryKey)) onMe();
    if (owner && persisted(e.query.queryKey) && (e.type === "updated" || e.type === "removed")) timer ??= setTimeout(save, wait);
  });
  const hidden = () => {
    if (document.visibilityState === "hidden" && timer) save();
  };
  if (typeof document !== "undefined") document.addEventListener("visibilitychange", hidden);
  return () => {
    stop();
    tabs.close();
    clearTimeout(timer);
    if (typeof document !== "undefined") document.removeEventListener("visibilitychange", hidden);
  };
}

/**
 * The disk cache for the app's start: opens the store, restores and keeps writing it. Never fails
 * (not even synchronously): whatever goes wrong, the app starts without the disk.
 */
export async function startCache(qc: QueryClient, build: string, open: () => KeyValueStore | null = () => idbStore(DB_NAME)): Promise<void> {
  try {
    const store = open();
    persistCache(qc, store, build, await restoreCache(qc, store, build));
  } catch {
    // the app runs without the cache on disk
  }
}
