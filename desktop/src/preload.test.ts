import { beforeAll, describe, expect, it, vi } from "vitest";
import { MAX_CONTEXT_TEXT } from "./contextMenu";

const send = vi.fn();
vi.mock("electron", () => ({
  contextBridge: { exposeInMainWorld: vi.fn() },
  ipcRenderer: { send, invoke: vi.fn() },
}));

class FakeElement {
  constructor(
    private attrs: Record<string, string>,
    public innerText = "",
    private body: FakeElement | null = null,
  ) {}
  closest(sel: string) {
    return sel === "[data-ctx]" && "data-ctx" in this.attrs ? this : null;
  }
  getAttribute(name: string) {
    return this.attrs[name] ?? null;
  }
  querySelector(sel: string) {
    return sel === "[data-ctx-body]" ? this.body : null;
  }
}

let onContextMenu: ((e: { target: unknown }) => void) | undefined;
let captured = false;

beforeAll(async () => {
  Object.assign(globalThis, {
    Element: FakeElement,
    location: { protocol: "https:", origin: "https://agent.prophey.ai" },
    document: {
      addEventListener: (type: string, fn: (e: { target: unknown }) => void, useCapture?: boolean) => {
        if (type === "contextmenu") {
          onContextMenu = fn;
          captured = Boolean(useCapture);
        }
      },
    },
  });
  await import("./preload");
});

describe("preload contextmenu capture", () => {
  it("does not fall back to outer bubble innerText when [data-ctx-body] is absent", () => {
    expect(captured).toBe(true);
    send.mockClear();
    const msgWithoutBody = new FakeElement(
      { "data-ctx": "message", "data-ctx-url": "/projects/p1?msg=7" },
      "已从项目对话转发 1 条消息",
      null,
    );
    onContextMenu!({ target: msgWithoutBody });
    expect(send).toHaveBeenCalledWith("host:context-target", {
      kind: "message",
      url: "https://agent.prophey.ai/projects/p1?msg=7",
      openUrl: undefined,
      text: undefined,
    });
  });

  it("reads [data-ctx-body] innerText and caps at MAX_CONTEXT_TEXT", () => {
    send.mockClear();
    const body = new FakeElement({ "data-ctx-body": "" }, "z".repeat(MAX_CONTEXT_TEXT + 200));
    const msgWithBody = new FakeElement({ "data-ctx": "message" }, "leader · 09:00\nignored", body);
    onContextMenu!({ target: msgWithBody });
    expect(send).toHaveBeenCalledWith("host:context-target", {
      kind: "message",
      url: undefined,
      openUrl: undefined,
      text: "z".repeat(MAX_CONTEXT_TEXT),
    });
  });
});
