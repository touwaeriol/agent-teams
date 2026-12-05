import { describe, expect, it } from "vitest";
import { SLOP_PX } from "./edgeBack";
import { PULL_ARMED, PULL_MAX, pullArmed, pullDistance, pulling } from "./pullRefresh";

describe("pull to refresh", () => {
  it("follows at half the distance past the slop, at most 110; armed from 60", () => {
    expect(pullDistance(SLOP_PX)).toBe(0);
    expect(pullDistance(SLOP_PX + 100)).toBe(50);
    expect(pullDistance(400)).toBe(110);
    expect(pullDistance(-20)).toBe(0);
    expect(pullArmed(59)).toBe(false);
    expect(pullArmed(60)).toBe(true);
    expect(pullArmed(pullDistance(SLOP_PX + PULL_ARMED * 2))).toBe(true);
    expect(pullDistance(PULL_MAX * 10)).toBe(PULL_MAX);
  });

  it("a tap that drifts down less than the slop is not a pull (#120)", () => {
    for (const dy of [-5, 0, 3, 5, 7, SLOP_PX - 1]) expect(pulling(dy, 0)).toBe(false);
    expect(pulling(SLOP_PX, 0)).toBe(true);
    expect(pulling(30, 0)).toBe(true);
    // Once pulling, moving back up keeps following the finger (down to 0) instead of letting the page scroll.
    expect(pulling(2, 5)).toBe(true);
  });
});
