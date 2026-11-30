// Whether an element of a chat shows on screen: the chat's 待处理 button only flashes a card that
// is already there instead of scrolling to it.
import { onScopeDispose, ref, toValue, watch, type MaybeRefOrGetter } from "vue";

/** How much of it must show to count as on screen (px). */
const SHOWN = 24;

/** The nearest ancestor that scrolls, the window's box without one. */
function viewport(el: HTMLElement): { top: number; bottom: number } {
  for (let p = el.parentElement; p; p = p.parentElement) {
    const y = getComputedStyle(p).overflowY;
    if ((y === "auto" || y === "scroll") && p.scrollHeight > p.clientHeight) return p.getBoundingClientRect();
  }
  return { top: 0, bottom: window.innerHeight };
}

/** The element with this id shows at least SHOWN px inside its scrolling box (a missing one is in older pages: not). */
export function isOnScreen(id: string | undefined): boolean {
  const el = id ? document.getElementById(id) : null;
  if (!el) return false;
  const box = viewport(el);
  const r = el.getBoundingClientRect();
  return r.bottom >= box.top + SHOWN && r.top <= box.bottom - SHOWN;
}

/** isOnScreen(id), kept fresh as anything scrolls, the window resizes or the id changes. */
export function useOnScreen(id: MaybeRefOrGetter<string | undefined>) {
  const shown = ref(false);
  let frame = 0;
  const update = () => {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(() => (shown.value = isOnScreen(toValue(id))));
  };
  watch(() => toValue(id), update, { immediate: true, flush: "post" });
  document.addEventListener("scroll", update, { capture: true, passive: true });
  window.addEventListener("resize", update, { passive: true });
  onScopeDispose(() => {
    cancelAnimationFrame(frame);
    document.removeEventListener("scroll", update, { capture: true });
    window.removeEventListener("resize", update);
  });
  return shown;
}
