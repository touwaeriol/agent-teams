// Scroll position of the shell's main content area across navigations: browser back/forward returns to where the user
// was, a new page starts at the top, a same-page change (query: panel, tab, sheet) leaves it alone. The window does not
// scroll in this app (html/body are 100% high), the shell's content column does, so vue-router's scrollBehavior alone
// does nothing; this keeps that column's offsets per history entry (vue-router's history.state.position).
import { onBeforeUnmount, onMounted, type Ref } from "vue";
import { START_LOCATION, type RouteLocationNormalized, type RouterScrollBehavior } from "vue-router";

/** How long a restore keeps trying while the page's data loads and the content grows tall enough. */
const RESTORE_MS = 2000;

export function createMainScroll(state: () => unknown = () => window.history.state) {
  const tops = new Map<number, number>();
  let main: HTMLElement | null = null;
  let shown = 0;
  let restoring = 0;
  const position = () => Number((state() as { position?: unknown } | null)?.position) || 0;
  const targetOf = (el: HTMLElement) => el.querySelector<HTMLElement>("[data-page-scroller]") ?? el;

  /** Sets the offset and, while the content is too short to reach it, retries each frame until the user scrolls. */
  function scrollTo(el: HTMLElement, top: number) {
    const run = ++restoring;
    const until = performance.now() + RESTORE_MS;
    const step = () => {
      const target = targetOf(el);
      if (target !== el && el.scrollTop !== 0) el.scrollTop = 0;
      target.scrollTop = top;
      const at = target.scrollTop;
      if (Math.abs(at - top) < 1 || performance.now() > until) return;
      requestAnimationFrame(() => {
        const next = targetOf(el);
        if (run === restoring && (next !== target || next.scrollTop === at)) step();
      });
    };
    step();
  }

  /** router.beforeEach: the old page is still on screen (also on popstate), so its offset is still readable. */
  const remember = () => {
    if (main) tops.set(shown, targetOf(main).scrollTop);
  };

  const behavior: RouterScrollBehavior = (to: RouteLocationNormalized, from: RouteLocationNormalized, saved) => {
    shown = position();
    if (from !== START_LOCATION && to.path === from.path) return false;
    if (main) scrollTo(main, saved ? (tops.get(shown) ?? 0) : 0);
    return saved ?? (to.hash ? { el: to.hash } : { top: 0 });
  };

  /** For the scrolling element of a shell: tracked while mounted. */
  function useMainScroller(el: Ref<HTMLElement | null>) {
    onMounted(() => (main = el.value));
    onBeforeUnmount(() => {
      if (main === el.value) main = null;
    });
  }

  return { remember, behavior, useMainScroller };
}

export const mainScroll = createMainScroll();
export const useMainScroller = mainScroll.useMainScroller;
