// System notifications on this device: the user stream's `notification` frames (send / dismiss / badge) shown
// the way this client can — the desktop shell's native notifications, the iOS app's APNs (plus its badge), a
// browser's Web Push service worker (public/sw.js) or `new Notification()`, and an in-page toast (env.inApp) when
// the device was not allowed to notify. NotificationRuntime.vue wires it to the router and the stream.
import { ref } from "vue";
import type { NotificationEventFrame, PushDeviceInput } from "@/api/views";
import { desktopBridge, type DesktopBridge } from "./desktop";
import { nativeHost, type NativeHost, type PushPermission } from "./host";
import { isNativeClient } from "./runtimeOrigin";

/** The browser's opt-out of Web Push on this device (停用本机推送), so sign-in does not subscribe it again. */
export const WEB_PUSH_OFF = "at:web-push-off";
export const SW_URL = "/sw.js";
/** Frame ids remembered against a replayed stream (resume after a reconnect). */
const RECENT_IDS = 200;

type Listener = (f: NotificationEventFrame) => void;
const listeners = new Set<Listener>();

/** The user stream hands its `notification` frames here (api/sse.ts). */
export function emitNotification(f: NotificationEventFrame) {
  listeners.forEach((fn) => fn(f));
}

export function onNotificationFrame(fn: Listener): () => void {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

/** Which client this page runs in, for showing notifications and registering the device. */
export type DeviceKind = "desktop" | "ios" | "web";

export function deviceKind(win: Window = window): DeviceKind {
  if (desktopBridge(win)) return "desktop";
  return nativeHost(win)?.pushStatus ? "ios" : "web";
}

/** One notification as this device shows it: 去处理 / a click opens `url`. */
export interface Shown {
  tag: string;
  title: string;
  body: string;
  url: string;
}

/** Web Push is subscribed and registered on this browser: the service worker shows the notifications. */
export const webPushOn = ref(false);

/** VAPID public key (base64url) → the bytes PushManager.subscribe takes. */
export function urlBase64ToUint8Array(base64: string): Uint8Array<ArrayBuffer> {
  const b64 = (base64 + "=".repeat((4 - (base64.length % 4)) % 4)).replace(/-/g, "+").replace(/_/g, "/");
  return Uint8Array.from(atob(b64), (c) => c.charCodeAt(0));
}

export const notificationSupported = (win: Window = window) => "Notification" in win;

/** Web Push needs a service worker on the site's own origin: not inside the bundled desktop / mobile clients. */
export const webPushSupported = (win: Window = window) =>
  !isNativeClient() && "serviceWorker" in win.navigator && "PushManager" in win && notificationSupported(win);

export const browserPermission = (win: Window = window): NotificationPermission | "unsupported" =>
  notificationSupported(win) ? (win as Window & { Notification: typeof Notification }).Notification.permission : "unsupported";

/** The device registration body of a Web Push subscription, or null when it lacks its keys. */
export function webPushInput(sub: PushSubscription, name: string): PushDeviceInput | null {
  const j = sub.toJSON();
  const { p256dh, auth } = j.keys ?? {};
  return j.endpoint && p256dh && auth ? { platform: "web", device_name: name, web_push: { endpoint: j.endpoint, p256dh, auth } } : null;
}

async function registration(): Promise<ServiceWorkerRegistration> {
  await navigator.serviceWorker.register(SW_URL);
  return navigator.serviceWorker.ready;
}

export async function existingSubscription(): Promise<PushSubscription | null> {
  return (await registration()).pushManager.getSubscription();
}

export async function subscribeWebPush(vapid: string): Promise<PushSubscription> {
  const reg = await registration();
  return (await reg.pushManager.getSubscription()) ?? reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: urlBase64ToUint8Array(vapid) });
}

