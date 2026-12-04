// @vitest-environment jsdom
import { describe, expect, it } from "vitest";
import { foldBoxes, foldOf, paneOf, readViewport, trackPane, type Segment } from "./layout";
import { HOST_DISPLAY_EVENT, type HostDisplay } from "./host";

const seg = (x: number, y: number, width: number, height: number): Segment => ({ x, y, width, height });
const SIDE = [seg(0, 0, 540, 720), seg(574, 0, 540, 720)];
const STACKED = [seg(0, 0, 673, 420), seg(0, 420, 673, 421)];

describe("paneOf", () => {
  it.each([
    ["iPhone SE", 375, 667, "compact"],
    ["Galaxy Z Fold folded", 344, 882, "compact"],
    ["iPad split 1/2", 590, 820, "compact"],
    ["just below medium", 699, 900, "compact"],
    ["medium from 700", 700, 900, "medium"],
    ["Galaxy Z Fold open (673 wide: still one column)", 673, 841, "compact"],
    ["Pixel Fold open", 841, 701, "medium"],
    ["iPad split 2/3", 780, 820, "medium"],
    ["iPad portrait", 820, 1180, "medium"],
    ["just below expanded", 1023, 800, "medium"],
    ["iPad landscape", 1180, 820, "expanded"],
    ["desktop", 1440, 900, "expanded"],
  ])("%s → %s", (_name, width, height, pane) => {
    expect(paneOf({ width, height })).toMatchObject({ pane, fold: "none", segments: [] });
  });

  it("two side-by-side segments are two columns whatever the width", () => {
    expect(paneOf({ width: 1114, height: 720, segments: SIDE })).toMatchObject({ pane: "medium", fold: "side-by-side", segments: SIDE });
    expect(paneOf({ width: 600, height: 400, segments: [seg(0, 0, 290, 400), seg(310, 0, 290, 400)] }).pane).toBe("medium");
  });
  it("two stacked segments (tabletop) are one column", () => {
    expect(paneOf({ width: 1400, height: 900, segments: STACKED })).toMatchObject({ pane: "compact", fold: "stacked" });
  });
  it("short windows and posture", () => {
    expect(paneOf({ width: 874, height: 402 })).toMatchObject({ pane: "medium", short: true, posture: "continuous" });
    expect(paneOf({ width: 673, height: 841, posture: "folded" })).toMatchObject({ posture: "folded", short: false });
  });
  it("foldOf ignores one segment and odd counts", () => {
    expect(foldOf(null)).toBe("none");
    expect(foldOf([seg(0, 0, 400, 800)])).toBe("none");
    expect(foldOf([...SIDE, seg(0, 0, 1, 1)])).toBe("none");
  });
});

describe("foldBoxes", () => {
  it("no hinge: the shell's own layout", () => {
    expect(foldBoxes({ fold: "none", segments: [] })).toBeNull();
  });
  it("side by side: list over the first segment, the page over the second, the hinge left empty", () => {
    expect(foldBoxes({ fold: "side-by-side", segments: [seg(0, 0, 540, 720), seg(574, 0, 540, 720)] })).toEqual({
      frame: {},
      list: { width: "540px" },
      page: { flex: "none", width: "540px", marginLeft: "34px" },
    });
  });
  it("stacked: the page on top (by order, not by DOM position), the list below the fold", () => {
    expect(foldBoxes({ fold: "stacked", segments: [seg(0, 0, 1104, 426), seg(0, 458, 1104, 426)] })).toEqual({
      frame: { flexDirection: "column" },
      list: { width: "100%", height: "426px", marginTop: "32px" },
      page: { flex: "none", order: -1, height: "426px" },
    });
  });
});

describe("readViewport / trackPane", () => {
  function fakeWindow(width: number, height: number) {
    const target = new EventTarget();
    const posture = Object.assign(new EventTarget(), { type: "continuous" });
    const win = Object.assign(target, {
      innerWidth: width, innerHeight: height, document,
      viewport: { segments: null as Segment[] | null },
      visualViewport: null,
      navigator: { devicePosture: posture },
      matchMedia: () => ({ matches: false, addEventListener() {}, removeEventListener() {} }),
    });
    return { win: win as unknown as Window & typeof win, posture };
  }

  it("reads segments from window.viewport, else visualViewport", () => {
    const { win } = fakeWindow(1114, 720);
    win.viewport.segments = SIDE;
    expect(readViewport(win).segments).toBe(SIDE);
    const old = Object.assign(fakeWindow(1114, 720).win, { viewport: undefined, visualViewport: { segments: SIDE } });
    expect(readViewport(old as unknown as Window).segments).toBe(SIDE);
  });

  it("follows resizes and posture changes and marks <html>", () => {
    const { win, posture } = fakeWindow(390, 844);
    const stop = trackPane(win);
    const root = document.documentElement.dataset;
    expect(root).toMatchObject({ pane: "compact", fold: "none", posture: "continuous" });

    Object.assign(win, { innerWidth: 1114, innerHeight: 720 });
    win.viewport.segments = SIDE;
    win.dispatchEvent(new Event("resize"));
    expect(root).toMatchObject({ pane: "medium", fold: "side-by-side" });

    posture.type = "folded";
    posture.dispatchEvent(new Event("change"));
    expect(root.posture).toBe("folded");

    stop();
    Object.assign(win, { innerWidth: 1440 });
    win.viewport.segments = null;
    win.dispatchEvent(new Event("resize"));
    expect(root.pane).toBe("medium");
  });

  it("takes the app shell's fold and posture over the browser's and follows its changes", () => {
    const { win } = fakeWindow(840, 900);
    let display: HostDisplay = { segments: [], posture: "continuous" };
    Object.assign(win, { agentTeamsHost: { display: () => display } });
    win.viewport.segments = SIDE;
    expect(readViewport(win)).toMatchObject({ segments: [], posture: "continuous" });

    const stop = trackPane(win);
    const root = document.documentElement.dataset;
    expect(root).toMatchObject({ pane: "medium", fold: "none" });
    display = { segments: STACKED, posture: "folded" };
    win.dispatchEvent(new Event(HOST_DISPLAY_EVENT));
    expect(root).toMatchObject({ pane: "compact", fold: "stacked", posture: "folded" });
    stop();
  });
});
