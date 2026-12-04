// Text size chosen in 外观 (#107 design: 小 / 标准 / 大 / 特大), on top of the system's own setting:
//   root font size = the system text size × the user's scale
// - Android app: the shell writes the system fontScale to --fs (mobile/host.js); the user's scale is --fs-user,
//   and styles/base.css multiplies them: calc(100% × --fs × --fs-user).
// - iOS: the root size comes from Dynamic Type (font: -apple-system-body), which CSS cannot multiply, so the
//   system size is measured (the inline size removed) and the product written inline; re-measured when the page
//   comes back (the system setting may have changed meanwhile).
// - Desktop and browsers: 100% (the browser's own setting) × --fs-user.
// Remembered in this browser; 标准 (1) removes everything we set. Everything in rem follows (Tailwind sizes).
import { ref, watch } from "vue";

export const FONT_SCALES = [0.88, 1, 1.18, 1.35] as const;
export type FontScale = (typeof FONT_SCALES)[number];
const KEY = "fontScale";

export function readFontScale(): FontScale {
  try {
    const v = Number(localStorage.getItem(KEY));
    return (FONT_SCALES as readonly number[]).includes(v) ? (v as FontScale) : 1;
  } catch {
    return 1;
  }
}

/** Writes `scale` onto the root: --fs-user everywhere, plus the measured product inline under iOS Dynamic Type. */
export function applyFontScale(root: HTMLElement, scale: number, win: Window = window): void {
  root.style.removeProperty("font-size");
  root.style.removeProperty("--fs-user");
  if (scale === 1) return;
  // Measured before --fs-user is set again, so the system size never includes the old scale.
  const system = root.dataset.platform === "ios" ? parseFloat(win.getComputedStyle(root).fontSize) : 0;
  root.style.setProperty("--fs-user", String(scale));
  if (system > 0) root.style.fontSize = `${Math.round(system * scale * 100) / 100}px`;
}

const scale = ref<FontScale>(1);
let started = false;

/** Applies the remembered scale and keeps <html> in step. Call once at startup (after initPlatform). */
export function trackFontScale(win: Window = window): void {
  if (started) return;
  started = true;
  scale.value = readFontScale();
  const apply = () => applyFontScale(win.document.documentElement, scale.value, win);
  watch(scale, apply, { immediate: true });
  win.document.addEventListener("visibilitychange", () => win.document.visibilityState === "visible" && apply());
}

export function useFontScale() {
  if (!started && typeof window !== "undefined") trackFontScale(window);
  return {
    scale,
    setScale(s: FontScale) {
      scale.value = s;
      try {
        if (s === 1) localStorage.removeItem(KEY);
        else localStorage.setItem(KEY, String(s));
      } catch {
        /* private mode: this page only */
      }
    },
  };
}
