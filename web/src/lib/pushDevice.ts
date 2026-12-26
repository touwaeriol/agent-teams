// This device's push registration: what sign-in does on its own (the desktop id, a browser's existing Web Push
// subscription) and what 开启通知 / 停用本机推送 do (ask the OS or browser, subscribe, register with the server).
import { ref } from "vue";
import { notifications } from "@/api/notifications";
import type { PushDeviceView } from "@/api/views";
import { $t } from "@/i18n";
import { desktopBridge } from "./desktop";
import { nativeHost, type ApnsEnv, type PushPermission } from "./host";
import {
  browserName,
  browserPermission,
  desktopName,
  existingSubscription,
  subscribeWebPush,
  WEB_PUSH_OFF,
  webPushInput,
  webPushOn,
  webPushSupported,
  type DeviceKind,
} from "./notifications";
import { toast } from "./toast";

export type DevicePermission = PushPermission | "unsupported";

/** Whether this device may show system notifications (the desktop client always may). */
export const permission = ref<DevicePermission>("unsupported");

/** The OS or browser can still be asked (the desktop client needs no asking). */
export const canAskPermission = (kind: DeviceKind, p: DevicePermission) => kind !== "desktop" && p === "prompt";

export async function readPermission(kind: DeviceKind): Promise<DevicePermission> {
  if (kind === "desktop") return "granted";
  if (kind === "ios") {
    const s = await nativeHost()?.pushStatus?.();
    return !s || !s.supported ? "unsupported" : s.permission;
  }
  const p = browserPermission();
  return p === "default" ? "prompt" : p;
}

export async function refreshPermission(kind: DeviceKind): Promise<DevicePermission> {
  return (permission.value = await readPermission(kind));
}

export const registerIos = (token: string, apnsEnv?: ApnsEnv, bundleId?: string) =>
  notifications.register({
    platform: "ios",
    apns_token: token,
    apns_env: apnsEnv,
    ...(bundleId ? { bundle_id: bundleId } : {}),
    device_name: "iOS App",
  });

async function registerSubscription(sub: PushSubscription) {
  const input = webPushInput(sub, browserName(navigator.userAgent));
  if (!input) return;
  await notifications.register(input);
  webPushOn.value = true;
}

/** Sign-in: register what needs no question (the desktop id; a browser's subscription unless switched off here). */
export async function syncThisDevice(kind: DeviceKind): Promise<void> {
  if (kind === "desktop") {
    const bridge = desktopBridge();
    const id = await bridge?.deviceId?.();
    if (id) await notifications.register({ platform: "desktop", desktop_id: id, device_name: desktopName(bridge?.platform) });
    return;
  }
  if (kind !== "web" || !webPushSupported() || browserPermission() !== "granted" || localStorage.getItem(WEB_PUSH_OFF)) return;
  const sub = await existingSubscription();
  if (sub) await registerSubscription(sub);
}

/** 开启浏览器推送: asks the browser, then subscribes to Web Push when the server has a VAPID key. */
async function enableWeb(vapid: string): Promise<DevicePermission> {
  const asked = await Notification.requestPermission();
  if (asked !== "granted") return asked === "default" ? "prompt" : asked;
  localStorage.removeItem(WEB_PUSH_OFF);
  if (vapid && webPushSupported()) await registerSubscription(await subscribeWebPush(vapid));
  return "granted";
}

/** 开启系统通知 in the iOS app: the system asks, the token is registered. */
async function enableIos(): Promise<DevicePermission> {
  const r = await nativeHost()?.requestPushPermission?.();
  if (!r) return "unsupported";
  if (r.error) throw new Error(r.error);
  if (r.token) await registerIos(r.token, r.apnsEnv, r.bundleId);
  return r.permission;
}

/** 开启通知 on this device (desktop needs nothing); returns the permission it ended with. */
export async function enableThisDevice(kind: DeviceKind, vapid: string): Promise<DevicePermission> {
  const enable: Record<DeviceKind, () => Promise<DevicePermission>> = { desktop: async () => "granted", ios: enableIos, web: () => enableWeb(vapid) };
  return (permission.value = await enable[kind]());
}

/** The toast after 开启通知: on, or how to turn it on later. */
export function announceEnabled(p: DevicePermission): void {
  if (p === "granted") toast.success($t("系统通知已开启"));
  else toast.info($t("通知被拒绝了，可以稍后在系统或浏览器设置里开启"));
}

/** 停用本机推送: unsubscribes this browser and removes its registrations; sign-in will not subscribe it again. */
export async function disableWebPush(devices: PushDeviceView[]): Promise<void> {
  localStorage.setItem(WEB_PUSH_OFF, "1");
  await (await existingSubscription())?.unsubscribe();
  webPushOn.value = false;
  await Promise.all(devices.filter((d) => d.platform === "web" && d.current_session).map((d) => notifications.removeDevice(d.id)));
}

let synced = false;
/** syncThisDevice once per page load (the shells remount when switching between project and settings). */
export function syncOnce(kind: DeviceKind): void {
  if (synced) return;
  synced = true;
  syncThisDevice(kind).catch(() => (synced = false));
}
