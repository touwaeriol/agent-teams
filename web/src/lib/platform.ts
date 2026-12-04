// Which platform and shell the app runs in. The platform decides interaction habits (touch target
// size, system font, iOS / Material conventions); the layout comes from the window (lib/layout.ts),
// never from the platform. Written once at startup to <html data-platform data-shell> for CSS;
// components read usePlatform(). The web build never imports @capacitor/core: inside the app it
// only reads the global the native shell injects (window.Capacitor) and the shell's UA token.
import { mobileShellOrigin } from "./clientShell";

export type Platform = "ios" | "android" | "desktop";
export type Shell = "app" | "pwa" | "browser";

export interface PlatformInfo {
  platform: Platform;
  shell: Shell;
}

/** What detection reads, so tests can feed it without a browser. */
export interface PlatformEnv {
  userAgent: string;
  /** navigator.userAgentData.platform (Chromium), if any. */
  uaPlatform?: string;
  maxTouchPoints: number;
  /** Capacitor.getPlatform() of the native shell ("ios" | "android" | "web"), if injected. */
  capacitor?: string;
  /** Installed web app: display-mode standalone / fullscreen, or iOS navigator.standalone. */
  standalone: boolean;
  /** The desktop (Electron) client's UA token. */
  desktopClient: boolean;
}

export function detectPlatform(env: PlatformEnv): Platform {
  if (env.capacitor === "ios" || env.capacitor === "android") return env.capacitor;
  if (/^android$/i.test(env.uaPlatform ?? "") || /\bAndroid\b/i.test(env.userAgent)) return "android";
  if (/\b(iPhone|iPad|iPod)\b/.test(env.userAgent)) return "ios";
  // iPadOS asks for the desktop site: a Mac UA with a touch screen.
  if (/\bMacintosh\b/.test(env.userAgent) && env.maxTouchPoints > 1) return "ios";
  return "desktop";
}

export function detectShell(env: PlatformEnv): Shell {
  const native = env.capacitor === "ios" || env.capacitor === "android";
  if (native || mobileShellOrigin(env.userAgent) || env.desktopClient) return "app";
  return env.standalone ? "pwa" : "browser";
}

export const detect = (env: PlatformEnv): PlatformInfo => ({ platform: detectPlatform(env), shell: detectShell(env) });

type BrowserWindow = Window & {
  Capacitor?: { getPlatform?: () => string };
  navigator: Navigator & { userAgentData?: { platform?: string }; standalone?: boolean };
};

export function readEnv(win: Window = window): PlatformEnv {
  const w = win as BrowserWindow;
  const nav = w.navigator;
  const display = (q: string) => typeof w.matchMedia === "function" && w.matchMedia(q).matches;
  return {
    userAgent: nav.userAgent,
    uaPlatform: nav.userAgentData?.platform,
    maxTouchPoints: nav.maxTouchPoints ?? 0,
    capacitor: w.Capacitor?.getPlatform?.(),
    standalone: nav.standalone === true || display("(display-mode: standalone)") || display("(display-mode: fullscreen)"),
    desktopClient: /\bAgentTeamsDesktop\//.test(nav.userAgent),
  };
}

export function applyPlatform(root: HTMLElement, info: PlatformInfo): void {
  root.dataset.platform = info.platform;
  root.dataset.shell = info.shell;
}

let current: PlatformInfo | null = null;

/** Detects once and marks <html>; call at startup before the app mounts. */
export function initPlatform(win: Window = window): PlatformInfo {
  current = detect(readEnv(win));
  applyPlatform(win.document.documentElement, current);
  return current;
}

/** The platform and shell (fixed for the page's life; detected on first use if initPlatform has not run). */
export function usePlatform(): Readonly<PlatformInfo> {
  current ??= typeof window === "undefined" ? { platform: "desktop", shell: "browser" } : detect(readEnv(window));
  return current;
}
/** Phones and tablets: touch-sized controls, system font, native conventions. */
export const isTouchPlatform = (info: PlatformInfo = usePlatform()): boolean => info.platform !== "desktop";
