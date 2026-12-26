// The mobile shell's native extras (mobile/host.js, window.agentTeamsHost). The web build never
// imports Capacitor: everything here is optional and does nothing in a browser or the desktop client.
import type { Posture, Segment } from "./layout";
import type { Theme } from "./theme";

export type HapticKind = "light" | "medium" | "heavy" | "selection" | "success" | "warning" | "error";

export interface HostKeyboard {
  /** On-screen keyboard height in CSS px (0 when hidden). */
  height: number;
  /** It covers the WebView (iOS, resize "none") rather than shrinking it (Android). */
  overlays: boolean;
}

/** What the shell knows about the screen; a missing field means "ask the browser". */
export interface HostDisplay {
  keyboard?: HostKeyboard;
  /** Viewport segments around a fold (Android: Jetpack WindowManager); [] when there is none. */
  segments?: Segment[];
  posture?: Posture;
}

export type PushPermission = "prompt" | "granted" | "denied";
export type ApnsEnv = "production" | "sandbox";

export interface NativeHost {
  setTheme?: (theme: Theme) => void;
  haptic?: (kind: HapticKind) => void;
  display?: () => HostDisplay;
  /** Android's back button: while subscribed the page handles it; returns the unsubscribe. */
  onBackButton?: (cb: () => void) => () => void;
  exitApp?: () => void;
  /** iOS push (APNs): permission state, asking for it (with the device token and bundleId when granted), new tokens. */
  pushStatus?: () => Promise<{ supported: boolean; permission: PushPermission; apnsEnv?: ApnsEnv; bundleId?: string }>;
  requestPushPermission?: () => Promise<{ permission: PushPermission; token?: string; apnsEnv?: ApnsEnv; bundleId?: string; error?: string }>;
  onPushToken?: (cb: (info: { token: string; apnsEnv: ApnsEnv; bundleId?: string }) => void) => () => void;
  /** A tapped notification: the in-app address to open. */
  onNotificationOpen?: (cb: (url: string) => void) => () => void;
  /** Takes back a delivered notification and / or sets the app icon badge. */
  syncNotifications?: (opts: { dismissTag?: string; badge?: number }) => Promise<void>;
  /** Tells the shell this bundled web build's version (APP_VERSION), shown on its 更新与版本 page. */
  setWebVersion?: (version: string) => void;
  /** Android: a newer release the shell found (at start, then every 6 hours); returns the unsubscribe. */
  onUpdateAvailable?: (cb: (update: { version: string }) => void) => () => void;
}

/** Fired on window whenever HostDisplay changes. */
export const HOST_DISPLAY_EVENT = "agentteams:display";

export const nativeHost = (win: Window = window): NativeHost | undefined => (win as Window & { agentTeamsHost?: NativeHost }).agentTeamsHost;

export const hostDisplay = (win: Window = window): HostDisplay => nativeHost(win)?.display?.() ?? {};
