// The app proper, imported by main.ts once the interface language is loaded, so module-level
// strings (t() in plain .ts files) are already in that language.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { createPinia } from "pinia";
import { createApp } from "vue";
import { ApiError } from "./api/client";
import { endSessionOn401 } from "./api/session";
import { startCache } from "./api/persistCache";
import { DEFAULT_STALE_MS, trackFetches } from "./lib/liveCache";
import { APP_VERSION } from "./lib/appVersion";
import { nativeHost } from "./lib/host";
import { initClientRuntime } from "./lib/runtimeOrigin";
import { installPageTransitions } from "./lib/transitions";
import { installSelectionHaptics } from "./lib/haptics";
import { usePlatform } from "./lib/platform";
import { attachDemo, demoHistory } from "@/design/demo/bridge";
import App from "./App.vue";
import i18n from "./i18n";
import { makeRouter } from "./router";

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: DEFAULT_STALE_MS,
      // Switching away from a project and back keeps its cache (the stream resumes and replays).
      gcTime: 30 * 60_000,
      // Polling (refetchInterval) pauses while the tab is in the background (the default, kept);
      // the event streams keep the cache up to date there. Back in the foreground (visibilitychange)
      // only the queries stale by their own rule are refetched: the ones the stream covers stay
      // (liveStaleTime), nothing reloads.
      refetchOnWindowFocus: true,
      // 4xx answers are final; retry only network errors and 5xx.
      retry: (count, error) => count < 2 && !(error instanceof ApiError && error.status < 500),
    },
  },
});

// What the event streams keep fresh: fetch times and writes made during a fetch (lib/liveCache.ts).
trackFetches(queryClient);

// A 401 anywhere means the session ended (api/session.ts).
endSessionOn401(queryClient);

// Load the client shell's server + Bearer credentials (if inside Electron/Capacitor) and the cache on
// disk first, then mount the app; if no server is configured yet in the client shell, initClientRuntime
// opens the server picker and returns false.
void Promise.all([initClientRuntime(), startCache(queryClient, __BUILD_ID__)]).then(([ready]) => {
  if (!ready) return;
  nativeHost()?.setWebVersion?.(APP_VERSION);
  const router = makeRouter(queryClient, demoHistory());
  attachDemo(router);
  const { platform, shell } = usePlatform();
  // Push / pop transitions in the phone and tablet one-column layout (ShellFrame marks it data-single).
  installPageTransitions(router, {
    target: () => document.querySelector<HTMLElement>("[data-single] [data-main] > [data-scroller]"),
    enabled: () => platform !== "desktop" && document.querySelector("[data-single]") !== null,
    browserAnimatesHistory: platform === "ios" && shell === "browser",
  });
  if (platform !== "desktop") installSelectionHaptics();
  createApp(App).use(i18n).use(createPinia()).use(VueQueryPlugin, { queryClient }).use(router).mount("#app");
});
