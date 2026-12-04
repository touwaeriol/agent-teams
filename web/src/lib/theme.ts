// Light by default; the choice is remembered in this browser. The `dark` class on <html> drives
// both our tokens (styles/base.css) and Element Plus' dark variables.
import { ref, watch } from "vue";
import { nativeHost } from "./host";

export type Theme = "light" | "dark";

/** The page background of each theme (--background in styles/base.css): the browser / PWA status bar colour.
 *  index.html sets the same values before first paint (its theme-color meta and inline script): change both together. */
export const THEME_COLOR: Record<Theme, string> = { light: "#fafaf8", dark: "#12131c" };

export function readTheme(): Theme {
  try {
    return localStorage.getItem("theme") === "dark" ? "dark" : "light";
  } catch {
    return "light";
  }
}

const theme = ref<Theme>(readTheme());

watch(
  theme,
  (t) => {
    document.documentElement.classList.toggle("dark", t === "dark");
    document.querySelectorAll<HTMLMetaElement>('meta[name="theme-color"]').forEach((m) => (m.content = THEME_COLOR[t]));
    nativeHost()?.setTheme?.(t); // the mobile app's status bar text
    try {
      localStorage.setItem("theme", t);
    } catch {
      /* private mode: keep it for this page only */
    }
  },
  { immediate: true },
);

export function useTheme() {
  return { theme, setTheme: (t: Theme) => (theme.value = t) };
}
