// The open / close plumbing every modal layer of ours shares (BottomSheet, ActionSheet): stays mounted
// until its leave transition ends, stacks above Element's layers, isolates the page behind it, joins the
// overlay stack (Esc, Android back), keeps Tab inside the panel and gives focus back on close.
import { isolate, isTopOverlay, pushOverlay, trapTab } from "@/lib/overlay";
import { useZIndex } from "element-plus";
import { nextTick, onBeforeUnmount, ref, watch, type Ref } from "vue";

export function useModalLayer(open: Ref<boolean>, opts: { onOpen?: (layer: HTMLElement) => void; onRelease?: () => void } = {}) {
  const { nextZIndex } = useZIndex();
  const mounted = ref(false);
  const zIndex = ref(0);
  const layer = ref<HTMLElement | null>(null);
  const panel = ref<HTMLElement | null>(null);
  const close = () => (open.value = false);

  let undo: Array<() => void> = [];
  let restoreFocus: HTMLElement | null = null;
  function onKey(e: KeyboardEvent) {
    if (!isTopOverlay(close)) return;
    if (e.key === "Escape") {
      e.stopPropagation();
      close();
    } else if (panel.value) trapTab(e, panel.value);
  }
  function release() {
    undo.forEach((fn) => fn());
    undo = [];
    opts.onRelease?.();
  }

  watch(
    open,
    async (v) => {
      if (!v) {
        release();
        restoreFocus?.focus?.({ preventScroll: true });
        restoreFocus = null;
        return;
      }
      restoreFocus = document.activeElement as HTMLElement | null;
      zIndex.value = nextZIndex();
      mounted.value = true;
      await nextTick();
      if (!layer.value || !open.value) return;
      document.addEventListener("keydown", onKey, true);
      undo = [isolate(layer.value), pushOverlay(close), () => document.removeEventListener("keydown", onKey, true)];
      opts.onOpen?.(layer.value);
      panel.value?.focus({ preventScroll: true });
    },
    { immediate: true },
  );
  onBeforeUnmount(release);

  /** Call from the panel's after-leave: unmounts the layer. */
  const onLeft = () => (mounted.value = false);
  return { mounted, zIndex, layer, panel, close, onLeft };
}
