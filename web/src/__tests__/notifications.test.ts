// @vitest-environment jsdom
// System notifications on this device (lib/notifications.ts): frames routed to the desktop shell, the iOS app,
// a browser's Notification or the in-page banner; skipped while the user looks at the page (tests always show);
// take-backs and badges; the VAPID key bytes, device names and the stream hand-off.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { NotificationEventFrame } from "@/api/views";
import {
  banners,
  browserName,
  createNotifier,
  desktopName,
  deviceKind,
  emitNotification,
  onNotificationFrame,
  samePlace,
  urlBase64ToUint8Array,
  webPushInput,
  type NotifierEnv,
} from "@/lib/notifications";

const send = (patch: Partial<NotificationEventFrame> = {}): NotificationEventFrame => ({
  op: "send",
  id: "n1",
  tag: "q-1",
  kind: "question",
  title: "需要你决定",
  body: "选 A 还是 B",
  url: "/projects/p1/threads/3?card=q1",
  unread_total: 2,
  ...patch,
});

class FakeNotification {
  static permission: NotificationPermission = "granted";
  static made: FakeNotification[] = [];
  onclick: (() => void) | null = null;
  close = vi.fn();
  constructor(
    public title: string,
    public options: NotificationOptions,
  ) {
    FakeNotification.made.push(this);
  }
}

function env(patch: Partial<NotifierEnv> = {}): NotifierEnv {
  return {
    kind: "web",
    hostPermission: () => undefined,
    Notification: FakeNotification as unknown as typeof Notification,
    webPushOn: () => false,
    focused: () => false,
    currentPath: () => "/projects/p1",
    navigate: vi.fn(),
    appBadge: vi.fn(),
    ...patch,
  };
}

beforeEach(() => {
  FakeNotification.permission = "granted";
  FakeNotification.made = [];
  banners.value = [];
});

describe("urlBase64ToUint8Array", () => {
  it("decodes base64url without padding", () => {
    expect([...urlBase64ToUint8Array("AQID-_8")]).toEqual([1, 2, 3, 251, 255]);
    expect([...urlBase64ToUint8Array("AA")]).toEqual([0]);
  });
});

describe("desktop", () => {
  it("shows through the shell and sets the badge; dismiss takes it back", () => {
    const desktop = { showNotification: vi.fn(async () => true), setBadgeCount: vi.fn(async () => {}), dismissNotification: vi.fn(async () => {}) };
    const notify = createNotifier(env({ kind: "desktop", desktop }));
    notify(send());
    expect(desktop.showNotification).toHaveBeenCalledWith({ tag: "q-1", title: "需要你决定", body: "选 A 还是 B", url: "/projects/p1/threads/3?card=q1" });
    expect(desktop.setBadgeCount).toHaveBeenCalledWith(2);
    notify({ op: "dismiss", tag: "q-1", unread_total: 1 });
    expect(desktop.dismissNotification).toHaveBeenCalledWith("q-1");
    expect(desktop.setBadgeCount).toHaveBeenLastCalledWith(1);
    notify({ op: "badge", unread_total: 0 });
    expect(desktop.setBadgeCount).toHaveBeenLastCalledWith(0);
  });

  it("falls back to the page's Notification on an older shell", () => {
    createNotifier(env({ kind: "desktop", desktop: {} }))(send());
    expect(FakeNotification.made).toHaveLength(1);
  });
});

describe("iOS app", () => {
  it("leaves showing to APNs when allowed, syncs the badge and take-backs", () => {
    const host = { syncNotifications: vi.fn(async () => {}) };
    const notify = createNotifier(env({ kind: "ios", host, hostPermission: () => "granted" }));
    notify(send());
    expect(banners.value).toEqual([]);
    expect(host.syncNotifications).toHaveBeenCalledWith({ badge: 2 });
    notify({ op: "dismiss", tag: "q-1", unread_total: 1 });
    expect(host.syncNotifications).toHaveBeenLastCalledWith({ dismissTag: "q-1", badge: 1 });
  });

  it("shows the banner while notifications are not allowed", () => {
    createNotifier(env({ kind: "ios", host: {}, hostPermission: () => "prompt" }))(send());
    expect(banners.value).toEqual([{ tag: "q-1", title: "需要你决定", body: "选 A 还是 B", url: "/projects/p1/threads/3?card=q1", canAsk: true }]);
  });
});

