// The open / close plumbing every modal layer of ours shares (BottomSheet, ActionSheet): stays mounted
// until its leave transition ends, stacks above Element's layers, isolates the page behind it, joins the
// overlay stack (Esc, Android back), keeps Tab inside the panel and gives focus back on close.
import { inFreeLayer, isolate, isTopOverlay, pushOverlay, trapTab } from "@/lib/overlay";
import { useZIndex } from "element-plus";
import { nextTick, onBeforeUnmount, ref, watch, type Ref } from "vue";

/** Element's pickers and menus, teleported to <body>, hidden with display: none when closed. */
const POPPERS = ".el-select__popper, .el-picker__popper, .el-dropdown__popper, .el-cascader__dropdown, .el-autocomplete__popper, .el-color-picker__panel";
const openPopper = (): boolean => [...document.querySelectorAll<HTMLElement>(POPPERS)].some((el) => el.style.display !== "none" && el.getAttribute("aria-hidden") !== "true");

/** Longer than any leave animation of ours (280 ms). */
const LEAVE_MAX_MS = 600;

export function useModalLayer(open: Ref<boolean>, opts: { onOpen?: (layer: HTMLElement) => void; onRelease?: () => void; onLeft?: () => void } = {}) {
  const { nextZIndex } = useZIndex();
  const mounted = ref(false);
  const zIndex = ref(0);
  const layer = ref<HTMLElement | null>(null);
  const panel = ref<HTMLElement | null>(null);
  const close = () => (open.value = false);

  let undo: Array<() => void> = [];
  let leaveTimer: ReturnType<typeof setTimeout> | undefined;
  let restoreFocus: HTMLElement | null = null;
  function onKey(e: KeyboardEvent) {
    if (!isTopOverlay(close) || inFreeLayer(e.target)) return;
    if (e.key === "Escape") {
      // A select / date picker / menu opened from the panel closes first (Element handles its own Esc).
      if (openPopper()) return;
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
        // The leave transition unmounts the layer; if it never runs or never ends (closed before the
        // panel rendered, an animation that fires no animationend) the timer does, so no empty layer stays.
        leaveTimer = setTimeout(onLeft, panel.value ? LEAVE_MAX_MS : 0);
        restoreFocus?.focus?.({ preventScroll: true });
        restoreFocus = null;
        return;
      }
      clearTimeout(leaveTimer);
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
  onBeforeUnmount(() => {
    clearTimeout(leaveTimer);
    release();
  });

  /** Call from the panel's after-leave: unmounts the layer (once). */
  function onLeft() {
    clearTimeout(leaveTimer);
    if (!mounted.value || open.value) return;
    mounted.value = false;
    opts.onLeft?.();
  }
  return { mounted, zIndex, layer, panel, close, onLeft };
}
