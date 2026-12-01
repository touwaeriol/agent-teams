import { describe, expect, it, vi } from "vitest";
import type { EditFlags, MenuItemConstructorOptions } from "electron";
import {
  MAX_CONTEXT_TEXT,
  contextMenuTemplate,
  trimSeparators,
  validateContextTarget,
  type ContextMenuInput,
  type ContextMenuOptions,
} from "./contextMenu";

const defaultFlags = (overrides: Partial<EditFlags> = {}): EditFlags => ({
  canUndo: false,
  canRedo: false,
  canCut: false,
  canCopy: false,
  canPaste: false,
  canDelete: false,
  canSelectAll: false,
  canEditRichly: false,
  ...overrides,
});

const makeParams = (overrides: Partial<ContextMenuInput> = {}): ContextMenuInput => ({
  isEditable: false,
  editFlags: defaultFlags(),
  selectionText: "",
  linkURL: "",
  mediaType: "none",
  srcURL: "",
  misspelledWord: "",
  dictionarySuggestions: [],
  x: 10,
  y: 20,
  ...overrides,
});

function makeOpts(overrides: Partial<ContextMenuOptions> = {}) {
  const spies = {
    replaceMisspelling: vi.fn<(word: string) => void>(),
    addWordToDictionary: vi.fn<(word: string) => void>(),
    copyText: vi.fn<(text: string) => void>(),
    openExternal: vi.fn<(url: string) => void>(),
    openInNewWindow: vi.fn<(url: string) => void>(),
    copyImageAt: vi.fn<(x: number, y: number) => void>(),
    downloadURL: vi.fn<(url: string) => void>(),
    inspectElement: vi.fn<(x: number, y: number) => void>(),
  };
  const opts: ContextMenuOptions = {
    platform: "win32",
    devTools: false,
    inMainFrame: true,
    ...spies,
    ...overrides,
  };
  return { opts, spies };
}

const view = (items: MenuItemConstructorOptions[]) => items.map((i) => (i.type === "separator" ? "---" : i.label));

function expectCleanSeparators(items: MenuItemConstructorOptions[]) {
  if (items.length === 0) return;
  expect(items[0]?.type).not.toBe("separator");
  expect(items[items.length - 1]?.type).not.toBe("separator");
  for (let i = 1; i < items.length; i++) {
    expect(items[i - 1]?.type === "separator" && items[i]?.type === "separator").toBe(false);
  }
}

const clickByLabel = (items: MenuItemConstructorOptions[], label: string) => {
  const item = items.find((i) => i.label === label);
  expect(item, `menu item "${label}" should exist`).toBeDefined();
  item!.click?.({} as never, undefined, {} as never);
};

