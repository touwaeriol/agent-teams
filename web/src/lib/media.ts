import { onBeforeUnmount, ref, type Ref } from "vue";
import { PANE_MEDIUM } from "./layout";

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