const OS: [RegExp, string][] = [
  [/iPhone|iPad/, "iOS"],
  [/Android/, "Android"],
  [/Mac OS X|Macintosh/, "macOS"],
  [/Windows/, "Windows"],
  [/Linux/, "Linux"],
];
const BROWSERS: [RegExp, string][] = [
  [/Edg\//, "Edge"],
  [/Firefox\//, "Firefox"],
  [/Chrome\//, "Chrome"],
  [/Safari\//, "Safari"],
];
const pick = (list: [RegExp, string][], ua: string) => list.find(([re]) => re.test(ua))?.[1];

/** "Chrome · macOS": how this browser shows in 已注册设备. */
export function browserName(ua: string): string {
  return [pick(BROWSERS, ua) ?? "Browser", pick(OS, ua)].filter(Boolean).join(" · ");
}

const DESKTOP_OS: Record<string, string> = { darwin: "macOS", win32: "Windows", linux: "Linux" };
export const desktopName = (platform = "") => ["Agent Teams Desktop", DESKTOP_OS[platform]].filter(Boolean).join(" · ");

/** The url points at the page the user is looking at (same path; the query only picks a card on it). */
export function samePlace(path: string, url: string | undefined): boolean {
  if (!url) return false;
  try {
    return new URL(url, "http://local").pathname === path;
  } catch {
    return false;
  }
}

const HINT_MAX = 80;
/** The toast text of a notification: 标题：正文, cut short. */
export function hintText(n: Pick<Shown, "title" | "body">): string {
  const text = n.body ? `${n.title}：${n.body}` : n.title;
  return text.length > HINT_MAX ? `${text.slice(0, HINT_MAX - 1)}…` : text;
}

export interface NotifierEnv {
  kind: DeviceKind;
  desktop?: DesktopBridge;
  host?: NativeHost;
  /** iOS: the system permission, read when a frame arrives. */
  hostPermission: () => PushPermission | undefined;
  /** The browser's Notification class, when it has one. */
  Notification?: typeof Notification;
  webPushOn: () => boolean;
  /** The window is visible and focused. */
  focused: () => boolean;
  currentPath: () => string;
  navigate: (url: string) => void;
  /** Browser app badge (navigator.setAppBadge / clearAppBadge). */
  appBadge?: (n: number) => void;
  /** The device may not notify: a passing in-page hint (a toast); the inbox keeps what was missed. */
  inApp: (n: Shown) => void;
}

const shownOf = (f: NotificationEventFrame): Shown => ({
  tag: f.tag || f.id || f.url || "agent-teams",
  title: f.title || "Agent Teams",
  body: f.body ?? "",
  url: f.url || "/",
});

/** Remembers the last `limit` ids; true when the id was already seen. */
function recentIds(limit: number) {
  const ids = new Set<string>();
  return (id: string | undefined) => {
    if (!id) return false;
    if (ids.has(id)) return true;
    ids.add(id);
    if (ids.size > limit) ids.delete(ids.values().next().value!);
    return false;
  };
}

/** The frame handler of this device: shows, takes back and badges notifications through `env`. */
export function createNotifier(env: NotifierEnv): (f: NotificationEventFrame) => void {
  const seen = recentIds(RECENT_IDS);
  const shown = new Map<string, Notification>();
  // One hint per tag: a question updated again does not stack another toast.
  const hinted = new Set<string>();
  const hint = (n: Shown) => {
    if (hinted.has(n.tag)) return;
    hinted.add(n.tag);
    env.inApp(n);
  };

  const badge = (n: number | undefined) => {
    if (typeof n !== "number") return;
    if (env.kind === "desktop") void env.desktop?.setBadgeCount?.(n);
    else if (env.kind === "ios") void env.host?.syncNotifications?.({ badge: n });
    else env.appBadge?.(n);
  };

  const browser = (n: Shown) => {
    if (env.webPushOn()) return;
    const N = env.Notification;
    if (N?.permission !== "granted") return hint(n);
    shown.get(n.tag)?.close();
    const note = new N(n.title, { body: n.body, tag: n.tag });
    note.onclick = () => {
      window.focus();
      env.navigate(n.url);
      note.close();
    };
    shown.set(n.tag, note);
  };

  const show: Record<DeviceKind, (n: Shown) => void> = {
    desktop: (n) => (env.desktop?.showNotification ? void env.desktop.showNotification(n) : browser(n)),
    // APNs shows it outside the app; inside, only a user who has not allowed notifications needs the hint.
    ios: (n) => (env.hostPermission() === "granted" ? undefined : hint(n)),
    web: browser,
  };

  const send = (f: NotificationEventFrame) => {
    if (seen(f.id)) return;
    badge(f.unread_total);
    if (f.kind !== "test" && env.focused() && samePlace(env.currentPath(), f.url)) return;
    show[env.kind](shownOf(f));
  };

  const close = (tag: string) => {
    hinted.delete(tag);
    if (env.kind === "desktop") void env.desktop?.dismissNotification?.(tag);
    shown.get(tag)?.close();
    shown.delete(tag);
  };

  const dismiss = (f: NotificationEventFrame) => {
    if (f.tag) close(f.tag);
    if (env.kind === "ios") return void env.host?.syncNotifications?.({ dismissTag: f.tag, badge: f.unread_total });
    badge(f.unread_total);
  };

  const ops: Record<NotificationEventFrame["op"], (f: NotificationEventFrame) => void> = { send, dismiss, badge: (f) => badge(f.unread_total) };
  return (f) => ops[f.op]?.(f);
}