describe("contextMenuTemplate", () => {
  it("builds editable menu with editFlags grey-out and Mac pasteAndMatchStyle", () => {
    const flags = defaultFlags({ canUndo: true, canPaste: true, canSelectAll: true });
    const winItems = contextMenuTemplate(makeParams({ isEditable: true, editFlags: flags }), makeOpts({ platform: "win32" }).opts);
    expectCleanSeparators(winItems);
    expect(view(winItems)).toEqual(["撤销", "重做", "---", "剪切", "复制", "粘贴", "全选"]);
    expect(winItems.find((i) => i.role === "undo")?.enabled).toBe(true);
    expect(winItems.find((i) => i.role === "redo")?.enabled).toBe(false);
    expect(winItems.find((i) => i.role === "cut")?.enabled).toBe(false);
    expect(winItems.find((i) => i.role === "copy")?.enabled).toBe(false);
    expect(winItems.find((i) => i.role === "paste")?.enabled).toBe(true);
    expect(winItems.find((i) => i.role === "selectAll")?.enabled).toBe(true);

    const macItems = contextMenuTemplate(makeParams({ isEditable: true, editFlags: flags }), makeOpts({ platform: "darwin" }).opts);
    expectCleanSeparators(macItems);
    expect(view(macItems)).toEqual(["撤销", "重做", "---", "剪切", "复制", "粘贴", "粘贴并匹配样式", "全选"]);
    expect(macItems.find((i) => i.role === "pasteAndMatchStyle")?.enabled).toBe(true);
  });

  it("shows spellcheck suggestions and add-to-dictionary for misspelled words", () => {
    const { opts, spies } = makeOpts();
    const items = contextMenuTemplate(
      makeParams({
        isEditable: true,
        misspelledWord: "teh",
        dictionarySuggestions: ["the", "ten"],
      }),
      opts,
    );
    expectCleanSeparators(items);
    expect(view(items).slice(0, 5)).toEqual(["the", "ten", "---", "添加到词典", "---"]);

    clickByLabel(items, "the");
    expect(spies.replaceMisspelling).toHaveBeenCalledWith("the");

    clickByLabel(items, "添加到词典");
    expect(spies.addWordToDictionary).toHaveBeenCalledWith("teh");

    const noSugg = contextMenuTemplate(makeParams({ isEditable: true, misspelledWord: "xyzzy" }), opts);
    expectCleanSeparators(noSugg);
    expect(view(noSugg).slice(0, 2)).toEqual(["添加到词典", "---"]);
  });

  it("shows Copy and Select All on read-only selected text, and nothing on blank click in packaged mode", () => {
    const { opts } = makeOpts();
    expect(contextMenuTemplate(makeParams(), opts)).toEqual([]);
    expect(contextMenuTemplate(makeParams({ selectionText: "   " }), opts)).toEqual([]);

    const selected = contextMenuTemplate(makeParams({ selectionText: "Agent Teams" }), opts);
    expectCleanSeparators(selected);
    expect(view(selected)).toEqual(["复制", "全选"]);
    expect(selected.map((i) => i.role)).toEqual(["copy", "selectAll"]);
  });

  it("shows link actions for http, https (including same-origin and GitHub) and mailto", () => {
    for (const url of [
      "https://agent.prophey.ai/projects/p1/threads/80",
      "https://github.com/touwaeriol/agent-teams/pull/1",
      "http://127.0.0.1:5173/sessions/new",
      "mailto:team@example.com",
    ]) {
      const { opts, spies } = makeOpts();
      const items = contextMenuTemplate(makeParams({ linkURL: url }), opts);
      expectCleanSeparators(items);
      expect(view(items)).toEqual(["复制链接", "在浏览器中打开"]);

      clickByLabel(items, "复制链接");
      expect(spies.copyText).toHaveBeenCalledWith(url);

      clickByLabel(items, "在浏览器中打开");
      expect(spies.openExternal).toHaveBeenCalledWith(url);
    }
  });

  it("shows no menu for dangerous or unsupported link schemes", () => {
    const { opts } = makeOpts({ devTools: false });
    for (const url of [
      "javascript:alert(1)",
      "file:///etc/passwd",
      "data:text/html,<script>alert(1)</script>",
      "vbscript:msgbox(1)",
      "agentteams://projects/p1",
      "about:blank",
    ]) {
      expect(contextMenuTemplate(makeParams({ linkURL: url }), opts)).toEqual([]);
    }
  });

  it("shows image actions and restricts Save / Copy Address by srcURL scheme", () => {
    const { opts, spies } = makeOpts();
    const httpImg = contextMenuTemplate(
      makeParams({ mediaType: "image", srcURL: "https://agent.prophey.ai/api/attachments/1.png", x: 120, y: 240 }),
      opts,
    );
    expectCleanSeparators(httpImg);
    expect(view(httpImg)).toEqual(["复制图片", "图片另存为…", "复制图片地址"]);

    clickByLabel(httpImg, "复制图片");
    expect(spies.copyImageAt).toHaveBeenCalledWith(120, 240);
    clickByLabel(httpImg, "图片另存为…");
    expect(spies.downloadURL).toHaveBeenCalledWith("https://agent.prophey.ai/api/attachments/1.png");
    clickByLabel(httpImg, "复制图片地址");
    expect(spies.copyText).toHaveBeenCalledWith("https://agent.prophey.ai/api/attachments/1.png");

    // data: and blob: allow copy image + save as, without copy image address
    for (const srcURL of ["data:image/png;base64,AAAA", "blob:https://agent.prophey.ai/123", "blob:null/123"]) {
      const items = contextMenuTemplate(makeParams({ mediaType: "image", srcURL }), opts);
      expect(view(items)).toEqual(["复制图片", "图片另存为…"]);
    }

    // file: and blob:file: never expose URL download/copy items
    for (const srcURL of ["file:///etc/passwd", "blob:file:///etc/passwd"]) {
      const items = contextMenuTemplate(makeParams({ mediaType: "image", srcURL }), opts);
      expect(view(items)).toEqual(["复制图片"]);
    }

    expect(contextMenuTemplate(makeParams({ mediaType: "image", srcURL: "" }), opts)).toEqual([]);
  });

  it("drops Copy Image in subframes (copyImageAt only hits the top frame) but keeps Save / Copy Address", () => {
    const params = makeParams({ mediaType: "image", srcURL: "https://deliverables.example/a.png" });
    expect(view(contextMenuTemplate(params, makeOpts().opts))).toEqual(["复制图片", "图片另存为…", "复制图片地址"]);
    expect(view(contextMenuTemplate(params, makeOpts({ inMainFrame: false }).opts))).toEqual(["图片另存为…", "复制图片地址"]);
    const dataImg = makeParams({ mediaType: "image", srcURL: "data:image/png;base64,AAAA" });
    expect(view(contextMenuTemplate(dataImg, makeOpts({ inMainFrame: false }).opts))).toEqual(["图片另存为…"]);
  });

  it("appends Inspect Element only in development builds", () => {
    const { opts: devOpts, spies } = makeOpts({ devTools: true });
    const blankDev = contextMenuTemplate(makeParams({ x: 33, y: 44 }), devOpts);
    expectCleanSeparators(blankDev);
    expect(view(blankDev)).toEqual(["检查元素"]);
    clickByLabel(blankDev, "检查元素");
    expect(spies.inspectElement).toHaveBeenCalledWith(33, 44);

    const linkDev = contextMenuTemplate(makeParams({ linkURL: "https://example.com" }), devOpts);
    expectCleanSeparators(linkDev);
    expect(view(linkDev)).toEqual(["复制链接", "在浏览器中打开", "---", "检查元素"]);

    const linkPackaged = contextMenuTemplate(makeParams({ linkURL: "https://example.com" }), makeOpts({ devTools: false }).opts);
    expect(view(linkPackaged)).not.toContain("检查元素");
  });

  it("separates combined sections cleanly without duplicate or edge separators", () => {
    const { opts } = makeOpts({ devTools: true });
    const combined = contextMenuTemplate(
      makeParams({
        selectionText: "logo",
        linkURL: "https://example.com",
        mediaType: "image",
        srcURL: "https://example.com/logo.png",
      }),
      opts,
    );
    expectCleanSeparators(combined);
    expect(view(combined)).toEqual([
      "复制",
      "全选",
      "---",
      "复制链接",
      "在浏览器中打开",
      "---",
      "复制图片",
      "图片另存为…",
      "复制图片地址",
      "---",
      "检查元素",
    ]);
  });
});

