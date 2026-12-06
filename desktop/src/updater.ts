// Client updates from GitHub Releases (publish config in electron-builder.config.cjs); packaged
// builds only. With 自动更新 on (the default) new versions download in the background and install on
// quit. The settings page follows the download (host:update-status: progress, then 立即重启更新 or
// 重试), and once it is downloaded the menu's 检查更新… turns into 重启以更新. Nothing of this shows
// inside the site. With it off, a system notification says a new version is out and clicking it
// downloads it. An unsigned Mac build cannot install updates (Squirrel.Mac needs a signature): it
// never downloads and links to the release instead.
import { Notification, app, shell } from "electron";
import { autoUpdater, type UpdateInfo } from "electron-updater";
import { canInstallUpdates } from "./config";
import { settingsStore } from "./serverStore";
import { checkResult, nextStatus, type CheckResult, type UpdateEvent, type UpdateStatus } from "./updateState";

const RELEASES_URL = "https://github.com/touwaeriol/agent-teams/releases";
const CHECK_EVERY_MS = 6 * 60 * 60 * 1000;

export const updatesEnabled = (env: Record<string, string | undefined>) => app.isPackaged && env.AGENT_TEAMS_NO_UPDATE !== "1";

const installs = () => canInstallUpdates(process.platform, require("../package.json") as { macSigned?: boolean });

let status: UpdateStatus = { state: "idle" };
let onStatus: (s: UpdateStatus) => void = () => undefined;

export const updateStatus = () => status;

function track(e: UpdateEvent) {
  const next = nextStatus(status, e);
  if (next === status) return;
  status = next;
  onStatus(status);
}

/** What the settings page shows about updates: "auto" installs itself, "notify" links to the release, "none" in development. */
export const updateMode = (env: Record<string, string | undefined>) => (!updatesEnabled(env) ? "none" : installs() ? "auto" : "notify");

/** Restarts into the downloaded version: silently on Windows, and the app comes back by itself. */
export const installNow = () => {
  if (status.state === "downloaded") autoUpdater.quitAndInstall(true, true);
};

function download(version: string) {
  track({ type: "downloading", version });
  void autoUpdater.downloadUpdate().catch(() => undefined); // failures arrive as "error"
}

function notifyAvailable(info: UpdateInfo) {
  if (!Notification.isSupported()) return;
  const n = new Notification({ title: `Agent Teams 有新版本 ${info.version}`, body: installs() ? "点这里下载，下好后在设置里重启更新。" : "点这里打开下载页。" });
  n.on("click", () => (installs() ? download(info.version) : void shell.openExternal(RELEASES_URL)));
  n.show();
}

/** Starts background checks; `listener` hears every status change (the settings page, the menu). */
export function startAutoUpdate(listener: (s: UpdateStatus) => void) {
  onStatus = listener;
  autoUpdater.autoInstallOnAppQuit = true;
  autoUpdater.on("error", (err) => {
    console.warn("[updater]", err?.message ?? err);
    track({ type: "error", message: err?.message ?? String(err) });
  });
  autoUpdater.on("update-available", (info) => {
    if (autoUpdater.autoDownload) track({ type: "downloading", version: info.version });
    else notifyAvailable(info);
  });
  autoUpdater.on("download-progress", (p) => track({ type: "progress", ...p }));
  autoUpdater.on("update-downloaded", (info) => track({ type: "downloaded", version: info.version }));
  const check = () => {
    autoUpdater.autoDownload = installs() && settingsStore.load().autoUpdate;
    void autoUpdater.checkForUpdates().catch((err: unknown) => console.warn("[updater]", err));
  };
  check();
  setInterval(check, CHECK_EVERY_MS).unref();
}

/** 检查更新 (and 重试) on the settings page: checks now and, when it can install, downloads what it finds. */
export async function checkForUpdatesNow(): Promise<CheckResult> {
  if (status.state === "downloaded") return { state: "available", version: status.version, downloaded: true };
  try {
    const result = await autoUpdater.checkForUpdates();
    const r = checkResult(app.getVersion(), result?.isUpdateAvailable ? result.updateInfo.version : null, installs(), RELEASES_URL);
    if (r.state === "available" && r.downloading && !autoUpdater.autoDownload) download(r.version);
    return r;
  } catch (err) {
    return { state: "error", message: err instanceof Error ? err.message : String(err) };
  }
}
