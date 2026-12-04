// Sheets (design #107 §3–5): how a modal panel is drawn for the window it gets, its detents and
// what a drag does. Pure functions, so components/common/BottomSheet.vue stays a thin shell over them.
//   dialog  the desktop's centred el-dialog (expanded windows, and desktop browsers wider than a phone)
//   card    iPad (iOS, two columns): a centred 540 × 620 form card
//   wide    Android tablets (two columns, or the 600–699 rail): a bottom sheet at most 640 wide
//   bottom  phones (also in landscape: short windows), a split window narrower than that, and both hinge layouts (in one segment)
import { computed, type ComputedRef } from "vue";
import type { PaneInfo, Segment } from "./layout";
import { usePane } from "./layout";
import type { Platform } from "./platform";
import { usePlatform } from "./platform";

/** The desktop dialog's default classes (the shape FormDialog, InfoDialog and ConfirmAction always had). */
export const DIALOG_CLASS = "at-dialog w-[calc(100%-2rem)] max-w-lg";

export type SheetForm = "dialog" | "card" | "wide" | "bottom";
export type Detent = "medium" | "large";
export type Detents = Record<Detent, number>;

/** Width from which Android draws the rail and a centred sheet instead of the phone's full width one. */
export const RAIL_WIDTH = 600;

export function sheetForm(platform: Platform, pane: Pick<PaneInfo, "pane" | "fold" | "short">, width: number): SheetForm {
  // A short phone window (landscape) gets the bottom sheet, at the large detent (detentHeights); desktop windows keep the width rules.
  if (pane.fold !== "none" || (pane.short && platform !== "desktop")) return "bottom";
  if (pane.pane === "expanded") return "dialog";
  if (platform === "desktop") return pane.pane === "compact" ? "bottom" : "dialog";
  if (pane.pane === "medium") return platform === "ios" ? "card" : "wide";
  return platform === "android" && width >= RAIL_WIDTH ? "wide" : "bottom";
}

/** Live form for the current platform and window. */
export function useSheetForm(): ComputedRef<SheetForm> {
  const pane = usePane();
  const { platform } = usePlatform();
  // pane.value is replaced on every resize, so reading it here also follows the width.
  return computed(() => sheetForm(platform, pane.value, typeof window === "undefined" ? 1024 : window.innerWidth));
}

/** The box the sheet lives in: across a hinge only the second segment (right of a vertical hinge, below a fold). */
export function sheetBox(pane: Pick<PaneInfo, "fold" | "segments">): Partial<Record<"left" | "right" | "width" | "top" | "height", string>> {
  const seg: Segment | undefined = pane.segments[1];
  if (!seg || pane.fold === "none") return {};
  return pane.fold === "side-by-side" ? { left: `${seg.x}px`, right: "auto", width: `${seg.width}px` } : { top: `${seg.y}px`, height: `${seg.height}px` };
}

export interface DetentInput {
  /** Height of the sheet's box (the visible viewport or the segment). */
  height: number;
  /** Top safe area in px (status bar, Dynamic Island). */
  safeTop: number;
  platform: Platform;
  pane: Pick<PaneInfo, "fold" | "short">;
  /** The on-screen keyboard is up (html[data-keyboard]): the fields get all the room, as in iOS sheets. */
  keyboard?: boolean;
}

/** Medium is just over half the box (more across a hinge); large stops under the status bar (iOS leaves 10 to show the page behind). With the keyboard up both are large. */
export function detentHeights({ height, safeTop, platform, pane, keyboard }: DetentInput): Detents {
  if (pane.fold === "stacked") return { medium: height, large: height };
  // Landscape: one detent, 10 below the top, never into a kept status bar.
  if (pane.short) {
    const large = height - Math.max(10, safeTop);
    return { medium: large, large };
  }
  const large = height - safeTop - (platform === "ios" ? 10 : 0);
  if (keyboard) return { medium: large, large };
  return { medium: Math.min(large, Math.round(height * (pane.fold === "side-by-side" ? 0.62 : 0.55))), large };
}

/** Height while dragging: follows the finger, past the large detent at a fifth of the distance. */
export function dragHeight(startHeight: number, dy: number, d: Detents): number {
  const h = startHeight - dy;
  return Math.max(0, h > d.large ? d.large + (h - d.large) * 0.2 : h);
}

export const scrimOpacity = (h: number, d: Detents): number => Math.min(1, Math.max(0, h / d.medium));

/** Flick speed (px/ms, positive = down) that closes; up / down speeds that pick a detent. */
export const CLOSE_SPEED = 0.9;
export const DETENT_SPEED = 0.5;
/** Below this share of the box a release closes (a fit sheet: below this share of its own height). */
export const CLOSE_SHARE = 0.3;
export const FIT_CLOSE_SHARE = 0.6;

/** Where a release lands: a flick down or below `closeBelow` px closes, a flick picks a detent, else the nearest one. */
export function releaseTarget(h: number, velocity: number, d: Detents, closeBelow: number): Detent | "close" {
  if (h < closeBelow || velocity > CLOSE_SPEED) return "close";
  if (velocity < -DETENT_SPEED) return "large";
  if (velocity > DETENT_SPEED) return "medium";
  return Math.abs(h - d.large) < Math.abs(h - d.medium) ? "large" : "medium";
}

/** Release speed from the last samples of a drag (px/ms), looking back at most `windowMs`. */
export function velocityOf(samples: readonly { t: number; y: number }[], windowMs = 100): number {
  const last = samples.at(-1);
  if (!last) return 0;
  const first = samples.find((s) => last.t - s.t <= windowMs) ?? last;
  const dt = last.t - first.t;
  return dt > 0 ? (last.y - first.y) / dt : 0;
}
