// @vitest-environment jsdom
// System notifications on this device (lib/notifications.ts): frames routed to the desktop shell, the iOS app,
// a browser's Notification in the background; an in-app card (env.inApp) in front, or where the device may not notify;
// nothing while the user looks at the page (tests always go to the system);
// take-backs and badges; the VAPID key bytes, device names and the stream hand-off.
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { NotificationEventFrame } from "@/api/views";
import {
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
    inApp: { show: vi.fn(), close: vi.fn() },
    ...patch,
  };
}

beforeEach(() => {
  FakeNotification.permission = "granted";
  FakeNotification.made = [];
});

const HINT = { tag: "q-1", title: "需要你决定", body: "选 A 还是 B", url: "/projects/p1/threads/3?card=q1" };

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
    const e = env({ kind: "ios", host, hostPermission: () => "granted" });
    const notify = createNotifier(e);
    notify(send());
    expect(e.inApp.show).not.toHaveBeenCalled();
    expect(host.syncNotifications).toHaveBeenCalledWith({ badge: 2 });
    notify({ op: "dismiss", tag: "q-1", unread_total: 1 });
    expect(host.syncNotifications).toHaveBeenLastCalledWith({ dismissTag: "q-1", badge: 1 });
  });

  it("sets the badge from a stream's opening badge frame (0 clears it, the host also clears the delivered ones)", () => {
    const host = { syncNotifications: vi.fn(async () => {}) };
    const notify = createNotifier(env({ kind: "ios", host, hostPermission: () => "granted" }));
    notify({ op: "badge", tag: "badge", unread_total: 0 });
    expect(host.syncNotifications).toHaveBeenLastCalledWith({ badge: 0 });
  });

  it("hands it to the in-app cards while notifications are not allowed (they merge one tag)", () => {
    const e = env({ kind: "ios", host: {}, hostPermission: () => "prompt" });
    const notify = createNotifier(e);
    notify(send());
    notify(send({ id: "n2", body: "更新" }));
    expect(e.inApp.show).toHaveBeenCalledTimes(2);
    expect(e.inApp.show).toHaveBeenNthCalledWith(1, HINT);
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
    const e = env({ webPushOn: () => true });
    createNotifier(e)(send());
    expect(FakeNotification.made).toEqual([]);
    expect(e.inApp.show).not.toHaveBeenCalled();
  });

  it("hands it to the in-app cards without permission; a take-back closes the card", () => {
    FakeNotification.permission = "default";
    const e = env();
    const notify = createNotifier(e);
    notify(send());
    expect(e.inApp.show).toHaveBeenCalledExactlyOnceWith(HINT);
    FakeNotification.permission = "denied";
    notify(send({ id: "n3", tag: "q-2" }));
    expect(vi.mocked(e.inApp.show).mock.calls.map(([n]) => n.tag)).toEqual(["q-1", "q-2"]);
    notify({ op: "dismiss", tag: "q-1" });
    expect(e.inApp.close).toHaveBeenCalledWith("q-1");
    expect(FakeNotification.made).toEqual([]);
  });

  it("does not hint once the browser may notify", () => {
    const e = env();
    createNotifier(e)(send());
    expect(e.inApp.show).not.toHaveBeenCalled();
    expect(FakeNotification.made).toHaveLength(1);
  });

  it("drops a frame replayed after a reconnect", () => {
    const notify = createNotifier(env());
    notify(send());
    notify(send());
    expect(FakeNotification.made).toHaveLength(1);
  });

  it("in front: an in-app card instead of the system notification, none on the page looked at; a test goes to the system", () => {
    const e = env({ focused: () => true, currentPath: () => "/projects/p1/threads/3" });
    const notify = createNotifier(e);
    notify(send());
    expect(e.inApp.show).not.toHaveBeenCalled();
    notify(send({ id: "n2", tag: "q-9", url: "/projects/p1/threads/9" }));
    expect(e.inApp.show).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ tag: "q-9" }));
    expect(FakeNotification.made).toEqual([]);
    notify(send({ id: "t1", kind: "test", tag: "test" }));
    expect(FakeNotification.made).toHaveLength(1);
    expect(e.inApp.show).toHaveBeenCalledTimes(1);
  });

  it("in the background: the system notification only, even on the page last looked at", () => {
    const e = env({ focused: () => false, currentPath: () => "/projects/p1/threads/3" });
    createNotifier(e)(send());
    expect(FakeNotification.made).toHaveLength(1);
    expect(e.inApp.show).not.toHaveBeenCalled();
  });

  it.each(["desktop", "ios"] as const)("in front on %s: an in-app card, no system notification", (kind) => {
    const desktop = { showNotification: vi.fn(async () => true) };
    const e = env({ kind, desktop, host: {}, hostPermission: () => "granted", focused: () => true });
    createNotifier(e)(send());
    expect(e.inApp.show).toHaveBeenCalledExactlyOnceWith(HINT);
    expect(desktop.showNotification).not.toHaveBeenCalled();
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