describe("trimSeparators", () => {
  const sep: MenuItemConstructorOptions = { type: "separator" };
  const item = (label: string): MenuItemConstructorOptions => ({ label });

  it("removes leading, trailing and consecutive separators", () => {
    expect(trimSeparators([])).toEqual([]);
    expect(trimSeparators([sep, sep])).toEqual([]);
    expect(view(trimSeparators([sep, sep, item("A"), sep, sep, sep, item("B"), sep]))).toEqual(["A", "---", "B"]);
  });
});

describe("validateContextTarget", () => {
  const app = "https://agent.prophey.ai";
  const page = "https://agent.prophey.ai/projects/p1";

  it("accepts same-origin message, thread and deliverable targets and caps message text", () => {
    expect(validateContextTarget({ kind: "message", text: "  hello\n\n  " }, page, app)).toEqual({
      kind: "message",
      text: "  hello",
    });
    expect(validateContextTarget({ kind: "message", text: "a".repeat(MAX_CONTEXT_TEXT + 50), url: `${app}/projects/p1?msg=9` }, page, app)).toEqual({
      kind: "message",
      text: "a".repeat(MAX_CONTEXT_TEXT),
      url: `${app}/projects/p1?msg=9`,
    });
    expect(
      validateContextTarget(
        { kind: "thread", url: `${app}/projects/p1/threads/80`, openUrl: `${app}/projects/p1/threads/80/full` },
        page,
        app,
      ),
    ).toEqual({
      kind: "thread",
      url: `${app}/projects/p1/threads/80`,
      openUrl: `${app}/projects/p1/threads/80/full`,
    });
    expect(validateContextTarget({ kind: "deliverable", url: `${app}/projects/p1/deliverables/dl_1` }, page, app)).toEqual({
      kind: "deliverable",
      url: `${app}/projects/p1/deliverables/dl_1`,
    });
  });

  it("rejects foreign senders, cross-origin URLs, unknown kinds and empty targets", () => {
    const validThread = { kind: "thread", url: `${app}/projects/p1/threads/80` };
    expect(validateContextTarget(validThread, "file:///app/connect/index.html", app)).toBeNull();
    expect(validateContextTarget(validThread, "https://github.com/login", app)).toBeNull();
    expect(validateContextTarget(validThread, page, "")).toBeNull();

    expect(validateContextTarget({ kind: "thread", url: "https://evil.example/threads/80" }, page, app)).toBeNull();
    expect(
      validateContextTarget(
        { kind: "thread", url: `${app}/projects/p1/threads/80`, openUrl: "https://evil.example/full" },
        page,
        app,
      ),
    ).toBeNull();
    expect(validateContextTarget({ kind: "message", text: "hi", url: "javascript:alert(1)" }, page, app)).toBeNull();
    expect(validateContextTarget({ kind: "message", text: "   " }, page, app)).toBeNull();
    expect(validateContextTarget({ kind: "deliverable" }, page, app)).toBeNull();
    expect(validateContextTarget(null, page, app)).toBeNull();
  });
});