describe("browser", () => {
  it("creates one Notification per tag (replacing the older one), opens its page on click", () => {
    const navigate = vi.fn();
    const focus = vi.spyOn(window, "focus").mockImplementation(() => {});
    const notify = createNotifier(env({ navigate }));
    notify(send());
    notify(send({ id: "n2", body: "更新" }));
    const [first, second] = FakeNotification.made;
    expect(first.close).toHaveBeenCalled();
    expect(second.options).toEqual({ body: "更新", tag: "q-1" });
    second.onclick!();
    expect(focus).toHaveBeenCalled();
    expect(navigate).toHaveBeenCalledWith("/projects/p1/threads/3?card=q1");
    expect(second.close).toHaveBeenCalled();
    notify({ op: "dismiss", tag: "q-1", unread_total: 0 });
    expect(second.close).toHaveBeenCalledTimes(2);
  });

  it("leaves it to the service worker while Web Push is on", () => {
    createNotifier(env({ webPushOn: () => true }))(send());
    expect(FakeNotification.made).toEqual([]);
    expect(banners.value).toEqual([]);
  });

  it("draws the banner without permission (offering to ask only while the browser can)", () => {
    FakeNotification.permission = "default";
    const notify = createNotifier(env());
    notify(send());
    expect(banners.value[0]).toMatchObject({ tag: "q-1", canAsk: true });
    FakeNotification.permission = "denied";
    notify(send({ id: "n2", tag: "q-2" }));
    expect(banners.value.map((b) => [b.tag, b.canAsk])).toEqual([
      ["q-2", false],
      ["q-1", true],
    ]);
    notify({ op: "dismiss", tag: "q-1" });
    expect(banners.value.map((b) => b.tag)).toEqual(["q-2"]);
  });

  it("drops a frame replayed after a reconnect", () => {
    const notify = createNotifier(env());
    notify(send());
    notify(send());
    expect(FakeNotification.made).toHaveLength(1);
  });

  it("skips the alert while the user looks at that conversation, but always shows a test", () => {
    const notify = createNotifier(env({ focused: () => true, currentPath: () => "/projects/p1/threads/3" }));
    notify(send());
    expect(FakeNotification.made).toEqual([]);
    notify(send({ id: "t1", kind: "test", tag: "test" }));
    expect(FakeNotification.made).toHaveLength(1);
    createNotifier(env({ focused: () => false, currentPath: () => "/projects/p1/threads/3" }))(send({ id: "n3" }));
    expect(FakeNotification.made).toHaveLength(2);
  });

  it("moves the app badge", () => {
    const appBadge = vi.fn();
    createNotifier(env({ appBadge }))({ op: "badge", unread_total: 4 });
    expect(appBadge).toHaveBeenCalledWith(4);
  });
});

describe("helpers", () => {
  afterEach(() => {
    delete (window as { agentTeamsDesktop?: unknown }).agentTeamsDesktop;
    delete (window as { agentTeamsHost?: unknown }).agentTeamsHost;
  });

  it("tells the client apart", () => {
    expect(deviceKind()).toBe("web");
    (window as { agentTeamsHost?: unknown }).agentTeamsHost = { pushStatus: async () => ({ supported: true, permission: "granted" }) };
    expect(deviceKind()).toBe("ios");
    (window as { agentTeamsDesktop?: unknown }).agentTeamsDesktop = {};
    expect(deviceKind()).toBe("desktop");
  });

  it("compares paths only", () => {
    expect(samePlace("/projects/p1/threads/3", "/projects/p1/threads/3?card=review")).toBe(true);
    expect(samePlace("/projects/p1", "/projects/p1/threads/3")).toBe(false);
    expect(samePlace("/projects/p1", undefined)).toBe(false);
  });

  it("names devices", () => {
    expect(browserName("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 Chrome/131.0 Safari/537.36")).toBe("Chrome · macOS");
    expect(browserName("Mozilla/5.0 (Windows NT 10.0) Chrome/131.0 Safari/537.36 Edg/131.0")).toBe("Edge · Windows");
    expect(desktopName("darwin")).toBe("Agent Teams Desktop · macOS");
    expect(desktopName()).toBe("Agent Teams Desktop");
  });

  it("turns a subscription into the device body", () => {
    const sub = (keys?: Record<string, string>) => ({ toJSON: () => ({ endpoint: "https://push.example/1", keys }) }) as unknown as PushSubscription;
    expect(webPushInput(sub({ p256dh: "k", auth: "a" }), "Chrome")).toEqual({
      platform: "web",
      device_name: "Chrome",
      web_push: { endpoint: "https://push.example/1", p256dh: "k", auth: "a" },
    });
    expect(webPushInput(sub(), "Chrome")).toBeNull();
  });

  it("hands the stream's frames to the listeners", () => {
    const got = vi.fn();
    const stop = onNotificationFrame(got);
    emitNotification(send());
    stop();
    emitNotification(send());
    expect(got).toHaveBeenCalledTimes(1);
  });
});
