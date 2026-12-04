// Pull to refresh (#107 design §4 下拉刷新): the indicator follows the finger at half its distance (at most 110 px);
// from 60 px a release refreshes. Pure: pullRefresh.test.ts; PullToRefresh.vue draws it.
export const PULL_MAX = 110;
export const PULL_ARMED = 60;
/** Height the iOS spinner keeps while refreshing. */
export const PULL_HOLD = 50;

export const pullDistance = (dy: number): number => Math.max(0, Math.min(PULL_MAX, dy * 0.5));
export const pullArmed = (pull: number): boolean => pull >= PULL_ARMED;
