// The large title of a phone page (#107 design §4 大标题收缩): it scrolls away with the content; as it passes under the
// bar the bar's small title fades in and the bar turns frosted. Pulled down at the top it grows a little.
// Driven by the scroll container's scroll events, read once per frame (no scroll-driven animations: iOS 15).
import { ref, watch, type Ref } from "vue";

/** How far the content scrolls before the small title is fully in (about the large title's height). */
export const COLLAPSE_PX = 40;
const STRETCH_PX = 60;
const STRETCH_MAX = 0.1;

export interface LargeTitleState {
  /** 0 at the top, 1 once the large title is under the bar. */
  progress: number;
  /** The large title's scale while pulled down past the top. */
  scale: number;
}

export function largeTitleAt(top: number): LargeTitleState {
  return {
    progress: Math.min(1, Math.max(0, top / COLLAPSE_PX)),
    scale: top < 0 ? 1 + (Math.min(-top, STRETCH_PX) / STRETCH_PX) * STRETCH_MAX : 1,
  };
}

/** The scroll offset of the scroll container around `anchor` ([data-page-scroller], else [data-scroller]), at most once a frame. */
export function useScrollTop(
  anchor: Ref<HTMLElement | null>,
  enabled: () => boolean,
  target?: () => HTMLElement | null | undefined,
): Ref<number> {
  const top = ref(0);
  let frame = 0;
  watch(
    [enabled, anchor, () => target?.()] as const,
    ([on, el, explicit], _prev, onCleanup) => {
      if (!on) return;
      const scroller =
        explicit ??
        el?.closest<HTMLElement>("[data-page-scroller]") ??
        el?.parentElement?.querySelector<HTMLElement>(":scope > [data-page-scroller]") ??
        el?.closest<HTMLElement>("[data-scroller]") ??
        null;
      if (!scroller) return;
      const read = () => {
        frame = 0;
        top.value = scroller.scrollTop;
      };
      const onScroll = () => (frame ||= requestAnimationFrame(read));
      scroller.addEventListener("scroll", onScroll, { passive: true });
      read();
      onCleanup(() => {
        scroller.removeEventListener("scroll", onScroll);
        cancelAnimationFrame(frame);
        frame = 0;
      });
    },
    { immediate: true, flush: "post" },
  );
  return top;
}
