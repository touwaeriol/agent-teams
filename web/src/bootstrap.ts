// The app proper, imported by main.ts once the interface language is loaded, so module-level
// strings (t() in plain .ts files) are already in that language.
import { QueryClient, VueQueryPlugin } from "@tanstack/vue-query";
import { createPinia } from "pinia";
import { createApp } from "vue";
import { ApiError } from "./api/client";
import { DB_NAME, persistCache, restoreCache } from "./api/persistCache";
import { idbStore } from "./lib/idbStore";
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
      // the event streams keep the cache up to date there.
      refetchOnWindowFocus: false,
      // 4xx answers are final; retry only network errors and 5xx.
      retry: (count, error) => count < 2 && !(error instanceof ApiError && error.status < 500),
    },
  },
});

// What the event streams keep fresh: fetch times and writes made during a fetch (lib/liveCache.ts).
trackFetches(queryClient);

// A 401 anywhere (/api/me too: a user restored from disk) means the session ended: drop the user
// so the app shows the login page (and the cache on disk is wiped, persistCache.ts).
queryClient.getQueryCache().subscribe((event) => {
  const error = event.query.state.error;
  if (event.type === "updated" && error instanceof ApiError && error.status === 401 && queryClient.getQueryData(["me"]) !== null) {
    queryClient.setQueryData(["me"], null);
  }
});

// The cache on disk first (a reload shows the lists at once, then refetches them), then the app.
const disk = idbStore(DB_NAME);
void restoreCache(queryClient, disk, __BUILD_ID__).then((user) => {
  persistCache(queryClient, disk, __BUILD_ID__, user);
  createApp(App)
    .use(i18n)
    .use(createPinia())
    .use(VueQueryPlugin, { queryClient })
    .use(makeRouter(queryClient))
    .mount("#app");
});
