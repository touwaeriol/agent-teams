import { describe, expect, it } from "vitest";
import { actionWidth, openWidth, swipeArmed, swipeCanStart, swipeEnd, swipeOffset } from "./swipe";

const both = { leading: 1, trailing: 2 };
const leftOnly4 = { leading: 0, trailing: 4 };

describe("swipe", () => {
  it("ignores touches starting inside the 20px left-edge back zone", () => {
    expect(swipeCanStart(0)).toBe(false);
    expect(swipeCanStart(20)).toBe(false);
    expect(swipeCanStart(21)).toBe(true);
    expect(swipeCanStart(30, 12)).toBe(false);
    expect(swipeCanStart(33, 12)).toBe(true);
  });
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
  it("4-action rows use compact button width and keep open state below full-swipe threshold", () => {
    expect(actionWidth(3)).toBe(76);
    expect(actionWidth(4)).toBe(56);
    expect(openWidth(4)).toBe(224);
    expect(swipeEnd("ios", -120, 0, 366, leftOnly4)).toEqual({ open: -224 });
    expect(swipeArmed("ios", -224, 366, true, 4)).toBe(false);
    expect(swipeArmed("ios", -235, 366, true, 4)).toBe(true);
    expect(swipeEnd("ios", -235, 0, 366, leftOnly4)).toEqual({ run: "trailing" });
  });
  it("non-full-swipe rows never arm or auto-run on iOS or Android, settling open instead", () => {
    expect(swipeArmed("ios", -350, 390, false, 4)).toBe(false);
    expect(swipeArmed("android", -350, 390, false, 4)).toBe(false);
    expect(swipeEnd("ios", -350, -1.5, 390, leftOnly4, false)).toEqual({ open: -224 });
    expect(swipeEnd("android", -350, -1.5, 390, leftOnly4, false)).toEqual({ open: -224 });
    expect(swipeEnd("ios", -40, 0, 390, leftOnly4, false)).toEqual({ close: true });
  });
  it("Android: past 35% or a flick runs the action, either side", () => {
    expect(swipeEnd("android", -140, 0, 390, both)).toEqual({ run: "trailing" });
    expect(swipeEnd("android", 60, 1, 390, both)).toEqual({ run: "leading" });
    expect(swipeEnd("android", -100, 0, 390, both)).toEqual({ close: true });
    // Flung back the other way to cancel: never runs the action.
    expect(swipeEnd("android", -40, 1.2, 390, both)).toEqual({ close: true });
    expect(swipeEnd("android", 40, -1.2, 390, both)).toEqual({ close: true });
    expect(swipeEnd("android", -40, -1.2, 390, both)).toEqual({ run: "trailing" });
  });
});
