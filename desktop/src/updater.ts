// Client updates from GitHub Releases (publish config in electron-builder.config.cjs); packaged
// builds only. With 自动更新 on (the default) new versions download in the background and install on
// quit; once one is downloaded the site shows a bar offering to restart now (agentTeamsDesktop.onUpdate).
// With it off, a system notification says a new version is out and clicking it downloads it. An
// unsigned Mac build cannot install updates (Squirrel.Mac needs a signature): it links to the release.
import { Notification, app, shell } from "electron";
import { autoUpdater, type UpdateInfo } from "electron-updater";
import { canInstallUpdates } from "./config";
import { settingsStore } from "./serverStore";
import { checkResult, type CheckResult, type UpdateEvent } from "./updateState";

const RELEASES_URL = "https://github.com/touwaeriol/agent-teams/releases";
const CHECK_EVERY_MS = 6 * 60 * 60 * 1000;

export const updatesEnabled = (env: Record<string, string | undefined>) => app.isPackaged && env.AGENT_TEAMS_NO_UPDATE !== "1";

const installs = () => canInstallUpdates(process.platform, require("../package.json") as { macSigned?: boolean });

let ready: UpdateEvent | null = null;
let send: (e: UpdateEvent) => void = () => {};

/** What the settings page shows about updates: "auto" installs itself, "notify" links to the release, "none" in development. */
export const updateMode = (env: Record<string, string | undefined>) => (!updatesEnabled(env) ? "none" : installs() ? "auto" : "notify");

/** The downloaded update, if any (the site asks when it loads, in case it missed the event). */
export const readyUpdate = () => ready;

export const installNow = () => {
  if (ready) autoUpdater.quitAndInstall();
};

function notifyAvailable(info: UpdateInfo) {
  if (!Notification.isSupported()) return;
  const n = new Notification({ title: `Agent Teams 有新版本 ${info.version}`, body: installs() ? "点这里下载，下好后提示重启。" : "点这里打开下载页。" });
  n.on("click", () => (installs() ? void autoUpdater.downloadUpdate().catch(() => undefined) : void shell.openExternal(RELEASES_URL)));
  n.show();
}

/** Starts background checks; `onEvent` passes downloaded updates to the window. */
export function startAutoUpdate(onEvent: (e: UpdateEvent) => void) {
  send = onEvent;
  autoUpdater.autoInstallOnAppQuit = true;
  autoUpdater.on("error", (err) => console.warn("[updater]", err?.message ?? err));
  autoUpdater.on("update-available", (info) => {
    if (!autoUpdater.autoDownload) notifyAvailable(info);
  });
  autoUpdater.on("update-downloaded", (info) => {
    ready = { state: "ready", version: info.version };
    send(ready);
  });
  const check = () => {
    autoUpdater.autoDownload = installs() && settingsStore.load().autoUpdate;
    void autoUpdater.checkForUpdates().catch((err: unknown) => console.warn("[updater]", err));
  };
  check();
  setInterval(check, CHECK_EVERY_MS).unref();
}

/** 检查更新 on the settings page: checks now and, when it can install, downloads what it finds. */
export async function checkForUpdatesNow(): Promise<CheckResult> {
  try {
    const result = await autoUpdater.checkForUpdates();
    const r = checkResult(app.getVersion(), result?.isUpdateAvailable ? result.updateInfo.version : null, installs(), RELEASES_URL);
    if (r.state === "available" && r.downloading && !autoUpdater.autoDownload) void autoUpdater.downloadUpdate().catch(() => undefined);
    return ready && r.state === "available" ? { state: "available", version: ready.version, downloaded: true } : r;
  } catch (err) {
    return { state: "error", message: err instanceof Error ? err.message : String(err) };
  }
}
