// Keyboard-aware app box. Mobile browsers (iOS Safari and WKWebView, Android Chrome) shrink only
// the *visual* viewport when the on-screen keyboard opens and pan it over the page, so a composer
// pinned to the bottom of a 100%-high app ends up under the keyboard. While the keyboard is up we
// publish the visible box on <html> (--vv-top / --vv-height, read by #app in styles/base.css) and
// set data-keyboard (which drops the home-indicator inset); otherwise nothing is set and the app
// is simply 100dvh. Pinch zoom (scale ≠ 1) is left alone.

/** The visible box while the keyboard is up, or null when the layout needs nothing. */
export interface ViewportBox {
  top: number;
  height: number;
}

/** Less than this much hidden is browser chrome (URL bar, iPad shortcut bar), not a keyboard. */
export const KEYBOARD_MIN_PX = 120;

type VV = Pick<VisualViewport, "height" | "offsetTop" | "scale">;

export function keyboardBox(innerHeight: number, vv: VV | null | undefined): ViewportBox | null {
  if (!vv || Math.abs(vv.scale - 1) > 0.01) return null;
  if (innerHeight - vv.height < KEYBOARD_MIN_PX) return null;
  return { top: Math.max(0, Math.round(vv.offsetTop)), height: Math.round(vv.height) };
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
  if (!vv) return () => {};
  const root = win.document.documentElement;
  const update = () => applyViewportBox(root, keyboardBox(win.innerHeight, vv));
  vv.addEventListener("resize", update);
  vv.addEventListener("scroll", update);
  update();
  return () => {
    vv.removeEventListener("resize", update);
    vv.removeEventListener("scroll", update);
    applyViewportBox(root, null);
  };
}
