// Pull to refresh (#107 design §4 下拉刷新): a pull starts once the finger has moved down the touch slop (a tap that
// drifts a few px stays a tap: iOS sends every touchmove, #120); the indicator then follows at half the distance past
// the slop (at most 110 px); from 60 px a release refreshes. Pure: pullRefresh.test.ts; PullToRefresh.vue draws it.
import { SLOP_PX } from "./edgeBack";

export const PULL_MAX = 110;
export const PULL_ARMED = 60;
/** Height the iOS spinner keeps while refreshing. */
export const PULL_HOLD = 50;

/** Whether a touchmove `dy` px below the start is (still) a pull, given the current pull distance. */
export const pulling = (dy: number, pull: number): boolean => pull > 0 || dy >= SLOP_PX;
export const pullDistance = (dy: number): number => Math.max(0, Math.min(PULL_MAX, (dy - SLOP_PX) * 0.5));
export const pullArmed = (pull: number): boolean => pull >= PULL_ARMED;
