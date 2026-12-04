// Swipe actions on list rows (#107 design §4 滑动操作). iOS: a left swipe shows the trailing buttons (a right swipe the
// leading ones); past half their width the row stays open, past 60% of the row the first button fills it and a
// release runs it. Android (Material): one action on either side, past 35% (or a flick) a release runs it.
// Pure: swipe.test.ts. SwipeRow.vue drives the row with these.
import type { Platform } from "./platform";

/** Width of one iOS action button. */
export const ACTION_WIDTH = 76;
export const IOS_FULL = 0.6;
export const ANDROID_FIRE = 0.35;
/** Flick speeds (px/ms) that open the buttons (iOS) or run the action (Android). */
export const OPEN_SPEED = 0.5;
export const FIRE_SPEED = 0.8;
/** Past the end of a side without actions the row moves at this share of the finger. */
const RESIST = 0.15;

export interface SwipeSides {
  /** Buttons revealed by a right swipe (left edge). */
  leading: number;
  /** Buttons revealed by a left swipe (right edge). */
  trailing: number;
}

/** Row offset for a drag of `dx` from `base` (the open offset it started at). */
export function swipeOffset(base: number, dx: number, sides: SwipeSides): number {
  const off = base + dx;
  return (off < 0 && !sides.trailing) || (off > 0 && !sides.leading) ? off * RESIST : off;
}

export type SwipeEnd = { run: "leading" | "trailing" } | { open: number } | { close: true };

/** True while the offset would run the first action on release (the full swipe / armed state). */
export function swipeArmed(platform: Platform, off: number, width: number): boolean {
  return Math.abs(off) > width * (platform === "android" ? ANDROID_FIRE : IOS_FULL);
}

/** What a release at `off` with speed `vx` does. */
export function swipeEnd(platform: Platform, off: number, vx: number, width: number, sides: SwipeSides): SwipeEnd {
  const side = off < 0 ? "trailing" : "leading";
  const count = sides[side];
  if (!off || !count) return { close: true };
  // A flick counts only in the direction of the offset: flinging a row back to cancel never runs an action.
  const flickAt = (speed: number) => (off < 0 ? vx < -speed : vx > speed);
  if (platform === "android") return swipeArmed(platform, off, width) || flickAt(FIRE_SPEED) ? { run: side } : { close: true };
  if (swipeArmed(platform, off, width)) return { run: side };
  const open = count * ACTION_WIDTH;
  const flick = flickAt(OPEN_SPEED);
  return Math.abs(off) > open / 2 || flick ? { open: off < 0 ? -open : open } : { close: true };
}
