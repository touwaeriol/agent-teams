import { describe, expect, it } from "vitest";
import { pullArmed, pullDistance } from "./pullRefresh";
import { swipeArmed, swipeEnd, swipeOffset } from "./swipe";

const both = { leading: 1, trailing: 2 };

describe("swipe", () => {
  it("follows the finger, resists towards a side without actions", () => {
    expect(swipeOffset(0, -100, both)).toBe(-100);
    expect(swipeOffset(-152, 40, both)).toBe(-112);
    expect(swipeOffset(0, 100, { leading: 0, trailing: 2 })).toBe(15);
  });
  it("iOS: past half the buttons stays open, a full swipe runs the first action, else it closes", () => {
    expect(swipeEnd("ios", -90, 0, 390, both)).toEqual({ open: -152 });
    expect(swipeEnd("ios", -60, 0, 390, both)).toEqual({ close: true });
    expect(swipeEnd("ios", -60, -0.7, 390, both)).toEqual({ open: -152 });
    expect(swipeEnd("ios", -250, 0, 390, both)).toEqual({ run: "trailing" });
    expect(swipeEnd("ios", 50, 0, 390, both)).toEqual({ open: 76 });
    expect(swipeEnd("ios", 40, 0, 390, { leading: 0, trailing: 2 })).toEqual({ close: true });
    expect(swipeArmed("ios", -235, 390)).toBe(true);
  });
  it("Android: past 35% or a flick runs the action, either side", () => {
    expect(swipeEnd("android", -140, 0, 390, both)).toEqual({ run: "trailing" });
    expect(swipeEnd("android", 60, 1, 390, both)).toEqual({ run: "leading" });
    expect(swipeEnd("android", -100, 0, 390, both)).toEqual({ close: true });
  });
});

describe("pull to refresh", () => {
  it("follows at half the distance, at most 110; armed from 60", () => {
    expect(pullDistance(100)).toBe(50);
    expect(pullDistance(400)).toBe(110);
    expect(pullDistance(-20)).toBe(0);
    expect(pullArmed(59)).toBe(false);
    expect(pullArmed(60)).toBe(true);
  });
});
