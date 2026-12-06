// 设置 → 通知: the page's pure rules (this device's status line, the switches, time zones).
import type { NotificationKind, PushPlatform } from "@/api/views";
import { $t } from "@/i18n";
import type { Tone } from "@/components/common/tone";
import type { DeviceKind } from "@/lib/notifications";
import type { DevicePermission } from "@/lib/pushDevice";

export const DEVICE_LABEL = (): Record<DeviceKind, string> => ({ ios: $t("iOS App"), desktop: $t("桌面客户端"), web: $t("网页浏览器") });

/** By platform; a device row's platform is a plain string, so an unknown one finds nothing. */
export const PLATFORM_LABEL = (): Partial<Record<string, string>> =>
  ({ ios: "iOS", desktop: $t("桌面"), web: $t("网页"), android: "Android" }) satisfies Record<PushPlatform, string>;

export const TYPE_ROWS = (): { key: NotificationKind; label: string; hint: string }[] => [
  { key: "question", label: $t("提问卡片"), hint: $t("员工或组长通过提问卡请你做决定时") },
  { key: "approval", label: $t("权限与计划审批"), hint: $t("需要你批准权限、方案或服务器凭据时") },
  { key: "acceptance", label: $t("待验收提醒"), hint: $t("讨论串开出 PR 等待你验收合并，或合并出错时") },
  { key: "ai_request", label: $t("AI 主动请求回复"), hint: $t("AI 在对话中主动发通知请你回复某个问题时") },
];

export interface DeviceStatus {
  text: string;
  tone: Tone;
}

/** What this device's notifications look like now. */
export function deviceStatus(kind: DeviceKind, permission: DevicePermission, webPush: boolean): DeviceStatus {
  if (kind === "desktop") return { text: $t("桌面原生系统通知已启用"), tone: "ok" };
  if (kind === "ios") {
    const ios: Record<DevicePermission, DeviceStatus> = {
      granted: { text: $t("已开启 iOS 推送"), tone: "ok" },
      prompt: { text: $t("未开启"), tone: "neutral" },
      denied: { text: $t("已在系统设置中关闭 — 请前往 iOS 设置开启"), tone: "warn" },
      unsupported: { text: $t("这台设备不支持推送"), tone: "neutral" },
    };
    return ios[permission];
  }
  if (webPush) return { text: $t("已开启 Web 推送"), tone: "ok" };
  const web: Record<DevicePermission, DeviceStatus> = {
    granted: { text: $t("浏览器通知已授权"), tone: "ok" },
    prompt: { text: $t("未授权"), tone: "neutral" },
    denied: { text: $t("已被浏览器拦截"), tone: "warn" },
    unsupported: { text: $t("这个浏览器不支持系统通知"), tone: "neutral" },
  };
  return web[permission];
}

const COMMON_ZONES = [
  "Asia/Shanghai",
  "Asia/Hong_Kong",
  "Asia/Taipei",
  "Asia/Tokyo",
  "Asia/Seoul",
  "Asia/Singapore",
  "Asia/Kolkata",
  "Asia/Dubai",
  "Europe/London",
  "Europe/Paris",
  "Europe/Berlin",
  "Europe/Moscow",
  "America/New_York",
  "America/Chicago",
  "America/Denver",
  "America/Los_Angeles",
  "America/Sao_Paulo",
  "Australia/Sydney",
  "Pacific/Auckland",
  "UTC",
];

export const browserZone = (): string => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";

/** The common zones, with the browser's and the saved one first when they are not among them. */
export function zoneOptions(saved: string, browser = browserZone()): string[] {
  return [...new Set([saved, browser, ...COMMON_ZONES].filter(Boolean))];
}

/** Mutes or unmutes one project in the list. */
export const toggleMuted = (list: string[] | null, pid: string, muted: boolean): string[] =>
  muted ? [...new Set([...(list ?? []), pid])] : (list ?? []).filter((x) => x !== pid);
