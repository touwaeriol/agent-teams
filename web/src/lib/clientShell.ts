// The site running inside an Agent Teams client (desktop: Electron, mobile: Capacitor) can go back
// to the client's server picker. Desktop exposes agentTeamsDesktop.switchServer (preload); the
// mobile shell is recognised by its User-Agent token and its local pages live at the Capacitor
// origin (https://localhost on Android, capacitor://localhost on iOS).
export interface ShellWindow {
  navigator: { userAgent: string };
  location: { assign(url: string): void };
  agentTeamsDesktop?: { switchServer?: () => void };
}

/** The mobile shell's server picker, or null outside the mobile app. */
export function mobilePickerUrl(userAgent: string): string | null {
  if (!/\bAgentTeamsApp\//.test(userAgent)) return null;
  const origin = /\bAndroid\b/i.test(userAgent) ? "https://localhost" : "capacitor://localhost";
  return `${origin}/index.html?switch=1`;
}

/** What 切换服务器 does in this window, or null in a plain browser (no button then). */
export function switchServerAction(win: ShellWindow): (() => void) | null {
  const desktop = win.agentTeamsDesktop?.switchServer;
  if (desktop) return () => desktop();
  const url = mobilePickerUrl(win.navigator.userAgent);
  return url ? () => win.location.assign(url) : null;
}
