// The shapes the settings page and the menu's 检查更新… dialog see about client updates. Pure: updateState.test.ts.

export type CheckResult =
  | { state: "latest"; version: string }
  | { state: "available"; version: string; downloading?: boolean; downloaded?: boolean; url?: string }
  | { state: "error"; message: string };

/** What a manual check found: up to date, downloading (builds that install), or a link to the release. */
export function checkResult(current: string, latest: string | null, installs: boolean, releasesUrl: string): CheckResult {
  if (!latest || latest === current) return { state: "latest", version: current };
  return installs ? { state: "available", version: latest, downloading: true } : { state: "available", version: latest, url: releasesUrl };
}

/** Download progress, already formatted for the page: "12.3 MB", "2.1 MB/s". */
export type Progress = { percent: number; done: string; total: string; speed?: string };

/** The background download the settings page follows (pushed over host:update-status). */
export type UpdateStatus =
  | { state: "idle" }
  | { state: "downloading"; version: string; progress?: Progress }
  | { state: "downloaded"; version: string }
  | { state: "failed"; version: string; message: string };

export type UpdateEvent =
  | { type: "downloading"; version: string }
  | { type: "progress"; percent: number; transferred: number; total: number; bytesPerSecond: number }
  | { type: "downloaded"; version: string }
  | { type: "error"; message: string };

const UNITS = ["B", "KB", "MB", "GB"];

/** 1536 → "1.5 KB"; one decimal below 100, none above. */
export function formatBytes(n: number): string {
  let v = Math.max(0, n);
  let i = 0;
  for (; v >= 1024 && i < UNITS.length - 1; i++) v /= 1024;
  return `${i === 0 || v >= 100 ? Math.round(v) : v.toFixed(1)} ${UNITS[i]}`;
}

export function progressOf(e: { percent: number; transferred: number; total: number; bytesPerSecond: number }): Progress {
  const percent = Math.min(100, Math.max(0, Math.floor(e.percent)));
  return { percent, done: formatBytes(e.transferred), total: formatBytes(e.total), ...(e.bytesPerSecond > 0 ? { speed: `${formatBytes(e.bytesPerSecond)}/s` } : {}) };
}

/**
 * The next status. A finished download stays until a newer one finishes; progress and errors only
 * count while downloading (a failed background check is not shown, a manual one reports itself).
 */
export function nextStatus(s: UpdateStatus, e: UpdateEvent): UpdateStatus {
  if (e.type === "downloaded") return { state: "downloaded", version: e.version };
  if (s.state === "downloaded") return s;
  if (e.type === "downloading") return s.state === "downloading" && s.version === e.version ? s : { state: "downloading", version: e.version };
  if (s.state !== "downloading") return s;
  return e.type === "progress" ? { ...s, progress: progressOf(e) } : { state: "failed", version: s.version, message: e.message };
}

/** What a button of the update dialog does besides closing it. */
export type UpdateAction = "install" | "openDownload";

/** The native message box for the menu's 检查更新…: the window stays on its page. */
export interface UpdateDialog {
  type: "info" | "error";
  message: string;
  detail: string;
  buttons: { label: string; action?: UpdateAction }[];
}

const OK = [{ label: "好" }];

/** The dialog for one manual check result (`current`: this build's version). */
export function updateDialog(r: CheckResult, current: string): UpdateDialog {
  if (r.state === "error") return { type: "error", message: "检查更新失败", detail: r.message, buttons: OK };
  if (r.state === "latest") return { type: "info", message: "已是最新版本", detail: `当前版本 ${current}。`, buttons: OK };
  if (r.downloaded) return { type: "info", message: `新版本 ${r.version} 已下载好`, detail: "重启后即完成更新。", buttons: [{ label: "立即重启", action: "install" }, { label: "稍后" }] };
  if (r.downloading) return { type: "info", message: `发现新版本 ${r.version}`, detail: "正在后台下载，下载好后菜单里的「检查更新…」会变成「重启以更新」。", buttons: OK };
  return { type: "info", message: `发现新版本 ${r.version}`, detail: `当前版本 ${current}，这个版本需要到下载页手动安装。`, buttons: r.url ? [{ label: "打开下载页", action: "openDownload" }, { label: "稍后" }] : OK };
}
