// Touch feedback at the moments the design names (轻 / 中 / 选择 / 成功 / 警告). Only the mobile app
// has it (Capacitor Haptics through mobile/host.js); elsewhere this does nothing.
import { nativeHost, type HapticKind } from "./host";

export type { HapticKind };

export function haptic(kind: HapticKind, win: Window = window): void {
  nativeHost(win)?.haptic?.(kind);
}
