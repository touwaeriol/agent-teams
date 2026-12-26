// Prefetching what a click is about to show (#75 F5): a thread row or a project hovered with the mouse for HOVER_MS or
// touched (no hover on touch screens: at pointerdown, before the click), and, when the browser is idle, what opening
// the most recently active threads of the open project loads.
// Each query is fetched at most once per RECENT_MS and only when stale by the queries' own rule (liveStaleTime:
// fresh while the project stream keeps it up to date), so prefetching never refetches what the cache already has.
import { useQueryClient, type FetchQueryOptions, type QueryClient } from "@tanstack/vue-query";
import { getCurrentScope, onScopeDispose, watch } from "vue";
import type { ThreadView } from "@/api/views";
import { DEFAULT_STALE_MS, LIVE_MAX_MS, liveStaleTime } from "@/lib/liveCache";
import { lastActivity } from "@/lib/threadList";
import { fetchConversationModel, fetchCoordinator, fetchMessages, fetchQuestions, fetchHome, fetchThread, keys, messagePaging } from "./queries";

/** How long the pointer rests on a row before its data is fetched. */
export const HOVER_MS = 150;
/** How many of the most recently active threads are prefetched when idle. */
export const IDLE_THREADS = 4;
/** A query prefetched this recently is not prefetched again (moving over the same rows back and forth). */
const RECENT_MS = 30_000;

const recent = new Map<string, number>();
/** Forgets what was prefetched (another user, tests). */
export const resetPrefetch = () => recent.clear();

function firstTime(key: readonly unknown[], now = Date.now()): boolean {
  const k = JSON.stringify(key);
  const at = recent.get(k);
  if (at !== undefined && now - at < RECENT_MS) return false;
  recent.set(k, now);
  return true;
}

const prefetch = (qc: QueryClient, o: FetchQueryOptions) => (firstTime(o.queryKey) ? qc.prefetchQuery(o) : Promise.resolve());

/** The newest page of a conversation's messages (what its chat shows first). */
export function prefetchMessages(qc: QueryClient, cid: string): Promise<void> {
  const queryKey = keys.messages(cid);
  if (!firstTime(queryKey)) return Promise.resolve();
  return qc.prefetchInfiniteQuery({ queryKey, queryFn: ({ pageParam }) => fetchMessages(cid, pageParam), ...messagePaging, staleTime: liveStaleTime });
}

/** What opening a thread loads: its full view (the list's row is trimmed), its lead chat's newest messages, its questions and the chat box's model. */
export async function prefetchThread(qc: QueryClient, tid: string): Promise<void> {
  await Promise.all([
    prefetch(qc, { queryKey: keys.thread(tid), queryFn: () => fetchThread(tid), staleTime: liveStaleTime }),
    prefetchMessages(qc, tid),
    prefetch(qc, { queryKey: keys.questions(tid), queryFn: () => fetchQuestions(tid), staleTime: liveStaleTime }),
    prefetch(qc, { queryKey: keys.conversationModel(tid), queryFn: () => fetchConversationModel(tid), staleTime: LIVE_MAX_MS }),
  ]);
}

/** What opening a project loads: its home, and the coordinator the message box at its bottom writes to. */
export async function prefetchProject(qc: QueryClient, pid: string): Promise<void> {
  await Promise.all([
    prefetch(qc, { queryKey: keys.home(pid), queryFn: () => fetchHome(qc, pid), staleTime: DEFAULT_STALE_MS }),
    prefetch(qc, { queryKey: keys.coordinator(pid), queryFn: () => fetchCoordinator(pid), staleTime: liveStaleTime }),
  ]);
}

/**
 * Pointer handlers (v-on) running `run` once the mouse rested on the element for HOVER_MS, or at once when a finger or
 * pen touches it (they have no hover; the click follows the pointerdown by about 100 ms).
 */
export function useHoverPrefetch(run: () => unknown) {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const pointerleave = () => clearTimeout(timer);
  const pointerenter = (e: PointerEvent) => {
    if (e.pointerType !== "mouse") return;
    pointerleave();
    timer = setTimeout(run, HOVER_MS);
  };
  const pointerdown = (e: PointerEvent) => e.pointerType !== "mouse" && run();
  if (getCurrentScope()) onScopeDispose(pointerleave);
  return { pointerenter, pointerleave, pointerdown };
}

export function usePrefetchThread(tid: () => string) {
  const qc = useQueryClient();
  return useHoverPrefetch(() => prefetchThread(qc, tid()));
}

export function usePrefetchProject(pid: () => string | null) {
  const qc = useQueryClient();
  return useHoverPrefetch(() => {
    const id = pid();
    return id && prefetchProject(qc, id);
  });
}

/** usePrefetchProject for a list of projects: one pointer at a time, so the rows share one timer. */
export function usePrefetchProjects() {
  let current = "";
  const h = usePrefetchProject(() => current || null);
  return (pid: string) => ({
    pointerenter: (e: PointerEvent) => ((current = pid), h.pointerenter(e)),
    pointerleave: h.pointerleave,
    pointerdown: (e: PointerEvent) => ((current = pid), h.pointerdown(e)),
  });
}

/** The page is shown and the user did not ask to save data. */
function mayPrefetch(): boolean {
  const connection = (navigator as Navigator & { connection?: { saveData?: boolean } }).connection;
  return document.visibilityState === "visible" && !connection?.saveData;
}

/** Runs fn when the browser is idle (a short timeout where requestIdleCallback is missing); returns the cancel. */
function whenIdle(fn: () => void): () => void {
  if (typeof requestIdleCallback === "function") {
    const handle = requestIdleCallback(fn, { timeout: 5_000 });
    return () => cancelIdleCallback(handle);
  }
  const handle = setTimeout(fn, 1_000);
  return () => clearTimeout(handle);
}

/** The k most recently active threads that are not archived. */
export function recentThreads(threads: ThreadView[], k = IDLE_THREADS): ThreadView[] {
  return threads
    .filter((t) => t.status !== "archived")
    .sort((a, b) => Date.parse(lastActivity(b)) - Date.parse(lastActivity(a)))
    .slice(0, k);
}

/** One after another, while the page may prefetch. */
async function prefetchAll(qc: QueryClient, tids: string[]): Promise<void> {
  for (const tid of tids) {
    if (!mayPrefetch()) return;
    await prefetchThread(qc, tid);
  }
}

/** When idle, prefetches what opening the most recently active threads loads (again when that set changes). */
export function useIdlePrefetch(threads: () => ThreadView[] | undefined, k = IDLE_THREADS) {
  const qc = useQueryClient();
  let cancel = () => {};
  watch(
    () => recentThreads(threads() ?? [], k).map((t) => t.id).join(","),
    (ids) => {
      cancel();
      cancel = ids ? whenIdle(() => void prefetchAll(qc, ids.split(","))) : () => {};
    },
    { immediate: true },
  );
  if (getCurrentScope()) onScopeDispose(() => cancel());
}
