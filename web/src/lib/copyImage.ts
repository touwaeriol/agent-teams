// 复制图片 for every image the site shows (attachment thumbnails, the in-page preview, sent
// messages): the clipboard gets a real PNG that pastes anywhere. Inside the desktop client the shell
// writes it natively (preload's agentTeamsDesktop.copyImage → Electron clipboard.writeImage); a
// browser uses the async Clipboard API, which in Chromium only takes image/png, so other formats
// are redrawn as PNG first. `src` is anything the page itself can fetch: a blob: preview, a data:
// URL or an /api/attachments/… address. In a browser that address is same-origin and the session
// cookie goes along; in the bundled desktop / mobile clients it is cross-origin (the URL carries its
// own media ticket, no credentials are sent), and it may redirect to the object store's presigned
// URL, after which the request's origin is `null` — so the store's CORS has to allow any origin.
import { $t } from "@/i18n";
import { isNativeClient } from "@/lib/runtimeOrigin";
import { toast } from "@/lib/toast";

const PNG = "image/png";

interface DesktopBridge {
  copyImage?: (png: Uint8Array) => Promise<boolean>;
}

const desktop = (): DesktopBridge | undefined => (window as { agentTeamsDesktop?: DesktopBridge }).agentTeamsDesktop;

/** Redraws any image the browser can decode as PNG. */
export async function toPng(blob: Blob): Promise<Blob> {
  const bitmap = await createImageBitmap(blob);
  const canvas = document.createElement("canvas");
  canvas.width = bitmap.width;
  canvas.height = bitmap.height;
  canvas.getContext("2d")!.drawImage(bitmap, 0, 0);
  bitmap.close();
  return new Promise((resolve, reject) => canvas.toBlob((b) => (b ? resolve(b) : reject(new Error($t("图片无法转换成 PNG")))), PNG));
}

/** The image at `src` as PNG. */
export async function imagePng(src: string): Promise<Blob> {
  const res = await fetch(src, { credentials: isNativeClient() ? "omit" : "same-origin" });
  if (!res.ok) throw new Error($t("图片读取失败（{status}）", { status: res.status }));
  const blob = await res.blob();
  return blob.type === PNG ? blob : toPng(blob);
}

/** Puts the image at `src` on the clipboard as PNG; rejects when it could not. */
export async function copyImage(src: string): Promise<void> {
  const shell = desktop()?.copyImage;
  if (shell) {
    const png = await imagePng(src);
    if (!(await shell(new Uint8Array(await png.arrayBuffer())))) throw new Error($t("桌面客户端没能写入剪贴板"));
    return;
  }
  if (typeof ClipboardItem === "undefined" || !navigator.clipboard?.write) throw new Error($t("这个浏览器不支持复制图片"));
  // The blob goes in as a promise so the write starts inside the click (Safari drops it otherwise).
  await navigator.clipboard.write([new ClipboardItem({ [PNG]: imagePng(src) })]);
}

/** The 复制图片 button's action: copies and says how it went. */
export async function copyImageWithToast(src: string): Promise<boolean> {
  try {
    await copyImage(src);
    toast.success($t("已复制图片"));
    return true;
  } catch (e) {
    toast.error($t("复制图片失败：{reason}", { reason: e instanceof Error ? e.message : String(e) }));
    return false;
  }
}
