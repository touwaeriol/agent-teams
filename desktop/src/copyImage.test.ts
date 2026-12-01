import { describe, expect, it, vi } from "vitest";
import { MAX_COPY_IMAGE_BYTES, copyImageBytes, copyImageFromPage, type DecodedImage } from "./copyImage";

const APP = "https://agent.example.com";
const PAGE = `${APP}/projects/p1`;
const bytes = new Uint8Array([0x89, 0x50, 0x4e, 0x47]);

describe("copyImageBytes", () => {
  it("accepts a non-empty Uint8Array from a same-origin frame", () => {
    expect(copyImageBytes(bytes, PAGE, APP)).toBe(bytes);
  });

  it.each([
    ["another origin", `https://evil.example.com/x`],
    ["a local page", "file:///app/pages/connect.html"],
    ["a blank sender", ""],
  ])("refuses %s", (_name, sender) => {
    expect(copyImageBytes(bytes, sender, APP)).toBeNull();
  });

  it("refuses when no server is connected", () => {
    expect(copyImageBytes(bytes, PAGE, "")).toBeNull();
  });

  it.each([
    ["a string", "iVBORw0KGgo="],
    ["an ArrayBuffer", bytes.buffer],
    ["an array", [1, 2, 3]],
    ["empty bytes", new Uint8Array()],
    ["too many bytes", new Uint8Array(MAX_COPY_IMAGE_BYTES + 1)],
  ])("refuses %s", (_name, raw) => {
    expect(copyImageBytes(raw, PAGE, APP)).toBeNull();
  });
});

describe("copyImageFromPage", () => {
  const image = (empty: boolean): DecodedImage => ({ isEmpty: () => empty, toPNG: () => new Uint8Array([1, 2]) });

  it("decodes the bytes and writes them as PNG", async () => {
    const decode = vi.fn(() => image(false));
    const writePng = vi.fn(async () => {});
    await expect(copyImageFromPage(bytes, PAGE, APP, { decode, writePng })).resolves.toBe(true);
    expect(decode).toHaveBeenCalledWith(bytes);
    expect(writePng).toHaveBeenCalledWith(new Uint8Array([1, 2]));
  });

  it("writes nothing when the bytes are not an image", async () => {
    const writePng = vi.fn(async () => {});
    await expect(copyImageFromPage(bytes, PAGE, APP, { decode: () => image(true), writePng })).resolves.toBe(false);
    expect(writePng).not.toHaveBeenCalled();
  });

  it("never decodes a payload from another origin", async () => {
    const decode = vi.fn(() => image(false));
    const writePng = vi.fn(async () => {});
    await expect(copyImageFromPage(bytes, "https://evil.example.com/", APP, { decode, writePng })).resolves.toBe(false);
    expect(decode).not.toHaveBeenCalled();
    expect(writePng).not.toHaveBeenCalled();
  });
});
