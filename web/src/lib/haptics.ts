// Touch feedback at the moments the design names (#107 §4: 轻 / 中 / 选择 / 成功 / 警告). The mobile app plays it
// natively (Capacitor Haptics through mobile/host.js); Android's browser gets a short vibration (navigator.vibrate);
// iOS Safari and the desktop have no such thing, so nothing happens there.
import { nativeHost, type HapticKind } from "./host";

export type { HapticKind };

/** Vibration patterns (ms) for the Android browser, as in the design's prototype. */
export const VIBRATION: Record<HapticKind, number | number[]> = {
  light: 8,
  selection: 5,
  medium: 14,
  heavy: 22,
  success: [8, 40, 8],
  warning: [12, 50, 12],
  error: [12, 50, 12, 50, 12],
};

export function haptic(kind: HapticKind, win: Window = window): void {
  const host = nativeHost(win);
  if (host) return void host.haptic?.(kind);
  if (win.document?.documentElement.dataset.platform !== "android") return;
  try {
    win.navigator?.vibrate?.(VIBRATION[kind]);
  } catch {
    /* blocked (no user gesture yet, or a frame without permission) */
  }
}

/** One tick per selection control changed (design: 分段控件 / 开关 / 单选 → 选择): checkboxes and radios (also Element's
 * checkbox, radio and segmented control) on change, Element's switch on click (it toggles without a change event).
 * Returns the cleanup. */
export function installSelectionHaptics(win: Window = window): () => void {
  const tick = () => haptic("selection", win);
  const onChange = (e: Event) => (e.target as Element | null)?.matches?.("input[type=checkbox], input[type=radio]") && tick();
  const onClick = (e: Event) => (e.target as Element | null)?.closest?.(".el-switch:not(.is-disabled)") && tick();
  win.document.addEventListener("change", onChange, true);
  win.document.addEventListener("click", onClick, true);
  return () => {
    win.document.removeEventListener("change", onChange, true);
    win.document.removeEventListener("click", onClick, true);
  };
}