describe("business context menu items", () => {
  const app = "https://agent.prophey.ai";

  it("places message actions ahead of generic selection/link items, omitting 复制消息 without body or 复制消息链接 without url", () => {
    const { opts, spies } = makeOpts();
    const withUrl = contextMenuTemplate(
      makeParams({ selectionText: "部分文字", linkURL: "https://github.com/touwaeriol/agent-teams" }),
      {
        ...opts,
        target: { kind: "message", text: "完整消息正文", url: `${app}/projects/p1?msg=42` },
      },
    );
    expectCleanSeparators(withUrl);
    expect(view(withUrl)).toEqual([
      "复制消息",
      "复制消息链接",
      "---",
      "复制",
      "全选",
      "---",
      "复制链接地址",
      "在浏览器中打开链接地址",
    ]);
    clickByLabel(withUrl, "复制消息");
    expect(spies.copyText).toHaveBeenCalledWith("完整消息正文");
    clickByLabel(withUrl, "复制消息链接");
    expect(spies.copyText).toHaveBeenCalledWith(`${app}/projects/p1?msg=42`);

    const withoutUrl = contextMenuTemplate(makeParams(), {
      ...opts,
      target: { kind: "message", text: "讨论串消息" },
    });
    expect(view(withoutUrl)).toEqual(["复制消息"]);

    // Image-only / bodyless message: no 复制消息, only 复制消息链接 when url exists
    const noBodyTarget = validateContextTarget({ kind: "message", url: `${app}/projects/p1?msg=99` }, `${app}/projects/p1`, app);
    expect(noBodyTarget).toEqual({ kind: "message", text: "", url: `${app}/projects/p1?msg=99` });
    const noBodyItems = contextMenuTemplate(makeParams(), { ...opts, target: noBodyTarget });
    expect(view(noBodyItems)).toEqual(["复制消息链接"]);
    expect(validateContextTarget({ kind: "message" }, `${app}/projects/p1`, app)).toBeNull();
  });

  it("offers thread actions (preferring openUrl for new window) and deduplicates identical RouterLink URLs", () => {
    const { opts, spies } = makeOpts();
    const url = `${app}/projects/p1/threads/80`;
    const openUrl = `${app}/projects/p1/threads/80/full`;
    const items = contextMenuTemplate(makeParams({ linkURL: url }), {
      ...opts,
      target: { kind: "thread", url, openUrl },
    });
    expectCleanSeparators(items);
    expect(view(items)).toEqual(["在新窗口中打开", "复制讨论串链接", "在浏览器中打开"]);

    clickByLabel(items, "在新窗口中打开");
    expect(spies.openInNewWindow).toHaveBeenCalledWith(openUrl);
    clickByLabel(items, "复制讨论串链接");
    expect(spies.copyText).toHaveBeenCalledWith(url);
    clickByLabel(items, "在浏览器中打开");
    expect(spies.openExternal).toHaveBeenCalledWith(url);

    // A distinct nested link inside a thread row (e.g. /deliverables tag) uses distinct link-address labels
    const nestedLink = contextMenuTemplate(makeParams({ linkURL: `${url}/deliverables` }), {
      ...opts,
      target: { kind: "thread", url, openUrl },
    });
    expectCleanSeparators(nestedLink);
    expect(view(nestedLink)).toEqual([
      "在新窗口中打开",
      "复制讨论串链接",
      "在浏览器中打开",
      "---",
      "复制链接地址",
      "在浏览器中打开链接地址",
    ]);
  });

  it("offers deliverable actions, deduplicates hosted RouterLink URLs, and distinguishes external-link deliverables", () => {
    const { opts, spies } = makeOpts({ devTools: true });
    const url = `${app}/projects/p1/deliverables/dl_1`;
    const items = contextMenuTemplate(makeParams({ linkURL: url }), {
      ...opts,
      target: { kind: "deliverable", url },
    });
    expectCleanSeparators(items);
    expect(view(items)).toEqual(["在新窗口中打开", "复制链接", "在浏览器中打开", "---", "检查元素"]);

    clickByLabel(items, "在新窗口中打开");
    expect(spies.openInNewWindow).toHaveBeenCalledWith(url);
    clickByLabel(items, "复制链接");
    expect(spies.copyText).toHaveBeenCalledWith(url);
    clickByLabel(items, "在浏览器中打开");
    expect(spies.openExternal).toHaveBeenCalledWith(url);

    // Non-hosted deliverable (<a href="https://figma.com/...">): distinguishes deliverable link vs external href
    const extHref = "https://figma.com/file/abc";
    const extSpies = makeOpts();
    const extItems = contextMenuTemplate(makeParams({ linkURL: extHref }), {
      ...extSpies.opts,
      target: { kind: "deliverable", url },
    });
    expectCleanSeparators(extItems);
    expect(view(extItems)).toEqual([
      "在新窗口中打开",
      "复制链接",
      "在浏览器中打开",
      "---",
      "复制链接地址",
      "在浏览器中打开链接地址",
    ]);
    clickByLabel(extItems, "复制链接");
    expect(extSpies.spies.copyText).toHaveBeenCalledWith(url);
    clickByLabel(extItems, "复制链接地址");
    expect(extSpies.spies.copyText).toHaveBeenCalledWith(extHref);
    clickByLabel(extItems, "在浏览器中打开链接地址");
    expect(extSpies.spies.openExternal).toHaveBeenCalledWith(extHref);
  });
});
