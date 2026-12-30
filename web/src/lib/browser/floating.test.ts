import { describe, expect, it } from "vitest";
import { avoid, clampIcon, clampRect, heightOf, homeRect, resized } from "./floating";

const room = { width: 1440, height: 900 };
const composer = { left: 280, right: 972, top: 766, bottom: 880 };
const bottom = (r: { y: number; w: number }) => r.y + heightOf(r.w);

describe("where the window may be", () => {
  it("stays inside the app and between its least and largest size", () => {
    expect(clampRect({ x: -50, y: 5000, w: 100 }, room)).toEqual({ x: 8, y: 900 - heightOf(360) - 8, w: 360 });
    const large = clampRect({ x: 0, y: 0, w: 5000 }, room);
    expect(large.w).toBe(960);
    expect(bottom(clampRect({ x: 0, y: 0, w: 900 }, { width: 1440, height: 500 }))).toBeLessThanOrEqual(492);
    expect(clampIcon({ x: 9999, y: -3 }, room)).toEqual({ x: 1384, y: 8 });
  });
  it("rests in its column above the message box, and stays where it covers none", () => {
    const home = homeRect({ left: 256, right: 1000 }, room);
    expect(home.x + home.w).toBe(984);
    expect(bottom(avoid(home, [composer], room))).toBe(composer.top - 12);
    const beside = { x: 1000, y: 460, w: 400 };
    expect(avoid(beside, [composer], room)).toBe(beside);
  });
  it("is resized by a corner with the other side fixed", () => {
    const from = { x: 400, y: 100, w: 500 };
    expect(resized(from, 60, "r", room)).toMatchObject({ x: 400, w: 560 });
    expect(resized(from, -60, "l", room)).toMatchObject({ x: 340, w: 560 });
    expect(resized(from, 400, "l", room)).toMatchObject({ x: 540, w: 360 });
  });
});
