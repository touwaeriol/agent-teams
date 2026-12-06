import { beforeAll, describe, expect, it, vi } from "vitest";
import { MAX_CONTEXT_TEXT } from "./contextMenu";

const { send, invoke, on, removeListener, exposed } = vi.hoisted(() => ({
  send: vi.fn(),
  invoke: vi.fn(),
  on: vi.fn(),
  removeListener: vi.fn(),
  exposed: {} as Record<string, Record<string, unknown>>,
}));
vi.mock("electron", () => ({
  contextBridge: { exposeInMainWorld: (name: string, api: Record<string, unknown>) => (exposed[name] = api) },
  ipcRenderer: { send, invoke, on, removeListener },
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

describe("preload agentTeamsDesktop.copyImage", () => {
  it("is offered to the site and hands the PNG bytes to main over host:copy-image", async () => {
    const copyImage = exposed.agentTeamsDesktop?.copyImage as ((png: Uint8Array) => Promise<boolean>) | undefined;
    expect(copyImage).toBeTypeOf("function");
    invoke.mockResolvedValueOnce(true);
    const png = new Uint8Array([1, 2, 3]);
    await expect(copyImage!(png)).resolves.toBe(true);
    expect(invoke).toHaveBeenCalledWith("host:copy-image", png);
    expect(exposed.agentTeamsHost).toBeUndefined();
  });
});

describe("preload agentTeamsDesktop notifications", () => {
  const api = () => exposed.agentTeamsDesktop as Record<string, (...args: unknown[]) => unknown>;

  it.each([
    ["deviceId", [], "host:desktop-device-id", []],
    ["showNotification", [{ tag: "t", title: "a", body: "b", url: "/x" }], "host:notify-show", [{ tag: "t", title: "a", body: "b", url: "/x" }]],
    ["dismissNotification", ["t"], "host:notify-dismiss", ["t"]],
    ["setBadgeCount", [3], "host:notify-badge", [3]],
  ])("%s invokes its channel", async (name, args, channel, sent) => {
    invoke.mockClear();
    invoke.mockResolvedValueOnce("r");
    await expect(api()[name]!(...args)).resolves.toBe("r");
    expect(invoke).toHaveBeenCalledWith(channel, ...sent);
  });

  it("onNavigate passes only string urls and unsubscribes the same listener", () => {
    on.mockClear();
    const fn = vi.fn();
    const off = api().onNavigate!(fn) as () => void;
    expect(on).toHaveBeenCalledWith("host:navigate", expect.any(Function));
    const listener = on.mock.calls[0]![1] as (e: unknown, url: unknown) => void;
    listener({}, "/projects/p1?msg=42");
    listener({}, 42);
    expect(fn).toHaveBeenCalledTimes(1);
    expect(fn).toHaveBeenCalledWith("/projects/p1?msg=42");
    off();
    expect(removeListener).toHaveBeenCalledWith("host:navigate", listener);
  });
});
