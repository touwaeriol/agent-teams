// 复制图片 from the site (web/src/lib/copyImage.ts → preload's agentTeamsDesktop.copyImage): the page
// sends the PNG bytes over host:copy-image; main decodes them with nativeImage (a broken or foreign
// payload stops here) and writes a PNG with clipboard.write (Electron 45 dropped writeImage for the
// W3C-style API). Pure logic here; main.ts wires the IPC, nativeImage and the clipboard.
import { isSameOrigin } from "./navigation";

/** Largest image accepted (a screenshot is a few MB; the site sends PNG). */
export const MAX_COPY_IMAGE_BYTES = 64 << 20;

/**
 * The bytes a page sent with host:copy-image, or null: only from a frame same-origin with the
 * connected server (like validateContextTarget), only a non-empty Uint8Array within the cap.
 */
export function copyImageBytes(raw: unknown, senderUrl: string, appOrigin: string): Uint8Array | null {
  if (!appOrigin || !isSameOrigin(senderUrl, appOrigin)) return null;
  if (!(raw instanceof Uint8Array) || raw.byteLength === 0 || raw.byteLength > MAX_COPY_IMAGE_BYTES) return null;
  return raw;
}

/** The decoded picture (nativeImage); `isEmpty` when the bytes were not an image Electron can read. */
export interface DecodedImage {
  isEmpty(): boolean;
  toPNG(): Uint8Array;
}

/** host:copy-image: true when the clipboard now holds the image as PNG. */
export async function copyImageFromPage(
  raw: unknown,
  senderUrl: string,
  appOrigin: string,
  io: { decode: (bytes: Uint8Array) => DecodedImage; writePng: (png: Uint8Array) => Promise<void> },
): Promise<boolean> {
  const bytes = copyImageBytes(raw, senderUrl, appOrigin);
  if (!bytes) return false;
  const image = io.decode(bytes);
  if (image.isEmpty()) return false;
  await io.writePng(image.toPNG());
  return true;
}
