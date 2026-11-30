// Right-click context menu for every webContents. Pure (builds the template; main.ts pops it up).
import type { ContextMenuParams, MenuItemConstructorOptions } from "electron";
import { parseHttpUrl } from "./config";
import { canOpenExternal } from "./navigation";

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
  replaceMisspelling: (word: string) => void;
  addWordToDictionary: (word: string) => void;
  copyText: (text: string) => void;
  openExternal: (url: string) => void;
  copyImageAt: (x: number, y: number) => void;
  downloadURL: (url: string) => void;
  inspectElement: (x: number, y: number) => void;
}

const sep: MenuItemConstructorOptions = { type: "separator" };
const isSeparator = (item: MenuItemConstructorOptions) => item.type === "separator";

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

function linkItems(p: ContextMenuInput, o: ContextMenuOptions): MenuItemConstructorOptions[] {
  if (!canOpenExternal(p.linkURL)) return [];
  return [
    { label: "复制链接", click: () => o.copyText(p.linkURL) },
    { label: "在浏览器中打开", click: () => o.openExternal(p.linkURL) },
  ];
}

function imageItems(p: ContextMenuInput, o: ContextMenuOptions): MenuItemConstructorOptions[] {
  if (p.mediaType !== "image" || !p.srcURL) return [];
  return [
    { label: "复制图片", click: () => o.copyImageAt(p.x, p.y) },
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
  const textSection = params.isEditable ? editItems(params, opts) : selectionItems(params);
  const devSection: MenuItemConstructorOptions[] = opts.devTools
    ? [{ label: "检查元素", click: () => opts.inspectElement(params.x, params.y) }]
    : [];
  return trimSeparators([...textSection, sep, ...linkItems(params, opts), sep, ...imageItems(params, opts), sep, ...devSection]);
}
