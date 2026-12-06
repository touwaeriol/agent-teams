// The desktop shell's preload bridge (desktop/src/preload, window.agentTeamsDesktop). Every method is optional:
// older desktop builds lack the newer ones, and a browser or the mobile client has no bridge at all.
export interface DesktopBridge {
  version?: string;
  platform?: string;
  copyImage?: (png: Uint8Array) => Promise<boolean>;
  /** A stable id of this installation (push device registration). */
  deviceId?: () => Promise<string>;
  showNotification?: (p: { tag: string; title: string; body: string; url: string }) => Promise<boolean>;
  dismissNotification?: (tag: string) => Promise<void>;
  setBadgeCount?: (count: number) => Promise<void>;
  /** A clicked notification: the in-app address to open; returns the unsubscribe. */
  onNavigate?: (cb: (url: string) => void) => () => void;
}

export const desktopBridge = (win: Window = window): DesktopBridge | undefined => (win as Window & { agentTeamsDesktop?: DesktopBridge }).agentTeamsDesktop;
