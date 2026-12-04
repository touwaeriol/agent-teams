import { computed, onBeforeUnmount, ref, type ComputedRef, type Ref } from "vue";
import { PANE_EXPANDED, PANE_MEDIUM, usePane } from "./layout";

export function matches(query: string): boolean {
  return typeof window !== "undefined" && typeof window.matchMedia === "function" && window.matchMedia(query).matches;
}

/** Live media query. */
export function useMedia(query: string): Ref<boolean> {
  const on = ref(matches(query));
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") return on;
  const mq = window.matchMedia(query);
  const update = () => (on.value = mq.matches);
  mq.addEventListener("change", update);
  onBeforeUnmount(() => mq.removeEventListener("change", update));
  return on;
}

/** Phone layout: the compact pane (lib/layout.ts), below Tailwind's md (700px, tailwind.config.ts). */
export const PHONE = `(max-width: ${PANE_MEDIUM - 1}px)`;
export const useIsMobile = () => useMedia(PHONE);

/** The desktop layout: from 1024 wide, unless the window spans a hinge (then each segment is a phone-sized column). */
export function useIsWide(): ComputedRef<boolean> {
  const wide = useMedia(`(min-width: ${PANE_EXPANDED}px)`);
  const pane = usePane();
  return computed(() => wide.value && pane.value.fold === "none");
}
