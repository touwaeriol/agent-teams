// Where an element of a chat sits against what is on screen: above (or not loaded yet), here, or
// below. The locate arrow above the message box points its way and says 在屏幕上 when it is here.
import { onScopeDispose, ref, toValue, watch, type MaybeRefOrGetter } from "vue";

export type Place = "above" | "here" | "below";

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

/** Where the element with this id is; a missing one is in older pages, so above. */
export function placeOf(id: string | undefined): Place {
  const el = id ? document.getElementById(id) : null;
  if (!el) return "above";
  const box = viewport(el);
  const r = el.getBoundingClientRect();
  if (r.bottom < box.top + SHOWN) return "above";
  if (r.top > box.bottom - SHOWN) return "below";
  return "here";
}

/** placeOf(id), kept fresh as anything scrolls, the window resizes or the id changes. */
export function usePlace(id: MaybeRefOrGetter<string | undefined>) {
  const place = ref<Place>("above");
  let frame = 0;
  const update = () => {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(() => (place.value = placeOf(toValue(id))));
  };
  watch(() => toValue(id), update, { immediate: true, flush: "post" });
  document.addEventListener("scroll", update, { capture: true, passive: true });
  window.addEventListener("resize", update, { passive: true });
  onScopeDispose(() => {
    cancelAnimationFrame(frame);
    document.removeEventListener("scroll", update, { capture: true });
    window.removeEventListener("resize", update);
  });
  return place;
}
