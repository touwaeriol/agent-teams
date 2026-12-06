import { describe, expect, it, vi } from "vitest";
import {
  MAX_BADGE,
  MAX_BODY,
  MAX_TAG,
  MAX_TITLE,
  createNotificationCenter,
  deviceId,
  isSitePath,
  newDeviceId,
  normalizeBadgeCount,
  normalizeDevice,
  openAction,
  validateNotificationPayload,
  type DeviceState,
  type NativeNotification,
} from "./notifications";

const ui = "app://bundle";
const ok = { tag: "thread:12", title: "组长", body: "需要你确认", url: "/projects/p1/threads/12?card=q1" };

describe("validateNotificationPayload", () => {
  it.each(["/projects/p1?card=q1", "/projects/p1/threads/12?msg=42", "/", "/sessions/s1#bottom"])("accepts %s", (url) =>
    expect(validateNotificationPayload({ ...ok, url }, ui)).toBe(true),
  );

  it("accepts an empty body and works on a dev http origin", () => {
    expect(validateNotificationPayload({ ...ok, body: "" }, ui)).toBe(true);
    expect(validateNotificationPayload(ok, "http://localhost:5173")).toBe(true);
  });

  it.each([
    ["absolute URL", { ...ok, url: "https://evil.com/x" }],
    ["protocol-relative", { ...ok, url: "//evil.com" }],
    ["backslash host", { ...ok, url: "/\\evil" }],
    ["backslash inside", { ...ok, url: "/a\\b" }],
    ["relative path", { ...ok, url: "projects/p1" }],
    ["javascript:", { ...ok, url: "javascript:alert(1)" }],
    ["newline", { ...ok, url: "/projects/\nx" }],
    ["tab", { ...ok, url: "/projects/\tx" }],
    ["NUL", { ...ok, url: "/projects/\u0000" }],
    ["DEL", { ...ok, url: "/projects/\u007f" }],
    ["empty tag", { ...ok, tag: "" }],
    ["empty title", { ...ok, title: "" }],
    ["long tag", { ...ok, tag: "t".repeat(MAX_TAG + 1) }],
    ["long title", { ...ok, title: "t".repeat(MAX_TITLE + 1) }],
    ["long body", { ...ok, body: "b".repeat(MAX_BODY + 1) }],
    ["non-string body", { ...ok, body: 3 }],
    ["missing url", { tag: "t", title: "t", body: "" }],
    ["null", null],
    ["string", "hello"],
  ])("rejects %s", (_name, raw) => expect(validateNotificationPayload(raw, ui)).toBe(false));

  it("accepts fields at their limits", () => {
    expect(validateNotificationPayload({ ...ok, tag: "t".repeat(MAX_TAG), title: "t".repeat(MAX_TITLE), body: "b".repeat(MAX_BODY) }, ui)).toBe(true);
  });

  it("isSitePath rejects non-strings", () => expect(isSitePath(42, ui)).toBe(false));
});

describe("normalizeBadgeCount", () => {
  it.each([
    [3, 3],
    [0, 0],
    [2.7, 2],
    [-5, 0],
    [MAX_BADGE + 1, MAX_BADGE],
    [Number.NaN, 0],
    [Number.POSITIVE_INFINITY, 0],
    ["4", 0],
    [null, 0],
    [undefined, 0],
  ])("%s → %s", (raw, want) => expect(normalizeBadgeCount(raw)).toBe(want));
});

class FakeNotification implements NativeNotification {
  listeners: Record<string, (() => void)[]> = {};
  shown = 0;
  closed = 0;
  constructor(public options: { title: string; body: string }) {}
  on(event: string, fn: () => void) {
    (this.listeners[event] ??= []).push(fn);
  }
  emit(event: string) {
    for (const fn of this.listeners[event] ?? []) fn();
  }
  show() {
    this.shown++;
  }
  close() {
    this.closed++;
    this.emit("close"); // Electron fires "close" when closed programmatically
  }
}

function setup(supported = true) {
  const created: FakeNotification[] = [];
  const onOpen = vi.fn();
  const center = createNotificationCenter(
    {
      isSupported: () => supported,
      create: (o) => {
        const n = new FakeNotification(o);
        created.push(n);
        return n;
      },
    },
    onOpen,
  );
  return { center, created, onOpen };
}

