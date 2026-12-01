// Right-click context menu for every webContents. Pure (builds the template; main.ts pops it up).
import type { ContextMenuParams, MenuItemConstructorOptions } from "electron";
import { parseHttpUrl } from "./config";
import { canOpenExternal, isSameOrigin } from "./navigation";

/** Keep in sync with MAX_TEXT in preload.ts (sandboxed preload cannot require local modules). */
export const MAX_CONTEXT_TEXT = 20_000;

export type ContextTarget =
  | { kind: "message"; text: string; url?: string }
  | { kind: "thread"; url: string; openUrl?: string }
  | { kind: "deliverable"; url: string; openUrl?: string };

export type ContextMenuInput = Pick<
  ContextMenuParams,
  | "isEditable"
  | "editFlags"
  | "selectionText"
  | "linkURL"
  | "mediaType"
  | "srcURL"
  | "misspelledWord"
  | "dictionarySuggestions"
  | "x"
  | "y"
>;

export interface ContextMenuOptions {
  platform: NodeJS.Platform;
  /** Show 检查元素 at the bottom (development builds only). */
  devTools: boolean;
  /** Semantic object under the cursor from a same-origin page (`data-ctx`). */
  target?: ContextTarget | null;
  /** The right-click hit the top frame; copyImageAt cannot reach into subframes (cross-origin iframes run in their own process). */
  inMainFrame: boolean;
  replaceMisspelling: (word: string) => void;
  addWordToDictionary: (word: string) => void;
  copyText: (text: string) => void;
  openExternal: (url: string) => void;
  openInNewWindow?: (url: string) => void;
  copyImageAt: (x: number, y: number) => void;
  downloadURL: (url: string) => void;
  inspectElement: (x: number, y: number) => void;
}

const sep: MenuItemConstructorOptions = { type: "separator" };
const isSeparator = (item: MenuItemConstructorOptions) => item.type === "separator";

/**
 * Validates the `[data-ctx]` payload sent by preload.ts: only accepted when the sender frame is
 * same-origin with `appOrigin`, and every URL (`url`, `openUrl`) is also same-origin.
 */
export function validateContextTarget(raw: unknown, senderUrl: string, appOrigin: string): ContextTarget | null {
  if (!appOrigin || !isSameOrigin(senderUrl, appOrigin) || !raw || typeof raw !== "object") return null;
  const r = raw as Record<string, unknown>;
  const checkSameOrigin = (v: unknown): string | undefined | null => {
    if (v === undefined || v === null || v === "") return undefined;
    if (typeof v !== "string" || !isSameOrigin(v, appOrigin)) return null;
    return v;
  };
  const url = checkSameOrigin(r.url);
  const openUrl = checkSameOrigin(r.openUrl);
  if (url === null || openUrl === null) return null;
  if (r.kind === "message") {
    const text = typeof r.text === "string" ? r.text.slice(0, MAX_CONTEXT_TEXT).trimEnd() : "";
    if (text.trim().length === 0 && !url) return null;
    return { kind: "message", text, ...(url ? { url } : {}) };
  }
  if ((r.kind === "thread" || r.kind === "deliverable") && url) {
    return { kind: r.kind, url, ...(openUrl ? { openUrl } : {}) };
  }
  return null;
}

function sameUrl(a: string | undefined, b: string | undefined): boolean {
  if (!a || !b) return false;
  return (parseHttpUrl(a)?.href ?? a) === (parseHttpUrl(b)?.href ?? b);
}

function canDownloadImage(raw: string): boolean {
  if (parseHttpUrl(raw)) return true;
  try {
    const { protocol, pathname } = new URL(raw);
    if (protocol === "data:") return true;
    return protocol === "blob:" && (parseHttpUrl(pathname) !== null || pathname.startsWith("null/"));
  } catch {
    return false;
  }
}

function targetItems(t: ContextTarget | null | undefined, o: ContextMenuOptions): MenuItemConstructorOptions[] {
  if (!t) return [];
  if (t.kind === "message") {
    return [
      ...(t.text.trim().length > 0 ? [{ label: "复制消息", click: () => o.copyText(t.text) }] : []),
      ...(t.url ? [{ label: "复制消息链接", click: () => o.copyText(t.url!) }] : []),
    ];
  }
  const copyLabel = t.kind === "thread" ? "复制讨论串链接" : "复制链接";
  const winUrl = t.openUrl ?? t.url;
  return [
    ...(o.openInNewWindow ? [{ label: "在新窗口中打开", click: () => o.openInNewWindow!(winUrl) }] : []),
    { label: copyLabel, click: () => o.copyText(t.url) },
    { label: "在浏览器中打开", click: () => o.openExternal(t.url) },
  ];
}

