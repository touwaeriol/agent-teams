import { describe, expect, it } from "vitest";
import { decodeFrame, readMessage, toPage, viewPath, type FrameSize } from "./wire";

function message(f: Partial<Record<"version" | "format" | "width" | "height" | "deviceWidth" | "deviceHeight" | "offsetTop", number>> = {}, jpeg = [0xff, 0xd8, 1]) {
  const m = { version: 1, format: 1, width: 640, height: 400, deviceWidth: 1280, deviceHeight: 800, offsetTop: 0, ...f };
  const v = new DataView(new ArrayBuffer(24 + jpeg.length));
  v.setUint8(0, m.version);
  v.setUint8(1, m.format);
  v.setUint16(4, m.width);
  v.setUint16(6, m.height);
  v.setFloat32(8, m.deviceWidth);
  v.setFloat32(12, m.deviceHeight);
  v.setFloat32(16, m.offsetTop);
  v.setFloat32(20, 1);
  jpeg.forEach((b, i) => v.setUint8(24 + i, b));
  return v.buffer;
}

describe("a picture of the live view", () => {
  it("is a big-endian header and the JPEG after it", () => {
    expect(decodeFrame(message({ offsetTop: 12.5 }))).toEqual({ width: 640, height: 400, deviceWidth: 1280, deviceHeight: 800, offsetTop: 12.5, jpeg: new Uint8Array([0xff, 0xd8, 1]) });
  });

  it("is dropped when this page cannot show it", () => {
    expect(decodeFrame(message({ version: 2 }))).toBeNull();
    expect(decodeFrame(message({ format: 2 }))).toBeNull();
    expect(decodeFrame(message({ width: 0 }))).toBeNull();
    expect(decodeFrame(message({ deviceWidth: 0 }))).toBeNull();
    expect(decodeFrame(message({}, []))).toBeNull();
    expect(decodeFrame(new ArrayBuffer(3))).toBeNull();
  });
});

describe("a point of the window in the page", () => {
  const f: FrameSize = { width: 640, height: 400, deviceWidth: 1280, deviceHeight: 800, offsetTop: 0 };
  const box = { left: 100, top: 50, width: 320, height: 200 };

  it("goes through the picture's own size, whatever it is shown at", () => {
    expect(toPage({ x: 100, y: 50 }, box, f)).toEqual({ x: 0, y: 0 });
    expect(toPage({ x: 260, y: 150 }, box, f)).toEqual({ x: 640, y: 400 });
    expect(toPage({ x: 260, y: 150 }, { ...box, width: 640, height: 400 }, f)).toEqual({ x: 320, y: 200 });
  });

  it("starts below what the picture has above the page", () => {
    expect(toPage({ x: 100, y: 150 }, box, { ...f, offsetTop: 56 })).toEqual({ x: 0, y: 344 });
    expect(toPage({ x: 100, y: 50 }, box, { ...f, offsetTop: 56 })).toEqual({ x: 0, y: 0 });
  });

  it("stays at the edge when a drag leaves the picture", () => {
    expect(toPage({ x: 0, y: 900 }, box, f)).toEqual({ x: 0, y: 800 });
    expect(toPage({ x: 900, y: 0 }, box, f)).toEqual({ x: 1280, y: 0 });
  });

  it("is nowhere while the picture has no size", () => {
    expect(toPage({ x: 1, y: 1 }, { ...box, width: 0 }, f)).toBeNull();
  });
});

describe("the server's text messages", () => {
  it("leave out what is empty or false", () => {
    expect(readMessage('{"type":"state","url":"https://a.b/"}')).toEqual({ type: "state", state: { url: "https://a.b/", title: "", loading: false, canBack: false, canForward: false } });
    expect(readMessage('{"type":"state","loading":true,"can_back":true,"can_forward":true}')).toMatchObject({ state: { url: "", loading: true, canBack: true, canForward: true } });
    const text = { key: "网页提示：{text}", params: { text: "hi" } };
    expect(readMessage(JSON.stringify({ type: "error", code: "dialog", message: "网页提示：hi", text }))).toEqual({ type: "error", code: "dialog", message: "网页提示：hi", text });
    expect(readMessage('{"type":"error","code":"bad_url","message":"no"}')).toEqual({ type: "error", code: "bad_url", message: "no" });
    expect(readMessage('{"type":"closed","code":"tab_closed"}')).toEqual({ type: "closed", code: "tab_closed" });
  });

  it("are ignored when they are new or broken", () => {
    for (const m of ['{"type":"later"}', '{"type":"constructor"}', "null", "{", "3"]) expect(readMessage(m)).toBeNull();
  });
});

it("names the view by browser and tab", () => {
  expect(viewPath("br_1", "A/B")).toBe("/api/browsers/br_1/tabs/A%2FB/view");
});
