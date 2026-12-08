// The site running inside the mobile client (Capacitor) links to the client's own local pages:
// 更换服务器 and 更新与版本 (phones have no app menu; the desktop client keeps these in its menu and
// adds nothing to the site). The mobile shell is recognised by its User-Agent token and its local
// pages live at the Capacitor origin (https://localhost on Android, capacitor://localhost on iOS).
// In a plain browser the site offers 下载客户端 instead: every client is published on one GitHub Release.
import type { Shell } from "./platform";
import { bundledPrivacyPage, namesHostedService } from "./edition";
import { apiOrigin, isNativeClient } from "./runtimeOrigin";

export const OFFICIAL_PRIVACY_URL = "https://agent.prophey.ai/privacy.html";
const LOCAL_PRIVACY_URL = "/privacy.html";

/**
 * Public privacy policy URL: relative in browsers; the connected server's /privacy.html in native
 * clients, falling back to the official one (the China edition: its own page bundled in the app).
 */
export function privacyPolicyUrl(): string {
  if (!isNativeClient()) return LOCAL_PRIVACY_URL;
  const remote = apiOrigin();
  if (remote) return `${remote}/privacy.html`;
  return namesHostedService() ? OFFICIAL_PRIVACY_URL : bundledPrivacyPage();
}

export interface ShellWindow {
  navigator: { userAgent: string };
  location: { assign(url: string): void; host?: string };
  agentTeamsHost?: { showConnect?: () => void; showSettings?: (opts?: { check?: boolean }) => void };
}

export interface ClientShell {
  switchServer: () => void;
  /** 更新与版本; `check` checks for updates right away (the Android app then downloads the new version). */
  openSettings: (check?: boolean) => void;
}

/** The latest release: Mac and Windows installers and the Android APK (iOS ships through the App Store / TestFlight). */
export const CLIENT_DOWNLOAD_URL = "https://github.com/touwaeriol/agent-teams/releases/latest";

/** 下载客户端 shows on the web only (browser or installed web app); the clients update themselves. */
export const offersClientDownload = (shell: Shell): boolean => shell !== "app";

/** The mobile shell's origin for its local pages, or null outside the mobile app. */
export function mobileShellOrigin(userAgent: string): string | null {
  if (!/\bAgentTeamsApp\//.test(userAgent)) return null;
  return /\bAndroid\b/i.test(userAgent) ? "https://localhost" : "capacitor://localhost";
}

/** Host label shown on the sign-in screen's server pill (remote server host when bundled locally). */
export function currentServerHost(loc: { host: string } = location): string {
  const remote = apiOrigin();
  if (!remote) return loc.host;
  try {
    return new URL(remote).host;
  } catch {
    return remote;
  }
}

/** The mobile client this window runs in, or null (browser, desktop client: no client buttons then). */
export function clientShell(win: ShellWindow): ClientShell | null {
  const origin = mobileShellOrigin(win.navigator.userAgent);
  if (!origin) return null;
  return {
    switchServer: () => (win.agentTeamsHost?.showConnect ? win.agentTeamsHost.showConnect() : win.location.assign(`${origin}/connect.html?switch=1`)),
    openSettings: (check = false) =>
      win.agentTeamsHost?.showSettings ? win.agentTeamsHost.showSettings({ check }) : win.location.assign(`${origin}/settings.html${check ? "?check=1" : ""}`),
  };
}

/** This window's client, read once. */
export const currentClient = (): ClientShell | null => (typeof window === "undefined" ? null : clientShell(window as unknown as ShellWindow));