function spellItems(p: ContextMenuInput, o: ContextMenuOptions): MenuItemConstructorOptions[] {
  const suggestions = p.dictionarySuggestions.map((word) => ({
    label: word,
    click: () => o.replaceMisspelling(word),
  }));
  const addWord: MenuItemConstructorOptions[] = p.misspelledWord
    ? [{ label: "添加到词典", click: () => o.addWordToDictionary(p.misspelledWord) }]
    : [];
  return [...suggestions, sep, ...addWord];
}

function editItems(p: ContextMenuInput, o: ContextMenuOptions): MenuItemConstructorOptions[] {
  const f = p.editFlags;
  return [
    ...spellItems(p, o),
    sep,
    { role: "undo", label: "撤销", enabled: f.canUndo },
    { role: "redo", label: "重做", enabled: f.canRedo },
    sep,
    { role: "cut", label: "剪切", enabled: f.canCut },
    { role: "copy", label: "复制", enabled: f.canCopy },
    { role: "paste", label: "粘贴", enabled: f.canPaste },
    ...(o.platform === "darwin" ? [{ role: "pasteAndMatchStyle", label: "粘贴并匹配样式", enabled: f.canPaste } as const] : []),
    { role: "selectAll", label: "全选", enabled: f.canSelectAll },
  ];
}

function selectionItems(p: ContextMenuInput): MenuItemConstructorOptions[] {
  if (p.selectionText.trim().length === 0) return [];
  return [
    { role: "copy", label: "复制" },
    { role: "selectAll", label: "全选" },
  ];
}

function linkItems(p: ContextMenuInput, o: ContextMenuOptions, hasBizItems: boolean): MenuItemConstructorOptions[] {
  if (!canOpenExternal(p.linkURL)) return [];
  const t = o.target;
  if (t && (t.kind === "thread" || t.kind === "deliverable") && (sameUrl(p.linkURL, t.url) || sameUrl(p.linkURL, t.openUrl))) {
    return [];
  }
  return [
    { label: hasBizItems ? "复制链接地址" : "复制链接", click: () => o.copyText(p.linkURL) },
    { label: hasBizItems ? "在浏览器中打开链接地址" : "在浏览器中打开", click: () => o.openExternal(p.linkURL) },
  ];
}

function imageItems(p: ContextMenuInput, o: ContextMenuOptions): MenuItemConstructorOptions[] {
  if (p.mediaType !== "image" || !p.srcURL) return [];
  return [
    ...(o.inMainFrame ? [{ label: "复制图片", click: () => o.copyImageAt(p.x, p.y) }] : []),
    ...(canDownloadImage(p.srcURL) ? [{ label: "图片另存为…", click: () => o.downloadURL(p.srcURL) }] : []),
    ...(parseHttpUrl(p.srcURL) ? [{ label: "复制图片地址", click: () => o.copyText(p.srcURL) }] : []),
  ];
}

export function trimSeparators(items: readonly MenuItemConstructorOptions[]): MenuItemConstructorOptions[] {
  const out: MenuItemConstructorOptions[] = [];
  for (const item of items) {
    if (isSeparator(item) && (out.length === 0 || isSeparator(out[out.length - 1]!))) continue;
    out.push(item);
  }
  if (out.length > 0 && isSeparator(out[out.length - 1]!)) out.pop();
  return out;
}

export function contextMenuTemplate(params: ContextMenuInput, opts: ContextMenuOptions): MenuItemConstructorOptions[] {
  const bizSection = targetItems(opts.target, opts);
  const textSection = params.isEditable ? editItems(params, opts) : selectionItems(params);
  const devSection: MenuItemConstructorOptions[] = opts.devTools
    ? [{ label: "检查元素", click: () => opts.inspectElement(params.x, params.y) }]
    : [];
  return trimSeparators([
    ...bizSection,
    sep,
    ...textSection,
    sep,
    ...linkItems(params, opts, bizSection.length > 0),
    sep,
    ...imageItems(params, opts),
    sep,
    ...devSection,
  ]);
}
