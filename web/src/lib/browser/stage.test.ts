import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { MOVE_MS, stagePointer } from "./stage";
import type { FrameSize, ViewInput } from "./wire";

const frame = { width: 640, height: 400, deviceWidth: 1280, deviceHeight: 800, offsetTop: 0, scale: 1 } as unknown as FrameSize;
const box = { left: 100, top: 50, width: 320, height: 200 } as DOMRect;
const mouse = (x: number, y: number, own: object = {}) => ({ clientX: x, clientY: y, button: 0, detail: 1, ctrlKey: false, metaKey: false, altKey: false, shiftKey: false, ...own }) as unknown as MouseEvent & WheelEvent;

let sent: ViewInput[];
const stage = (shown = true) => stagePointer({ mac: false, send: (m) => sent.push(m), picture: () => (shown ? { frame, box } : null) });
beforeEach(() => {
  sent = [];
  vi.useFakeTimers();
});
afterEach(() => vi.useRealTimers());

describe("the pointer on the picture", () => {
  it("clicks where the page has it, by the picture on screen", () => {
    const s = stage();
    expect(s.down(mouse(260, 150))).toBe(true);
    expect(s.up(mouse(260, 150))).toBe(true);
    expect(sent).toMatchObject([{ action: "down", x: 640, y: 400, button: "left", clicks: 1 }, { action: "up", x: 640, y: 400 }]);
  });
  it("sends moves thinned out, and the last one before a press", () => {
    const s = stage();
    for (let i = 0; i < 20; i++) s.move(mouse(100 + i, 50));
    expect(sent.length).toBeLessThanOrEqual(1);
    s.down(mouse(119, 50));
    expect(sent.at(-2)).toMatchObject({ action: "move", x: 76 });
    expect(sent.at(-1)).toMatchObject({ action: "down", x: 76 });
    vi.advanceTimersByTime(MOVE_MS * 3);
    expect(sent.filter((m) => m.type === "mouse" && m.action === "move").length).toBeLessThanOrEqual(2);
  });
  it("adds wheel steps up; lines count as pixels", () => {
    const s = stage();
    s.wheel(mouse(260, 150, { deltaX: 0, deltaY: 10, deltaMode: 0 }));
    s.wheel(mouse(260, 150, { deltaX: 0, deltaY: 2, deltaMode: 1 }));
    s.wheel(mouse(260, 150, { deltaX: 0, deltaY: 5, deltaMode: 0 }));
    vi.advanceTimersByTime(100);
    expect(sent.reduce((n, m) => n + (m.type === "wheel" ? m.dy : 0), 0)).toBe(95);
  });
  it("scrolls the page as far as the finger went", () => {
    const s = stage();
    const at = (y: number) => ({ clientX: 260, clientY: y }) as Touch;
    s.touch(at(150));
    s.drag({ touches: [at(130)] } as unknown as TouchEvent);
    vi.advanceTimersByTime(100);
    expect(sent).toMatchObject([{ type: "wheel", dx: 0, dy: 80 }]);
  });
  it("lets a button go whose release went missing, so that the next click works", () => {
    const s = stage();
    s.down(mouse(260, 150, { buttons: 1 }));
    s.move(mouse(180, 100, { buttons: 0 }));
    expect(sent.filter((m) => m.type === "mouse" && m.action === "up")).toMatchObject([{ x: 320, y: 200, button: "left" }]);
    expect(s.down(mouse(180, 100, { buttons: 1 }))).toBe(true);
  });
  it("does nothing before the first picture", () => {
    const s = stage(false);
    expect(s.down(mouse(260, 150))).toBe(false);
    s.move(mouse(1, 1));
    vi.advanceTimersByTime(100);
    expect(sent).toEqual([]);
  });
});
