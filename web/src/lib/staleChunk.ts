// A page left open across a deploy still points at the old lazy chunks, which the new build no longer has
// (the server answers index.html for them): the dynamic import fails and the navigation silently stops.
// The fix is a full page load of the target, which fetches the new build. Once per target, so a chunk that
// is really broken does not reload forever.

/** The messages browsers (Chrome, Firefox, Safari) and Vite's preloader use for a lazy chunk that failed to load. */
const CHUNK_ERROR = /Failed to fetch dynamically imported module|error loading dynamically imported module|Importing a module script failed|Unable to preload CSS/i;

export const isChunkLoadError = (e: unknown): boolean => e instanceof Error && CHUNK_ERROR.test(e.message);

export interface ReloadMark {
  path: string;
  at: number;
}

/** Whether to reload for `path` now: not when the last reload went to the same path less than `windowMs` ago. */
export const shouldReload = (last: ReloadMark | null, path: string, now: number, windowMs = 10_000): boolean =>
  !last || last.path !== path || now - last.at > windowMs;

const KEY = "at:chunk-reload";

function lastMark(): ReloadMark | null {
  try {
    return JSON.parse(sessionStorage.getItem(KEY) ?? "null") as ReloadMark | null;
  } catch {
    return null;
  }
}

/** Load `path` as a new page when shouldReload allows it; returns whether it did. */
export function reloadTo(path: string): boolean {
  const now = Date.now();
  if (!shouldReload(lastMark(), path, now)) return false;
  sessionStorage.setItem(KEY, JSON.stringify({ path, at: now } satisfies ReloadMark));
  window.location.assign(path);
  return true;
}
