// The mobile shell's native extras (mobile/host.js, window.agentTeamsHost). The web build never
// imports Capacitor: everything here is optional and does nothing in a browser or the desktop client.
import type { Posture, Segment } from "./layout";
import type { Theme } from "./theme";

export type HapticKind = "light" | "medium" | "heavy" | "selection" | "success" | "warning" | "error";

/** What the shell knows about the screen; a missing field means "ask the browser". */
export interface HostDisplay {
  /** On-screen keyboard height in CSS px (0 when hidden); the WebView itself never resizes for it on iOS. */
  keyboard?: number;
  /** Viewport segments around a fold (Android: Jetpack WindowManager); [] when there is none. */
  segments?: Segment[];
  posture?: Posture;
}

export interface NativeHost {
  setTheme?: (theme: Theme) => void;
  haptic?: (kind: HapticKind) => void;
  display?: () => HostDisplay;
}

/** Fired on window whenever HostDisplay changes. */
export const HOST_DISPLAY_EVENT = "agentteams:display";

export const nativeHost = (win: Window = window): NativeHost | undefined => (win as Window & { agentTeamsHost?: NativeHost }).agentTeamsHost;

export const hostDisplay = (win: Window = window): HostDisplay => nativeHost(win)?.display?.() ?? {};
