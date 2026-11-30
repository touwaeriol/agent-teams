// Scroll position per inner scrolling pane (the thread list, the library…), kept in memory across
// remounts, v-show toggles and KeepAlive activations.
import { nextTick, onActivated, onBeforeUnmount, onDeactivated, watch, type Ref } from "vue";

const RESTORE_MS = 2000;
const tops = new Map<string, number>();

/** Forgets saved scroll positions (tests). */
export const resetScrollMemory = () => tops.clear();

/** Remembers `el.scrollTop` under `key()` while `active()` is true and restores it when shown or remounted. */
export function useScrollMemory(key: () => string | null, el: Ref<HTMLElement | null>, active: () => boolean = () => true): void {
  let alive = true;
  let run = 0;
  let appliedAt: number | null = null;
  let detach: (() => void) | null = null;
  const shown = () => alive && active();

  function restore() {
    const node = el.value;
    const k = key();
    if (!node || !k || !shown()) return;
    const id = ++run;
    const top = tops.get(k) ?? 0;
    const until = performance.now() + RESTORE_MS;
    const step = () => {
      if (id !== run || !shown() || el.value !== node || key() !== k) return;
      node.scrollTop = top;
      const at = node.scrollTop;
      appliedAt = at;
      if (Math.abs(at - top) < 1 || performance.now() > until) return;
      requestAnimationFrame(() => id === run && node.scrollTop === at && step());
    };
    step();
  }

  function bind(node: HTMLElement | null) {
    detach?.();
    detach = null;
    if (!node) return;
    const onScroll = () => {
      const k = key();
      if (!k || !shown()) return;
      if (appliedAt !== null && Math.abs(node.scrollTop - appliedAt) < 1) return;
      appliedAt = null;
      run++;
      tops.set(k, node.scrollTop);
    };
    node.addEventListener("scroll", onScroll, { passive: true });
    detach = () => node.removeEventListener("scroll", onScroll);
  }

  watch(el, (node) => (bind(node), restore()), { immediate: true, flush: "post" });
  watch(
    [key, active] as const,
    ([k, on], prev) => {
      if (on && (!prev || k !== prev[0] || !prev[1])) void nextTick(restore);
    },
    { flush: "post" },
  );
  onActivated(() => {
    alive = true;
    void nextTick(restore);
  });
  onDeactivated(() => {
    alive = false;
    run++;
  });
  onBeforeUnmount(() => {
    alive = false;
    run++;
    detach?.();
  });
}
