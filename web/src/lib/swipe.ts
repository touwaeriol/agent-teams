// Swipe actions on list rows (#107 design §4 滑动操作). iOS: a left swipe shows the trailing buttons (a right swipe the
// leading ones); past half their width the row stays open, past 60% of the row the first button fills it and a
// release runs it. Android (Material): one action on either side, past 35% (or a flick) a release runs it.
// Pure: swipe.test.ts. SwipeRow.vue drives the row with these.
import { EDGE_PX } from "./edgeBack";
import type { Platform } from "./platform";

/** Width of one iOS action button (compact when 4+ actions sit on one row). */
export const ACTION_WIDTH = 76;
export const COMPACT_ACTION_WIDTH = 56;
export const IOS_FULL = 0.6;
export const ANDROID_FIRE = 0.35;
/** Minimum extra drag past the open buttons before iOS full-swipe arms. */
const FULL_CLEARANCE = 8;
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

/** Width of one button when `count` buttons sit on that side. */
export const actionWidth = (count: number): number => (count >= 4 ? COMPACT_ACTION_WIDTH : ACTION_WIDTH);

/** Total open width for `count` buttons on a side. */
export const openWidth = (count: number): number => count * actionWidth(count);

/** Avoids the left-edge back gesture zone (edgeBack EDGE_PX = 20). */
export const swipeCanStart = (clientX: number, inset = 0): boolean => clientX > inset + EDGE_PX;

/** Row offset for a drag of `dx` from `base` (the open offset it started at). */
export function swipeOffset(base: number, dx: number, sides: SwipeSides): number {
  const off = base + dx;
  return (off < 0 && !sides.trailing) || (off > 0 && !sides.leading) ? off * RESIST : off;
}

export type SwipeEnd = { run: "leading" | "trailing" } | { open: number } | { close: true };

/** True while the offset would run the first action on release (the full swipe / armed state). */
export function swipeArmed(platform: Platform, off: number, width: number, fullSwipe = true, count = 0): boolean {
  if (!fullSwipe || width <= 0) return false;
  if (platform === "android") return Math.abs(off) > width * ANDROID_FIRE;
  const threshold = Math.max(width * IOS_FULL, count > 0 ? openWidth(count) + FULL_CLEARANCE : 0);
  return Math.abs(off) > threshold;
}

/** What a release at `off` with speed `vx` does. */
export function swipeEnd(platform: Platform, off: number, vx: number, width: number, sides: SwipeSides, fullSwipe = true): SwipeEnd {
  const side = off < 0 ? "trailing" : "leading";
  const count = sides[side];
  if (!off || !count) return { close: true };
  // A flick counts only in the direction of the offset: flinging a row back to cancel never runs an action.
  const flickAt = (speed: number) => (off < 0 ? vx < -speed : vx > speed);
  if (platform === "android" && fullSwipe) {
    return swipeArmed(platform, off, width, true, count) || flickAt(FIRE_SPEED) ? { run: side } : { close: true };
  }
  if (swipeArmed(platform, off, width, fullSwipe, count)) return { run: side };
  const open = openWidth(count);
  const flick = flickAt(OPEN_SPEED);
  return Math.abs(off) > open / 2 || flick ? { open: off < 0 ? -open : open } : { close: true };
}
