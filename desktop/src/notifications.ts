// Native notifications for the bundled site (preload's agentTeamsDesktop.showNotification and
// friends): payload checks, one live notification per tag (a new one replaces it, another device
// dismisses it), where a click goes, the badge count and the desktop's push device id. Pure: main.ts
// injects Electron's Notification, the window and the jsonStore.
import { randomBytes } from "node:crypto";
import { isSameOrigin } from "./navigation";

export const MAX_TAG = 256;
export const MAX_TITLE = 256;
export const MAX_BODY = 1000;
export const MAX_BADGE = 9999;

export interface NotificationPayload {
  tag: string;
  title: string;
  body: string;
  url: string;
}

const text = (v: unknown, max: number, required: boolean): v is string =>
  typeof v === "string" && v.length <= max && (!required || v.length > 0);

export const isValidTag = (tag: unknown): tag is string => text(tag, MAX_TAG, true);

/** A path on the site (`/projects/p1?card=q1`): no scheme, host, backslash or control character. */
export function isSitePath(url: unknown, uiOrigin: string): url is string {
  if (typeof url !== "string" || !url.startsWith("/") || url.startsWith("//") || url.startsWith("/\\")) return false;
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f\\]/.test(url)) return false;
  try {
    return isSameOrigin(new URL(url, `${uiOrigin}/`).href, uiOrigin);
  } catch {
    return false;
  }
}

export function validateNotificationPayload(raw: unknown, uiOrigin: string): raw is NotificationPayload {
  const p = (raw ?? {}) as Partial<Record<keyof NotificationPayload, unknown>>;
  return isValidTag(p.tag) && text(p.title, MAX_TITLE, true) && text(p.body, MAX_BODY, false) && isSitePath(p.url, uiOrigin);
}

/** The app badge: an integer in [0, MAX_BADGE], 0 for anything else. */
export function normalizeBadgeCount(raw: unknown): number {
  if (typeof raw !== "number" || !Number.isFinite(raw)) return 0;
  return Math.min(MAX_BADGE, Math.max(0, Math.floor(raw)));
}

/** The part of Electron's Notification the center uses. */
export interface NativeNotification {
  on(event: "click" | "close", fn: () => void): unknown;
  show(): void;
  close(): void;
}

export interface NotificationAdapter {
  isSupported(): boolean;
  create(options: { title: string; body: string }): NativeNotification;
}

export function createNotificationCenter(adapter: NotificationAdapter, onOpen: (url: string) => void) {
  const active = new Map<string, NativeNotification>();
  const forget = (tag: string, n: NativeNotification) => {
    if (active.get(tag) === n) active.delete(tag);
  };
  const dismiss = (tag: unknown) => {
    if (!isValidTag(tag)) return;
    const n = active.get(tag);
    if (!n) return;
    active.delete(tag);
    n.close();
  };
  const show = ({ tag, title, body, url }: NotificationPayload): boolean => {
    if (!adapter.isSupported()) return false;
    dismiss(tag);
    const n = adapter.create({ title, body });
    n.on("click", () => {
      forget(tag, n);
      onOpen(url);
    });
    n.on("close", () => forget(tag, n));
    active.set(tag, n);
    n.show();
    return true;
  };
  const clearAll = () => {
    const all = [...active.values()];
    active.clear();
    for (const n of all) n.close();
  };
  return { show, dismiss, clearAll, size: () => active.size };
}

export type NotificationCenter = ReturnType<typeof createNotificationCenter>;

/** Opening a site URL: Vue Router navigation when the SPA is already in the window, a page load otherwise. */
export type OpenAction = { kind: "navigate"; path: string } | { kind: "load"; url: string };

export function openAction(url: string, currentUrl: string | null | undefined, uiOrigin: string): OpenAction {
  if (!currentUrl || !isSameOrigin(currentUrl, uiOrigin) || !isSameOrigin(url, uiOrigin)) return { kind: "load", url };
  const u = new URL(url);
  return { kind: "navigate", path: `${u.pathname}${u.search}${u.hash}` };
}

const DEVICE_ID = /^dtk_[0-9a-f]{32}$/;

export interface DeviceState {
  id: string | null;
}

export const normalizeDevice = (raw: unknown): DeviceState => {
  const id = (raw as Partial<DeviceState> | null)?.id;
  return { id: typeof id === "string" && DEVICE_ID.test(id) ? id : null };
};

export const newDeviceId = () => `dtk_${randomBytes(16).toString("hex")}`;

/** This installation's push device id (`platform: "desktop"`), created and saved on first use. */
export function deviceId(store: { load(): DeviceState; save(v: unknown): DeviceState }, generate = newDeviceId): string {
  return store.load().id ?? store.save({ id: generate() }).id ?? generate();
}
