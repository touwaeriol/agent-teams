// "返回" buttons: back to wherever the user came from in this app (the thread they had open, the library…),
// or, on a page opened directly (a shared link, a new tab), up to a fixed parent page.
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { useRouter, type RouteLocationRaw, type Router } from "vue-router";

/** The entry before this one is a page of this app: vue-router records its path as history.state.back. */
export const cameFromApp = (state: unknown): boolean => typeof (state as { back?: unknown } | null)?.back === "string";

/**
 * Back one entry when the user came from a page of this app (restoring its URL: open thread, tab, panel), else to
 * `fallback`, replacing this entry: as if the page had been opened from its parent, so browser back afterwards does not
 * bounce here again.
 */
export function goBack(router: Pick<Router, "back" | "replace" | "options">, fallback: RouteLocationRaw): void {
  if (cameFromApp(router.options.history.state)) router.back();
  else void router.replace(fallback);
}

/** A plain left click (not opening a new tab or window), which the back link handles itself. */
const plainClick = (e: MouseEvent) => !e.defaultPrevented && e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey;

/** For a back link: its href is the fallback (so middle click / new window opens the parent page); a click goes back. */
export function useBack(fallback: MaybeRefOrGetter<RouteLocationRaw>) {
  const router = useRouter();
  const href = computed(() => router.resolve(toValue(fallback)).href);
  function onClick(e: MouseEvent) {
    if (!plainClick(e)) return;
    e.preventDefault();
    goBack(router, toValue(fallback));
  }
  return { href, onClick };
}
