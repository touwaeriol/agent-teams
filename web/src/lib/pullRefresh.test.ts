import { describe, expect, it } from "vitest";
import { PULL_ARMED, PULL_MAX, pullArmed, pullDistance } from "./pullRefresh";

describe("pull to refresh", () => {
  it("follows at half the distance, at most 110; armed from 60", () => {
    expect(pullDistance(100)).toBe(50);
    expect(pullDistance(400)).toBe(110);
    expect(pullDistance(-20)).toBe(0);
    expect(pullArmed(59)).toBe(false);
    expect(pullArmed(60)).toBe(true);
    expect(pullArmed(pullDistance(PULL_ARMED * 2))).toBe(true);
    expect(pullDistance(PULL_MAX * 10)).toBe(PULL_MAX);
  });
});
