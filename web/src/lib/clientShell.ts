// The site running inside an Agent Teams client (desktop: Electron, mobile: Capacitor) talks to the
// client for what lives on the device: 更换服务器 and 客户端设置 (the client's own local pages) and,
// on desktop, the "new version downloaded" bar. Desktop exposes agentTeamsDesktop (preload); the
// mobile shell is recognised by its User-Agent token and its local pages live at the Capacitor origin
// (https://localhost on Android, capacitor://localhost on iOS). In a plain browser there is no client.
export interface UpdateReady {
  state: string;
  version: string;
}

interface DesktopBridge {
  switchServer?: () => void;
  openSettings?: () => void;
  installUpdate?: () => void;
  onUpdate?: (cb: (e: UpdateReady) => void) => void;
}

export interface ShellWindow {
  navigator: { userAgent: string };
  location: { assign(url: string): void };
  agentTeamsDesktop?: DesktopBridge;
}

export interface ClientShell {
  kind: "desktop" | "mobile";
  switchServer: () => void;
  openSettings: () => void;
  /** Desktop only: calls `cb` once a new version has downloaded. */
  onUpdate?: (cb: (e: UpdateReady) => void) => void;
  installUpdate?: () => void;
}

/** The mobile shell's origin for its local pages, or null outside the mobile app. */
export function mobileShellOrigin(userAgent: string): string | null {
  if (!/\bAgentTeamsApp\//.test(userAgent)) return null;
  return /\bAndroid\b/i.test(userAgent) ? "https://localhost" : "capacitor://localhost";
}

/** The client this window runs in, or null in a plain browser (no client buttons then). */
export function clientShell(win: ShellWindow): ClientShell | null {
  const d = win.agentTeamsDesktop;
  if (d?.switchServer && d.openSettings) {
    return { kind: "desktop", switchServer: () => d.switchServer!(), openSettings: () => d.openSettings!(), onUpdate: d.onUpdate, installUpdate: d.installUpdate };
  }
  const origin = mobileShellOrigin(win.navigator.userAgent);
  if (!origin) return null;
  return { kind: "mobile", switchServer: () => win.location.assign(`${origin}/index.html?switch=1`), openSettings: () => win.location.assign(`${origin}/settings.html`) };
}

/** This window's client, read once. */
export const currentClient = (): ClientShell | null => (typeof window === "undefined" ? null : clientShell(window as unknown as ShellWindow));