describe("createNotificationCenter", () => {
  it("shows a native notification with title and body", () => {
    const { center, created } = setup();
    expect(center.show(ok)).toBe(true);
    expect(created).toHaveLength(1);
    expect(created[0]!.options).toEqual({ title: ok.title, body: ok.body });
    expect(created[0]!.shown).toBe(1);
    expect(center.size()).toBe(1);
  });

  it("does nothing when notifications are unsupported", () => {
    const { center, created } = setup(false);
    expect(center.show(ok)).toBe(false);
    expect(created).toHaveLength(0);
  });

  it("replaces the notification with the same tag and keeps the new one", () => {
    const { center, created } = setup();
    center.show(ok);
    center.show({ ...ok, body: "新消息" });
    expect(created[0]!.closed).toBe(1);
    expect(created[1]!.closed).toBe(0);
    expect(center.size()).toBe(1);
    center.dismiss(ok.tag);
    expect(created[1]!.closed).toBe(1);
    expect(center.size()).toBe(0);
  });

  it("keeps notifications with different tags apart", () => {
    const { center, created } = setup();
    center.show(ok);
    center.show({ ...ok, tag: "thread:13" });
    center.dismiss("thread:13");
    expect(created[0]!.closed).toBe(0);
    expect(created[1]!.closed).toBe(1);
    expect(center.size()).toBe(1);
  });

  it("dismiss ignores unknown and invalid tags", () => {
    const { center, created } = setup();
    center.show(ok);
    center.dismiss("other");
    center.dismiss("");
    center.dismiss(42);
    center.dismiss("t".repeat(MAX_TAG + 1));
    expect(created[0]!.closed).toBe(0);
  });

  it("a click opens the notification's url and forgets it", () => {
    const { center, created, onOpen } = setup();
    center.show(ok);
    created[0]!.emit("click");
    expect(onOpen).toHaveBeenCalledWith(ok.url);
    expect(center.size()).toBe(0);
    center.dismiss(ok.tag);
    expect(created[0]!.closed).toBe(0);
  });

  it("a notification closed by the user is forgotten", () => {
    const { center, created } = setup();
    center.show(ok);
    created[0]!.emit("close");
    expect(center.size()).toBe(0);
  });

  it("clearAll closes everything (sign-out, server switch)", () => {
    const { center, created } = setup();
    center.show(ok);
    center.show({ ...ok, tag: "thread:13" });
    center.clearAll();
    expect(created.map((n) => n.closed)).toEqual([1, 1]);
    expect(center.size()).toBe(0);
  });
});

describe("openAction", () => {
  const url = `${ui}/projects/p1?card=q1#x`;
  it("navigates in the SPA when it is already loaded", () =>
    expect(openAction(url, `${ui}/projects`, ui)).toEqual({ kind: "navigate", path: "/projects/p1?card=q1#x" }));

  it.each([
    ["no window", undefined],
    ["blank window", ""],
    ["offline page", "file:///app/connect/offline.html"],
    ["another origin", "https://github.com/login"],
  ])("loads the page when %s", (_name, current) => expect(openAction(url, current, ui)).toEqual({ kind: "load", url }));

  it("never navigates to a foreign url", () =>
    expect(openAction("https://evil.com/x", `${ui}/`, ui)).toEqual({ kind: "load", url: "https://evil.com/x" }));
});

describe("deviceId", () => {
  const memoryStore = (initial: unknown = null) => {
    let value = normalizeDevice(initial);
    return {
      load: () => value,
      save: (v: unknown): DeviceState => (value = normalizeDevice(v)),
    };
  };

  it("creates a dtk_ id once and keeps it", () => {
    const store = memoryStore();
    const id = deviceId(store);
    expect(id).toMatch(/^dtk_[0-9a-f]{32}$/);
    expect(deviceId(store)).toBe(id);
    expect(store.load().id).toBe(id);
  });

  it("reuses a stored id", () => {
    const id = `dtk_${"a".repeat(32)}`;
    expect(deviceId(memoryStore({ id }), () => "unused")).toBe(id);
  });

  it("replaces a malformed stored id", () => {
    const store = memoryStore({ id: "dtk_nothex" });
    expect(deviceId(store)).toMatch(/^dtk_[0-9a-f]{32}$/);
  });

  it("generates distinct ids", () => expect(newDeviceId()).not.toBe(newDeviceId()));

  it.each([null, {}, { id: 3 }, { id: "abc" }, { id: `dtk_${"A".repeat(32)}` }])("normalizeDevice(%j) has no id", (raw) =>
    expect(normalizeDevice(raw)).toEqual({ id: null }),
  );
});
