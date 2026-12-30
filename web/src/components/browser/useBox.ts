import { onBeforeUnmount, ref, watch, type Ref } from "vue";

/** The live content size of an element (0 until it is measured). */
export function useBox(el: Ref<HTMLElement | null>): Ref<{ w: number; h: number }> {
  const box = ref({ w: 0, h: 0 });
  if (typeof ResizeObserver === "undefined") return box;
  const ro = new ResizeObserver(([e]) => e && (box.value = { w: e.contentRect.width, h: e.contentRect.height }));
  watch(
    el,
    (now, before) => {
      if (before) ro.unobserve(before);
      if (now) ro.observe(now);
    },
    { immediate: true },
  );
  onBeforeUnmount(() => ro.disconnect());
  return box;
}
