// The app proper, imported by main.ts once the interface language is loaded, so module-level
// strings (t() in plain .ts files) are already in that language.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { createPinia } from "pinia";
import { createApp } from "vue";
import { ApiError } from "./api/client";
import { endSessionOn401 } from "./api/session";
import { startCache } from "./api/persistCache";
import { DEFAULT_STALE_MS, trackFetches } from "./lib/liveCache";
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

// The cache on disk first (a reload shows the lists at once, then refetches them), then the app;
// startCache never fails, so the app always mounts.
void startCache(queryClient, __BUILD_ID__).then(() =>
  createApp(App)
    .use(i18n)
    .use(createPinia())
    .use(VueQueryPlugin, { queryClient })
    .use(makeRouter(queryClient))
    .mount("#app"),
);
