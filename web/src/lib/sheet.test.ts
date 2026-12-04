import { describe, expect, it } from "vitest";
import { detentHeights, dragHeight, releaseTarget, scrimOpacity, sheetBox, sheetForm, velocityOf } from "./sheet";

const flat = { fold: "none", short: false, segments: [] } as const;

describe("sheetForm", () => {
  it("phones get a bottom sheet, the desktop keeps its dialog", () => {
    expect(sheetForm("ios", { pane: "compact", fold: "none" }, 402)).toBe("bottom");
    expect(sheetForm("android", { pane: "compact", fold: "none" }, 412)).toBe("bottom");
    expect(sheetForm("desktop", { pane: "expanded", fold: "none" }, 1440)).toBe("dialog");
    expect(sheetForm("ios", { pane: "expanded", fold: "none" }, 1180)).toBe("dialog");
  });
  it("iPad two columns: a form card; Android tablets and the rail: the ≤ 640 sheet", () => {
    expect(sheetForm("ios", { pane: "medium", fold: "none" }, 820)).toBe("card");
    expect(sheetForm("android", { pane: "medium", fold: "none" }, 840)).toBe("wide");
    expect(sheetForm("android", { pane: "compact", fold: "none" }, 640)).toBe("wide");
    expect(sheetForm("ios", { pane: "compact", fold: "none" }, 640)).toBe("bottom");
  });
  it("narrow desktop windows get the sheet, medium ones keep the dialog", () => {
    expect(sheetForm("desktop", { pane: "compact", fold: "none" }, 500)).toBe("bottom");
    expect(sheetForm("desktop", { pane: "medium", fold: "none" }, 900)).toBe("dialog");
  });
  it("across a hinge always a bottom sheet (in one segment)", () => {
    expect(sheetForm("android", { pane: "medium", fold: "side-by-side" }, 1114)).toBe("bottom");
    expect(sheetForm("desktop", { pane: "compact", fold: "stacked" }, 1114)).toBe("bottom");
  });
});

describe("sheetBox", () => {
  const segs = [
    { x: 0, y: 0, width: 540, height: 720 },
    { x: 574, y: 0, width: 540, height: 720 },
  ];
  it("right of a vertical hinge, below a fold, else the whole viewport", () => {
    expect(sheetBox({ fold: "side-by-side", segments: segs })).toEqual({ left: "574px", right: "auto", width: "540px" });
    expect(sheetBox({ fold: "stacked", segments: [segs[0], { x: 0, y: 400, width: 900, height: 380 }] })).toEqual({ top: "400px", height: "380px" });
    expect(sheetBox({ fold: "none", segments: [] })).toEqual({});
  });
});

describe("detentHeights", () => {
  it("medium is 55%, large stops under the status bar (iOS 10 lower)", () => {
    expect(detentHeights({ height: 874, safeTop: 62, platform: "ios", pane: flat })).toEqual({ medium: 481, large: 802 });
    expect(detentHeights({ height: 915, safeTop: 40, platform: "android", pane: flat })).toEqual({ medium: 503, large: 875 });
  });
  it("landscape opens straight at the large height; a tabletop fold fills the lower half", () => {
    expect(detentHeights({ height: 402, safeTop: 0, platform: "ios", pane: { fold: "none", short: true } })).toEqual({ medium: 392, large: 392 });
    expect(detentHeights({ height: 380, safeTop: 0, platform: "android", pane: { fold: "stacked", short: true } })).toEqual({ medium: 380, large: 380 });
  });
  it("with the keyboard up the medium detent grows to large", () => {
    expect(detentHeights({ height: 520, safeTop: 62, platform: "ios", pane: flat, keyboard: true })).toEqual({ medium: 448, large: 448 });
  });
  it("across a vertical hinge medium is taller (62%)", () => {
    expect(detentHeights({ height: 720, safeTop: 24, platform: "android", pane: { fold: "side-by-side", short: false } }).medium).toBe(446);
  });
});

describe("drag", () => {
  const d = { medium: 480, large: 800 };
  it("follows the finger, past large at a fifth", () => {
    expect(dragHeight(480, 100, d)).toBe(380);
    expect(dragHeight(480, -200, d)).toBe(680);
    expect(dragHeight(800, -100, d)).toBe(820);
    expect(dragHeight(100, 500, d)).toBe(0);
  });
  it("dims the scrim with the height below medium", () => {
    expect(scrimOpacity(240, d)).toBe(0.5);
    expect(scrimOpacity(900, d)).toBe(1);
  });
  it("release: flick or low closes, flicks pick a detent, else the nearest", () => {
    expect(releaseTarget(500, 1.2, d, 262)).toBe("close");
    expect(releaseTarget(200, 0, d, 262)).toBe("close");
    expect(releaseTarget(500, -0.6, d, 262)).toBe("large");
    expect(releaseTarget(700, 0.6, d, 262)).toBe("medium");
    expect(releaseTarget(700, 0, d, 262)).toBe("large");
    expect(releaseTarget(600, 0, d, 262)).toBe("medium");
  });
  it("measures the release speed over the last 100 ms", () => {
    expect(velocityOf([])).toBe(0);
    expect(velocityOf([{ t: 0, y: 0 }, { t: 200, y: 50 }, { t: 250, y: 100 }, { t: 300, y: 200 }])).toBe(1.5);
  });
});
