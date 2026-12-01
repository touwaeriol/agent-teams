// @vitest-environment jsdom
// 复制图片 (lib/copyImage.ts): the clipboard always gets image/png; other formats are redrawn
// through a canvas; inside the desktop client the PNG bytes go to the shell instead; failures toast.
import { Blob as NodeBlob } from "node:buffer";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const { toast } = vi.hoisted(() => ({ toast: { success: vi.fn(), error: vi.fn() } }));
vi.mock("@/lib/toast", () => ({ toast }));

import { copyImage, copyImageWithToast, imagePng, toPng } from "@/lib/copyImage";

// Node's Blob: jsdom's has no arrayBuffer().
const blob = (bytes: number[], type: string) => new NodeBlob([new Uint8Array(bytes)], { type }) as unknown as Blob;
const png = blob([0x89, 0x50, 0x4e, 0x47], "image/png");
const jpeg = blob([0xff, 0xd8, 0xff], "image/jpeg");
const redrawn = blob([9, 9], "image/png");

class FakeClipboardItem {
  constructor(public items: Record<string, Blob | Promise<Blob>>) {}
}
const write = vi.fn(async (_items: FakeClipboardItem[]) => {});
const fetchMock = vi.fn();
const drawImage = vi.fn();
const close = vi.fn();

function serve(blob: Blob, status = 200) {
  fetchMock.mockResolvedValue({ ok: status < 400, status, blob: async () => blob });
}
async function written(): Promise<Blob> {
  const item = write.mock.calls.at(-1)![0][0]!;
  expect(Object.keys(item.items)).toEqual(["image/png"]);
  return item.items["image/png"]!;
}

beforeEach(() => {
  vi.stubGlobal("fetch", fetchMock);
  vi.stubGlobal("ClipboardItem", FakeClipboardItem);
  vi.stubGlobal("createImageBitmap", vi.fn(async () => ({ width: 30, height: 20, close })));
  Object.defineProperty(navigator, "clipboard", { value: { write }, configurable: true });
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockReturnValue({ drawImage } as unknown as CanvasRenderingContext2D);
  vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation(function (this: HTMLCanvasElement, cb: BlobCallback, type?: string) {
    expect(type).toBe("image/png");
    expect([this.width, this.height]).toEqual([30, 20]);
    cb(redrawn);
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  write.mockClear();
  fetchMock.mockReset();
  toast.success.mockClear();
  toast.error.mockClear();
  delete (window as { agentTeamsDesktop?: unknown }).agentTeamsDesktop;
});

describe("imagePng", () => {
  it("passes a PNG through untouched, fetching with the page's cookies", async () => {
    serve(png);
    await expect(imagePng("/api/attachments/a1")).resolves.toBe(png);
    expect(fetchMock).toHaveBeenCalledWith("/api/attachments/a1", { credentials: "same-origin" });
    expect(drawImage).not.toHaveBeenCalled();
  });

  it("redraws any other format as PNG", async () => {
    serve(jpeg);
    await expect(imagePng("blob:http://localhost/x")).resolves.toBe(redrawn);
    expect(createImageBitmap).toHaveBeenCalledWith(jpeg);
    expect(drawImage).toHaveBeenCalled();
    expect(close).toHaveBeenCalled();
  });

  it("rejects when the image cannot be fetched", async () => {
    serve(png, 410);
    await expect(imagePng("/api/attachments/gone")).rejects.toThrow("410");
  });

  it("rejects when the canvas yields nothing", async () => {
    vi.spyOn(HTMLCanvasElement.prototype, "toBlob").mockImplementation((cb: BlobCallback) => cb(null));
    await expect(toPng(jpeg)).rejects.toThrow("PNG");
  });
});

describe("copyImage in a browser", () => {
  it("writes one ClipboardItem with image/png", async () => {
    serve(png);
    await copyImage("blob:http://localhost/p");
    expect(await written()).toBe(png);
  });

  it("writes the redrawn PNG for a JPEG", async () => {
    serve(jpeg);
    await copyImage("/api/attachments/j");
    expect(await written()).toBe(redrawn);
  });

  it("rejects without the async Clipboard API", async () => {
    vi.stubGlobal("ClipboardItem", undefined);
    await expect(copyImage("blob:x")).rejects.toThrow("不支持");
  });
});

describe("copyImage in the desktop client", () => {
  it("hands the PNG bytes to the shell instead of the Clipboard API", async () => {
    const shell = vi.fn(async (_b: Uint8Array) => true);
    (window as { agentTeamsDesktop?: unknown }).agentTeamsDesktop = { version: "1", platform: "win32", copyImage: shell };
    serve(jpeg);
    await copyImage("blob:x");
    expect(write).not.toHaveBeenCalled();
    expect(Array.from(shell.mock.calls[0]![0])).toEqual([9, 9]);
  });

  it("rejects when the shell could not write", async () => {
    (window as { agentTeamsDesktop?: unknown }).agentTeamsDesktop = { copyImage: async () => false };
    serve(png);
    await expect(copyImage("blob:x")).rejects.toThrow("剪贴板");
  });

  it("falls back to the Clipboard API on an older shell without copyImage", async () => {
    (window as { agentTeamsDesktop?: unknown }).agentTeamsDesktop = { version: "0.1.0", platform: "darwin" };
    serve(png);
    await copyImage("blob:x");
    expect(await written()).toBe(png);
  });
});

describe("copyImageWithToast", () => {
  it("says it copied", async () => {
    serve(png);
    await expect(copyImageWithToast("blob:x")).resolves.toBe(true);
    expect(toast.success).toHaveBeenCalledWith("已复制图片");
  });

  it("says why it failed", async () => {
    write.mockRejectedValueOnce(new Error("Document is not focused."));
    serve(png);
    await expect(copyImageWithToast("blob:x")).resolves.toBe(false);
    expect(toast.error).toHaveBeenCalledWith("复制图片失败：Document is not focused.");
    expect(toast.success).not.toHaveBeenCalled();
  });
});
