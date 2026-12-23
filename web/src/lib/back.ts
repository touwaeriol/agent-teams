// "返回" buttons: back to wherever the user came from in this app (the thread they had open, the library…),
// or, on a page opened directly (a shared link, a new tab), up to a fixed parent page.
import { computed, toValue, type MaybeRefOrGetter } from "vue";
import { useRouter, type RouteLocationRaw, type Router } from "vue-router";

/** The entry before this one is a page of this app: vue-router records its path as history.state.back. */
export const cameFromApp = (state: unknown): state is { back: string } => typeof (state as { back?: unknown } | null)?.back === "string";

type AppRouter = Pick<Router, "back" | "replace" | "resolve" | "options">;
/** The part of the Navigation API used here (not in TypeScript's DOM types yet). */
type NavigationApi = { canGoBack: boolean; back: () => { committed: Promise<unknown>; finished: Promise<unknown> } };

/**
 * Back to `from`, the page of this app before this one. An embedded prototype's own navigations sit in the window's
 * history too, so history.back() would only step inside its iframe; the Navigation API walks this page's entries alone.
 * Without it (older Safari and WKWebView) and with such an iframe on screen, this entry is replaced by `from` instead,
 * with no `back`: vue-router would keep this entry's, `from` itself, and the next back would end up on the same page.
 */
function leave(router: AppRouter, from: string): void {
  const navigation = (window as { navigation?: NavigationApi }).navigation;
  if (navigation?.canGoBack) {
    const { committed, finished } = navigation.back();
    // Both reject when another navigation overtakes this one.
    void Promise.allSettled([committed, finished]);
  } else if (document.querySelector("iframe:not([aria-hidden])")) {
    const { path, query, hash } = router.resolve(from);
    void router.replace({ path, query, hash, state: { back: null } });
  } else router.back();
}

/**
 * Back one entry when the user came from a page of this app (restoring its URL: open thread, tab, panel), else to
 * `fallback`, replacing this entry: as if the page had been opened from its parent, so browser back afterwards does not
 * bounce here again.
 */
export function goBack(router: AppRouter, fallback: RouteLocationRaw): void {
  const { state } = router.options.history;
  if (cameFromApp(state)) leave(router, state.back);
  else void router.replace(fallback);
}

/**
 * Back one entry only when the previous app entry resolved by `router` satisfies `accept` (e.g. belongs to the expected
 * parent board rather than another project before a lastBoard restore or a sibling thread); else replaces with `fallback`.
 */
export function goBackIf(
  router: AppRouter,
  fallback: RouteLocationRaw,
  accept: (back: ReturnType<Router["resolve"]>) => boolean,
): void {
  const { state } = router.options.history;
  if (cameFromApp(state) && accept(router.resolve(state.back))) leave(router, state.back);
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
