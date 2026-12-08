// The site running inside the mobile client (Capacitor) links to the client's own local pages:
// 更换服务器 and 更新与版本 (phones have no app menu; the desktop client keeps these in its menu and
// adds nothing to the site). The mobile shell is recognised by its User-Agent token and its local
// pages live at the Capacitor origin (https://localhost on Android, capacitor://localhost on iOS).
import { apiOrigin, isNativeClient } from "./runtimeOrigin";

export const OFFICIAL_PRIVACY_URL = "https://agent.prophey.ai/privacy.html";

/** Public privacy policy URL: the connected server's /privacy.html in native clients (official fallback), relative in browsers. */
export function privacyPolicyUrl(): string {
  if (!isNativeClient()) return "/privacy.html";
  const remote = apiOrigin();
  return remote ? `${remote}/privacy.html` : OFFICIAL_PRIVACY_URL;
}

export interface ShellWindow {
  navigator: { userAgent: string };
  location: { assign(url: string): void; host?: string };
  agentTeamsHost?: { showConnect?: () => void; showSettings?: () => void };
}

export interface ClientShell {
  switchServer: () => void;
  openSettings: () => void;
}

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
    openSettings: () => (win.agentTeamsHost?.showSettings ? win.agentTeamsHost.showSettings() : win.location.assign(`${origin}/settings.html`)),
  };
}

/** This window's client, read once. */
export const currentClient = (): ClientShell | null => (typeof window === "undefined" ? null : clientShell(window as unknown as ShellWindow));
