// Keyboard-aware app box. Mobile browsers (iOS Safari and WKWebView, Android Chrome) shrink only
// the *visual* viewport when the on-screen keyboard opens and pan it over the page, so a composer
// pinned to the bottom of a 100%-high app ends up under the keyboard. While the keyboard is up we
// publish the visible box on <html> (--vv-top / --vv-height, read by #app in styles/base.css) and
// set data-keyboard (which drops the home-indicator inset); otherwise nothing is set and the app
// is simply 100dvh. Pinch zoom (scale ≠ 1) is left alone.
// In the mobile app the shell reports the keyboard itself (lib/host.ts) and that wins: on iOS
// (Keyboard plugin, resize "none") it covers the WebView and nothing shrinks; on Android the whole
// WebView shrinks (innerHeight with it), so neither shows a gap between innerHeight and the visual viewport.
import { HOST_DISPLAY_EVENT, hostDisplay, type HostKeyboard } from "./host";

/** The visible box while the keyboard is up, or null when the layout needs nothing. */
export interface ViewportBox {
  top: number;
  height: number;
}

/** Less than this much hidden is browser chrome (URL bar, iPad shortcut bar), not a keyboard. */
export const KEYBOARD_MIN_PX = 120;

type VV = Pick<VisualViewport, "height" | "offsetTop" | "scale">;

export function keyboardBox(innerHeight: number, vv: VV | null | undefined, keyboard?: HostKeyboard): ViewportBox | null {
  const view = vv && Math.abs(vv.scale - 1) <= 0.01 ? vv : null;
  if (keyboard) return keyboard.height > 0 ? shellBox(innerHeight, view, keyboard) : null;
  if (!view || innerHeight - view.height < KEYBOARD_MIN_PX) return null;
  return { top: Math.max(0, Math.round(view.offsetTop)), height: Math.round(view.height) };
}

/** The part of the visual viewport above the shell's keyboard; a WebView that shrank for it is already clear. */
function shellBox(innerHeight: number, view: VV | null, { height, overlays }: HostKeyboard): ViewportBox {
  const clear = overlays ? innerHeight - height : innerHeight;
  return { top: Math.max(0, Math.round(view?.offsetTop ?? 0)), height: Math.round(Math.min(clear, view?.height ?? clear)) };
}

export function applyViewportBox(root: HTMLElement, box: ViewportBox | null): void {
  if (!box) {
    root.style.removeProperty("--vv-top");
    root.style.removeProperty("--vv-height");
    delete root.dataset.keyboard;
    return;
  }
  root.style.setProperty("--vv-top", `${box.top}px`);
  root.style.setProperty("--vv-height", `${box.height}px`);
  root.dataset.keyboard = "";
}

/** Keeps <html> in step with the visual viewport; returns the cleanup. Call once at startup. */
export function trackVisualViewport(win: Window = window): () => void {
  const vv = win.visualViewport;
  const root = win.document.documentElement;
  const update = () => applyViewportBox(root, keyboardBox(win.innerHeight, vv, hostDisplay(win).keyboard));
  vv?.addEventListener("resize", update);
  vv?.addEventListener("scroll", update);
  win.addEventListener(HOST_DISPLAY_EVENT, update);
  update();
  return () => {
    vv?.removeEventListener("resize", update);
    vv?.removeEventListener("scroll", update);
    win.removeEventListener(HOST_DISPLAY_EVENT, update);
    applyViewportBox(root, null);
  };
}
