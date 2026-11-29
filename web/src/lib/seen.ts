import { onScopeDispose, ref, watch, type Ref } from "vue";

/**
 * True once `el` has been on screen, and from then on: what an element shows (a preview's signed URL) is fetched only
 * when it is seen, not for every card of a strip scrolled out of view. True at once without IntersectionObserver.
 */
export function useSeenOnce(el: Ref<Element | null>): Ref<boolean> {
  const seen = ref(typeof IntersectionObserver === "undefined");
  let io: IntersectionObserver | undefined;
  const stop = () => {
    io?.disconnect();
    io = undefined;
  };
  watch(
    el,
    (node) => {
      stop();
      if (!node || seen.value) return;
      io = new IntersectionObserver((entries) => {
        if (!entries.some((e) => e.isIntersecting)) return;
        seen.value = true;
        stop();
      });
      io.observe(node);
    },
    { immediate: true, flush: "post" },
  );
  onScopeDispose(stop);
  return seen;
}
