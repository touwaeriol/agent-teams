import { createApp } from "vue";
import { initLocale } from "./i18n";
import { currentPath, isChunkLoadError, reloadTo } from "./lib/staleChunk";
import "./lib/theme";
import { trackPane } from "./lib/layout";
import { trackFontScale } from "./lib/fontScale";
import { trackMotion } from "./lib/motion";
import { initPlatform } from "./lib/platform";
import { trackVisualViewport } from "./lib/visualViewport";
// Order matters: fonts, tokens + preflight, Element Plus, its theme, then Tailwind utilities (win last).
import "./styles/fonts.css";
import "./styles/base.css";
import "element-plus/dist/index.css";
import "element-plus/theme-chalk/dark/css-vars.css";
import "./styles/element.css";
import "./styles/color-mix-fallback.css";
import "./styles/index.css";

// <html data-platform data-shell data-pane data-motion …> before the first paint; the app box follows the on-screen keyboard (styles/base.css #app).
initPlatform();
trackPane();
trackMotion();
trackFontScale();
trackVisualViewport();

// Dev-only office renderer demo (no backend, no login): /dev/office under `npm run dev`.
const officeDemo = import.meta.env.DEV && window.location.pathname.startsWith("/dev/office");

if (officeDemo) {
  void import("./office/demo/OfficeDemo.vue").then((m) => createApp(m.default).mount("#app"));
} else {
  // The language first, then the app (bootstrap.ts), so every string loads in that language. A language pack this page
  // cannot load (a deploy since index.html was fetched) reloads the page once; otherwise the app starts in Chinese.
  void initLocale()
    .then(() => false, (e: unknown) => isChunkLoadError(e) && reloadTo(currentPath()))
    .then((reloading) => reloading || import("./bootstrap"));
}
